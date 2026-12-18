package api

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/rahbut/docking/internal/db"
	"github.com/rahbut/docking/internal/stacks"
)

// EnvironmentStatus enriches a persisted Environment with live connectivity and
// version telemetry (never exposing raw API tokens).
type EnvironmentStatus struct {
	db.Environment
	EffectivePublicHost string                   `json:"effectivePublicHost"`
	Connected           bool                     `json:"connected"`
	HostName            string                   `json:"hostName,omitempty"`
	DockerVersion       string                   `json:"dockerVersion,omitempty"`
	DockingVersion      string                   `json:"dockingVersion,omitempty"`
	LatencyMs           int64                    `json:"latencyMs,omitempty"`
	Error               string                   `json:"error,omitempty"`
	StacksMountIssue    *stacks.StacksMountIssue `json:"stacksMountIssue,omitempty"`
}

type probeResult struct {
	Connected        bool                     `json:"connected"`
	HostName         string                   `json:"hostName,omitempty"`
	DockerVersion    string                   `json:"dockerVersion,omitempty"`
	DockingVersion   string                   `json:"dockingVersion,omitempty"`
	StacksDir        string                   `json:"stacksDir,omitempty"`
	LatencyMs        int64                    `json:"latencyMs"`
	Error            string                   `json:"error,omitempty"`
	StacksMountIssue *stacks.StacksMountIssue `json:"stacksMountIssue,omitempty"`
}

var nonSlugRe = regexp.MustCompile(`[^a-z0-9]+`)

func slugifyEnvID(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = nonSlugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 40 {
		s = strings.Trim(s[:40], "-")
	}
	if s == "" {
		s = "host"
	}
	if s == "local" || s == "all" {
		s += "-host"
	}
	return s
}

func normalizeEndpoint(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("endpoint URL is required")
	}
	if !strings.Contains(trimmed, "://") {
		trimmed = "http://" + trimmed
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid endpoint URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("endpoint scheme must be http or https")
	}
	if u.Host == "" {
		return "", fmt.Errorf("endpoint hostname is required")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

func effectivePublicHost(env db.Environment) string {
	if h := strings.TrimSpace(env.PublicHost); h != "" {
		return h
	}
	if env.Kind == "remote" && env.Endpoint != "" {
		if u, err := url.Parse(env.Endpoint); err == nil {
			return u.Hostname()
		}
	}
	return ""
}

func newRemoteTransport(tlsSkipVerify bool) *http.Transport {
	return &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		MaxIdleConns:          32,
		IdleConnTimeout:       60 * time.Second,
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: tlsSkipVerify, //nolint:gosec // user opt-in for self-signed LAN certs
		},
	}
}

func newRemoteHTTPClient(tlsSkipVerify bool, timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: newRemoteTransport(tlsSkipVerify),
	}
}

