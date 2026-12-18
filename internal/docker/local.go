package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/events"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"

	"github.com/rahbut/docking/internal/operations"
	"github.com/rahbut/docking/internal/stacks"
)

type prevContainerSample struct {
	cpuTotal   uint64
	sysTotal   uint64
	netBytes   uint64
	diskBytes  uint64
	capturedAt time.Time
}

// LocalDockerProvider implements EnvironmentProvider against the local Docker
// daemon socket and local /opt/stacks directory.
type LocalDockerProvider struct {
	id        string
	stacksDir string
	cli       *client.Client

	statsMu   sync.Mutex
	prevStats map[string]prevContainerSample
}

// NewLocalProvider creates a LocalDockerProvider using Docker environment
// defaults (DOCKER_HOST or /var/run/docker.sock) with API version negotiation.
func NewLocalProvider(id, stacksDir, dockerHost string) (*LocalDockerProvider, error) {
	opts := []client.Opt{
		client.FromEnv,
		client.WithAPIVersionNegotiation(),
	}
	if dockerHost != "" {
		opts = append(opts, client.WithHost(dockerHost))
	}
	cli, err := client.NewClientWithOpts(opts...)
	if err != nil {
		return nil, fmt.Errorf("docker client init: %w", err)
	}
	return &LocalDockerProvider{
		id:        id,
		stacksDir: stacksDir,
		cli:       cli,
		prevStats: make(map[string]prevContainerSample),
	}, nil
}

func (p *LocalDockerProvider) ID() string        { return p.id }
func (p *LocalDockerProvider) StacksDir() string { return p.stacksDir }
func (p *LocalDockerProvider) Close() error      { return p.cli.Close() }

func (p *LocalDockerProvider) Info(ctx context.Context) (HostInfo, error) {
	info, err := p.cli.Info(ctx)
	if err != nil {
		return HostInfo{
			EnvironmentID: p.id,
			Name:          "Local Docker",
			Connected:     false,
			Error:         err.Error(),
		}, err
	}
	diskPath := p.stacksDir
	diskTotal, diskUsed, diskPct := readDiskUsage(diskPath)
	if diskTotal == 0 {
		diskPath = "/"
		diskTotal, diskUsed, diskPct = readDiskUsage(diskPath)
	}

	return HostInfo{
		EnvironmentID:     p.id,
		Name:              info.Name,
		DockerVersion:     info.ServerVersion,
		OperatingSystem:   info.OperatingSystem,
		KernelVersion:     info.KernelVersion,
		Architecture:      info.Architecture,
		CPUs:              info.NCPU,
		MemoryBytes:       info.MemTotal,
		DiskTotalBytes:    diskTotal,
		DiskUsedBytes:     diskUsed,
		DiskUsedPct:       diskPct,
		DiskPath:          diskPath,
		ContainersTotal:   info.Containers,
		ContainersRunning: info.ContainersRunning,
		ContainersPaused:  info.ContainersPaused,
		ContainersStopped: info.ContainersStopped,
		ImagesTotal:       info.Images,
		Connected:         true,
		StacksMountIssue:  stacks.CheckStacksDirMountParity(ctx, p.stacksDir),
	}, nil
}

