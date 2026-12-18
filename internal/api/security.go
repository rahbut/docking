package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/rahbut/docking/internal/db"
	"github.com/rahbut/docking/internal/docker"
	"github.com/rahbut/docking/internal/operations"
	"github.com/rahbut/docking/internal/scanner"
	"github.com/rahbut/docking/internal/stacks"
)

const (
	settingScannerEngine           = "scannerEngine"
	settingScannerMode             = "scannerMode"
	settingSafePullEnabled         = "safePullEnabled"
	settingSafePullRegressionsOnly = "safePullBlockRegressionsOnly"
	settingSafePullMaxCrit         = "safePullMaxCritical"
	settingSafePullMaxHigh         = "safePullMaxHigh"
)

func (s *Server) loadSecurityPolicy(ctx context.Context) scanner.Policy {
	p := scanner.DefaultPolicy()
	if v, err := s.Store.GetSetting(ctx, settingScannerEngine); err == nil {
		if v == string(scanner.EngineTrivy) {
			p.ScannerEngine = scanner.EngineTrivy
		} else if v == string(scanner.EngineGrype) {
			p.ScannerEngine = scanner.EngineGrype
		}
	}
	if v, err := s.Store.GetSetting(ctx, settingScannerMode); err == nil {
		switch scanner.Mode(v) {
		case scanner.ModeAuto, scanner.ModeDocker, scanner.ModeCLI:
			p.ScannerMode = scanner.Mode(v)
		}
	}
	if v, err := s.Store.GetSetting(ctx, settingSafePullEnabled); err == nil {
		p.SafePullEnabled = v == "true" || v == "1"
	}
	if v, err := s.Store.GetSetting(ctx, settingSafePullRegressionsOnly); err == nil {
		p.BlockRegressionsOnly = v != "false" && v != "0"
	}
	if v, err := s.Store.GetSetting(ctx, settingSafePullMaxCrit); err == nil {
		if n, err2 := strconv.Atoi(v); err2 == nil {
			p.MaxCritical = n
		}
	}
	if v, err := s.Store.GetSetting(ctx, settingSafePullMaxHigh); err == nil {
		if n, err2 := strconv.Atoi(v); err2 == nil {
			p.MaxHigh = n
		}
	}
	return p
}

func (s *Server) saveSecurityPolicy(ctx context.Context, p scanner.Policy) {
	_ = s.Store.UpsertSetting(ctx, settingScannerEngine, string(p.ScannerEngine), "security")
	_ = s.Store.UpsertSetting(ctx, settingScannerMode, string(p.ScannerMode), "security")
	_ = s.Store.UpsertSetting(ctx, settingSafePullEnabled, strconv.FormatBool(p.SafePullEnabled), "security")
	_ = s.Store.UpsertSetting(ctx, settingSafePullRegressionsOnly, strconv.FormatBool(p.BlockRegressionsOnly), "security")
	_ = s.Store.UpsertSetting(ctx, settingSafePullMaxCrit, strconv.Itoa(p.MaxCritical), "security")
	_ = s.Store.UpsertSetting(ctx, settingSafePullMaxHigh, strconv.Itoa(p.MaxHigh), "security")
}

func (s *Server) persistScanReport(ctx context.Context, envID string, rep *scanner.ScanReport) error {
	findingsJSON, err := json.Marshal(rep.Findings)
	if err != nil {
		findingsJSON = []byte("[]")
	}
	return s.Store.UpsertCVEScan(ctx, db.CVEScanRecord{
		EnvironmentID:   envID,
		ImageDigest:     rep.ImageDigest,
		ImageRef:        rep.ImageRef,
		Scanner:         rep.Scanner,
		CriticalCount:   rep.CriticalCount,
		HighCount:       rep.HighCount,
		MediumCount:     rep.MediumCount,
		LowCount:        rep.LowCount,
		FixableCritical: rep.FixableCritical,
		FixableHigh:     rep.FixableHigh,
		FindingsJSON:    string(findingsJSON),
	})
}

