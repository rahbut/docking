package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rahbut/docking/internal/config"
	"github.com/rahbut/docking/internal/db"
	"github.com/rahbut/docking/internal/docker"
	"github.com/rahbut/docking/internal/operations"
	"github.com/rahbut/docking/internal/scanner"
)

func TestSecurityPolicyAndCVEScanCacheEndpoints(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	defer store.Close()

	prov := &fakeStackProvider{
		id: "local",
		images: []docker.ImageSummary{
			{
				ID:       "sha256:imgid1",
				RepoTags: []string{"nginx:alpine"},
				Digests:  []string{"nginx@sha256:deadbeef"},
				InUse:    true,
			},
		},
	}
	srv := &Server{
		Config:    &config.Config{},
		Store:     store,
		Ops:       operations.NewManager(),
		Providers: map[string]docker.EnvironmentProvider{"local": prov},
		Hubs:      map[string]*docker.EventHub{},
		Version:   "test",
	}
	handler := srv.Router()

	// Setup admin
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup",
		bytes.NewBufferString(`{"username":"admin","password":"supersecretpassword"}`)))
	require.Equal(t, http.StatusCreated, rec.Code)
	cookie := rec.Result().Cookies()[0]

	// Default policy uses grype, safePullEnabled=false, blockRegressionsOnly=true
	req := httptest.NewRequest(http.MethodGet, "/api/v1/environments/local/security/policy", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"grype"`)
	assert.Contains(t, rec.Body.String(), `"blockRegressionsOnly":true`)

	// Update policy -> trivy + safePullEnabled=true + blockRegressionsOnly=false
	req = httptest.NewRequest(http.MethodPut, "/api/v1/environments/local/security/policy",
		bytes.NewBufferString(`{"scannerEngine":"trivy","safePullEnabled":true,"blockRegressionsOnly":false,"maxCritical":0,"maxHigh":5}`))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"trivy"`)
	assert.Contains(t, rec.Body.String(), `"safePullEnabled":true`)
	assert.Contains(t, rec.Body.String(), `"blockRegressionsOnly":false`)

	// Persist a cached scan and verify list + detail + CSV/SARIF export
	rep := &scanner.ScanReport{
		ImageDigest:     "sha256:deadbeef",
		ImageRef:        "nginx:alpine",
		Scanner:         "grype",
		CriticalCount:   1,
		FixableCritical: 1,
		Findings: []scanner.Finding{
			{ID: "CVE-2026-9999", Severity: "CRITICAL", PackageName: "openssl", InstalledVersion: "3.0.0", FixedVersion: "3.0.1"},
		},
	}
	require.NoError(t, srv.persistScanReport(context.Background(), "local", rep))

	req = httptest.NewRequest(http.MethodGet, "/api/v1/environments/local/security/scans", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"nginx:alpine"`)

	// Percent-encoded digest (%3A) as sent by encodeURIComponent in browser must resolve cleanly
	req = httptest.NewRequest(http.MethodGet, "/api/v1/environments/local/security/scans/sha256%3Adeadbeef", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"CVE-2026-9999"`)

	req = httptest.NewRequest(http.MethodGet, "/api/v1/environments/local/security/scans/sha256%3Adeadbeef/export?format=csv", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "CVE-2026-9999,CRITICAL,openssl")

	req = httptest.NewRequest(http.MethodGet, "/api/v1/environments/local/security/scans/sha256:deadbeef/export?format=sarif", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var sarif map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &sarif))
	assert.Equal(t, "2.1.0", sarif["version"])
}

