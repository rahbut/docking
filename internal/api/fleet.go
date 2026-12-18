package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/rahbut/docking/internal/db"
	"github.com/rahbut/docking/internal/docker"
	"github.com/rahbut/docking/internal/stacks"
)

// OverviewPayload matches the JSON returned by GET /api/v1/environments/{envId}/overview.
type OverviewPayload struct {
	Host   docker.HostInfo `json:"host"`
	Build  BuildInfo       `json:"build"`
	Counts OverviewCounts  `json:"counts"`
}

type BuildInfo struct {
	Version       string `json:"version"`
	BuildTime     string `json:"buildTime"`
	BootID        string `json:"bootId,omitempty"`
	IsContainer   bool   `json:"isContainer,omitempty"`
	SelfStackName string `json:"selfStackName,omitempty"`
}

type OverviewCounts struct {
	StacksTotal         int `json:"stacksTotal"`
	StacksRunning       int `json:"stacksRunning"`
	StacksExited        int `json:"stacksExited"`
	ContainersTotal     int `json:"containersTotal"`
	ContainersRunning   int `json:"containersRunning"`
	ContainersStopped   int `json:"containersStopped"`
	ContainersUnhealthy int `json:"containersUnhealthy"`
	UpdatesAvailable    int `json:"updatesAvailable"`
}

// EnvSnapshot bundles overview, stacks, containers, and recent stats history in
// one response so Primary can aggregate multi-host fleets in a single RTT per host.
type EnvSnapshot struct {
	Overview     OverviewPayload                     `json:"overview"`
	Stacks       []*stacks.Stack                     `json:"stacks"`
	Containers   []docker.ContainerSummary           `json:"containers"`
	StatsHistory []map[string]docker.ContainerStats  `json:"statsHistory,omitempty"`
}

type FleetHostOverview struct {
	Environment  EnvironmentStatus                  `json:"environment"`
	Overview     *OverviewPayload                   `json:"overview,omitempty"`
	Stacks       []*stacks.Stack                    `json:"stacks"`
	Containers   []docker.ContainerSummary          `json:"containers"`
	StatsHistory []map[string]docker.ContainerStats `json:"statsHistory,omitempty"`
}

type FleetTotals struct {
	HostsTotal          int `json:"hostsTotal"`
	HostsOnline         int `json:"hostsOnline"`
	StacksTotal         int `json:"stacksTotal"`
	StacksRunning       int `json:"stacksRunning"`
	StacksExited        int `json:"stacksExited"`
	ContainersTotal     int `json:"containersTotal"`
	ContainersRunning   int `json:"containersRunning"`
	ContainersStopped   int `json:"containersStopped"`
	ContainersUnhealthy int `json:"containersUnhealthy"`
	UpdatesAvailable    int `json:"updatesAvailable"`
	StaleStacks         int `json:"staleStacks"`
}

func (s *Server) buildLocalSnapshot(ctx context.Context, provider docker.EnvironmentProvider) EnvSnapshot {
	var (
		info          docker.HostInfo
		containers    []docker.ContainerSummary
		stackList     []*stacks.Stack
		updateSummary map[string]bool
		wg            sync.WaitGroup
	)
	wg.Add(4)
	go func() {
		defer wg.Done()
		info, _ = provider.Info(ctx)
	}()
	go func() {
		defer wg.Done()
		containers, _ = provider.ListContainers(ctx, true)
	}()
	go func() {
		defer wg.Done()
		stackList, _ = provider.ListStacks(ctx)
	}()
	go func() {
		defer wg.Done()
		updateSummary, _ = s.Store.GetAllStackUpdateSummary(ctx, provider.ID())
	}()
	wg.Wait()

	if containers == nil {
		containers = make([]docker.ContainerSummary, 0)
	}
	if stackList == nil {
		stackList = make([]*stacks.Stack, 0)
	}

	var statsHistory []map[string]docker.ContainerStats
	if hub, exists := s.Hubs[provider.ID()]; exists {
		stats := hub.LatestStats()
		for i := range containers {
			if st, ok := stats[containers[i].ID]; ok {
				containers[i].CPUPct = st.CPUPct
				containers[i].MemUsage = st.MemUsage
				containers[i].MemLimit = st.MemLimit
				containers[i].MemPct = st.MemPct
			}
		}
		statsHistory = hub.StatsHistory()
	}

	var runningStacks, exitedStacks, updatesAvailable int
	for _, st := range stackList {
		switch st.Status {
		case "running":
			runningStacks++
		case "exited":
			exitedStacks++
		}
		if hasUpd, ok := updateSummary[st.Name]; ok {
			v := hasUpd
			st.UpdateAvailable = &v
			if hasUpd {
				updatesAvailable++
			}
		}
	}

	var unhealthyCount int
	for _, c := range containers {
		if c.Health == "unhealthy" {
			unhealthyCount++
		}
	}

	return EnvSnapshot{
		Overview: OverviewPayload{
			Host:  info,
			Build: s.buildInfo(),
			Counts: OverviewCounts{
				StacksTotal:         len(stackList),
				StacksRunning:       runningStacks,
				StacksExited:        exitedStacks,
				ContainersTotal:     len(containers),
				ContainersRunning:   info.ContainersRunning,
				ContainersStopped:   info.ContainersStopped,
				ContainersUnhealthy: unhealthyCount,
				UpdatesAvailable:    updatesAvailable,
			},
		},
		Stacks:       stackList,
		Containers:   containers,
		StatsHistory: statsHistory,
	}
}