func recordToReport(rec *db.CVEScanRecord) *scanner.ScanReport {
	var findings []scanner.Finding
	_ = json.Unmarshal([]byte(rec.FindingsJSON), &findings)
	if findings == nil {
		findings = []scanner.Finding{}
	}
	return &scanner.ScanReport{
		ImageDigest:     rec.ImageDigest,
		ImageRef:        rec.ImageRef,
		Scanner:         rec.Scanner,
		CriticalCount:   rec.CriticalCount,
		HighCount:       rec.HighCount,
		MediumCount:     rec.MediumCount,
		LowCount:        rec.LowCount,
		FixableCritical: rec.FixableCritical,
		FixableHigh:     rec.FixableHigh,
		Findings:        findings,
		ScannedAt:       rec.ScannedAt,
	}
}

// ─── Security Status & Policy Handlers ────────────────────────────────────────

func (s *Server) handleSecurityStatus(w http.ResponseWriter, r *http.Request) {
	policy := s.loadSecurityPolicy(r.Context())
	var status scanner.Status
	if s.Scanner != nil {
		status = s.Scanner.Status(r.Context(), policy.ScannerEngine, policy.ScannerMode)
	} else {
		img, mb := scanner.ScannerImage(policy.ScannerEngine)
		status = scanner.Status{
			Engine:   policy.ScannerEngine,
			Mode:     policy.ScannerMode,
			Image:    img,
			ApproxMB: mb,
			Via:      "not_pulled",
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"scanner": status,
		"policy":  policy,
	})
}

func (s *Server) handleGetSecurityPolicy(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"policy": s.loadSecurityPolicy(r.Context()),
	})
}

func (s *Server) handleUpdateSecurityPolicy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	current := s.loadSecurityPolicy(ctx)

	var req struct {
		ScannerEngine        string `json:"scannerEngine"`
		ScannerMode          string `json:"scannerMode"`
		SafePullEnabled      *bool  `json:"safePullEnabled"`
		BlockRegressionsOnly *bool  `json:"blockRegressionsOnly"`
		MaxCritical          *int   `json:"maxCritical"`
		MaxHigh              *int   `json:"maxHigh"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if req.ScannerEngine != "" {
		switch scanner.Engine(req.ScannerEngine) {
		case scanner.EngineGrype, scanner.EngineTrivy:
			current.ScannerEngine = scanner.Engine(req.ScannerEngine)
		default:
			writeError(w, http.StatusBadRequest, "scannerEngine must be 'grype' or 'trivy'")
			return
		}
	}
	if req.ScannerMode != "" {
		switch scanner.Mode(req.ScannerMode) {
		case scanner.ModeAuto, scanner.ModeDocker, scanner.ModeCLI:
			current.ScannerMode = scanner.Mode(req.ScannerMode)
		default:
			writeError(w, http.StatusBadRequest, "scannerMode must be 'auto', 'docker', or 'cli'")
			return
		}
	}
	if req.SafePullEnabled != nil {
		current.SafePullEnabled = *req.SafePullEnabled
	}
	if req.BlockRegressionsOnly != nil {
		current.BlockRegressionsOnly = *req.BlockRegressionsOnly
	}
	if req.MaxCritical != nil {
		current.MaxCritical = *req.MaxCritical
	}
	if req.MaxHigh != nil {
		current.MaxHigh = *req.MaxHigh
	}

	s.saveSecurityPolicy(ctx, current)
	s.recordAudit(ctx, r, "local", "security_policy", string(current.ScannerEngine), "update", "ok")

	var status scanner.Status
	if s.Scanner != nil {
		status = s.Scanner.Status(ctx, current.ScannerEngine, current.ScannerMode)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"policy":  current,
		"scanner": status,
	})
}

func (s *Server) handlePullScannerImage(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	if s.Scanner == nil {
		writeError(w, http.StatusServiceUnavailable, "scanner unavailable")
		return
	}
	policy := s.loadSecurityPolicy(r.Context())
	engine := policy.ScannerEngine
	var req struct {
		Engine string `json:"engine"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.Engine == string(scanner.EngineTrivy) || req.Engine == string(scanner.EngineGrype) {
		engine = scanner.Engine(req.Engine)
	}

	imgRef, _ := scanner.ScannerImage(engine)
	op := s.Ops.Start(provider.ID(), imgRef, "pull-scanner", func(ctx context.Context, out io.Writer) error {
		return s.Scanner.PullScannerImage(ctx, engine, out)
	})
	s.recordAudit(r.Context(), r, provider.ID(), "scanner", imgRef, "pull", "ok")
	writeJSON(w, http.StatusAccepted, map[string]any{"operationId": op.ID, "operation": op.Snapshot()})
}

