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
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rahbut/docking/internal/config"
	"github.com/rahbut/docking/internal/db"
	"github.com/rahbut/docking/internal/docker"
	"github.com/rahbut/docking/internal/operations"
	"github.com/rahbut/docking/internal/stacks"
)

func TestAuthSetupLoginAndComposerize(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	defer store.Close()

	srv := &Server{
		Config:    &config.Config{},
		Store:     store,
		Ops:       operations.NewManager(),
		Providers: map[string]docker.EnvironmentProvider{},
		Hubs:      map[string]*docker.EventHub{},
		Version:   "test",
	}
	handler := srv.Router()

	// 1. Auth status shows needsSetup=true
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/status", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var status struct {
		NeedsSetup    bool `json:"needsSetup"`
		Authenticated bool `json:"authenticated"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &status))
	assert.True(t, status.NeedsSetup)
	assert.False(t, status.Authenticated)

	// 2. Unauthenticated protected route returns 401
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/environments", nil))
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// 3. Setup first admin user
	body := bytes.NewBufferString(`{"username":"admin","password":"supersecretpassword"}`)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", body))
	require.Equal(t, http.StatusCreated, rec.Code)
	cookies := rec.Result().Cookies()
	require.NotEmpty(t, cookies)

	// 4. Duplicate setup is rejected
	body = bytes.NewBufferString(`{"username":"admin2","password":"supersecretpassword"}`)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", body))
	assert.Equal(t, http.StatusConflict, rec.Code)

	// 5. Authenticated request succeeds
	req := httptest.NewRequest(http.MethodGet, "/api/v1/environments", nil)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"local"`)

	// 6. Settings GET & PUT validation
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewBufferString(`{"updateCheckTime":"03:30"}`))
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"03:30"`)

	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewBufferString(`{"updateCheckTime":"25:99"}`))
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

type fakeStackProvider struct {
	docker.EnvironmentProvider
	id           string
	checkResults map[string]stacks.ServiceUpdateResult
	stack        *stacks.Stack
	images       []docker.ImageSummary
	listImgErr   error
	checkCalls   int
	lastAction   docker.StackAction
}

func (f *fakeStackProvider) ID() string { return f.id }

func (f *fakeStackProvider) Info(_ context.Context) (docker.HostInfo, error) {
	return docker.HostInfo{EnvironmentID: f.id, Name: "test-host", Connected: true}, nil
}

func (f *fakeStackProvider) ListContainers(_ context.Context, _ bool) ([]docker.ContainerSummary, error) {
	return nil, nil
}

func (f *fakeStackProvider) ListImages(_ context.Context) ([]docker.ImageSummary, error) {
	if f.listImgErr != nil {
		return nil, f.listImgErr
	}
	return f.images, nil
}

func (f *fakeStackProvider) GetStack(_ context.Context, _ string) (*stacks.Stack, error) {
	cp := *f.stack
	return &cp, nil
}

func (f *fakeStackProvider) ListStacks(_ context.Context) ([]*stacks.Stack, error) {
	if f.stack == nil {
		return nil, nil
	}
	cp := *f.stack
	return []*stacks.Stack{&cp}, nil
}

func (f *fakeStackProvider) RunStackAction(ops *operations.Manager, name string, action docker.StackAction, onSuccess ...func(ctx context.Context)) (*operations.Operation, error) {
	f.lastAction = action
	return ops.Start(f.id, name, string(action), func(ctx context.Context, _ io.Writer) error {
		for _, fn := range onSuccess {
			if fn != nil {
				fn(ctx)
			}
		}
		return nil
	}), nil
}

func (f *fakeStackProvider) CheckStackUpdates(_ context.Context, _ string) (map[string]stacks.ServiceUpdateResult, error) {
	f.checkCalls++
	return f.checkResults, nil
}

func TestStackUpdateRefreshesImageUpdateCacheBeforeDone(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	defer store.Close()

	// Seed stale update_available=1 cache entry
	require.NoError(t, store.UpsertImageUpdate(context.Background(), db.ImageUpdateRecord{
		EnvironmentID:   "local",
		StackName:       "iperf3",
		ServiceName:     "iperf3",
		Image:           "networkstatic/iperf3",
		LocalDigest:     "sha256:old",
		RemoteDigest:    "sha256:new",
		UpdateAvailable: true,
	}))

	prov := &fakeStackProvider{
		id: "local",
		stack: &stacks.Stack{
			Name:      "iperf3",
			Status:    stacks.StatusRunning,
			IsManaged: true,
		},
		checkResults: map[string]stacks.ServiceUpdateResult{
			"iperf3": {
				Image:           "networkstatic/iperf3",
				LocalDigest:     "sha256:new",
				RemoteDigest:    "sha256:new",
				UpdateAvailable: false,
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

	// Setup auth
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup",
		bytes.NewBufferString(`{"username":"admin","password":"supersecretpassword"}`)))
	require.Equal(t, http.StatusCreated, rec.Code)
	cookie := rec.Result().Cookies()[0]

	// Trigger stack update
	req := httptest.NewRequest(http.MethodPost, "/api/v1/environments/local/stacks/iperf3/update", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusAccepted, rec.Code)

	var actionResp struct {
		OperationID string `json:"operationId"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &actionResp))
	op, ok := srv.Ops.Get(actionResp.OperationID)
	require.True(t, ok)

	select {
	case <-op.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("operation timed out")
	}

	assert.Equal(t, 1, prov.checkCalls)

	// Immediately after Done(), GET stack must reflect updateAvailable=false
	req = httptest.NewRequest(http.MethodGet, "/api/v1/environments/local/stacks/iperf3", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var getResp struct {
		Stack stacks.Stack `json:"stack"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &getResp))
	require.NotNil(t, getResp.Stack.UpdateAvailable)
	assert.False(t, *getResp.Stack.UpdateAvailable)
	assert.False(t, getResp.Stack.UpdateDetails["iperf3"].UpdateAvailable)

	// Delete stack clears cache
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/environments/local/stacks/iperf3", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusAccepted, rec.Code)
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &actionResp))
	op, ok = srv.Ops.Get(actionResp.OperationID)
	require.True(t, ok)
	<-op.Done()

	rows, err := store.GetStackImageUpdates(context.Background(), "local", "iperf3")
	require.NoError(t, err)
	assert.Empty(t, rows)
}

func TestHealthOverviewAndBeforeSelfRestartHook(t *testing.T) {
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "docking.db"))
	require.NoError(t, err)
	defer store.Close()

	// Seed an update_available=1 row for docking stack
	require.NoError(t, store.UpsertImageUpdate(context.Background(), db.ImageUpdateRecord{
		EnvironmentID:   "local",
		StackName:       "docking",
		ServiceName:     "docking",
		Image:           "ghcr.io/rahbut/docking:latest",
		LocalDigest:     "sha256:old",
		RemoteDigest:    "sha256:new",
		UpdateAvailable: true,
	}))

	prov := &fakeStackProvider{id: "local"}
	opsMgr := operations.NewManager()
	srv := &Server{
		Config:    &config.Config{},
		Store:     store,
		Ops:       opsMgr,
		Providers: map[string]docker.EnvironmentProvider{"local": prov},
		Hubs:      map[string]*docker.EventHub{},
		Version:   "v2026.04.18-abc",
		BuildTime: "2026-04-18T12:00:00Z",
	}
	handler := srv.Router()

	// 1. /health returns a stable bootId
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/health", nil))
	require.Equal(t, http.StatusOK, rec1.Code)
	var h1 struct {
		Status string `json:"status"`
		BootID string `json:"bootId"`
	}
	require.NoError(t, json.Unmarshal(rec1.Body.Bytes(), &h1))
	assert.Equal(t, "ok", h1.Status)
	assert.NotEmpty(t, h1.BootID)

	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/health", nil))
	var h2 struct {
		BootID string `json:"bootId"`
	}
	require.NoError(t, json.Unmarshal(rec2.Body.Bytes(), &h2))
	assert.Equal(t, h1.BootID, h2.BootID)

	// 2. /overview exposes build.bootId and build.selfStackName
	setupRec := httptest.NewRecorder()
	handler.ServeHTTP(setupRec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup",
		bytes.NewBufferString(`{"username":"admin","password":"supersecretpassword"}`)))
	require.Equal(t, http.StatusCreated, setupRec.Code)
	cookie := setupRec.Result().Cookies()[0]

	ovReq := httptest.NewRequest(http.MethodGet, "/api/v1/environments/local/overview", nil)
	ovReq.AddCookie(cookie)
	ovRec := httptest.NewRecorder()
	handler.ServeHTTP(ovRec, ovReq)
	require.Equal(t, http.StatusOK, ovRec.Code)
	var ov struct {
		Build BuildInfo `json:"build"`
	}
	require.NoError(t, json.Unmarshal(ovRec.Body.Bytes(), &ov))
	assert.Equal(t, h1.BootID, ov.Build.BootID)
	assert.NotEmpty(t, ov.Build.SelfStackName)

	// 3. beforeSelfRestartHook clears DB cache & attaches selfUpdate metadata to operation
	op := opsMgr.Start("local", "docking", "update", func(ctx context.Context, out io.Writer) error {
		srv.beforeSelfRestartHook("local", "docking", out)()
		return nil
	})
	<-op.Done()

	snap := op.Snapshot()
	meta, ok := snap.Metadata.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, true, meta["selfUpdate"])
	assert.Equal(t, "docking", meta["stackName"])
	assert.Equal(t, h1.BootID, meta["bootId"])

	rows, err := store.GetStackImageUpdates(context.Background(), "local", "docking")
	require.NoError(t, err)
	assert.Empty(t, rows)
}
