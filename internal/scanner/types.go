// Package scanner implements pluggable vulnerability scanning (Grype & Trivy)
// using ephemeral Docker containers (zero bloat in Docking's image, zero idle RAM)
// or local CLI binaries when installed, plus Safe-Pull policy evaluation and
// JSON/CSV/SARIF export.
package scanner

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

type Engine string

const (
	EngineGrype Engine = "grype"
	EngineTrivy Engine = "trivy"
)

type Mode string

const (
	ModeAuto   Mode = "auto"
	ModeDocker Mode = "docker"
	ModeCLI    Mode = "cli"
)

const (
	GrypeDockerImage = "anchore/grype:latest"
	TrivyDockerImage = "aquasec/trivy:latest"
)

// ScannerImage returns the Docker image and approximate compressed download size (MB).
func ScannerImage(engine Engine) (imageRef string, approxMB int) {
	if engine == EngineTrivy {
		return TrivyDockerImage, 64
	}
	return GrypeDockerImage, 31
}

// Status describes whether the selected scanner is ready to run without pulling.
type Status struct {
	Engine      Engine `json:"engine"`
	Mode        Mode   `json:"mode"`
	Image       string `json:"image"`
	ApproxMB    int    `json:"approxMb"`
	Ready       bool   `json:"ready"`
	Via         string `json:"via"` // "cli" | "docker" | "not_pulled"
}

// Finding represents a normalized CVE vulnerability entry.
type Finding struct {
	ID               string `json:"id"`
	Severity         string `json:"severity"` // CRITICAL | HIGH | MEDIUM | LOW | UNKNOWN
	PackageName      string `json:"packageName"`
	InstalledVersion string `json:"installedVersion"`
	FixedVersion     string `json:"fixedVersion,omitempty"`
	Title            string `json:"title,omitempty"`
	URL              string `json:"url,omitempty"`
}

// ScanReport is the normalized vulnerability report cached in SQLite by digest.
type ScanReport struct {
	ImageDigest     string    `json:"imageDigest"`
	ImageRef        string    `json:"imageRef"`
	Scanner         string    `json:"scanner"`
	CriticalCount   int       `json:"criticalCount"`
	HighCount       int       `json:"highCount"`
	MediumCount     int       `json:"mediumCount"`
	LowCount        int       `json:"lowCount"`
	FixableCritical int       `json:"fixableCritical"`
	FixableHigh     int       `json:"fixableHigh"`
	Findings        []Finding `json:"findings"`
	ScannedAt       time.Time `json:"scannedAt"`
}

// Policy defines Safe-Pull gating thresholds. Negative values disable that threshold.
type Policy struct {
	ScannerEngine        Engine `json:"scannerEngine"`
	ScannerMode          Mode   `json:"scannerMode"`
	SafePullEnabled      bool   `json:"safePullEnabled"`
	BlockRegressionsOnly bool   `json:"blockRegressionsOnly"`
	MaxCritical          int    `json:"maxCritical"`
	MaxHigh              int    `json:"maxHigh"`
}

// DefaultPolicy returns sensible homelab defaults (Grype ~31 MB, Safe-Pull opt-in,
// delta-aware regression gating on Critical CVEs).
func DefaultPolicy() Policy {
	return Policy{
		ScannerEngine:        EngineGrype,
		ScannerMode:          ModeAuto,
		SafePullEnabled:      false,
		BlockRegressionsOnly: true,
		MaxCritical:          0,
		MaxHigh:              -1,
	}
}

// GateDecision is the result of evaluating a ScanReport against a Safe-Pull Policy.
type GateDecision struct {
	Allowed          bool   `json:"allowed"`
	Reason           string `json:"reason,omitempty"`
	Note             string `json:"note,omitempty"`
	CriticalCount    int    `json:"criticalCount"`
	HighCount        int    `json:"highCount"`
	BaselineCritical *int   `json:"baselineCritical,omitempty"`
	BaselineHigh     *int   `json:"baselineHigh,omitempty"`
}

// EvaluatePolicy checks whether report passes the Safe-Pull policy thresholds
// without a baseline comparison.
func EvaluatePolicy(report *ScanReport, policy Policy) GateDecision {
	return EvaluatePolicyWithBaseline(report, nil, policy)
}