// ─── Scan Cache & Export Handlers ─────────────────────────────────────────────

// reconcileCVEScans prunes cached CVE scan records whose image digest no longer
// exists on the Docker host, or whose tag (image_ref) now points to a different
// digest on the host (e.g. an unpruned dangling image left behind after pull).
func (s *Server) reconcileCVEScans(ctx context.Context, envID string, imgs []docker.ImageSummary, scans []db.CVEScanRecord) []db.CVEScanRecord {
	if len(scans) == 0 {
		return scans
	}

	presentDigests := make(map[string]bool, len(imgs)*2)
	tagToDigests := make(map[string]map[string]bool, len(imgs))

	for _, img := range imgs {
		imgDigests := make([]string, 0, 1+len(img.Digests))
		if img.ID != "" {
			presentDigests[img.ID] = true
			imgDigests = append(imgDigests, img.ID)
		}
		for _, rd := range img.Digests {
			sha := rd
			if idx := strings.Index(rd, "@"); idx >= 0 {
				sha = rd[idx+1:]
			}
			if sha != "" {
				presentDigests[sha] = true
				imgDigests = append(imgDigests, sha)
			}
		}
		for _, tag := range img.RepoTags {
			if tag == "" || tag == "<dangling>" {
				continue
			}
			m, ok := tagToDigests[tag]
			if !ok {
				m = make(map[string]bool, len(imgDigests))
				tagToDigests[tag] = m
			}
			for _, d := range imgDigests {
				m[d] = true
			}
		}
	}

	kept := make([]db.CVEScanRecord, 0, len(scans))
	var staleDigests []string
	for _, sc := range scans {
		if !presentDigests[sc.ImageDigest] {
			staleDigests = append(staleDigests, sc.ImageDigest)
			continue
		}
		if sc.ImageRef != "" && !strings.HasPrefix(sc.ImageRef, "sha256:") {
			if currentDigests, tagExists := tagToDigests[sc.ImageRef]; tagExists && !currentDigests[sc.ImageDigest] {
				staleDigests = append(staleDigests, sc.ImageDigest)
				continue
			}
		}
		kept = append(kept, sc)
	}

	if len(staleDigests) > 0 {
		_ = s.Store.DeleteCVEScansByDigests(ctx, envID, staleDigests)
	}
	return kept
}

func (s *Server) handleListCVEScans(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	scans, err := s.Store.ListCVEScans(r.Context(), provider.ID())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if imgs, imgErr := provider.ListImages(r.Context()); imgErr == nil {
		scans = s.reconcileCVEScans(r.Context(), provider.ID(), imgs, scans)
	}

	var totalCrit, totalHigh, totalMed, totalLow, totalFixCrit int
	for _, sc := range scans {
		totalCrit += sc.CriticalCount
		totalHigh += sc.HighCount
		totalMed += sc.MediumCount
		totalLow += sc.LowCount
		totalFixCrit += sc.FixableCritical
	}

	var activeScan *operations.Snapshot
	if s.Ops != nil {
		if op, running := s.Ops.FindRunning(provider.ID(), "scan-all", ""); running {
			snap := op.Snapshot()
			activeScan = &snap
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"scans":      scans,
		"activeScan": activeScan,
		"totals": map[string]int{
			"scannedImages":   len(scans),
			"critical":        totalCrit,
			"fixableCritical": totalFixCrit,
			"high":            totalHigh,
			"medium":          totalMed,
			"low":             totalLow,
		},
	})
}

func unescapeParam(r *http.Request, key string) string {
	raw := chi.URLParam(r, key)
	if decoded, err := url.PathUnescape(raw); err == nil {
		return decoded
	}
	return raw
}

func (s *Server) handleGetCVEScan(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	digest := unescapeParam(r, "digest")
	rec, err := s.Store.GetCVEScanByDigest(r.Context(), provider.ID(), digest)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "scan not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, recordToReport(rec))
}