func readDiskUsage(targetPath string) (total, used uint64, pct float64) {
	if targetPath == "" {
		targetPath = "/"
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(targetPath, &st); err != nil {
		return 0, 0, 0
	}
	bsize := uint64(st.Bsize)
	total = st.Blocks * bsize
	avail := st.Bavail * bsize
	if total == 0 {
		return 0, 0, 0
	}
	if avail <= total {
		used = total - avail
	}
	pct = float64(used) / float64(total) * 100.0
	return total, used, pct
}

func (p *LocalDockerProvider) ListContainers(ctx context.Context, all bool) ([]ContainerSummary, error) {
	raw, err := p.cli.ContainerList(ctx, container.ListOptions{All: all})
	if err != nil {
		return nil, err
	}

	out := make([]ContainerSummary, 0, len(raw))
	for _, c := range raw {
		name := ""
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		shortID := c.ID
		if len(shortID) > 12 {
			shortID = shortID[:12]
		}
		ports := make([]PortMapping, 0, len(c.Ports))
		seenPort := make(map[string]struct{})
		for _, pt := range c.Ports {
			if pt.IP == "::" {
				continue
			}
			key := fmt.Sprintf("%s:%d:%d/%s", pt.IP, pt.PublicPort, pt.PrivatePort, pt.Type)
			if _, ok := seenPort[key]; ok {
				continue
			}
			seenPort[key] = struct{}{}
			ports = append(ports, PortMapping{
				IP:          pt.IP,
				PrivatePort: pt.PrivatePort,
				PublicPort:  pt.PublicPort,
				Type:        pt.Type,
			})
		}
		health := extractHealthFromStatus(c.Status)
		out = append(out, ContainerSummary{
			ID:      c.ID,
			ShortID: shortID,
			Name:    name,
			Image:   c.Image,
			ImageID: c.ImageID,
			State:   c.State,
			Status:  c.Status,
			Health:  health,
			Created: time.Unix(c.Created, 0).UTC(),
			Ports:   ports,
			Stack:   c.Labels["com.docker.compose.project"],
			Service: c.Labels["com.docker.compose.service"],
			Labels:  c.Labels,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func extractHealthFromStatus(status string) string {
	lower := strings.ToLower(status)
	switch {
	case strings.Contains(lower, "(healthy)"):
		return "healthy"
	case strings.Contains(lower, "(unhealthy)"):
		return "unhealthy"
	case strings.Contains(lower, "(health: starting)"):
		return "starting"
	default:
		return ""
	}
}

func (p *LocalDockerProvider) InspectContainer(ctx context.Context, id string) (*ContainerDetail, error) {
	insp, err := p.cli.ContainerInspect(ctx, id)
	if err != nil {
		return nil, err
	}
	shortID := insp.ID
	if len(shortID) > 12 {
		shortID = shortID[:12]
	}
	health := ""
	state := ""
	status := ""
	if insp.State != nil {
		state = insp.State.Status
		status = insp.State.Status
		if insp.State.Health != nil {
			health = insp.State.Health.Status
		}
	}
	var created time.Time
	if t, err := time.Parse(time.RFC3339Nano, insp.Created); err == nil {
		created = t.UTC()
	}
	var labels map[string]string
	image := insp.Image
	if insp.Config != nil {
		labels = insp.Config.Labels
		if insp.Config.Image != "" {
			image = insp.Config.Image
		}
	}
	summary := ContainerSummary{
		ID:      insp.ID,
		ShortID: shortID,
		Name:    strings.TrimPrefix(insp.Name, "/"),
		Image:   image,
		ImageID: insp.Image,
		State:   state,
		Status:  status,
		Health:  health,
		Created: created,
		Ports:   []PortMapping{},
		Stack:   labels["com.docker.compose.project"],
		Service: labels["com.docker.compose.service"],
		Labels:  labels,
	}
	return &ContainerDetail{
		Summary: summary,
		Raw:     insp,
	}, nil
}

func (p *LocalDockerProvider) StartContainer(ctx context.Context, id string) error {
	return p.cli.ContainerStart(ctx, id, container.StartOptions{})
}

func (p *LocalDockerProvider) StopContainer(ctx context.Context, id string) error {
	return p.cli.ContainerStop(ctx, id, container.StopOptions{})
}

func (p *LocalDockerProvider) RestartContainer(ctx context.Context, id string) error {
	return p.cli.ContainerRestart(ctx, id, container.StopOptions{})
}

func (p *LocalDockerProvider) PauseContainer(ctx context.Context, id string) error {
	return p.cli.ContainerPause(ctx, id)
}

func (p *LocalDockerProvider) UnpauseContainer(ctx context.Context, id string) error {
	return p.cli.ContainerUnpause(ctx, id)
}

func (p *LocalDockerProvider) RemoveContainer(ctx context.Context, id string, force bool) error {
	return p.cli.ContainerRemove(ctx, id, container.RemoveOptions{Force: force})
}

// StreamContainerLogs writes container logs into dst, demultiplexing Docker's
// stdout/stderr framing automatically when the container was created without TTY.
func (p *LocalDockerProvider) StreamContainerLogs(ctx context.Context, id, tail string, follow bool, dst io.Writer) error {
	if tail == "" {
		tail = "200"
	}
	insp, err := p.cli.ContainerInspect(ctx, id)
	if err != nil {
		return err
	}
	isTTY := insp.Config != nil && insp.Config.Tty

	reader, err := p.cli.ContainerLogs(ctx, id, container.LogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Follow:     follow,
		Timestamps: true,
		Tail:       tail,
	})
	if err != nil {
		return err
	}
	defer reader.Close()

	if isTTY {
		_, err = io.Copy(dst, reader)
		return err
	}
	_, err = stdcopy.StdCopy(dst, dst, reader)
	return err
}

// ExecContainer creates and attaches an interactive PTY exec session inside container id.
func (p *LocalDockerProvider) ExecContainer(ctx context.Context, id string, cmd []string) (*ExecSession, error) {
	if len(cmd) == 0 {
		cmd = []string{"/bin/sh", "-c", "command -v bash >/dev/null && exec bash || exec sh"}
	}
	created, err := p.cli.ContainerExecCreate(ctx, id, container.ExecOptions{
		AttachStdin:  true,
		AttachStdout: true,
		AttachStderr: true,
		Tty:          true,
		Cmd:          cmd,
		Env:          []string{"TERM=xterm-256color"},
	})
	if err != nil {
		return nil, fmt.Errorf("exec create: %w", err)
	}

	hijacked, err := p.cli.ContainerExecAttach(ctx, created.ID, container.ExecStartOptions{
		Tty: true,
	})
	if err != nil {
		return nil, fmt.Errorf("exec attach: %w", err)
	}

	return &ExecSession{
		Reader: hijacked.Reader,
		Writer: hijacked.Conn,
		Resize: func(rctx context.Context, rows, cols uint) error {
			return p.cli.ContainerExecResize(rctx, created.ID, container.ResizeOptions{
				Height: rows,
				Width:  cols,
			})
		},
		Close: func() error {
			hijacked.Close()
			return nil
		},
	}, nil
}

// WatchEvents streams normalized Docker Engine events until ctx is cancelled.
func (p *LocalDockerProvider) WatchEvents(ctx context.Context) (<-chan DockerEvent, <-chan error) {
	out := make(chan DockerEvent, 64)
	errCh := make(chan error, 1)

	msgs, errs := p.cli.Events(ctx, events.ListOptions{})

	go func() {
		defer close(out)
		defer close(errCh)
		for {
			select {
			case <-ctx.Done():
				return
			case err, ok := <-errs:
				if !ok {
					return
				}
				if err != nil {
					errCh <- err
				}
				return
			case msg, ok := <-msgs:
				if !ok {
					return
				}
				ts := time.Unix(msg.Time, 0).UTC()
				if msg.TimeNano > 0 {
					ts = time.Unix(0, msg.TimeNano).UTC()
				}
				evt := DockerEvent{
					Type:       string(msg.Type),
					Action:     string(msg.Action),
					ActorID:    msg.Actor.ID,
					ActorName:  msg.Actor.Attributes["name"],
					Stack:      msg.Actor.Attributes["com.docker.compose.project"],
					Attributes: msg.Actor.Attributes,
					Time:       ts,
				}
				select {
				case out <- evt:
				case <-ctx.Done():
					return
				}
			}
		}
	}()

	return out, errCh
}

// CollectStats gathers one-shot live CPU & memory metrics concurrently for all
// running containers (bounded worker concurrency to stay light on the daemon).
func (p *LocalDockerProvider) CollectStats(ctx context.Context) (map[string]ContainerStats, error) {
	containers, err := p.cli.ContainerList(ctx, container.ListOptions{All: false})
	if err != nil {
		return nil, err
	}

	results := make(map[string]ContainerStats, len(containers))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)

	for _, c := range containers {
		wg.Add(1)
		go func(containerID string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			st, err := p.singleContainerStats(ctx, containerID)
			if err != nil {
				return
			}
			mu.Lock()
			results[containerID] = st
			mu.Unlock()
		}(c.ID)
	}
	wg.Wait()

	// Prune previous-sample cache entries for containers no longer running.
	activeIDs := make(map[string]struct{}, len(containers))
	for _, c := range containers {
		activeIDs[c.ID] = struct{}{}
	}
	p.statsMu.Lock()
	for id := range p.prevStats {
		if _, ok := activeIDs[id]; !ok {
			delete(p.prevStats, id)
		}
	}
	p.statsMu.Unlock()

	return results, nil
}

func (p *LocalDockerProvider) singleContainerStats(ctx context.Context, id string) (ContainerStats, error) {
	sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	resp, err := p.cli.ContainerStatsOneShot(sctx, id)
	if err != nil {
		return ContainerStats{}, err
	}
	defer resp.Body.Close()

	var v container.StatsResponse
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return ContainerStats{}, err
	}

	now := time.Now().UTC()
	p.statsMu.Lock()
	if p.prevStats == nil {
		p.prevStats = make(map[string]prevContainerSample)
	}
	prev, hasPrev := p.prevStats[id]
	st, nextSample := computeContainerStats(id, &v, prev, hasPrev, now)
	p.prevStats[id] = nextSample
	p.statsMu.Unlock()

	return st, nil
}

// computeContainerStats calculates live delta CPU%, memory, network, and block
// I/O metrics from a Docker one-shot StatsResponse and the previous tick sample.
// Because ContainerStatsOneShot returns PreCPUStats=0, diffing against the
// previous tick gives true instantaneous CPU% without blocking 1s per container.
func computeContainerStats(id string, v *container.StatsResponse, prev prevContainerSample, hasPrev bool, now time.Time) (ContainerStats, prevContainerSample) {
	cpuTotal := v.CPUStats.CPUUsage.TotalUsage
	sysTotal := v.CPUStats.SystemUsage

	var cpuPct float64
	if hasPrev && cpuTotal >= prev.cpuTotal && sysTotal > prev.sysTotal {
		cpuPct = calculateCPUDeltaPercent(cpuTotal-prev.cpuTotal, sysTotal-prev.sysTotal, v)
	} else if v.PreCPUStats.SystemUsage > 0 && sysTotal > v.PreCPUStats.SystemUsage && cpuTotal >= v.PreCPUStats.CPUUsage.TotalUsage {
		cpuPct = calculateCPUDeltaPercent(cpuTotal-v.PreCPUStats.CPUUsage.TotalUsage, sysTotal-v.PreCPUStats.SystemUsage, v)
	}

	memUsage := v.MemoryStats.Usage
	if cache, ok := v.MemoryStats.Stats["inactive_file"]; ok && cache < memUsage {
		memUsage -= cache
	} else if cache, ok := v.MemoryStats.Stats["cache"]; ok && cache < memUsage {
		memUsage -= cache
	}
	memLimit := v.MemoryStats.Limit
	var memPct float64
	if memLimit > 0 {
		memPct = float64(memUsage) / float64(memLimit) * 100.0
	}

	var rx, tx uint64
	for _, netStat := range v.Networks {
		rx += netStat.RxBytes
		tx += netStat.TxBytes
	}

	var blkRead, blkWrite uint64
	for _, entry := range v.BlkioStats.IoServiceBytesRecursive {
		switch strings.ToLower(entry.Op) {
		case "read":
			blkRead += entry.Value
		case "write":
			blkWrite += entry.Value
		}
	}

	totalNet := rx + tx
	totalDisk := blkRead + blkWrite
	var netPerSec, diskPerSec float64
	if hasPrev {
		if dt := now.Sub(prev.capturedAt).Seconds(); dt > 0 {
			if totalNet >= prev.netBytes {
				netPerSec = float64(totalNet-prev.netBytes) / dt
			}
			if totalDisk >= prev.diskBytes {
				diskPerSec = float64(totalDisk-prev.diskBytes) / dt
			}
		}
	}

	nextSample := prevContainerSample{
		cpuTotal:   cpuTotal,
		sysTotal:   sysTotal,
		netBytes:   totalNet,
		diskBytes:  totalDisk,
		capturedAt: now,
	}

	return ContainerStats{
		ContainerID:     id,
		CPUPct:          cpuPct,
		MemUsage:        memUsage,
		MemLimit:        memLimit,
		MemPct:          memPct,
		NetRxBytes:      rx,
		NetTxBytes:      tx,
		NetBytesPerSec:  netPerSec,
		BlockReadBytes:  blkRead,
		BlockWriteBytes: blkWrite,
		DiskBytesPerSec: diskPerSec,
		Timestamp:       now,
	}, nextSample
}

func calculateCPUDeltaPercent(cpuDelta, systemDelta uint64, v *container.StatsResponse) float64 {
	if systemDelta == 0 || cpuDelta == 0 {
		return 0
	}
	onlineCPUs := float64(v.CPUStats.OnlineCPUs)
	if onlineCPUs == 0 {
		onlineCPUs = float64(len(v.CPUStats.CPUUsage.PercpuUsage))
	}
	if onlineCPUs == 0 {
		onlineCPUs = 1
	}
	return (float64(cpuDelta) / float64(systemDelta)) * onlineCPUs * 100.0
}

// ─── File-first Compose Stacks ────────────────────────────────────────────────

func (p *LocalDockerProvider) ListStacks(ctx context.Context) ([]*stacks.Stack, error) {
	list, err := stacks.ListStacks(ctx, p.stacksDir)
	if err != nil {
		return nil, err
	}
	if containers, cerr := p.ListContainers(ctx, true); cerr == nil {
		reconcileStackStatuses(list, containers)
	}
	return list, nil
}

func (p *LocalDockerProvider) GetStack(ctx context.Context, name string) (*stacks.Stack, error) {
	st, err := stacks.GetStack(ctx, p.stacksDir, name)
	if err != nil {
		return nil, err
	}
	if containers, cerr := p.ListContainers(ctx, true); cerr == nil {
		reconcileStackStatuses([]*stacks.Stack{st}, containers)
	}
	return st, nil
}

// reconcileStackStatuses derives each stack's live status from actual Docker
// containers belonging to that Compose project so stacks whose containers are
// omitted by `docker compose ls` (e.g. containers recreated by NAS UIs without
// `com.docker.compose.oneoff=False`) never get stuck showing "created".
func reconcileStackStatuses(stackList []*stacks.Stack, containers []ContainerSummary) {
	byStack := make(map[string][]ContainerSummary)
	for _, c := range containers {
		if c.Stack == "" || strings.EqualFold(c.Labels["com.docker.compose.oneoff"], "true") {
			continue
		}
		byStack[c.Stack] = append(byStack[c.Stack], c)
	}
	for _, st := range stackList {
		if st == nil {
			continue
		}
		cs := byStack[st.Name]
		if len(cs) == 0 {
			continue
		}
		st.Status = deriveStackStatusFromContainers(cs)
	}
}

func deriveStackStatusFromContainers(cs []ContainerSummary) string {
	var running, exited int
	for _, c := range cs {
		switch strings.ToLower(c.State) {
		case "running":
			running++
		case "exited", "dead":
			exited++
		}
	}
	switch {
	case running == len(cs):
		return stacks.StatusRunning
	case running > 0:
		return stacks.StatusPartial
	case exited > 0:
		return stacks.StatusExited
	default:
		return stacks.StatusCreated
	}
}

func (p *LocalDockerProvider) SaveStack(ctx context.Context, name, composeYAML, composeENV string, isCreate bool) (*stacks.Stack, error) {
	var s *stacks.Stack
	if isCreate {
		s = stacks.New(p.stacksDir, name, composeYAML, composeENV, true)
	} else {
		existing, err := stacks.GetStack(ctx, p.stacksDir, name)
		if err != nil {
			return nil, err
		}
		if !existing.IsManaged {
			return nil, fmt.Errorf("compose file for stack %q is not present on disk", name)
		}
		s = existing
		s.ComposeYAML = composeYAML
		s.ComposeENV = composeENV
	}
	if err := s.Save(isCreate); err != nil {
		return nil, err
	}
	return s, nil
}

func (p *LocalDockerProvider) RunStackAction(ops *operations.Manager, name string, action StackAction, onSuccess ...func(ctx context.Context)) (*operations.Operation, error) {
	s, err := stacks.GetStack(context.Background(), p.stacksDir, name)
	if err != nil {
		s = stacks.New(p.stacksDir, name, "", "", false)
		if s.DirExists() {
			_ = s.Load()
		}
	}

	op := ops.Start(p.id, name, string(action), func(ctx context.Context, out io.Writer) error {
		var err error
		switch action {
		case StackActionDeploy:
			err = s.Deploy(ctx, out)
		case StackActionStop:
			err = s.Stop(ctx, out)
		case StackActionRestart:
			err = s.Restart(ctx, out)
		case StackActionDown:
			err = s.Down(ctx, out)
		case StackActionPull:
			err = s.Pull(ctx, out)
		case StackActionUpdate:
			err = s.Update(ctx, out)
		case StackActionDelete:
			err = s.Delete(ctx, out)
		default:
			return fmt.Errorf("unsupported stack action %q", action)
		}
		if err == nil {
			for _, fn := range onSuccess {
				if fn != nil {
					fn(ctx)
				}
			}
		}
		return err
	})
	return op, nil
}

func (p *LocalDockerProvider) CheckStackUpdates(ctx context.Context, name string) (map[string]stacks.ServiceUpdateResult, error) {
	s, err := stacks.GetStack(ctx, p.stacksDir, name)
	if err != nil {
		return nil, err
	}
	return s.CheckUpdates(ctx)
}
