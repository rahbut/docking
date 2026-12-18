package scanner

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseGrypeJSON_AndPolicy(t *testing.T) {
	sample := []byte(`{
		"matches": [
			{
				"vulnerability": {
					"id": "CVE-2026-0001",
					"severity": "Critical",
					"description": "Buffer overflow in libfoo",
					"dataSource": "https://nvd.nist.gov/vuln/detail/CVE-2026-0001",
					"fix": { "versions": ["1.2.4"], "state": "fixed" }
				},
				"artifact": { "name": "libfoo", "version": "1.2.3" }
			},
			{
				"vulnerability": {
					"id": "CVE-2026-0002",
					"severity": "Critical",
					"description": "Unfixed issue in libbar",
					"fix": { "versions": [], "state": "not-fixed" }
				},
				"artifact": { "name": "libbar", "version": "0.9.0" }
			},
			{
				"vulnerability": {
					"id": "CVE-2026-0003",
					"severity": "High",
					"description": "High issue",
					"fix": { "versions": ["2.0.1"], "state": "fixed" }
				},
				"artifact": { "name": "openssl", "version": "2.0.0" }
			}
		]
	}`)

	rep, err := ParseGrypeJSON(sample, "nginx:alpine", "sha256:abc")
	require.NoError(t, err)
	assert.Equal(t, 2, rep.CriticalCount)
	assert.Equal(t, 1, rep.FixableCritical)
	assert.Equal(t, 1, rep.HighCount)
	assert.Equal(t, 1, rep.FixableHigh)
	require.Len(t, rep.Findings, 3)

	// Default policy: MaxCritical=0 -> blocked by 2 Critical
	pol := DefaultPolicy()
	dec := EvaluatePolicy(rep, pol)
	assert.False(t, dec.Allowed)
	assert.Contains(t, dec.Reason, "2 Critical")

	// Raise MaxCritical to 2 -> passes
	pol.MaxCritical = 2
	dec = EvaluatePolicy(rep, pol)
	assert.True(t, dec.Allowed)

	// Set MaxHigh to 0 -> blocked by 1 High
	pol.MaxHigh = 0
	dec = EvaluatePolicy(rep, pol)
	assert.False(t, dec.Allowed)
	assert.Contains(t, dec.Reason, "1 High")
}

func TestParseTrivyJSON_AndExports(t *testing.T) {
	sample := []byte(`{
		"Results": [
			{
				"Vulnerabilities": [
					{
						"VulnerabilityID": "CVE-2026-1111",
						"PkgName": "curl",
						"InstalledVersion": "8.0.0",
						"FixedVersion": "8.0.1",
						"Severity": "HIGH",
						"Title": "curl heap overflow",
						"PrimaryURL": "https://avd.aquasec.com/nvd/cve-2026-1111"
					}
				]
			}
		]
	}`)

	rep, err := ParseTrivyJSON(sample, "alpine:3.20", "sha256:def")
	require.NoError(t, err)
	assert.Equal(t, 0, rep.CriticalCount)
	assert.Equal(t, 1, rep.HighCount)
	assert.Equal(t, 1, rep.FixableHigh)

	csvBytes, err := ExportCSV(rep)
	require.NoError(t, err)
	assert.Contains(t, string(csvBytes), "CVE-2026-1111,HIGH,curl,8.0.0,8.0.1")

	sarifBytes, err := ExportSARIF(rep)
	require.NoError(t, err)
	var sarif map[string]any
	require.NoError(t, json.Unmarshal(sarifBytes, &sarif))
	assert.Equal(t, "2.1.0", sarif["version"])
}

func TestEvaluatePolicyWithBaseline_DeltaAware(t *testing.T) {
	pol := DefaultPolicy()
	pol.BlockRegressionsOnly = true
	pol.MaxCritical = 0
	pol.MaxHigh = 10

	running := &ScanReport{CriticalCount: 5, HighCount: 20}

	// Improvement (5 -> 2 Critical, 20 -> 15 High): allowed even though above absolute caps!
	improved := &ScanReport{CriticalCount: 2, HighCount: 15}
	dec := EvaluatePolicyWithBaseline(improved, running, pol)
	assert.True(t, dec.Allowed)
	assert.Contains(t, dec.Note, "5 → 2")
	assert.Contains(t, dec.Note, "20 → 15")

	// Unchanged (5 -> 5 Critical, 20 -> 20 High): allowed (no regression)
	unchanged := &ScanReport{CriticalCount: 5, HighCount: 20}
	dec = EvaluatePolicyWithBaseline(unchanged, running, pol)
	assert.True(t, dec.Allowed)
	assert.Contains(t, dec.Note, "unchanged")

	// Regression (5 -> 6 Critical): blocked with delta reason
	regressed := &ScanReport{CriticalCount: 6, HighCount: 10}
	dec = EvaluatePolicyWithBaseline(regressed, running, pol)
	assert.False(t, dec.Allowed)
	assert.Contains(t, dec.Reason, "was 5, +1 regression")

	// No baseline (fresh deploy): falls back to absolute threshold -> blocked
	dec = EvaluatePolicyWithBaseline(improved, nil, pol)
	assert.False(t, dec.Allowed)
	assert.Contains(t, dec.Reason, "2 Critical (max 0)")

	// Strict absolute mode (BlockRegressionsOnly=false): blocks even improvements
	pol.BlockRegressionsOnly = false
	dec = EvaluatePolicyWithBaseline(improved, running, pol)
	assert.False(t, dec.Allowed)
	assert.Contains(t, dec.Reason, "2 Critical (max 0)")
}