func (s *Server) handleExportCVEScan(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	digest := unescapeParam(r, "digest")
	rec, err := s.Store.GetCVEScanByDigest(r.Context(), provider.ID(), digest)
	if err != nil {
		writeError(w, http.StatusNotFound, "scan not found")
		return
	}
	report := recordToReport(rec)
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "json"
	}

	safeName := strings.ReplaceAll(strings.ReplaceAll(report.ImageRef, "/", "_"), ":", "_")
	switch format {
	case "csv":
		data, err := scanner.ExportCSV(report)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", safeName+"-cves.csv"))
		_, _ = w.Write(data)
	case "sarif":
		data, err := scanner.ExportSARIF(report)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/sarif+json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", safeName+".sarif.json"))
		_, _ = w.Write(data)
	default:
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", safeName+"-cves.json"))
		_ = json.NewEncoder(w).Encode(report)
	}
}

// ─── Trigger Scans (Single Image, All In-Use Images, Stack) ───────────────────

func (s *Server) handleScanImage(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	if s.Scanner == nil {
		writeError(w, http.StatusServiceUnavailable, "scanner unavailable")
		return
	}
	imageID := unescapeParam(r, "id")
	if existing, running := s.Ops.FindRunning(provider.ID(), "scan-image", imageID); running {
		writeJSON(w, http.StatusAccepted, map[string]any{
			"operationId":    existing.ID,
			"operation":      existing.Snapshot(),
			"alreadyRunning": true,
		})
		return
	}
	policy := s.loadSecurityPolicy(r.Context())

	op := s.Ops.Start(provider.ID(), imageID, "scan-image", func(ctx context.Context, out io.Writer) error {
		rep, err := s.Scanner.ScanImage(ctx, policy.ScannerEngine, policy.ScannerMode, imageID, out)
		if err != nil {
			return err
		}
		return s.persistScanReport(ctx, provider.ID(), rep)
	})
	s.recordAudit(r.Context(), r, provider.ID(), "image", imageID, "scan", "ok")
	writeJSON(w, http.StatusAccepted, map[string]any{"operationId": op.ID, "operation": op.Snapshot()})
}

func (s *Server) handleScanAllImages(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	if s.Scanner == nil {
		writeError(w, http.StatusServiceUnavailable, "scanner unavailable")
		return
	}
	if existing, running := s.Ops.FindRunning(provider.ID(), "scan-all", ""); running {
		writeJSON(w, http.StatusAccepted, map[string]any{
			"operationId":    existing.ID,
			"operation":      existing.Snapshot(),
			"alreadyRunning": true,
		})
		return
	}
	policy := s.loadSecurityPolicy(r.Context())

	op := s.Ops.Start(provider.ID(), "in-use-images", "scan-all", func(ctx context.Context, out io.Writer) error {
		imgs, err := provider.ListImages(ctx)
		if err != nil {
			return err
		}

		// Reconcile cached scans against current host images before scanning
		// so removed/superseded image digests don't linger in totals.
		if existingScans, lerr := s.Store.ListCVEScans(ctx, provider.ID()); lerr == nil {
			s.reconcileCVEScans(ctx, provider.ID(), imgs, existingScans)
		}

		var targets []string
		seen := make(map[string]bool)
		danglingInUse := 0
		for _, img := range imgs {
			if !img.InUse {
				continue
			}
			if img.Dangling {
				danglingInUse++
				continue
			}
			ref := img.ID
			if len(img.RepoTags) > 0 && img.RepoTags[0] != "<dangling>" {
				ref = img.RepoTags[0]
			}
			if !seen[ref] {
				seen[ref] = true
				targets = append(targets, ref)
			}
		}
		if danglingInUse > 0 {
			_, _ = fmt.Fprintf(out, "\x1b[33mℹ Skipping %d dangling in-use image(s) (recreate containers to use updated tags).\x1b[0m\r\n", danglingInUse)
		}
		if len(targets) == 0 {
			_, _ = fmt.Fprint(out, "No in-use images to scan.\r\n")
			return nil
		}
		_, _ = fmt.Fprintf(out, "\x1b[38;5;111mScanning %d in-use images with %s...\x1b[0m\r\n", len(targets), policy.ScannerEngine)
		succeeded, failed := 0, 0
		for i, ref := range targets {
			_, _ = fmt.Fprintf(out, "\r\n[%d/%d] %s\r\n", i+1, len(targets), ref)
			rep, err := s.Scanner.ScanImage(ctx, policy.ScannerEngine, policy.ScannerMode, ref, out)
			if err != nil {
				failed++
				_, _ = fmt.Fprintf(out, "\x1b[33m! skipped %s: %v\x1b[0m\r\n", ref, err)
				continue
			}
			if perr := s.persistScanReport(ctx, provider.ID(), rep); perr != nil {
				failed++
				_, _ = fmt.Fprintf(out, "\x1b[33m! failed to store report for %s: %v\x1b[0m\r\n", ref, perr)
				continue
			}
			succeeded++
		}
		_, _ = fmt.Fprintf(out, "\r\n\x1b[32m✓ Finished scanning %d/%d in-use images", succeeded, len(targets))
		if failed > 0 {
			_, _ = fmt.Fprintf(out, " (%d skipped/failed)", failed)
		}
		_, _ = fmt.Fprint(out, "\x1b[0m\r\n")
		if succeeded == 0 && failed > 0 {
			return fmt.Errorf("all %d image scans failed", failed)
		}
		return nil
	})
	s.recordAudit(r.Context(), r, provider.ID(), "security", "all", "scan_all", "ok")
	writeJSON(w, http.StatusAccepted, map[string]any{"operationId": op.ID, "operation": op.Snapshot()})
}

