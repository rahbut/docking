package stacks

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/api/types/strslice"
	"github.com/docker/docker/client"
)

type beforeSelfRestartKey struct{}

// WithBeforeSelfRestart attaches a callback to ctx that runs immediately before
// the sibling container is started during a self-update (after pull and sibling
// container creation succeed, before Docker can send SIGTERM to this container).
func WithBeforeSelfRestart(ctx context.Context, fn func()) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, beforeSelfRestartKey{}, fn)
}

func beforeSelfRestartFromContext(ctx context.Context) func() {
	if ctx == nil {
		return nil
	}
	fn, _ := ctx.Value(beforeSelfRestartKey{}).(func())
	return fn
}

// IsSelfContainer reports whether Docking is running inside its container image.
func IsSelfContainer() bool {
	return os.Getenv("DOCKING_IS_CONTAINER") == "1"
}

var (
	selfStackMu     sync.Mutex
	selfStackCached string
	selfStackDone   bool
)

// resetSelfStackCache clears the cached self stack name (used in tests).
func resetSelfStackCache() {
	selfStackMu.Lock()
	selfStackCached = ""
	selfStackDone = false
	selfStackMu.Unlock()
}

// SelfStackName returns the Docker Compose project name that Docking itself is
// running inside. When running in a container, it inspects its own container
// labels (com.docker.compose.project) via the Docker daemon, falling back to
// COMPOSE_PROJECT_NAME and finally "docking".
func SelfStackName() string {
	selfStackMu.Lock()
	if selfStackDone {
		name := selfStackCached
		selfStackMu.Unlock()
		return name
	}
	selfStackMu.Unlock()

	resolved := resolveSelfStackName()

	selfStackMu.Lock()
	selfStackCached = resolved
	selfStackDone = true
	selfStackMu.Unlock()
	return resolved
}

func resolveSelfStackName() string {
	if IsSelfContainer() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if cli, err := newSelfUpdateDockerClient(); err == nil {
			defer cli.Close()
			if insp, err := inspectSelfContainer(ctx, cli); err == nil && insp.Config != nil {
				if proj := strings.TrimSpace(insp.Config.Labels["com.docker.compose.project"]); proj != "" {
					return proj
				}
			}
		}
	}
	if name := strings.TrimSpace(os.Getenv("COMPOSE_PROJECT_NAME")); name != "" {
		return name
	}
	return "docking"
}

// IsSelf reports whether this stack is the Compose project Docking itself is
// running inside.
func (s *Stack) IsSelf() bool {
	return s != nil && s.Name != "" && s.Name == SelfStackName()
}

func newSelfUpdateDockerClient() (*client.Client, error) {
	return client.NewClientWithOpts(
		client.FromEnv,
		client.WithAPIVersionNegotiation(),
	)
}

var containerIDHexRE = regexp.MustCompile(`[0-9a-f]{64}`)

// parseContainerIDFromProc extracts a 64-character hex Docker container ID from
// /proc/self/mountinfo or /proc/self/cgroup content as a fallback when custom
// hostname: overrides HOSTNAME.
func parseContainerIDFromProc(mountinfo, cgroup string) string {
	for _, line := range strings.Split(mountinfo, "\n") {
		if !strings.Contains(line, "/containers/") {
			continue
		}
		idx := strings.Index(line, "/containers/")
		rest := line[idx+len("/containers/"):]
		if m := containerIDHexRE.FindString(rest); m != "" {
			return m
		}
	}
	for _, line := range strings.Split(cgroup, "\n") {
		if m := containerIDHexRE.FindString(line); m != "" {
			return m
		}
	}
	return ""
}

func selfContainerIDCandidates() []string {
	var ids []string
	seen := make(map[string]struct{})
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}

	add(os.Getenv("HOSTNAME"))

	var mountinfo, cgroup string
	if b, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
		mountinfo = string(b)
	}
	if b, err := os.ReadFile("/proc/self/cgroup"); err == nil {
		cgroup = string(b)
	}
	add(parseContainerIDFromProc(mountinfo, cgroup))
	return ids
}

func inspectSelfContainer(ctx context.Context, cli *client.Client) (container.InspectResponse, error) {
	candidates := selfContainerIDCandidates()
	if len(candidates) == 0 {
		return container.InspectResponse{}, fmt.Errorf("cannot determine container ID (HOSTNAME not set)")
	}
	var lastErr error
	for _, id := range candidates {
		insp, err := cli.ContainerInspect(ctx, id)
		if err == nil {
			return insp, nil
		}
		lastErr = err
	}
	return container.InspectResponse{}, lastErr
}