// EvaluatePolicyWithBaseline checks whether candidate passes the Safe-Pull
// policy, comparing against baseline when policy.BlockRegressionsOnly is enabled.
// Updates that reduce or maintain CVE counts compared to the running baseline
// are allowed even if absolute counts remain above MaxCritical/MaxHigh.
func EvaluatePolicyWithBaseline(candidate, baseline *ScanReport, policy Policy) GateDecision {
	if candidate == nil {
		return GateDecision{Allowed: true}
	}
	crit := candidate.CriticalCount
	high := candidate.HighCount

	exceedsCrit := policy.MaxCritical >= 0 && crit > policy.MaxCritical
	exceedsHigh := policy.MaxHigh >= 0 && high > policy.MaxHigh

	if !exceedsCrit && !exceedsHigh {
		return GateDecision{
			Allowed:       true,
			CriticalCount: crit,
			HighCount:     high,
		}
	}

	if policy.BlockRegressionsOnly && baseline != nil {
		baseCrit := baseline.CriticalCount
		baseHigh := baseline.HighCount
		critRegressed := exceedsCrit && crit > baseCrit
		highRegressed := exceedsHigh && high > baseHigh

		if !critRegressed && !highRegressed {
			var notes []string
			if exceedsCrit {
				if crit < baseCrit {
					notes = append(notes, fmt.Sprintf("improved Critical: %d → %d", baseCrit, crit))
				} else {
					notes = append(notes, fmt.Sprintf("unchanged Critical: %d → %d", baseCrit, crit))
				}
			}
			if exceedsHigh {
				if high < baseHigh {
					notes = append(notes, fmt.Sprintf("improved High: %d → %d", baseHigh, high))
				} else {
					notes = append(notes, fmt.Sprintf("unchanged High: %d → %d", baseHigh, high))
				}
			}
			return GateDecision{
				Allowed:          true,
				Note:             strings.Join(notes, ", "),
				CriticalCount:    crit,
				HighCount:        high,
				BaselineCritical: &baseCrit,
				BaselineHigh:     &baseHigh,
			}
		}

		var reasons []string
		if critRegressed {
			reasons = append(reasons, fmt.Sprintf("%d Critical (was %d, +%d regression; max %d)",
				crit, baseCrit, crit-baseCrit, policy.MaxCritical))
		}
		if highRegressed {
			reasons = append(reasons, fmt.Sprintf("%d High (was %d, +%d regression; max %d)",
				high, baseHigh, high-baseHigh, policy.MaxHigh))
		}
		return GateDecision{
			Allowed:          false,
			Reason:           strings.Join(reasons, ", "),
			CriticalCount:    crit,
			HighCount:        high,
			BaselineCritical: &baseCrit,
			BaselineHigh:     &baseHigh,
		}
	}

	var reasons []string
	if exceedsCrit {
		reasons = append(reasons, fmt.Sprintf("%d Critical (max %d)", crit, policy.MaxCritical))
	}
	if exceedsHigh {
		reasons = append(reasons, fmt.Sprintf("%d High (max %d)", high, policy.MaxHigh))
	}
	return GateDecision{
		Allowed:       false,
		Reason:        strings.Join(reasons, ", "),
		CriticalCount: crit,
		HighCount:     high,
	}
}

// summarizeFindings computes counts and sorts findings by severity descending.
func summarizeFindings(report *ScanReport) {
	sevRank := map[string]int{
		"CRITICAL": 4,
		"HIGH":     3,
		"MEDIUM":   2,
		"LOW":      1,
		"UNKNOWN":  0,
	}

	// Deduplicate by (ID, PackageName, InstalledVersion)
	seen := make(map[string]struct{}, len(report.Findings))
	dedup := make([]Finding, 0, len(report.Findings))
	for _, f := range report.Findings {
		f.Severity = normalizeSeverity(f.Severity)
		key := f.ID + "|" + f.PackageName + "|" + f.InstalledVersion
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		dedup = append(dedup, f)
	}

	sort.Slice(dedup, func(i, j int) bool {
		ri, rj := sevRank[dedup[i].Severity], sevRank[dedup[j].Severity]
		if ri != rj {
			return ri > rj
		}
		return dedup[i].ID < dedup[j].ID
	})

	report.Findings = dedup
	report.CriticalCount, report.HighCount, report.MediumCount, report.LowCount = 0, 0, 0, 0
	report.FixableCritical, report.FixableHigh = 0, 0
	for _, f := range dedup {
		hasFix := strings.TrimSpace(f.FixedVersion) != ""
		switch f.Severity {
		case "CRITICAL":
			report.CriticalCount++
			if hasFix {
				report.FixableCritical++
			}
		case "HIGH":
			report.HighCount++
			if hasFix {
				report.FixableHigh++
			}
		case "MEDIUM":
			report.MediumCount++
		case "LOW":
			report.LowCount++
		}
	}
}

func normalizeSeverity(s string) string {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "CRITICAL":
		return "CRITICAL"
	case "HIGH":
		return "HIGH"
	case "MEDIUM", "MODERATE":
		return "MEDIUM"
	case "LOW", "NEGLIGIBLE":
		return "LOW"
	default:
		return "UNKNOWN"
	}
}

