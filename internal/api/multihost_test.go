package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/robfig/cron/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rahbut/docking/internal/config"
	"github.com/rahbut/docking/internal/db"
	"github.com/rahbut/docking/internal/docker"
	"github.com/rahbut/docking/internal/operations"
	"github.com/rahbut/docking/internal/stacks"
)

type multiHostFakeProvider struct {
	fakeStackProvider
	hostInfo   docker.HostInfo
	containers []docker.ContainerSummary
	execEcho   bool
}

func (m *multiHostFakeProvider) Info(_ context.Context) (docker.HostInfo, error) {
	return m.hostInfo, nil
}

func (m *multiHostFakeProvider) ListContainers(_ context.Context, _ bool) ([]docker.ContainerSummary, error) {
	return m.containers, nil
}

func (m *multiHostFakeProvider) ExecContainer(_ context.Context, _ string, _ []string) (*docker.ExecSession, error) {
	pr, pw := io.Pipe()
	return &docker.ExecSession{
		Reader: bufio.NewReader(pr),
		Writer: pw,
		Resize: func(_ context.Context, _, _ uint) error { return nil },
		Close: func() error {
			_ = pw.Close()
			return pr.Close()
		},
	}, nil
}

func TestHeadlessAgentModeAuth(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "agent.db"))
	require.NoError(t, err)
	defer store.Close()

	prov := &multiHostFakeProvider{
		fakeStackProvider: fakeStackProvider{
			id: "local",
			stack: &stacks.Stack{
				Name:      "remote-app",
				Status:    stacks.StatusRunning,
				IsManaged: true,
			},
		},
		hostInfo: docker.HostInfo{
			EnvironmentID: "local",
			Name:          "nas-box",
			DockerVersion: "27.1.0",
			Connected:     true,
		},
	}

	srv := &Server{
		Config: &config.Config{
			StacksDir:  "/opt/stacks",
			AgentToken: "super-secret-agent-token-123",
		},
		Store:     store,
		Ops:       operations.NewManager(),
		Providers: map[string]docker.EnvironmentProvider{"local": prov},
		Hubs:      map[string]*docker.EventHub{},
		Version:   "agent-v1",
	}
	h := srv.Router()

	// Auth status reports agentMode=true and needsSetup=false
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/status", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"agentMode":true`)
	assert.Contains(t, rec.Body.String(), `"needsSetup":false`)

	// Interactive setup & login are forbidden in headless agent mode
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"a","password":"password123"}`)))
	assert.Equal(t, http.StatusForbidden, rec.Code)

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"a","password":"password123"}`)))
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// Invalid token rejected
	req := httptest.NewRequest(http.MethodGet, "/api/v1/environments/local/overview", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// Valid agent token succeeds
	req = httptest.NewRequest(http.MethodGet, "/api/v1/environments/local/overview", nil)
	req.Header.Set("Authorization", "Bearer super-secret-agent-token-123")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"nas-box"`)
}

func TestMultiHostProxySSEWebSocketAndFleet(t *testing.T) {
	// 1. Start a real headless-agent Docking peer over httptest.Server
	agentStore, err := db.Open(filepath.Join(t.TempDir(), "agent.db"))
	require.NoError(t, err)
	defer agentStore.Close()

	var seenCookieHeader string
	var seenActorHeader string

	agentProv := &multiHostFakeProvider{
		fakeStackProvider: fakeStackProvider{
			id: "local",
			stack: &stacks.Stack{
				Name:      "media",
				Status:    stacks.StatusRunning,
				IsManaged: true,
			},
			checkResults: map[string]stacks.ServiceUpdateResult{
				"jellyfin": {Image: "jellyfin/jellyfin:latest", UpdateAvailable: true},
			},
		},
		hostInfo: docker.HostInfo{
			EnvironmentID:     "local",
			Name:              "nas-box",
			DockerVersion:     "27.3.1",
			CPUs:              8,
			MemoryBytes:       16 << 30,
			ContainersTotal:   1,
			ContainersRunning: 1,
			Connected:         true,
		},
		containers: []docker.ContainerSummary{
			{
				ID:    "c-remote-1",
				Name:  "jellyfin",
				Image: "sha256:abcdef1234567890", // stale untagged image
				State: "running",
				Stack: "media",
			},
		},
	}

	agentSrv := &Server{
		Config: &config.Config{
			StacksDir:  "/mnt/nas-stacks",
			AgentToken: "agent-secret-xyz",
		},
		Store:     agentStore,
		Ops:       operations.NewManager(),
		Providers: map[string]docker.EnvironmentProvider{"local": agentProv},
		Hubs:      map[string]*docker.EventHub{},
		Version:   "remote-1.2.3",
	}
	agentSrv.Scheduler = NewUpdateScheduler(agentSrv, cron.New())
	// Seed a CVE scan on agent with colon-encoded digest to test URL-encoding passthrough
	require.NoError(t, agentStore.UpsertCVEScan(context.Background(), db.CVEScanRecord{
		EnvironmentID: "local",
		ImageDigest:   "sha256:deadbeef",
		ImageRef:      "jellyfin/jellyfin:latest",
		Scanner:       "grype",
		CriticalCount: 1,
		FindingsJSON:  `[]`,
	}))

	agentRouter := agentSrv.Router()
	agentHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenCookieHeader = r.Header.Get("Cookie")
		seenActorHeader = r.Header.Get("X-Docking-Actor")
		agentRouter.ServeHTTP(w, r)
	}))
	defer agentHTTP.Close()

	// 2. Start Primary Docking server
	primaryStore, err := db.Open(filepath.Join(t.TempDir(), "primary.db"))
	require.NoError(t, err)
	defer primaryStore.Close()

	localProv := &multiHostFakeProvider{
		fakeStackProvider: fakeStackProvider{
			id: "local",
			stack: &stacks.Stack{
				Name:      "traefik",
				Status:    stacks.StatusRunning,
				IsManaged: true,
			},
		},
		hostInfo: docker.HostInfo{
			EnvironmentID:     "local",
			Name:              "primary-box",
			DockerVersion:     "27.2.0",
			CPUs:              4,
			MemoryBytes:       8 << 30,
			ContainersTotal:   1,
			ContainersRunning: 1,
			Connected:         true,
		},
		containers: []docker.ContainerSummary{
			{
				ID:    "c-local-1",
				Name:  "traefik",
				Image: "traefik:v3",
				State: "running",
				Stack: "traefik",
			},
		},
	}

	primarySrv := &Server{
		Config:    &config.Config{StacksDir: "/opt/stacks"},
		Store:     primaryStore,
		Ops:       operations.NewManager(),
		Providers: map[string]docker.EnvironmentProvider{"local": localProv},
		Hubs:      map[string]*docker.EventHub{},
		Version:   "primary-1.2.3",
	}
	primarySrv.Scheduler = NewUpdateScheduler(primarySrv, cron.New())

	primaryHTTP := httptest.NewServer(primarySrv.Router())
	defer primaryHTTP.Close()

	// Setup admin user & get session cookie on Primary
	resp, err := http.Post(primaryHTTP.URL+"/api/v1/auth/setup", "application/json",
		bytes.NewBufferString(`{"username":"rob","password":"supersecretpassword"}`))
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	cookies := resp.Cookies()
	require.NotEmpty(t, cookies)
	_ = resp.Body.Close()
	sessionCookie := cookies[0]

	doPrimary := func(method, path string, body string) *http.Response {
		var rdr io.Reader
		if body != "" {
			rdr = bytes.NewBufferString(body)
		}
		req, err := http.NewRequest(method, primaryHTTP.URL+path, rdr)
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(sessionCookie)
		res, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		return res
	}

	// 3. Register remote host via POST /api/v1/environments
	res := doPrimary(http.MethodPost, "/api/v1/environments",
		`{"name":"Home NAS","endpoint":"`+agentHTTP.URL+`","apiToken":"agent-secret-xyz","publicHost":"nas.local"}`)
	require.Equal(t, http.StatusCreated, res.StatusCode)
	rawCreate, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	assert.NotContains(t, string(rawCreate), "agent-secret-xyz", "API token must never be returned")
	var createEnvResp struct {
		Environment EnvironmentStatus `json:"environment"`
	}
	require.NoError(t, json.Unmarshal(rawCreate, &createEnvResp))
	assert.Equal(t, "home-nas", createEnvResp.Environment.ID)
	assert.True(t, createEnvResp.Environment.Connected)
	assert.Equal(t, "nas-box", createEnvResp.Environment.HostName)
	assert.Equal(t, "/mnt/nas-stacks", createEnvResp.Environment.StacksDir)
	assert.Equal(t, "nas.local", createEnvResp.Environment.EffectivePublicHost)

	// 4. Proxied REST GET strips Primary cookies & injects actor + Bearer token
	res = doPrimary(http.MethodGet, "/api/v1/environments/home-nas/stacks", "")
	require.Equal(t, http.StatusOK, res.StatusCode)
	bodyBytes, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	assert.Contains(t, string(bodyBytes), `"media"`)
	assert.Empty(t, seenCookieHeader, "Primary session cookie must be stripped when proxying")
	assert.Equal(t, "rob", seenActorHeader)

	// 5. Proxied URL-encoded path (sha256%3Adeadbeef) works cleanly
	res = doPrimary(http.MethodGet, "/api/v1/environments/home-nas/security/scans/sha256%3Adeadbeef", "")
	require.Equal(t, http.StatusOK, res.StatusCode)
	scanBytes, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	assert.Contains(t, string(scanBytes), `"jellyfin/jellyfin:latest"`)

	// 6. Proxied mutating action triggers operation on remote + streams over env-scoped SSE + logs Primary audit
	res = doPrimary(http.MethodPost, "/api/v1/environments/home-nas/stacks/media/deploy", "")
	require.Equal(t, http.StatusAccepted, res.StatusCode)
	var opResp struct {
		OperationID string `json:"operationId"`
	}
	require.NoError(t, json.NewDecoder(res.Body).Decode(&opResp))
	_ = res.Body.Close()
	require.NotEmpty(t, opResp.OperationID)

	// Stream remote operation SSE via Primary proxy
	sseRes := doPrimary(http.MethodGet, "/api/v1/environments/home-nas/operations/"+opResp.OperationID+"/stream", "")
	require.Equal(t, http.StatusOK, sseRes.StatusCode)
	assert.Contains(t, sseRes.Header.Get("Content-Type"), "text/event-stream")
	sseBody, _ := io.ReadAll(sseRes.Body)
	_ = sseRes.Body.Close()
	assert.Contains(t, string(sseBody), "event: done")

	// Primary audit log recorded the remote deploy with environmentId=home-nas
	logs, err := primaryStore.SearchAuditLogs(context.Background(), db.AuditFilter{EnvironmentID: "home-nas"})
	require.NoError(t, err)
	foundDeploy := false
	for _, l := range logs {
		if l.ResourceType == "stack" && l.ResourceID == "media" && l.Action == "deploy" {
			foundDeploy = true
		}
	}
	assert.True(t, foundDeploy, "expected primary audit log for remote stack deploy")

	// 7. Proxied WebSocket PTY exec echoes data end-to-end
	wsURL := "ws" + strings.TrimPrefix(primaryHTTP.URL, "http") + "/api/v1/environments/home-nas/containers/c-remote-1/exec"
	wsHeaders := http.Header{"Cookie": []string{sessionCookie.String()}}
	wsConn, _, err := websocket.DefaultDialer.Dial(wsURL, wsHeaders)
	require.NoError(t, err)
	require.NoError(t, wsConn.WriteMessage(websocket.BinaryMessage, []byte("hello-remote-pty")))
	_ = wsConn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, echoed, err := wsConn.ReadMessage()
	require.NoError(t, err)
	assert.Equal(t, "hello-remote-pty", string(echoed))
	_ = wsConn.Close()

	// 8. Add an offline remote host and verify Fleet Overview degrades gracefully
	_, err = primaryStore.CreateEnvironment(context.Background(), &db.Environment{
		ID:       "offline-box",
		Name:     "Offline Box",
		Kind:     "remote",
		Endpoint: "http://127.0.0.1:1", // guaranteed connection refused
		APIToken: "unused",
	})
	require.NoError(t, err)
	primarySrv.invalidateEnvCache()

	// Direct proxy to offline host returns 502 JSON
	offRes := doPrimary(http.MethodGet, "/api/v1/environments/offline-box/stacks", "")
	assert.Equal(t, http.StatusBadGateway, offRes.StatusCode)
	_ = offRes.Body.Close()

	// Fleet check-all-updates fans out to online remote and populates remote cache
	chkRes := doPrimary(http.MethodPost, "/api/v1/fleet/check-all-updates", "")
	require.Equal(t, http.StatusOK, chkRes.StatusCode)
	var chkBody struct {
		Checked      int `json:"checked"`
		UpdatesFound int `json:"updatesFound"`
		HostsChecked int `json:"hostsChecked"`
	}
	require.NoError(t, json.NewDecoder(chkRes.Body).Decode(&chkBody))
	_ = chkRes.Body.Close()
	assert.GreaterOrEqual(t, chkBody.HostsChecked, 2)
	assert.Equal(t, 1, chkBody.UpdatesFound)

	// Fleet overview aggregates local + home-nas + offline-box cleanly
	fleetRes := doPrimary(http.MethodGet, "/api/v1/fleet/overview", "")
	require.Equal(t, http.StatusOK, fleetRes.StatusCode)
	var fleet struct {
		Totals FleetTotals         `json:"totals"`
		Hosts  []FleetHostOverview `json:"hosts"`
	}
	require.NoError(t, json.NewDecoder(fleetRes.Body).Decode(&fleet))
	_ = fleetRes.Body.Close()

	assert.Equal(t, 3, fleet.Totals.HostsTotal)
	assert.Equal(t, 2, fleet.Totals.HostsOnline)
	assert.Equal(t, 2, fleet.Totals.StacksTotal)
	assert.Equal(t, 1, fleet.Totals.UpdatesAvailable)
	assert.Equal(t, 1, fleet.Totals.StaleStacks)
	require.Len(t, fleet.Hosts, 3)
}
