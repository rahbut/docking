package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
	"github.com/rs/zerolog/log"
)

const (
	settingUpdateCheckEnabled = "updateCheckEnabled"
	settingUpdateCheckTime    = "updateCheckTime"
	settingLastUpdateCheckAt  = "lastUpdateCheckAt"
)

// UpdateScheduler manages the daily background image update check cron job.
type UpdateScheduler struct {
	mu      sync.Mutex
	cron    *cron.Cron
	entryID cron.EntryID
	running bool
	srv     *Server
}

// NewUpdateScheduler binds a cron scheduler (in local timezone) to srv and
// registers the persisted schedule (defaulting to daily at 02:00).
func NewUpdateScheduler(srv *Server, c *cron.Cron) *UpdateScheduler {
	u := &UpdateScheduler{
		cron: c,
		srv:  srv,
	}
	ctx := context.Background()
	enabled, timeStr := u.LoadConfig(ctx)
	if enabled {
		_ = u.ApplySchedule(true, timeStr)
	}
	return u
}

func (u *UpdateScheduler) LoadConfig(ctx context.Context) (enabled bool, timeStr string) {
	enabled = true
	if v, err := u.srv.Store.GetSetting(ctx, settingUpdateCheckEnabled); err == nil {
		enabled = v != "false" && v != "0"
	} else {
		_ = u.srv.Store.UpsertSetting(ctx, settingUpdateCheckEnabled, "true", "scheduler")
	}

	timeStr = "02:00"
	if v, err := u.srv.Store.GetSetting(ctx, settingUpdateCheckTime); err == nil && isValidHHMM(v) {
		timeStr = v
	} else {
		_ = u.srv.Store.UpsertSetting(ctx, settingUpdateCheckTime, timeStr, "scheduler")
	}
	return enabled, timeStr
}

func (u *UpdateScheduler) ApplySchedule(enabled bool, timeStr string) error {
	u.mu.Lock()
	defer u.mu.Unlock()

	if u.entryID != 0 {
		u.cron.Remove(u.entryID)
		u.entryID = 0
	}
	if !enabled {
		log.Info().Msg("Scheduled stack update checks disabled")
		return nil
	}
	hour, min, err := parseHHMM(timeStr)
	if err != nil {
		return err
	}
	spec := fmt.Sprintf("%d %d * * *", min, hour)
	id, err := u.cron.AddFunc(spec, func() {
		u.RunCheckAllFleet(context.Background())
	})
	if err != nil {
		return err
	}
	u.entryID = id
	log.Info().Str("time", timeStr).Str("cron", spec).Msg("Scheduled daily stack update checks")
	return nil
}

// RunCheckAllFleet runs digest update checks across local and all registered
// remote environments concurrently.
func (u *UpdateScheduler) RunCheckAllFleet(ctx context.Context) (checked int, updatesFound int, hostsChecked int) {
	envs, err := u.srv.Store.ListEnvironments(ctx)
	if err != nil {
		c, f := u.RunCheckAll(ctx, "local")
		return c, f, 1
	}

	type hostRes struct {
		checked int
		updates int
		ok      bool
	}
	results := make([]hostRes, len(envs))
	var wg sync.WaitGroup

	for i, env := range envs {
		if env.Kind == "local" {
			wg.Add(1)
			go func(idx int, id string) {
				defer wg.Done()
				c, f := u.RunCheckAll(ctx, id)
				results[idx] = hostRes{checked: c, updates: f, ok: true}
			}(i, env.ID)
			continue
		}

		wg.Add(1)
		go func(idx int, endpoint, token string, skipTLS bool, envID string) {
			defer wg.Done()
			rctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			client := newRemoteHTTPClient(skipTLS, 2*time.Minute)
			req, err := http.NewRequestWithContext(rctx, http.MethodPost, strings.TrimRight(endpoint, "/")+"/api/v1/environments/local/stacks/check-all-updates", nil)
			if err != nil {
				return
			}
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			resp, err := client.Do(req)
			if err != nil {
				log.Warn().Err(err).Str("envId", envID).Msg("fleet update check: remote host unreachable")
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				log.Warn().Int("status", resp.StatusCode).Str("envId", envID).Msg("fleet update check: remote error")
				return
			}
			var body struct {
				Checked      int `json:"checked"`
				UpdatesFound int `json:"updatesFound"`
			}
			if json.NewDecoder(resp.Body).Decode(&body) == nil {
				results[idx] = hostRes{checked: body.Checked, updates: body.UpdatesFound, ok: true}
			}
		}(i, env.Endpoint, env.APIToken, env.TLSSkipVerify, env.ID)
	}
	wg.Wait()

	for _, r := range results {
		if r.ok {
			hostsChecked++
			checked += r.checked
			updatesFound += r.updates
		}
	}
	_ = u.srv.Store.UpsertSetting(ctx, settingLastUpdateCheckAt, time.Now().UTC().Format(time.RFC3339), "scheduler")
	log.Info().Int("hosts", hostsChecked).Int("checked", checked).Int("updatesFound", updatesFound).Msg("Completed fleet stack update check")
	return checked, updatesFound, hostsChecked
}