// ParseGrypeJSON parses `grype <image> -o json` stdout into a normalized ScanReport.
func ParseGrypeJSON(data []byte, imageRef, imageDigest string) (*ScanReport, error) {
	var raw struct {
		Matches []struct {
			Vulnerability struct {
				ID          string   `json:"id"`
				Severity    string   `json:"severity"`
				Description string   `json:"description"`
				DataSource  string   `json:"dataSource"`
				URLs        []string `json:"urls"`
				Fix         struct {
					Versions []string `json:"versions"`
					State    string   `json:"state"`
				} `json:"fix"`
			} `json:"vulnerability"`
			Artifact struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"artifact"`
		} `json:"matches"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse grype JSON: %w", err)
	}

	report := &ScanReport{
		ImageDigest: imageDigest,
		ImageRef:    imageRef,
		Scanner:     string(EngineGrype),
		Findings:    make([]Finding, 0, len(raw.Matches)),
		ScannedAt:   time.Now().UTC(),
	}

	for _, m := range raw.Matches {
		fixed := ""
		if len(m.Vulnerability.Fix.Versions) > 0 {
			fixed = strings.Join(m.Vulnerability.Fix.Versions, ", ")
		}
		link := m.Vulnerability.DataSource
		if link == "" && len(m.Vulnerability.URLs) > 0 {
			link = m.Vulnerability.URLs[0]
		}
		title := m.Vulnerability.Description
		if len(title) > 160 {
			title = title[:157] + "..."
		}
		report.Findings = append(report.Findings, Finding{
			ID:               m.Vulnerability.ID,
			Severity:         m.Vulnerability.Severity,
			PackageName:      m.Artifact.Name,
			InstalledVersion: m.Artifact.Version,
			FixedVersion:     fixed,
			Title:            title,
			URL:              link,
		})
	}
	summarizeFindings(report)
	return report, nil
}

// ParseTrivyJSON parses `trivy image --format json` stdout into a normalized ScanReport.
func ParseTrivyJSON(data []byte, imageRef, imageDigest string) (*ScanReport, error) {
	var raw struct {
		Results []struct {
			Vulnerabilities []struct {
				VulnerabilityID  string `json:"VulnerabilityID"`
				PkgName          string `json:"PkgName"`
				InstalledVersion string `json:"InstalledVersion"`
				FixedVersion     string `json:"FixedVersion"`
				Severity         string `json:"Severity"`
				Title            string `json:"Title"`
				PrimaryURL       string `json:"PrimaryURL"`
			} `json:"Vulnerabilities"`
		} `json:"Results"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse trivy JSON: %w", err)
	}

	report := &ScanReport{
		ImageDigest: imageDigest,
		ImageRef:    imageRef,
		Scanner:     string(EngineTrivy),
		Findings:    make([]Finding, 0),
		ScannedAt:   time.Now().UTC(),
	}
	for _, res := range raw.Results {
		for _, v := range res.Vulnerabilities {
			report.Findings = append(report.Findings, Finding{
				ID:               v.VulnerabilityID,
				Severity:         v.Severity,
				PackageName:      v.PkgName,
				InstalledVersion: v.InstalledVersion,
				FixedVersion:     v.FixedVersion,
				Title:            v.Title,
				URL:              v.PrimaryURL,
			})
		}
	}
	summarizeFindings(report)
	return report, nil
}

// ─── Exporters (JSON, CSV, SARIF) ─────────────────────────────────────────────

func ExportCSV(report *ScanReport) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"CVE", "Severity", "Package", "Installed", "Fixed", "Title", "URL"})
	for _, f := range report.Findings {
		_ = w.Write([]string{f.ID, f.Severity, f.PackageName, f.InstalledVersion, f.FixedVersion, f.Title, f.URL})
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

func ExportSARIF(report *ScanReport) ([]byte, error) {
	results := make([]map[string]any, 0, len(report.Findings))
	rules := make([]map[string]any, 0, len(report.Findings))
	seenRule := make(map[string]bool)

	for _, f := range report.Findings {
		level := "note"
		switch f.Severity {
		case "CRITICAL", "HIGH":
			level = "error"
		case "MEDIUM":
			level = "warning"
		}
		if !seenRule[f.ID] {
			seenRule[f.ID] = true
			rules = append(rules, map[string]any{
				"id":               f.ID,
				"shortDescription": map[string]string{"text": f.Title},
				"helpUri":          f.URL,
			})
		}
		msg := fmt.Sprintf("%s in %s@%s", f.ID, f.PackageName, f.InstalledVersion)
		if f.FixedVersion != "" {
			msg += fmt.Sprintf(" (fixed in %s)", f.FixedVersion)
		}
		results = append(results, map[string]any{
			"ruleId":  f.ID,
			"level":   level,
			"message": map[string]string{"text": msg},
			"locations": []map[string]any{
				{
					"physicalLocation": map[string]any{
						"artifactLocation": map[string]string{"uri": report.ImageRef},
					},
				},
			},
		})
	}

	doc := map[string]any{
		"$schema": "https://json.schemastore.org/sarif-2.1.0.json",
		"version": "2.1.0",
		"runs": []map[string]any{
			{
				"tool": map[string]any{
					"driver": map[string]any{
						"name":  "docking-" + report.Scanner,
						"rules": rules,
					},
				},
				"results": results,
			},
		},
	}
	return json.MarshalIndent(doc, "", "  ")
}