type stackServiceSecurity struct {
	Service string              `json:"service"`
	Image   string              `json:"image"`
	Digest  string              `json:"digest,omitempty"`
	Report  *scanner.ScanReport `json:"report,omitempty"`
}

func (s *Server) handleGetStackSecurity(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	name := chi.URLParam(r, "name")
	st, err := provider.GetStack(r.Context(), name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "stack not found")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	svcImages, _ := st.ServiceImages()
	svcNames := make([]string, 0, len(svcImages))
	for k := range svcImages {
		svcNames = append(svcNames, k)
	}
	sort.Strings(svcNames)

	out := make([]stackServiceSecurity, 0, len(svcNames))
	for _, svc := range svcNames {
		imgRef := svcImages[svc]
		item := stackServiceSecurity{Service: svc, Image: imgRef}
		if imgRef != "" && s.Scanner != nil {
			if digest, _, err := s.Scanner.ResolveImageDigest(r.Context(), imgRef); err == nil && digest != "" {
				item.Digest = digest
				if rec, err := s.Store.GetCVEScanByDigest(r.Context(), provider.ID(), digest); err == nil {
					item.Report = recordToReport(rec)
				}
			}
		}
		out = append(out, item)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"stack":    name,
		"services": out,
		"policy":   s.loadSecurityPolicy(r.Context()),
	})
}

func (s *Server) handleScanStack(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	if s.Scanner == nil {
		writeError(w, http.StatusServiceUnavailable, "scanner unavailable")
		return
	}
	name := chi.URLParam(r, "name")
	if existing, running := s.Ops.FindRunning(provider.ID(), "scan", name); running {
		writeJSON(w, http.StatusAccepted, map[string]any{
			"operationId":    existing.ID,
			"operation":      existing.Snapshot(),
			"alreadyRunning": true,
		})
		return
	}
	policy := s.loadSecurityPolicy(r.Context())

	op := s.Ops.Start(provider.ID(), name, "scan", func(ctx context.Context, out io.Writer) error {
		st, err := provider.GetStack(ctx, name)
		if err != nil {
			return err
		}
		svcImages, err := st.ServiceImages()
		if err != nil {
			return err
		}
		scanned := make(map[string]bool)
		for svc, imgRef := range svcImages {
			if imgRef == "" || scanned[imgRef] {
				continue
			}
			scanned[imgRef] = true
			_, _ = fmt.Fprintf(out, "\r\n\x1b[38;5;111mService %s (%s)\x1b[0m\r\n", svc, imgRef)
			rep, err := s.Scanner.ScanImage(ctx, policy.ScannerEngine, policy.ScannerMode, imgRef, out)
			if err != nil {
				return fmt.Errorf("scan %s: %w", imgRef, err)
			}
			_ = s.persistScanReport(ctx, provider.ID(), rep)
		}
		if len(scanned) == 0 {
			_, _ = fmt.Fprint(out, "No remote service images found in compose file.\r\n")
		}
		return nil
	})
	s.recordAudit(r.Context(), r, provider.ID(), "stack", name, "scan", "ok")
	writeJSON(w, http.StatusAccepted, map[string]any{"operationId": op.ID, "operation": op.Snapshot()})
}

