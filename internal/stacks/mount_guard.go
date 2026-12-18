package stacks

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/mount"
	"gopkg.in/yaml.v3"
)

// StacksMountIssue describes a host-vs-container path mismatch or missing bind
// mount for Docking's stacks directory when running inside a container.
type StacksMountIssue struct {
	ContainerPath string `json:"containerPath"`
	HostPath      string `json:"hostPath,omitempty"`
	Unmounted     bool   `json:"unmounted,omitempty"`
	Message       string `json:"message"`
}

var (
	selfMountsMu     sync.Mutex
	selfMountsCached []container.MountPoint
	selfMountsDone   bool
)

func resetSelfMountsCache() {
	selfMountsMu.Lock()
	selfMountsCached = nil
	selfMountsDone = false
	selfMountsMu.Unlock()
}

func selfContainerMounts(ctx context.Context) ([]container.MountPoint, error) {
	selfMountsMu.Lock()
	if selfMountsDone {
		out := make([]container.MountPoint, len(selfMountsCached))
		copy(out, selfMountsCached)
		selfMountsMu.Unlock()
		return out, nil
	}
	selfMountsMu.Unlock()

	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	cli, err := newSelfUpdateDockerClient()
	if err != nil {
		return nil, err
	}
	defer cli.Close()

	insp, err := inspectSelfContainer(cctx, cli)
	if err != nil {
		return nil, err
	}

	selfMountsMu.Lock()
	selfMountsCached = append([]container.MountPoint(nil), insp.Mounts...)
	selfMountsDone = true
	out := make([]container.MountPoint, len(selfMountsCached))
	copy(out, selfMountsCached)
	selfMountsMu.Unlock()
	return out, nil
}

// CheckStacksDirMountParity verifies that stacksDir inside a containerized
// Docking instance is backed by a host bind mount at the exact same path.
// Returns nil when running outside a container, when parity is satisfied, or
// when self-inspection is unavailable.
func CheckStacksDirMountParity(ctx context.Context, stacksDir string) *StacksMountIssue {
	if !IsSelfContainer() || strings.TrimSpace(stacksDir) == "" {
		return nil
	}
	mounts, err := selfContainerMounts(ctx)
	if err != nil {
		return nil
	}
	return checkPathAgainstMounts(stacksDir, mounts)
}

// checkPathAgainstMounts checks whether targetPath inside Docking's container
// resolves to the exact same path on the host filesystem via a bind mount.
func checkPathAgainstMounts(targetPath string, mounts []container.MountPoint) *StacksMountIssue {
	cleanTarget := filepath.Clean(targetPath)
	if cleanTarget == "" || cleanTarget == "." {
		return nil
	}

	var (
		bestSrc  string
		bestDst  string
		bestType mount.Type
	)
	for _, m := range mounts {
		if m.Source == "" || m.Destination == "" {
			continue
		}
		dst := filepath.Clean(m.Destination)
		if cleanTarget == dst || strings.HasPrefix(cleanTarget, dst+string(os.PathSeparator)) {
			if len(dst) > len(bestDst) {
				bestDst = dst
				bestSrc = filepath.Clean(m.Source)
				bestType = m.Type
			}
		}
	}

	if bestDst == "" {
		return &StacksMountIssue{
			ContainerPath: cleanTarget,
			Unmounted:     true,
			Message: fmt.Sprintf(
				"%s is not bind-mounted from the host. Mount your host stacks directory to the exact same path inside Docking (e.g. %s:%s) and set DOCKING_STACKS_DIR=%s so relative volume mounts resolve on the host.",
				cleanTarget, cleanTarget, cleanTarget, cleanTarget,
			),
		}
	}

	hostPath := bestSrc
	if rel, err := filepath.Rel(bestDst, cleanTarget); err == nil && rel != "." {
		hostPath = filepath.Join(bestSrc, rel)
	}
	hostPath = filepath.Clean(hostPath)

	if bestType != "" && bestType != mount.TypeBind {
		return &StacksMountIssue{
			ContainerPath: cleanTarget,
			HostPath:      hostPath,
			Message: fmt.Sprintf(
				"%s is backed by a %s mount (%s) instead of a matching host bind mount. Relative volumes in Compose files would resolve to %s on the host instead of %s. Use a 1:1 host bind mount and set DOCKING_STACKS_DIR to match.",
				cleanTarget, bestType, hostPath, cleanTarget, hostPath,
			),
		}
	}

	if hostPath != cleanTarget {
		return &StacksMountIssue{
			ContainerPath: cleanTarget,
			HostPath:      hostPath,
			Message: fmt.Sprintf(
				"Path mismatch: %s inside Docking is bind-mounted from %s on the host. Relative volumes (like ./config) would resolve to %s on the host instead of %s. Fix Docking's compose file to mount %s:%s and set DOCKING_STACKS_DIR=%s.",
				cleanTarget, hostPath, cleanTarget, hostPath, bestSrc, bestSrc, bestSrc,
			),
		}
	}

	return nil
}