func (s *Server) handleEnvSnapshot(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	snap := s.buildLocalSnapshot(r.Context(), provider)
	writeJSON(w, http.StatusOK, snap)
}

func fetchRemoteJSON(ctx context.Context, client *http.Client, endpoint, token, path string, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(endpoint, "/")+path, nil)
	if err != nil {
		return 0, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return resp.StatusCode, fmt.Errorf("%s", msg)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out); err != nil {
		return resp.StatusCode, err
	}
	return resp.StatusCode, nil
}

func fetchRemoteSnapshot(ctx context.Context, env db.Environment, timeout time.Duration) (*EnvSnapshot, int64, error) {
	start := time.Now()
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	client := newRemoteHTTPClient(env.TLSSkipVerify, timeout)

	var snap EnvSnapshot
	status, err := fetchRemoteJSON(rctx, client, env.Endpoint, env.APIToken, "/api/v1/environments/local/snapshot", &snap)
	if err == nil {
		if snap.Stacks == nil {
			snap.Stacks = make([]*stacks.Stack, 0)
		}
		if snap.Containers == nil {
			snap.Containers = make([]docker.ContainerSummary, 0)
		}
		return &snap, time.Since(start).Milliseconds(), nil
	}

	// Fallback for older Docking peers that predate /snapshot (404)
	if status != http.StatusNotFound {
		return nil, time.Since(start).Milliseconds(), err
	}

	var (
		ov     OverviewPayload
		stResp struct {
			Stacks []*stacks.Stack `json:"stacks"`
		}
		ctResp struct {
			Containers []docker.ContainerSummary `json:"containers"`
		}
		ovErr, stErr, ctErr error
		wg                  sync.WaitGroup
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		_, ovErr = fetchRemoteJSON(rctx, client, env.Endpoint, env.APIToken, "/api/v1/environments/local/overview", &ov)
	}()
	go func() {
		defer wg.Done()
		_, stErr = fetchRemoteJSON(rctx, client, env.Endpoint, env.APIToken, "/api/v1/environments/local/stacks", &stResp)
	}()
	go func() {
		defer wg.Done()
		_, ctErr = fetchRemoteJSON(rctx, client, env.Endpoint, env.APIToken, "/api/v1/environments/local/containers", &ctResp)
	}()
	wg.Wait()

	if ovErr != nil {
		return nil, time.Since(start).Milliseconds(), ovErr
	}
	if stErr != nil {
		return nil, time.Since(start).Milliseconds(), stErr
	}
	if ctErr != nil {
		return nil, time.Since(start).Milliseconds(), ctErr
	}

	if stResp.Stacks == nil {
		stResp.Stacks = make([]*stacks.Stack, 0)
	}
	if ctResp.Containers == nil {
		ctResp.Containers = make([]docker.ContainerSummary, 0)
	}
	return &EnvSnapshot{
		Overview:   ov,
		Stacks:     stResp.Stacks,
		Containers: ctResp.Containers,
	}, time.Since(start).Milliseconds(), nil
}