// ─── Safe-Pull Protection (`POST .../stacks/{name}/safe-update`) ──────────────

type SafePullBlockedService struct {
	Service       string `json:"service"`
	Image         string `json:"image"`
	Digest        string `json:"digest"`
	Reason        string `json:"reason"`
	CriticalCount int    `json:"criticalCount"`
	HighCount     int    `json:"highCount"`
}

type SafePullBlockedMetadata struct {
	StackName string                   `json:"stackName"`
	Policy    scanner.Policy           `json:"policy"`
	Services  []SafePullBlockedService `json:"services"`
}

func (s *Server) handleStackSafeUpdate(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	if s.Scanner == nil {
		writeError(w, http.StatusServiceUnavailable, "scanner unavailable")
		return
	}
	name := chi.URLParam(r, "name")
	policy := s.loadSecurityPolicy(r.Context())

	op := s.Ops.Start(provider.ID(), name, "safe-update", func(ctx context.Context, out io.Writer) error {
		st, err := provider.GetStack(ctx, name)
		if err != nil {
			return err
		}
		if !st.DirExists() {
			return fmt.Errorf("compose file for stack %q is not present on disk", name)
		}
		if err := st.Load(); err != nil {
			return err
		}
		if err := st.ValidateDeploySafety(ctx); err != nil {
			_, _ = fmt.Fprintf(out, "\x1b[1;31mSafe-Update blocked by safety check:\x1b[0m %s\r\n", err.Error())
			return err
		}

		svcImages, err := st.ServiceImages()
		if err != nil {
			return err
		}

		svcNames := make([]string, 0, len(svcImages))
		for k := range svcImages {
			svcNames = append(svcNames, k)
		}
		sort.Strings(svcNames)

		// Capture baseline image identities BEFORE pulling so delta-aware
		// Safe-Pull can compare candidate images against what is actually
		// running right now (preferring the live container's ImageID).
		type baselineInfo struct {
			digest  string
			imageID string
		}
		baselines := make(map[string]baselineInfo, len(svcNames))
		if policy.BlockRegressionsOnly {
			runningImgByService := make(map[string]string)
			if containers, cerr := provider.ListContainers(ctx, true); cerr == nil {
				for _, c := range containers {
					if c.Stack == name && c.Service != "" && c.ImageID != "" {
						// Prefer running container over exited container if multiple exist
						if _, exists := runningImgByService[c.Service]; !exists || c.State == "running" {
							runningImgByService[c.Service] = c.ImageID
						}
					}
				}
			}
			for _, svc := range svcNames {
				imgRef := svcImages[svc]
				if imgRef == "" {
					continue
				}
				inspectRef := runningImgByService[svc]
				if inspectRef == "" {
					inspectRef = imgRef
				}
				if bDigest, bID, _, berr := s.Scanner.ResolveImageIdentity(ctx, inspectRef); berr == nil && bDigest != "" {
					baselines[svc] = baselineInfo{digest: bDigest, imageID: bID}
				}
			}
		}

		// Step 1/3: Pull candidate images
		_, _ = fmt.Fprint(out, "\x1b[1;36m[1/3] Pulling candidate images...\x1b[0m\r\n")
		if err := st.Pull(ctx, out); err != nil {
			return err
		}

		// Step 2/3: Scan candidate images (with SQLite digest cache)
		_, _ = fmt.Fprintf(out, "\r\n\x1b[1;36m[2/3] Scanning pulled images (%s)...\x1b[0m\r\n", policy.ScannerEngine)

		var blocked []SafePullBlockedService
		scannedReports := make(map[string]*scanner.ScanReport)

		loadOrScan := func(ref, digest string) (*scanner.ScanReport, error) {
			if rep := scannedReports[digest]; rep != nil {
				return rep, nil
			}
			if cached, cerr := s.Store.GetCVEScanByDigest(ctx, provider.ID(), digest); cerr == nil && cached.Scanner == string(policy.ScannerEngine) {
				rep := recordToReport(cached)
				_, _ = fmt.Fprintf(out, "\x1b[32m⚡ Cache hit for %s:\x1b[0m %d Critical, %d High, %d Medium, %d Low\r\n",
					rep.ImageRef, rep.CriticalCount, rep.HighCount, rep.MediumCount, rep.LowCount)
				scannedReports[digest] = rep
				return rep, nil
			}
			rep, serr := s.Scanner.ScanImage(ctx, policy.ScannerEngine, policy.ScannerMode, ref, out)
			if serr != nil {
				return nil, serr
			}
			_ = s.persistScanReport(ctx, provider.ID(), rep)
			scannedReports[digest] = rep
			return rep, nil
		}

		for _, svc := range svcNames {
			imgRef := svcImages[svc]
			if imgRef == "" {
				continue
			}

			digest, _, err := s.Scanner.ResolveImageDigest(ctx, imgRef)
			if err != nil {
				return fmt.Errorf("resolve digest for %s: %w", imgRef, err)
			}

			rep, err := loadOrScan(imgRef, digest)
			if err != nil {
				return fmt.Errorf("scan %s: %w", imgRef, err)
			}

			decision := scanner.EvaluatePolicy(rep, policy)
			if !decision.Allowed && policy.BlockRegressionsOnly {
				if base, hasBase := baselines[svc]; hasBase && base.digest != "" {
					if base.digest == digest {
						decision = scanner.GateDecision{
							Allowed:       true,
							Note:          "image unchanged from currently running version",
							CriticalCount: decision.CriticalCount,
							HighCount:     decision.HighCount,
						}
					} else {
						_, _ = fmt.Fprintf(out, "\x1b[33m↻ Comparing %s against running baseline to check for regressions...\x1b[0m\r\n", svc)
						baseRef := base.imageID
						if baseRef == "" {
							baseRef = base.digest
						}
						if baseRep, berr := loadOrScan(baseRef, base.digest); berr == nil {
							decision = scanner.EvaluatePolicyWithBaseline(rep, baseRep, policy)
						}
					}
				}
			}

			if decision.Allowed && decision.Note != "" {
				_, _ = fmt.Fprintf(out, "\x1b[32m✓ %s allowed (%s)\x1b[0m\r\n", svc, decision.Note)
			}

			if !decision.Allowed {
				blocked = append(blocked, SafePullBlockedService{
					Service:       svc,
					Image:         imgRef,
					Digest:        digest,
					Reason:        decision.Reason,
					CriticalCount: decision.CriticalCount,
					HighCount:     decision.HighCount,
				})
			}
		}

		// Step 3/3: Policy Gate
		_, _ = fmt.Fprint(out, "\r\n\x1b[1;36m[3/3] Evaluating Safe-Pull policy...\x1b[0m\r\n")
		if len(blocked) > 0 {
			var parts []string
			for _, b := range blocked {
				parts = append(parts, fmt.Sprintf("%s: %s", b.Service, b.Reason))
			}
			reason := "Safe-Pull blocked deploy (" + strings.Join(parts, "; ") + "). Running containers were not modified."
			_ = s.Store.InsertAuditLog(ctx, db.AuditLog{
				EnvironmentID: provider.ID(),
				ResourceType:  "stack",
				ResourceID:    name,
				Action:        "safe_update",
				Outcome:       "blocked",
			})
			return &operations.BlockedError{
				Reason: reason,
				Metadata: SafePullBlockedMetadata{
					StackName: name,
					Policy:    policy,
					Services:  blocked,
				},
			}
		}

		_, _ = fmt.Fprint(out, "\x1b[32m✓ Safe-Pull policy passed — deploying stack...\x1b[0m\r\n")
		isSelfRestart := st.IsSelf() && stacks.IsSelfContainer()
		if isSelfRestart {
			ctx = stacks.WithBeforeSelfRestart(ctx, s.beforeSelfRestartHook(provider.ID(), name, out))
		}
		if st.HasBuildServices() {
			if err := st.Update(ctx, out); err != nil {
				return err
			}
		} else {
			if err := st.Deploy(ctx, out); err != nil {
				return err
			}
		}

		if !isSelfRestart {
			// Refresh update cache immediately before finishing so badges clear cleanly
			s.stackUpdateRefreshHook(provider, name)(ctx)
		}
		return nil
	})

	s.recordAudit(r.Context(), r, provider.ID(), "stack", name, "safe_update", "ok")
	writeJSON(w, http.StatusAccepted, map[string]any{"operationId": op.ID, "operation": op.Snapshot()})
}