func probeRemoteEnvironment(ctx context.Context, endpoint, token string, tlsSkipVerify bool, timeout time.Duration) probeResult {
	start := time.Now()
	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	client := newRemoteHTTPClient(tlsSkipVerify, timeout)
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, strings.TrimRight(endpoint, "/")+"/api/v1/environments/local/overview", nil)
	if err != nil {
		return probeResult{Error: err.Error(), LatencyMs: time.Since(start).Milliseconds()}
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return probeResult{
			Connected: false,
			LatencyMs: latency,
			Error:     friendlyConnectError(err),
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return probeResult{
			Connected: false,
			LatencyMs: latency,
			Error:     "authentication failed — check API token or DOCKING_AGENT_TOKEN",
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = fmt.Sprintf("remote returned HTTP %d", resp.StatusCode)
		}
		return probeResult{
			Connected: false,
			LatencyMs: latency,
			Error:     msg,
		}
	}

	var ov struct {
		Host struct {
			Name             string                   `json:"name"`
			DockerVersion    string                   `json:"dockerVersion"`
			Connected        bool                     `json:"connected"`
			Error            string                   `json:"error"`
			StacksMountIssue *stacks.StacksMountIssue `json:"stacksMountIssue"`
		} `json:"host"`
		Build struct {
			Version string `json:"version"`
		} `json:"build"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&ov); err != nil {
		return probeResult{
			Connected: false,
			LatencyMs: latency,
			Error:     "unexpected response from remote host (is it running Docking?)",
		}
	}

	res := probeResult{
		Connected:        ov.Host.Connected,
		HostName:         ov.Host.Name,
		DockerVersion:    ov.Host.DockerVersion,
		DockingVersion:   ov.Build.Version,
		LatencyMs:        latency,
		Error:            ov.Host.Error,
		StacksMountIssue: ov.Host.StacksMountIssue,
	}
	if !res.Connected && res.Error == "" {
		res.Error = "remote Docker daemon disconnected"
	}

	// Opportunistically fetch remote stacksDir from /api/v1/settings (best-effort)
	if sReq, err := http.NewRequestWithContext(pctx, http.MethodGet, strings.TrimRight(endpoint, "/")+"/api/v1/settings", nil); err == nil {
		if token != "" {
			sReq.Header.Set("Authorization", "Bearer "+token)
		}
		if sResp, err := client.Do(sReq); err == nil {
			defer sResp.Body.Close()
			if sResp.StatusCode == http.StatusOK {
				var st struct {
					StacksDir string `json:"stacksDir"`
				}
				if json.NewDecoder(io.LimitReader(sResp.Body, 64<<10)).Decode(&st) == nil {
					res.StacksDir = st.StacksDir
				}
			}
		}
	}

	return res
}

func friendlyConnectError(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "context deadline exceeded") || strings.Contains(msg, "Client.Timeout"):
		return "connection timed out"
	case strings.Contains(msg, "connection refused"):
		return "connection refused"
	case strings.Contains(msg, "x509:") || strings.Contains(msg, "tls:"):
		return "TLS certificate error (enable Skip TLS Verify for self-signed certs)"
	case strings.Contains(msg, "no such host"):
		return "hostname could not be resolved"
	default:
		return msg
	}
}

func (s *Server) invalidateEnvCache() {
	s.envCacheMu.Lock()
	s.envCache = nil
	s.envCacheMu.Unlock()
}

func (s *Server) getRemoteEnv(ctx context.Context, envID string) (*db.Environment, error) {
	s.envCacheMu.RLock()
	if s.envCache != nil {
		env, ok := s.envCache[envID]
		s.envCacheMu.RUnlock()
		if ok {
			copyEnv := env
			return &copyEnv, nil
		}
		return nil, sql.ErrNoRows
	}
	s.envCacheMu.RUnlock()

	envs, err := s.Store.ListEnvironments(ctx)
	if err != nil {
		return nil, err
	}
	cache := make(map[string]db.Environment, len(envs))
	for _, e := range envs {
		if e.Kind == "remote" {
			cache[e.ID] = e
		}
	}
	s.envCacheMu.Lock()
	s.envCache = cache
	s.envCacheMu.Unlock()

	env, ok := cache[envID]
	if !ok {
		return nil, sql.ErrNoRows
	}
	copyEnv := env
	return &copyEnv, nil
}

func (s *Server) handleListEnvironments(w http.ResponseWriter, r *http.Request) {
	envs, err := s.Store.ListEnvironments(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	skipProbe := r.URL.Query().Get("probe") == "false"
	out := make([]EnvironmentStatus, len(envs))

	var wg sync.WaitGroup
	for i, env := range envs {
		out[i] = EnvironmentStatus{
			Environment:         env,
			EffectivePublicHost: effectivePublicHost(env),
		}
		if skipProbe {
			if env.Kind == "local" {
				out[i].Connected = true
				out[i].DockingVersion = s.Version
			}
			continue
		}

		if env.Kind == "local" {
			if p, ok := s.Providers[env.ID]; ok {
				info, infoErr := p.Info(r.Context())
				out[i].Connected = info.Connected && infoErr == nil
				out[i].HostName = info.Name
				out[i].DockerVersion = info.DockerVersion
				out[i].DockingVersion = s.Version
				out[i].StacksMountIssue = info.StacksMountIssue
				if infoErr != nil {
					out[i].Error = infoErr.Error()
				} else if info.Error != "" {
					out[i].Error = info.Error
				}
			}
			continue
		}

		wg.Add(1)
		go func(idx int, e db.Environment) {
			defer wg.Done()
			pr := probeRemoteEnvironment(r.Context(), e.Endpoint, e.APIToken, e.TLSSkipVerify, 5*time.Second)
			out[idx].Connected = pr.Connected
			out[idx].HostName = pr.HostName
			out[idx].DockerVersion = pr.DockerVersion
			out[idx].DockingVersion = pr.DockingVersion
			out[idx].LatencyMs = pr.LatencyMs
			out[idx].Error = pr.Error
			out[idx].StacksMountIssue = pr.StacksMountIssue
			if pr.Connected && pr.StacksDir != "" && pr.StacksDir != e.StacksDir {
				out[idx].StacksDir = pr.StacksDir
				updated := e
				updated.StacksDir = pr.StacksDir
				if _, uerr := s.Store.UpdateEnvironment(r.Context(), &updated, false); uerr == nil {
					s.invalidateEnvCache()
				}
			}
		}(i, env)
	}
	wg.Wait()

	writeJSON(w, http.StatusOK, map[string]any{"environments": out})
}

type environmentUpsertRequest struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Endpoint      string `json:"endpoint"`
	APIToken      string `json:"apiToken"`
	PublicHost    string `json:"publicHost"`
	StacksDir     string `json:"stacksDir"`
	TLSSkipVerify bool   `json:"tlsSkipVerify"`
}

func (s *Server) handleCreateEnvironment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req environmentUpsertRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "host name is required")
		return
	}
	endpoint, err := normalizeEndpoint(req.Endpoint)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	token := strings.TrimSpace(req.APIToken)
	if token == "" {
		writeError(w, http.StatusBadRequest, "API token or DOCKING_AGENT_TOKEN is required")
		return
	}

	// Generate unique slug ID
	baseSlug := slugifyEnvID(name)
	id := baseSlug
	for n := 2; n < 100; n++ {
		if _, err := s.Store.GetEnvironment(ctx, id); errors.Is(err, sql.ErrNoRows) {
			break
		}
		id = fmt.Sprintf("%s-%d", baseSlug, n)
	}

	// Probe remote host to discover stacksDir & verify connectivity
	pr := probeRemoteEnvironment(ctx, endpoint, token, req.TLSSkipVerify, 5*time.Second)
	stacksDir := strings.TrimSpace(req.StacksDir)
	if stacksDir == "" {
		if pr.StacksDir != "" {
			stacksDir = pr.StacksDir
		} else {
			stacksDir = "/opt/stacks"
		}
	}

	created, err := s.Store.CreateEnvironment(ctx, &db.Environment{
		ID:            id,
		Name:          name,
		Kind:          "remote",
		Endpoint:      endpoint,
		StacksDir:     stacksDir,
		APIToken:      token,
		PublicHost:    strings.TrimSpace(req.PublicHost),
		TLSSkipVerify: req.TLSSkipVerify,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.invalidateEnvCache()
	s.recordAudit(ctx, r, created.ID, "environment", created.Name, "create", "ok")

	writeJSON(w, http.StatusCreated, map[string]any{
		"environment": EnvironmentStatus{
			Environment:         *created,
			EffectivePublicHost: effectivePublicHost(*created),
			Connected:           pr.Connected,
			HostName:            pr.HostName,
			DockerVersion:       pr.DockerVersion,
			DockingVersion:      pr.DockingVersion,
			LatencyMs:           pr.LatencyMs,
			Error:               pr.Error,
			StacksMountIssue:    pr.StacksMountIssue,
		},
	})
}

func (s *Server) handleUpdateEnvironment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	existing, err := s.Store.GetEnvironment(ctx, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "environment not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	var req environmentUpsertRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = existing.Name
	}

	updated := *existing
	updated.Name = name
	updated.PublicHost = strings.TrimSpace(req.PublicHost)
	updateToken := false

	if existing.Kind == "remote" {
		if strings.TrimSpace(req.Endpoint) != "" {
			ep, err := normalizeEndpoint(req.Endpoint)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			updated.Endpoint = ep
		}
		if strings.TrimSpace(req.StacksDir) != "" {
			updated.StacksDir = strings.TrimSpace(req.StacksDir)
		}
		updated.TLSSkipVerify = req.TLSSkipVerify
		if tok := strings.TrimSpace(req.APIToken); tok != "" {
			updated.APIToken = tok
			updateToken = true
		}
	}

	saved, err := s.Store.UpdateEnvironment(ctx, &updated, updateToken)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.invalidateEnvCache()
	s.recordAudit(ctx, r, saved.ID, "environment", saved.Name, "update", "ok")

	status := EnvironmentStatus{
		Environment:         *saved,
		EffectivePublicHost: effectivePublicHost(*saved),
	}
	if saved.Kind == "local" {
		if p, ok := s.Providers[saved.ID]; ok {
			info, infoErr := p.Info(ctx)
			status.Connected = info.Connected && infoErr == nil
			status.HostName = info.Name
			status.DockerVersion = info.DockerVersion
			status.DockingVersion = s.Version
			status.StacksMountIssue = info.StacksMountIssue
		}
	} else {
		pr := probeRemoteEnvironment(ctx, saved.Endpoint, saved.APIToken, saved.TLSSkipVerify, 5*time.Second)
		status.Connected = pr.Connected
		status.HostName = pr.HostName
		status.DockerVersion = pr.DockerVersion
		status.DockingVersion = pr.DockingVersion
		status.LatencyMs = pr.LatencyMs
		status.Error = pr.Error
		status.StacksMountIssue = pr.StacksMountIssue
		if pr.Connected && pr.StacksDir != "" && pr.StacksDir != saved.StacksDir {
			status.StacksDir = pr.StacksDir
			synced := *saved
			synced.StacksDir = pr.StacksDir
			if _, uerr := s.Store.UpdateEnvironment(ctx, &synced, false); uerr == nil {
				s.invalidateEnvCache()
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{"environment": status})
}

func (s *Server) handleDeleteEnvironment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	if id == "local" {
		writeError(w, http.StatusBadRequest, "cannot delete local environment")
		return
	}
	existing, err := s.Store.GetEnvironment(ctx, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "environment not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if err := s.Store.DeleteEnvironment(ctx, id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.invalidateEnvCache()
	s.recordAudit(ctx, r, id, "environment", existing.Name, "delete", "ok")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleTestEnvironment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	env, err := s.Store.GetEnvironment(ctx, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "environment not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if env.Kind == "local" {
		p, ok := s.Providers[env.ID]
		if !ok {
			writeJSON(w, http.StatusOK, probeResult{Connected: false, Error: "local provider unavailable"})
			return
		}
		start := time.Now()
		info, infoErr := p.Info(ctx)
		res := probeResult{
			Connected:        info.Connected && infoErr == nil,
			HostName:         info.Name,
			DockerVersion:    info.DockerVersion,
			DockingVersion:   s.Version,
			StacksDir:        s.Config.StacksDir,
			LatencyMs:        time.Since(start).Milliseconds(),
			StacksMountIssue: info.StacksMountIssue,
		}
		if infoErr != nil {
			res.Error = infoErr.Error()
		} else if info.Error != "" {
			res.Error = info.Error
		}
		writeJSON(w, http.StatusOK, res)
		return
	}

	res := probeRemoteEnvironment(ctx, env.Endpoint, env.APIToken, env.TLSSkipVerify, 5*time.Second)
	if res.Connected && res.StacksDir != "" && res.StacksDir != env.StacksDir {
		updated := *env
		updated.StacksDir = res.StacksDir
		if _, uerr := s.Store.UpdateEnvironment(ctx, &updated, false); uerr == nil {
			s.invalidateEnvCache()
		}
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleTestNewEnvironment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req environmentUpsertRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	endpoint, err := normalizeEndpoint(req.Endpoint)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	token := strings.TrimSpace(req.APIToken)
	if token == "" && strings.TrimSpace(req.ID) != "" {
		if existing, err := s.Store.GetEnvironment(ctx, strings.TrimSpace(req.ID)); err == nil {
			token = existing.APIToken
		}
	}
	res := probeRemoteEnvironment(ctx, endpoint, token, req.TLSSkipVerify, 5*time.Second)
	writeJSON(w, http.StatusOK, res)
}