// extractRelativeBindMounts returns relative volume bind specs found in a
// Compose YAML file (such as ./config:/config or ../shared:/shared).
func extractRelativeBindMounts(composeYAML string) []string {
	if strings.TrimSpace(composeYAML) == "" {
		return nil
	}
	var doc struct {
		Services map[string]struct {
			Volumes []any `yaml:"volumes"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(composeYAML), &doc); err != nil {
		return nil
	}

	seen := make(map[string]struct{})
	var out []string
	add := func(spec string) {
		if _, ok := seen[spec]; ok {
			return
		}
		seen[spec] = struct{}{}
		out = append(out, spec)
	}

	for _, svc := range doc.Services {
		for _, raw := range svc.Volumes {
			switch v := raw.(type) {
			case string:
				trimmed := strings.TrimSpace(v)
				if trimmed == "" {
					continue
				}
				src := trimmed
				if idx := strings.IndexByte(trimmed, ':'); idx >= 0 {
					src = strings.TrimSpace(trimmed[:idx])
				}
				if isRelativeMountSource(src) {
					add(trimmed)
				}
			case map[string]any:
				src, _ := v["source"].(string)
				src = strings.TrimSpace(src)
				if isRelativeMountSource(src) {
					target, _ := v["target"].(string)
					if target != "" {
						add(src + ":" + strings.TrimSpace(target))
					} else {
						add(src)
					}
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func isRelativeMountSource(src string) bool {
	return src == "." || src == ".." ||
		strings.HasPrefix(src, "./") || strings.HasPrefix(src, "../") ||
		strings.HasPrefix(src, `.\`) || strings.HasPrefix(src, `..\`)
}

// checkExistingWorkingDir ensures that any existing containers for stackName
// were started from the same working directory Docking is about to deploy from.
func checkExistingWorkingDir(stackName, stackPath string, existingDirs []string) error {
	cleanStack := filepath.Clean(stackPath)
	for _, dir := range existingDirs {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		cleanExisting := filepath.Clean(dir)
		if cleanExisting != cleanStack {
			return fmt.Errorf(
				"refusing to deploy %q: existing container(s) were started from %s, but Docking is deploying from %s. Redeploying from a different directory would change relative volume bind mounts and could cause data loss or recreated databases. Fix Docking's stacks mount / DOCKING_STACKS_DIR to match %s (or run Down first if you intentionally moved this stack)",
				stackName, cleanExisting, cleanStack, cleanExisting,
			)
		}
	}
	return nil
}

func existingProjectWorkingDirs(ctx context.Context, projectName string) ([]string, error) {
	idsOut, err := exec.CommandContext(ctx, "docker", "ps", "-a", "-q",
		"--filter", "label=com.docker.compose.project="+projectName).Output()
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(string(idsOut))
	if len(ids) == 0 {
		return nil, nil
	}
	args := append([]string{"inspect", "--format", `{{index .Config.Labels "com.docker.compose.project.working_dir"}}`}, ids...)
	inspOut, err := exec.CommandContext(ctx, "docker", args...).Output()
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{})
	var dirs []string
	for _, line := range strings.Split(strings.TrimSpace(string(inspOut)), "\n") {
		dir := strings.TrimSpace(line)
		if dir == "" || dir == "<no value>" {
			continue
		}
		if _, ok := seen[dir]; ok {
			continue
		}
		seen[dir] = struct{}{}
		dirs = append(dirs, dir)
	}
	return dirs, nil
}

// ValidateDeploySafety runs pre-flight checks before `docker compose up` to
// prevent relative bind mounts from resolving to the wrong host path.
func (s *Stack) ValidateDeploySafety(ctx context.Context) error {
	if s == nil || !s.DirExists() {
		return nil
	}
	// Self-updates run via a sibling container that translates container paths
	// to real host paths via resolveHostBindAndWorkdir, so allow self-update to
	// proceed even if the user is fixing Docking's own mount.
	if s.IsSelf() && IsSelfContainer() {
		return nil
	}

	// Guard A: Verify Docking's own container bind mount matches the host path.
	if IsSelfContainer() {
		if mounts, err := selfContainerMounts(ctx); err == nil {
			if issue := checkPathAgainstMounts(s.Path(), mounts); issue != nil {
				yamlContent := s.ComposeYAML
				if yamlContent == "" {
					if b, rerr := os.ReadFile(filepath.Join(s.Path(), s.ComposeFileName)); rerr == nil {
						yamlContent = string(b)
					}
				}
				relMounts := extractRelativeBindMounts(yamlContent)
				if len(relMounts) > 0 {
					return fmt.Errorf(
						"refusing to deploy %q: %s Affected relative volume(s): %s",
						s.Name, issue.Message, strings.Join(relMounts, ", "),
					)
				}
				return fmt.Errorf("refusing to deploy %q: %s", s.Name, issue.Message)
			}
		}
	}

	// Guard B: Verify existing containers for this stack weren't created from a
	// different working directory on the host.
	if dirs, err := existingProjectWorkingDirs(ctx, s.Name); err == nil && len(dirs) > 0 {
		if err := checkExistingWorkingDir(s.Name, s.Path(), dirs); err != nil {
			return err
		}
	}

	return nil
}