func TestCVEScanReconciliationAndUpsertReplacesMovedTag(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	defer store.Close()

	ctx := context.Background()
	prov := &fakeStackProvider{
		id: "local",
		images: []docker.ImageSummary{
			// New app:latest image on host
			{
				ID:       "sha256:newid",
				RepoTags: []string{"ghcr.io/example/app:latest"},
				Digests:  []string{"ghcr.io/example/app@sha256:d544f8c5"},
				InUse:    true,
			},
			// Old unpruned dangling app image still on disk
			{
				ID:       "sha256:oldid",
				RepoTags: []string{"<dangling>"},
				Digests:  []string{"ghcr.io/example/app@sha256:3e6487ef"},
				Dangling: true,
			},
			// Unrelated image still present
			{
				ID:       "sha256:redisid",
				RepoTags: []string{"redis:7-alpine"},
				Digests:  []string{"redis@sha256:1111aaaa"},
				InUse:    true,
			},
		},
	}
	srv := &Server{
		Config:    &config.Config{},
		Store:     store,
		Ops:       operations.NewManager(),
		Scanner:   scanner.NewRunner(""),
		Providers: map[string]docker.EnvironmentProvider{"local": prov},
		Hubs:      map[string]*docker.EventHub{},
		Version:   "test",
	}
	handler := srv.Router()

	// Setup admin
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup",
		bytes.NewBufferString(`{"username":"admin","password":"supersecretpassword"}`)))
	require.Equal(t, http.StatusCreated, rec.Code)
	cookie := rec.Result().Cookies()[0]

	// 1. Seed three scans directly:
	//    - old app:latest (8 Critical, now dangling on disk)
	//    - removed image (5 Critical, no longer on Docker host at all)
	//    - redis:7-alpine (0 Critical, 2 High, still active)
	require.NoError(t, srv.persistScanReport(ctx, "local", &scanner.ScanReport{
		ImageDigest:   "sha256:3e6487ef",
		ImageRef:      "ghcr.io/example/app:latest",
		Scanner:       "grype",
		CriticalCount: 8,
		HighCount:     12,
	}))
	require.NoError(t, srv.persistScanReport(ctx, "local", &scanner.ScanReport{
		ImageDigest:   "sha256:removed99",
		ImageRef:      "old/removed:1.0",
		Scanner:       "grype",
		CriticalCount: 5,
	}))
	require.NoError(t, srv.persistScanReport(ctx, "local", &scanner.ScanReport{
		ImageDigest: "sha256:1111aaaa",
		ImageRef:    "redis:7-alpine",
		Scanner:     "grype",
		HighCount:   2,
	}))

	// Listing scans must immediately prune BOTH the removed image AND the
	// superseded dangling app digest (since app:latest now points to sha256:d544f8c5).
	req := httptest.NewRequest(http.MethodGet, "/api/v1/environments/local/security/scans", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var listResp struct {
		Scans  []db.CVEScanRecord `json:"scans"`
		Totals map[string]int     `json:"totals"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listResp))
	require.Len(t, listResp.Scans, 1)
	assert.Equal(t, "sha256:1111aaaa", listResp.Scans[0].ImageDigest)
	assert.Equal(t, 0, listResp.Totals["critical"])
	assert.Equal(t, 2, listResp.Totals["high"])

	// 2. Verify UpsertCVEScan itself replaces an existing row for the same image_ref
	//    when a tag moves to a new digest (even before ListCVEScans reconciles).
	require.NoError(t, srv.persistScanReport(ctx, "local", &scanner.ScanReport{
		ImageDigest:   "sha256:3e6487ef",
		ImageRef:      "ghcr.io/example/app:latest",
		Scanner:       "grype",
		CriticalCount: 8,
	}))
	require.NoError(t, srv.persistScanReport(ctx, "local", &scanner.ScanReport{
		ImageDigest:   "sha256:d544f8c5",
		ImageRef:      "ghcr.io/example/app:latest",
		Scanner:       "grype",
		CriticalCount: 0,
		HighCount:     5,
	}))

	rawScans, err := store.ListCVEScans(ctx, "local")
	require.NoError(t, err)
	require.Len(t, rawScans, 2)
	for _, sc := range rawScans {
		assert.NotEqual(t, "sha256:3e6487ef", sc.ImageDigest)
	}
}

func TestScanAllDeduplicatesRunningOperationAndExposesActiveScan(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	defer store.Close()

	prov := &fakeStackProvider{id: "local"}
	ops := operations.NewManager()
	srv := &Server{
		Config:    &config.Config{},
		Store:     store,
		Ops:       ops,
		Scanner:   scanner.NewRunner(""),
		Providers: map[string]docker.EnvironmentProvider{"local": prov},
		Hubs:      map[string]*docker.EventHub{},
		Version:   "test",
	}
	handler := srv.Router()

	// Setup admin
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup",
		bytes.NewBufferString(`{"username":"admin","password":"supersecretpassword"}`)))
	require.Equal(t, http.StatusCreated, rec.Code)
	cookie := rec.Result().Cookies()[0]

	// Start a controlled running scan-all operation
	blockCh := make(chan struct{})
	defer close(blockCh)
	runningOp := ops.Start("local", "in-use-images", "scan-all", func(_ context.Context, _ io.Writer) error {
		<-blockCh
		return nil
	})

	// POST /security/scan-all must return the existing running operation instead of starting a second one
	req := httptest.NewRequest(http.MethodPost, "/api/v1/environments/local/security/scan-all", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusAccepted, rec.Code)
	var scanAllResp struct {
		OperationID    string `json:"operationId"`
		AlreadyRunning bool   `json:"alreadyRunning"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &scanAllResp))
	assert.Equal(t, runningOp.ID, scanAllResp.OperationID)
	assert.True(t, scanAllResp.AlreadyRunning)

	// GET /security/scans must expose activeScan so clients navigating back can re-attach
	req = httptest.NewRequest(http.MethodGet, "/api/v1/environments/local/security/scans", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var listResp struct {
		ActiveScan *operations.Snapshot `json:"activeScan"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listResp))
	require.NotNil(t, listResp.ActiveScan)
	assert.Equal(t, runningOp.ID, listResp.ActiveScan.ID)
	assert.Equal(t, operations.StatusRunning, listResp.ActiveScan.Status)
}