func (s *Server) handleFleetOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	envs, err := s.Store.ListEnvironments(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	hosts := make([]FleetHostOverview, len(envs))
	var wg sync.WaitGroup

	for i, env := range envs {
		if env.Kind == "local" {
			status := EnvironmentStatus{
				Environment:         env,
				EffectivePublicHost: effectivePublicHost(env),
				DockingVersion:      s.Version,
			}
			if p, ok := s.Providers[env.ID]; ok {
				snap := s.buildLocalSnapshot(ctx, p)
				status.Connected = snap.Overview.Host.Connected
				status.HostName = snap.Overview.Host.Name
				status.DockerVersion = snap.Overview.Host.DockerVersion
				status.Error = snap.Overview.Host.Error
				status.StacksMountIssue = snap.Overview.Host.StacksMountIssue
				ov := snap.Overview
				hosts[i] = FleetHostOverview{
					Environment:  status,
					Overview:     &ov,
					Stacks:       snap.Stacks,
					Containers:   snap.Containers,
					StatsHistory: snap.StatsHistory,
				}
			} else {
				status.Error = "local provider unavailable"
				hosts[i] = FleetHostOverview{
					Environment: status,
					Stacks:      make([]*stacks.Stack, 0),
					Containers:  make([]docker.ContainerSummary, 0),
				}
			}
			continue
		}

		wg.Add(1)
		go func(idx int, e db.Environment) {
			defer wg.Done()
			status := EnvironmentStatus{
				Environment:         e,
				EffectivePublicHost: effectivePublicHost(e),
			}
			snap, latency, err := fetchRemoteSnapshot(ctx, e, 8*time.Second)
			status.LatencyMs = latency
			if err != nil {
				status.Connected = false
				status.Error = friendlyConnectError(err)
				hosts[idx] = FleetHostOverview{
					Environment: status,
					Stacks:      make([]*stacks.Stack, 0),
					Containers:  make([]docker.ContainerSummary, 0),
				}
				return
			}
			status.Connected = snap.Overview.Host.Connected
			status.HostName = snap.Overview.Host.Name
			status.DockerVersion = snap.Overview.Host.DockerVersion
			status.DockingVersion = snap.Overview.Build.Version
			status.Error = snap.Overview.Host.Error
			status.StacksMountIssue = snap.Overview.Host.StacksMountIssue
			ov := snap.Overview
			hosts[idx] = FleetHostOverview{
				Environment:  status,
				Overview:     &ov,
				Stacks:       snap.Stacks,
				Containers:   snap.Containers,
				StatsHistory: snap.StatsHistory,
			}
		}(i, env)
	}
	wg.Wait()

	totals := FleetTotals{
		HostsTotal: len(hosts),
	}
	for _, h := range hosts {
		if h.Environment.Connected {
			totals.HostsOnline++
		}
		if h.Overview != nil {
			totals.StacksTotal += h.Overview.Counts.StacksTotal
			totals.StacksRunning += h.Overview.Counts.StacksRunning
			totals.StacksExited += h.Overview.Counts.StacksExited
			totals.ContainersTotal += h.Overview.Counts.ContainersTotal
			totals.ContainersRunning += h.Overview.Counts.ContainersRunning
			totals.ContainersStopped += h.Overview.Counts.ContainersStopped
			totals.ContainersUnhealthy += h.Overview.Counts.ContainersUnhealthy
			totals.UpdatesAvailable += h.Overview.Counts.UpdatesAvailable
		}
		// Count stacks with running containers on outdated untagged sha256 images
		staleSet := make(map[string]struct{})
		for _, c := range h.Containers {
			if c.Stack != "" && c.State == "running" && strings.HasPrefix(c.Image, "sha256:") {
				staleSet[c.Stack] = struct{}{}
			}
		}
		totals.StaleStacks += len(staleSet)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"totals": totals,
		"hosts":  hosts,
	})
}

func (s *Server) handleFleetCheckAllUpdates(w http.ResponseWriter, r *http.Request) {
	if s.Scheduler == nil {
		writeError(w, http.StatusServiceUnavailable, "scheduler unavailable")
		return
	}
	checked, updatesFound, hostsChecked := s.Scheduler.RunCheckAllFleet(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"checked":      checked,
		"updatesFound": updatesFound,
		"hostsChecked": hostsChecked,
	})
}