// RunCheckAll checks registry digests for all managed stacks in envID and
// persists results into SQLite image_update_cache.
func (u *UpdateScheduler) RunCheckAll(ctx context.Context, envID string) (checked int, updatesFound int) {
	u.mu.Lock()
	if u.running {
		u.mu.Unlock()
		return 0, 0
	}
	u.running = true
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.running = false
		u.mu.Unlock()
	}()

	provider, ok := u.srv.Providers[envID]
	if !ok {
		return 0, 0
	}
	stackList, err := provider.ListStacks(ctx)
	if err != nil {
		log.Warn().Err(err).Msg("scheduled update check: list stacks failed")
		return 0, 0
	}

	for _, st := range stackList {
		if !st.IsManaged {
			continue
		}
		results, err := provider.CheckStackUpdates(ctx, st.Name)
		if err != nil {
			continue
		}
		checked++
		if u.srv.saveStackUpdateResults(ctx, provider.ID(), st.Name, results) {
			updatesFound++
		}
	}

	_ = u.srv.Store.UpsertSetting(ctx, settingLastUpdateCheckAt, time.Now().UTC().Format(time.RFC3339), "scheduler")
	log.Info().Int("checked", checked).Int("updatesFound", updatesFound).Msg("Completed stack update check")
	return checked, updatesFound
}

func isValidHHMM(s string) bool {
	_, _, err := parseHHMM(s)
	return err == nil
}

func parseHHMM(s string) (int, int, error) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("time must be in HH:MM format")
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, fmt.Errorf("invalid HH:MM time %q", s)
	}
	return h, m, nil
}

// ─── Settings HTTP Handlers ───────────────────────────────────────────────────

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	enabled := true
	timeStr := "02:00"
	if s.Scheduler != nil {
		enabled, timeStr = s.Scheduler.LoadConfig(ctx)
	}
	lastCheck, _ := s.Store.GetSetting(ctx, settingLastUpdateCheckAt)
	writeJSON(w, http.StatusOK, map[string]any{
		"updateCheckEnabled": enabled,
		"updateCheckTime":    timeStr,
		"lastUpdateCheckAt":  lastCheck,
		"stacksDir":          s.Config.StacksDir,
	})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		UpdateCheckEnabled *bool  `json:"updateCheckEnabled"`
		UpdateCheckTime    string `json:"updateCheckTime"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	enabled := true
	timeStr := "02:00"
	if s.Scheduler != nil {
		enabled, timeStr = s.Scheduler.LoadConfig(ctx)
	}
	if req.UpdateCheckEnabled != nil {
		enabled = *req.UpdateCheckEnabled
	}
	if strings.TrimSpace(req.UpdateCheckTime) != "" {
		if !isValidHHMM(req.UpdateCheckTime) {
			writeError(w, http.StatusBadRequest, "updateCheckTime must be HH:MM (24-hour)")
			return
		}
		timeStr = strings.TrimSpace(req.UpdateCheckTime)
	}

	_ = s.Store.UpsertSetting(ctx, settingUpdateCheckEnabled, strconv.FormatBool(enabled), "scheduler")
	_ = s.Store.UpsertSetting(ctx, settingUpdateCheckTime, timeStr, "scheduler")

	if s.Scheduler != nil {
		if err := s.Scheduler.ApplySchedule(enabled, timeStr); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	s.recordAudit(ctx, r, "local", "settings", "scheduler", "update", "ok")
	lastCheck, _ := s.Store.GetSetting(ctx, settingLastUpdateCheckAt)
	writeJSON(w, http.StatusOK, map[string]any{
		"updateCheckEnabled": enabled,
		"updateCheckTime":    timeStr,
		"lastUpdateCheckAt":  lastCheck,
		"stacksDir":          s.Config.StacksDir,
	})
}

func (s *Server) handleCheckAllStackUpdates(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	if s.Scheduler == nil {
		writeError(w, http.StatusServiceUnavailable, "scheduler unavailable")
		return
	}
	checked, updatesFound := s.Scheduler.RunCheckAll(r.Context(), provider.ID())
	writeJSON(w, http.StatusOK, map[string]any{
		"checked":      checked,
		"updatesFound": updatesFound,
	})
}