// resolveHostBindAndWorkdir translates containerStackPath into a host bind spec
// and working directory for the sibling container using Docking's own mounts.
// When the stacks directory is bind-mounted (e.g. /srv/stacks -> /opt/stacks),
// binding the host source path to itself lets `docker compose` resolve relative
// volume paths and ../global.env against the real host filesystem.
func resolveHostBindAndWorkdir(containerStackPath string, mounts []container.MountPoint) (bindSpec, workDir string) {
	cleanStack := filepath.Clean(containerStackPath)

	var bestSrc, bestDst string
	for _, m := range mounts {
		if m.Source == "" || m.Destination == "" {
			continue
		}
		if m.Type != "" && m.Type != mount.TypeBind {
			continue
		}
		dst := filepath.Clean(m.Destination)
		if cleanStack == dst || strings.HasPrefix(cleanStack, dst+string(os.PathSeparator)) {
			if len(dst) > len(bestDst) {
				bestDst = dst
				bestSrc = filepath.Clean(m.Source)
			}
		}
	}

	if bestDst != "" {
		rel, err := filepath.Rel(bestDst, cleanStack)
		if err == nil {
			hostStackPath := bestSrc
			if rel != "." {
				hostStackPath = filepath.Join(bestSrc, rel)
			}
			return bestSrc + ":" + bestSrc, hostStackPath
		}
	}

	parent := filepath.Dir(cleanStack)
	return parent + ":" + parent, cleanStack
}

func resolveDockerSocketBind(mounts []container.MountPoint) string {
	for _, m := range mounts {
		if m.Source != "" && filepath.Clean(m.Destination) == "/var/run/docker.sock" {
			return filepath.Clean(m.Source) + ":/var/run/docker.sock"
		}
	}
	return "/var/run/docker.sock:/var/run/docker.sock"
}

func buildSiblingContainerConfig(selfImage string, composeArgs []string, stackPath string, mounts []container.MountPoint) (*container.Config, *container.HostConfig) {
	stacksBind, workDir := resolveHostBindAndWorkdir(stackPath, mounts)
	sockBind := resolveDockerSocketBind(mounts)

	cfg := &container.Config{
		Image:      selfImage,
		Entrypoint: strslice.StrSlice{"/usr/local/bin/docker"},
		Cmd:        strslice.StrSlice(composeArgs),
		WorkingDir: workDir,
	}
	hostCfg := &container.HostConfig{
		AutoRemove: true,
		Binds: []string{
			sockBind,
			stacksBind,
		},
	}
	return cfg, hostCfg
}

// SelfUpdate creates and starts a short-lived sibling container on the host
// Docker daemon to run `docker compose up -d --remove-orphans` outside this
// container's cgroup so it survives when Docker stops and recreates Docking.
func (s *Stack) SelfUpdate(ctx context.Context, out io.Writer) error {
	cli, err := newSelfUpdateDockerClient()
	if err != nil {
		return fmt.Errorf("self-update: docker client: %w", err)
	}
	defer cli.Close()

	insp, err := inspectSelfContainer(ctx, cli)
	if err != nil {
		return fmt.Errorf("self-update: inspect container: %w", err)
	}

	selfImage := ""
	if insp.Config != nil {
		selfImage = insp.Config.Image
	}
	selfImageID := insp.Image
	if selfImage == "" {
		selfImage = selfImageID
	}
	if selfImage == "" {
		return fmt.Errorf("self-update: could not determine self image")
	}

	composeArgs := s.ComposeOptions("up", "-d", "--remove-orphans")
	cfg, hostCfg := buildSiblingContainerConfig(selfImage, composeArgs, s.Path(), insp.Mounts)

	created, err := cli.ContainerCreate(ctx, cfg, hostCfg, nil, nil, "")
	if err != nil && selfImageID != "" && selfImageID != selfImage {
		// Fall back to the exact running image SHA if the original tag was retagged or removed.
		cfg.Image = selfImageID
		created, err = cli.ContainerCreate(ctx, cfg, hostCfg, nil, nil, "")
	}
	if err != nil {
		return fmt.Errorf("self-update: create sibling container: %w", err)
	}

	_, _ = fmt.Fprintf(out, "\r\nSpawning sibling container from %s to recreate stack %q...\r\n", cfg.Image, s.Name)
	if strings.TrimSpace(os.Getenv("DOCKING_AGENT_TOKEN")) != "" {
		_, _ = fmt.Fprint(out, "Docking agent will restart momentarily — reconnecting automatically once ready.\r\n")
	} else {
		_, _ = fmt.Fprint(out, "Docking will restart momentarily — this page will reload automatically once ready.\r\n")
	}

	if hook := beforeSelfRestartFromContext(ctx); hook != nil {
		hook()
	}

	if err := cli.ContainerStart(ctx, created.ID, container.StartOptions{}); err != nil {
		_ = cli.ContainerRemove(context.Background(), created.ID, container.RemoveOptions{Force: true})
		return fmt.Errorf("self-update: start sibling container: %w", err)
	}
	return nil
}
