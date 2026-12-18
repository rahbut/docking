// File-first /opt/stacks Docker Compose manager.
// Harvested and adapted from dockge/backend/stack/stack.go.
package stacks

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"

	"github.com/creack/pty"
	"gopkg.in/yaml.v3"
)

// Stack status strings for clean REST JSON APIs.
const (
	StatusUnknown = "unknown"
	StatusCreated = "created" // directory + compose file exists, never run
	StatusRunning = "running"
	StatusPartial = "partial"
	StatusExited  = "exited"
)

// AcceptedComposeFileNames lists compose file names in priority order.
var AcceptedComposeFileNames = []string{
	"compose.yaml",
	"docker-compose.yaml",
	"docker-compose.yml",
	"compose.yml",
}

var stackNameRE = regexp.MustCompile(`^[a-z0-9_-]+$`)

// ServiceUpdateResult is the per-service image update check result.
type ServiceUpdateResult struct {
	Image           string `json:"image"`
	LocalDigest     string `json:"localDigest,omitempty"`
	RemoteDigest    string `json:"remoteDigest,omitempty"`
	UpdateAvailable bool   `json:"updateAvailable"`
	Error           string `json:"error,omitempty"`
}

// ServiceStatus holds per-container state and port mappings for a stack service.
type ServiceStatus struct {
	Name    string   `json:"name"`
	State   string   `json:"state"`
	Health  string   `json:"health,omitempty"`
	Image   string   `json:"image,omitempty"`
	Ports   []string `json:"ports"`
	Running bool     `json:"running"`
}

// Stack represents a single file-first Docker Compose project.
type Stack struct {
	Name            string                         `json:"name"`
	Status          string                         `json:"status"`
	IsManaged       bool                           `json:"isManaged"`
	InStacksDir     bool                           `json:"inStacksDir"`
	ComposeFileName string                         `json:"composeFileName"`
	ConfigFilePath  string                         `json:"configFilePath,omitempty"`
	ComposeYAML     string                         `json:"composeYaml,omitempty"`
	ComposeENV      string                         `json:"composeEnv,omitempty"`
	Services        map[string]ServiceStatus       `json:"services,omitempty"`
	UpdateAvailable *bool                          `json:"updateAvailable"`
	UpdateDetails   map[string]ServiceUpdateResult `json:"updateDetails,omitempty"`

	stacksDir string
	dir       string
}

// New creates a Stack handle, resolving the existing compose file name from
// disk unless skipFS is true.
func New(stacksDir, name, composeYAML, composeENV string, skipFS bool) *Stack {
	s := &Stack{
		Name:            name,
		Status:          StatusUnknown,
		ComposeYAML:     composeYAML,
		ComposeENV:      composeENV,
		ComposeFileName: "compose.yaml",
		stacksDir:       stacksDir,
	}
	if !skipFS {
		for _, fn := range AcceptedComposeFileNames {
			if _, err := os.Stat(filepath.Join(s.Path(), fn)); err == nil {
				s.ComposeFileName = fn
				break
			}
		}
		s.IsManaged = s.DirExists()
		s.InStacksDir = s.IsManaged
	}
	return s
}

// Path returns the directory path for this stack.
func (s *Stack) Path() string {
	if s.dir != "" {
		return s.dir
	}
	return filepath.Join(s.stacksDir, s.Name)
}

// IsInStacksDir reports whether this stack's directory lives inside stacksDir
// under a folder matching the stack's project name.
func (s *Stack) IsInStacksDir() bool {
	if s.stacksDir == "" {
		return false
	}
	expected := filepath.Clean(filepath.Join(s.stacksDir, s.Name))
	return filepath.Clean(s.Path()) == expected
}

// isDirectChildOfStacksDir reports whether this stack's directory is a direct
// child of stacksDir (even if its Compose project name differs from the folder name).
func (s *Stack) isDirectChildOfStacksDir() bool {
	if s.stacksDir == "" {
		return false
	}
	return filepath.Dir(filepath.Clean(s.Path())) == filepath.Clean(s.stacksDir)
}

// DirExists reports whether the stack directory exists on disk.
func (s *Stack) DirExists() bool {
	if s.dir == "" && s.stacksDir == "" {
		return false
	}
	info, err := os.Stat(s.Path())
	return err == nil && info.IsDir()
}

// resolveConfigFile checks whether the primary compose file reported by
// `docker compose ls` exists on disk and returns its directory and file name.
func resolveConfigFile(configFiles string) (dir, fileName string, ok bool) {
	if strings.TrimSpace(configFiles) == "" {
		return "", "", false
	}
	first := strings.TrimSpace(strings.Split(configFiles, ",")[0])
	if first == "" {
		return "", "", false
	}
	info, err := os.Stat(first)
	if err != nil || info.IsDir() {
		return "", "", false
	}
	return filepath.Dir(first), filepath.Base(first), true
}

// Validate checks the stack name, compose YAML syntax, and .env format.
func (s *Stack) Validate() error {
	if !stackNameRE.MatchString(s.Name) {
		return fmt.Errorf("stack name must match [a-z0-9_-]+")
	}
	if strings.TrimSpace(s.ComposeYAML) == "" {
		return fmt.Errorf("compose YAML cannot be empty")
	}
	var doc any
	if err := yaml.Unmarshal([]byte(s.ComposeYAML), &doc); err != nil {
		return fmt.Errorf("invalid compose YAML: %w", err)
	}
	lines := strings.Split(s.ComposeENV, "\n")
	if len(lines) == 1 {
		trimmed := strings.TrimSpace(lines[0])
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") && !strings.Contains(trimmed, "=") {
			return fmt.Errorf("invalid .env format")
		}
	}
	return nil
}

// Load reads compose.yaml and .env from disk.
func (s *Stack) Load() error {
	b, err := os.ReadFile(filepath.Join(s.Path(), s.ComposeFileName))
	if err != nil {
		return err
	}
	s.ComposeYAML = string(b)
	if envBytes, err := os.ReadFile(filepath.Join(s.Path(), ".env")); err == nil {
		s.ComposeENV = string(envBytes)
	}
	s.IsManaged = true
	s.InStacksDir = s.IsInStacksDir()
	return nil
}

// Save writes compose.yaml and .env to disk.
func (s *Stack) Save(isCreate bool) error {
	if err := s.Validate(); err != nil {
		return err
	}
	dir := s.Path()
	if isCreate {
		if err := os.MkdirAll(s.stacksDir, 0o755); err != nil {
			return fmt.Errorf("ensure stacks dir: %w", err)
		}
		if _, err := os.Stat(dir); err == nil {
			return fmt.Errorf("stack %q already exists", s.Name)
		}
		if err := os.Mkdir(dir, 0o755); err != nil {
			return fmt.Errorf("create stack dir: %w", err)
		}
	} else {
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			return fmt.Errorf("stack %q not found on disk", s.Name)
		}
	}

	if err := os.WriteFile(filepath.Join(dir, s.ComposeFileName), []byte(s.ComposeYAML), 0o644); err != nil {
		return fmt.Errorf("write compose file: %w", err)
	}

	envPath := filepath.Join(dir, ".env")
	_, envExists := os.Stat(envPath)
	if envExists == nil || strings.TrimSpace(s.ComposeENV) != "" {
		if err := os.WriteFile(envPath, []byte(s.ComposeENV), 0o644); err != nil {
			return fmt.Errorf("write .env: %w", err)
		}
	}
	s.IsManaged = true
	s.InStacksDir = s.IsInStacksDir()
	s.ConfigFilePath = filepath.Join(dir, s.ComposeFileName)
	return nil
}

// ComposeOptions builds the `docker compose <cmd>` argument slice, prepending
// any --env-file options that exist on disk (global.env + stack .env).
func (s *Stack) ComposeOptions(cmd string, extra ...string) []string {
	if !s.DirExists() {
		opts := []string{"compose", "-p", s.Name, cmd}
		return append(opts, extra...)
	}

	opts := []string{"compose", cmd}
	opts = append(opts, extra...)

	if s.isDirectChildOfStacksDir() {
		globalEnv := filepath.Join(s.stacksDir, "global.env")
		stackEnv := filepath.Join(s.Path(), ".env")

		if _, err := os.Stat(globalEnv); err == nil {
			if _, err2 := os.Stat(stackEnv); err2 == nil {
				opts = insertAt(opts, 1, "--env-file", "./.env")
			}
			opts = insertAt(opts, 1, "--env-file", "../global.env")
		}
	}

	if !s.IsInStacksDir() {
		// Stack lives outside stacksDir or uses a project name that differs
		// from its folder name: pin project name and compose filename explicitly
		// so Docker Compose targets the exact project.
		if s.ComposeFileName != "" {
			opts = insertAt(opts, 1, "-f", s.ComposeFileName)
		}
		opts = insertAt(opts, 1, "-p", s.Name)
	}
	return opts
}

func insertAt(slice []string, idx int, vals ...string) []string {
	out := make([]string, 0, len(slice)+len(vals))
	out = append(out, slice[:idx]...)
	out = append(out, vals...)
	out = append(out, slice[idx:]...)
	return out
}

// ComposePTYRows and ComposePTYCols match Dockge's progress terminal geometry so
// Docker Compose TUI output (progress bars, spinners, and ESC[nA cursor-up
// redraws) renders on the exact right lines in xterm.js.
const (
	ComposePTYRows uint16 = 12
	ComposePTYCols uint16 = 105
)

func (s *Stack) runCompose(ctx context.Context, out io.Writer, args []string) error {
	cmd := exec.CommandContext(ctx, "docker", args...)
	if s.DirExists() {
		cmd.Dir = s.Path()
	}
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COMPOSE_ANSI=always")

	_, _ = fmt.Fprintf(out, "\x1b[38;5;111m$ docker %s\x1b[0m\r\n", strings.Join(args, " "))

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{
		Rows: ComposePTYRows,
		Cols: ComposePTYCols,
	})
	if err != nil {
		// Fallback to standard pipes if PTY allocation is unavailable.
		cmd.Stdout = out
		cmd.Stderr = out
		if runErr := cmd.Run(); runErr != nil {
			return fmt.Errorf("docker %s: %w", strings.Join(args, " "), runErr)
		}
		return nil
	}
	defer ptmx.Close()

	// Ensure context cancellation closes PTY promptly.
	doneWatch := make(chan struct{})
	defer close(doneWatch)
	go func() {
		select {
		case <-ctx.Done():
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			_ = ptmx.Close()
		case <-doneWatch:
		}
	}()

	buf := make([]byte, 4096)
	for {
		n, rerr := ptmx.Read(buf)
		if n > 0 {
			_, _ = out.Write(buf[:n])
		}
		if rerr != nil {
			// On Linux, PTY master returns EIO once the child closes its slave fd.
			if errors.Is(rerr, io.EOF) || errors.Is(rerr, syscall.EIO) {
				break
			}
			break
		}
	}

	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("docker %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

func (s *Stack) Deploy(ctx context.Context, out io.Writer) error {
	if s.IsSelf() && IsSelfContainer() {
		return s.SelfUpdate(ctx, out)
	}
	if err := s.ValidateDeploySafety(ctx); err != nil {
		_, _ = fmt.Fprintf(out, "\x1b[1;31mDeploy blocked by safety check:\x1b[0m %s\r\n", err.Error())
		return err
	}
	return s.runCompose(ctx, out, s.ComposeOptions("up", "-d", "--remove-orphans"))
}

func (s *Stack) Stop(ctx context.Context, out io.Writer) error {
	return s.runCompose(ctx, out, s.ComposeOptions("stop"))
}

func (s *Stack) Restart(ctx context.Context, out io.Writer) error {
	return s.runCompose(ctx, out, s.ComposeOptions("restart"))
}

func (s *Stack) Pull(ctx context.Context, out io.Writer) error {
	return s.runCompose(ctx, out, s.ComposeOptions("pull"))
}

func (s *Stack) Down(ctx context.Context, out io.Writer) error {
	var args []string
	if !s.DirExists() {
		args = []string{"compose", "-p", s.Name, "down"}
	} else {
		args = s.ComposeOptions("down")
	}
	return s.runCompose(ctx, out, args)
}

func (s *Stack) Delete(ctx context.Context, out io.Writer) error {
	if s.DirExists() {
		if err := s.runCompose(ctx, out, s.ComposeOptions("down", "--remove-orphans")); err != nil {
			return err
		}
		if s.IsInStacksDir() {
			return os.RemoveAll(s.Path())
		}
		return nil
	}
	return s.runCompose(ctx, out, []string{"compose", "-p", s.Name, "down"})
}

func (s *Stack) Update(ctx context.Context, out io.Writer) error {
	if err := s.ValidateDeploySafety(ctx); err != nil {
		_, _ = fmt.Fprintf(out, "\x1b[1;31mUpdate blocked by safety check:\x1b[0m %s\r\n", err.Error())
		return err
	}
	if err := s.Pull(ctx, out); err != nil {
		return err
	}
	if s.HasBuildServices() {
		if err := s.runCompose(ctx, out, s.ComposeOptions("build", "--pull")); err != nil {
			return err
		}
	}
	return s.Deploy(ctx, out)
}

// HasBuildServices reports whether any service in the compose YAML uses build:.
func (s *Stack) HasBuildServices() bool {
	var doc struct {
		Services map[string]map[string]any `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(s.ComposeYAML), &doc); err != nil {
		return false
	}
	for _, svc := range doc.Services {
		if _, ok := svc["build"]; ok {
			return true
		}
	}
	return false
}

// StatusConvert converts the `docker compose ls` status string to a canonical status.
func StatusConvert(status string) string {
	lower := strings.ToLower(status)
	hasRunning := strings.Contains(lower, "running")
	hasNonRunning := strings.Contains(lower, "exited") ||
		strings.Contains(lower, "created") ||
		strings.Contains(lower, "restarting") ||
		strings.Contains(lower, "paused") ||
		strings.Contains(lower, "dead")
	switch {
	case hasRunning && hasNonRunning:
		return StatusPartial
	case hasRunning:
		return StatusRunning
	case strings.Contains(lower, "exited") || strings.Contains(lower, "dead"):
		return StatusExited
	case strings.Contains(lower, "created"):
		return StatusCreated
	default:
		return StatusUnknown
	}
}

type composeLSItem struct {
	Name        string `json:"Name"`
	Status      string `json:"Status"`
	ConfigFiles string `json:"ConfigFiles"`
}

// readComposeTopLevelName extracts a valid top-level Compose `name:` field if
// defined in composePath (without env-var syntax), or returns "".
func readComposeTopLevelName(composePath string) string {
	b, err := os.ReadFile(composePath)
	if err != nil {
		return ""
	}
	var doc struct {
		Name string `yaml:"name"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return ""
	}
	name := strings.TrimSpace(doc.Name)
	if name != "" && stackNameRE.MatchString(name) {
		return name
	}
	return ""
}

// mergeComposeList merges `docker compose ls` items into byName (which starts
// with StatusCreated folder entries scanned from stacksDir). When a live
// Compose project runs from a folder in stacksDir under a different project
// name (e.g. folder `docking` started with `-p docking-agent`), the live
// project replaces the unclaimed `created` folder placeholder instead of
// appearing as a duplicate stack.
func mergeComposeList(stacksDir string, byName map[string]*Stack, composeList []composeLSItem) {
	diskOnlyByDir := make(map[string]string, len(byName))
	for name, st := range byName {
		if st.Status == StatusCreated && st.Path() != "" {
			diskOnlyByDir[filepath.Clean(st.Path())] = name
		}
	}

	claimedByCompose := make(map[string]bool, len(composeList))
	for _, item := range composeList {
		claimedByCompose[item.Name] = true
	}

	for _, item := range composeList {
		s, exists := byName[item.Name]
		if !exists {
			s = New(stacksDir, item.Name, "", "", true)
			if dir, fn, ok := resolveConfigFile(item.ConfigFiles); ok {
				s.dir = dir
				s.ComposeFileName = fn
				s.ConfigFilePath = filepath.Join(dir, fn)
				s.IsManaged = true
				s.InStacksDir = s.IsInStacksDir()

				cleanDir := filepath.Clean(dir)
				if placeholderName, ok := diskOnlyByDir[cleanDir]; ok && placeholderName != item.Name && !claimedByCompose[placeholderName] {
					delete(byName, placeholderName)
					delete(diskOnlyByDir, cleanDir)
				}
			}
			byName[item.Name] = s
		} else if dir, fn, ok := resolveConfigFile(item.ConfigFiles); ok {
			// Live Docker Compose ConfigFiles is authoritative for a running/exited
			// project's actual directory (e.g. if a backup folder also declared the
			// same top-level `name:`).
			if filepath.Clean(dir) != filepath.Clean(s.Path()) {
				s.dir = dir
				s.ComposeFileName = fn
				s.ConfigFilePath = filepath.Join(dir, fn)
				s.IsManaged = true
				s.InStacksDir = s.IsInStacksDir()
			}
		}
		s.Status = StatusConvert(item.Status)
		if item.ConfigFiles != "" && s.ConfigFilePath == "" {
			s.ConfigFilePath = item.ConfigFiles
		}
	}
}

// ListStacks scans stacksDir and merges with `docker compose ls --all --format json`.
func ListStacks(ctx context.Context, stacksDir string) ([]*Stack, error) {
	byName := make(map[string]*Stack)

	entries, err := os.ReadDir(stacksDir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		folderName := entry.Name()
		composeFile := ""
		for _, fn := range AcceptedComposeFileNames {
			if _, err2 := os.Stat(filepath.Join(stacksDir, folderName, fn)); err2 == nil {
				composeFile = fn
				break
			}
		}
		if composeFile == "" {
			continue
		}
		folderPath := filepath.Join(stacksDir, folderName)
		projectName := readComposeTopLevelName(filepath.Join(folderPath, composeFile))
		if projectName == "" {
			projectName = folderName
		}

		// Avoid letting a secondary/backup folder with a duplicate top-level `name:`
		// (e.g. `jellyfin-bak` declaring `name: jellyfin`) clobber the canonical folder.
		if existing, collision := byName[projectName]; collision {
			if folderName == projectName && filepath.Base(existing.Path()) != projectName {
				altKey := filepath.Base(existing.Path())
				existing.Name = altKey
				existing.InStacksDir = existing.IsInStacksDir()
				byName[altKey] = existing
			} else {
				projectName = folderName
			}
		}

		s := New(stacksDir, projectName, "", "", true)
		s.dir = folderPath
		s.ComposeFileName = composeFile
		s.ConfigFilePath = filepath.Join(folderPath, composeFile)
		s.IsManaged = true
		s.InStacksDir = s.IsInStacksDir()
		s.Status = StatusCreated
		byName[projectName] = s
	}

	// Merge live `docker compose ls` output.
	out, err := exec.CommandContext(ctx, "docker", "compose", "ls", "--all", "--format", "json").Output()
	if err == nil {
		var composeList []composeLSItem
		if json.Unmarshal(out, &composeList) == nil {
			mergeComposeList(stacksDir, byName, composeList)
		}
	}

	list := make([]*Stack, 0, len(byName))
	for _, s := range byName {
		list = append(list, s)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list, nil
}

// GetStack finds a single stack by name, loading its compose YAML and .env if
// managed on disk.
func GetStack(ctx context.Context, stacksDir, name string) (*Stack, error) {
	if !stackNameRE.MatchString(name) {
		return nil, fmt.Errorf("invalid stack name %q", name)
	}

	list, err := ListStacks(ctx, stacksDir)
	if err != nil {
		return nil, err
	}
	for _, item := range list {
		if item.Name == name {
			if item.IsManaged {
				_ = item.Load()
			}
			if svcs, err := item.GetServiceStatusList(ctx); err == nil {
				item.Services = svcs
			}
			return item, nil
		}
	}
	return nil, os.ErrNotExist
}

// GetServiceStatusList runs `docker compose ps --all --format json` and parses NDJSON output.
func (s *Stack) GetServiceStatusList(ctx context.Context) (map[string]ServiceStatus, error) {
	if !s.DirExists() {
		return map[string]ServiceStatus{}, nil
	}
	cmd := exec.CommandContext(ctx, "docker", s.ComposeOptions("ps", "--all", "--format", "json")...)
	cmd.Dir = s.Path()
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	result := make(map[string]ServiceStatus)
	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var obj struct {
			Service string `json:"Service"`
			State   string `json:"State"`
			Health  string `json:"Health"`
			Image   string `json:"Image"`
			Ports   string `json:"Ports"`
		}
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			continue
		}
		var ports []string
		for _, p := range strings.Split(obj.Ports, ", ") {
			p = strings.TrimSpace(p)
			if strings.Contains(p, "->") &&
				!strings.HasPrefix(p, ":::") &&
				!strings.HasPrefix(p, "[::]") {
				ports = append(ports, p)
			}
		}
		result[obj.Service] = ServiceStatus{
			Name:    obj.Service,
			State:   obj.State,
			Health:  obj.Health,
			Image:   obj.Image,
			Ports:   ports,
			Running: strings.EqualFold(obj.State, "running"),
		}
	}
	return result, scanner.Err()
}

// ServiceImages returns a map of service name to configured image reference
// parsed from ComposeYAML, with Docker Compose environment variable
// interpolation applied from OS env, stack .env, and global.env.
func (s *Stack) ServiceImages() (map[string]string, error) {
	var doc struct {
		Services map[string]map[string]any `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(s.ComposeYAML), &doc); err != nil {
		return nil, fmt.Errorf("parse compose yaml: %w", err)
	}
	env := s.composeEnvMap()
	out := make(map[string]string, len(doc.Services))
	for svcName, svc := range doc.Services {
		image, _ := svc["image"].(string)
		if image != "" {
			resolved, err := interpolateComposeString(image, func(k string) (string, bool) {
				if v, ok := os.LookupEnv(k); ok {
					return v, true
				}
				v, ok := env[k]
				return v, ok
			})
			if err != nil {
				return nil, fmt.Errorf("resolve image for service %q: %w", svcName, err)
			}
			image = resolved
		}
		out[svcName] = image
	}
	return out, nil
}

// composeEnvMap loads variables from global.env (if in stacksDir) and the
// stack's .env (from s.ComposeENV or disk), with stack .env overriding global.env.
func (s *Stack) composeEnvMap() map[string]string {
	env := make(map[string]string)
	if s.isDirectChildOfStacksDir() && s.stacksDir != "" {
		if b, err := os.ReadFile(filepath.Join(s.stacksDir, "global.env")); err == nil {
			parseDotEnvInto(string(b), env)
		}
	}
	if s.ComposeENV != "" {
		parseDotEnvInto(s.ComposeENV, env)
	} else if s.DirExists() {
		if b, err := os.ReadFile(filepath.Join(s.Path(), ".env")); err == nil {
			parseDotEnvInto(string(b), env)
		}
	}
	return env
}

func parseDotEnvInto(raw string, dst map[string]string) {
	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		if key == "" {
			continue
		}
		val := strings.TrimSpace(line[eq+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		} else if idx := strings.Index(val, " #"); idx >= 0 {
			val = strings.TrimSpace(val[:idx])
		} else if idx := strings.Index(val, "\t#"); idx >= 0 {
			val = strings.TrimSpace(val[:idx])
		}
		dst[key] = val
	}
}

// interpolateComposeString expands Docker Compose variable syntax:
// $$, $VAR, ${VAR}, ${VAR:-default}, ${VAR-default}, ${VAR:+alt}, ${VAR+alt},
// ${VAR:?err}, and ${VAR?err}, including nested expressions.
func interpolateComposeString(input string, lookup func(string) (string, bool)) (string, error) {
	var b strings.Builder
	for i := 0; i < len(input); {
		if input[i] != '$' {
			b.WriteByte(input[i])
			i++
			continue
		}
		if i+1 >= len(input) {
			b.WriteByte('$')
			i++
			continue
		}
		next := input[i+1]
		if next == '$' {
			b.WriteByte('$')
			i += 2
			continue
		}
		if next == '{' {
			end := findClosingBrace(input, i+2)
			if end < 0 {
				return "", fmt.Errorf("unclosed variable reference in %q", input)
			}
			expr := input[i+2 : end]
			val, err := evalComposeExpr(expr, lookup)
			if err != nil {
				return "", err
			}
			b.WriteString(val)
			i = end + 1
			continue
		}
		if isVarStart(next) {
			j := i + 2
			for j < len(input) && isVarChar(input[j]) {
				j++
			}
			name := input[i+1 : j]
			if v, ok := lookup(name); ok {
				b.WriteString(v)
			}
			i = j
			continue
		}
		b.WriteByte('$')
		i++
	}
	return b.String(), nil
}

func findClosingBrace(s string, start int) int {
	depth := 1
	for i := start; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func evalComposeExpr(expr string, lookup func(string) (string, bool)) (string, error) {
	nameEnd := 0
	for nameEnd < len(expr) && isVarChar(expr[nameEnd]) {
		nameEnd++
	}
	if nameEnd == 0 {
		return "", fmt.Errorf("invalid variable substitution ${%s}", expr)
	}
	name := expr[:nameEnd]
	rest := expr[nameEnd:]

	val, isSet := lookup(name)
	if rest == "" {
		return val, nil
	}

	colon := false
	if strings.HasPrefix(rest, ":") {
		colon = true
		rest = rest[1:]
	}
	if rest == "" {
		return "", fmt.Errorf("invalid variable substitution ${%s}", expr)
	}

	op := rest[0]
	arg := rest[1:]
	nonEmpty := isSet && (!colon || val != "")

	switch op {
	case '-':
		if nonEmpty {
			return val, nil
		}
		return interpolateComposeString(arg, lookup)
	case '+':
		if nonEmpty {
			return interpolateComposeString(arg, lookup)
		}
		return "", nil
	case '?':
		if nonEmpty {
			return val, nil
		}
		msg, err := interpolateComposeString(arg, lookup)
		if err != nil {
			return "", err
		}
		if msg == "" {
			msg = "required variable not set"
		}
		return "", fmt.Errorf("variable %s: %s", name, msg)
	default:
		return "", fmt.Errorf("unsupported variable modifier %q in ${%s}", op, expr)
	}
}

func isVarStart(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_'
}

func isVarChar(c byte) bool {
	return isVarStart(c) || (c >= '0' && c <= '9')
}

// CheckUpdates checks each service image against its OCI registry AND compares
// currently running containers against the local tag's image ID so containers
// left on an older untagged image (e.g. after a local build, pull, or blocked
// Safe-Pull) are still flagged as needing an update/recreate.
func (s *Stack) CheckUpdates(ctx context.Context) (map[string]ServiceUpdateResult, error) {
	services, err := s.ServiceImages()
	if err != nil {
		return nil, err
	}

	runningImgIDs := runningServiceImageIDs(ctx, s.Name)
	results := make(map[string]ServiceUpdateResult, len(services))

	for svcName, image := range services {
		if image == "" {
			results[svcName] = ServiceUpdateResult{
				Image: "(local build)", Error: "localBuild",
			}
			continue
		}

		localOut, err := exec.CommandContext(ctx, "docker", "image", "inspect",
			"--format", "{{.Id}}\t{{json .RepoDigests}}", image).Output()
		if err != nil {
			results[svcName] = ServiceUpdateResult{Image: image, Error: "notPulled"}
			continue
		}
		localImgID, localSHAs := parseLocalImageInspect(localOut)
		runningImgID := runningImgIDs[svcName]
		runningOutdated := runningImgID != "" && localImgID != "" && runningImgID != localImgID

		if len(localSHAs) == 0 {
			if runningOutdated {
				results[svcName] = ServiceUpdateResult{
					Image:           image,
					LocalDigest:     runningImgID,
					RemoteDigest:    localImgID,
					UpdateAvailable: true,
				}
				continue
			}
			results[svcName] = ServiceUpdateResult{Image: image, Error: "noLocalDigest"}
			continue
		}

		reg, repo, tag := ParseImageRef(image)
		remoteDigest, err := GetRegistryDigest(ctx, reg, repo, tag)
		if err != nil || remoteDigest == "" {
			if runningOutdated {
				results[svcName] = ServiceUpdateResult{
					Image:           image,
					LocalDigest:     runningImgID,
					RemoteDigest:    localImgID,
					UpdateAvailable: true,
				}
				continue
			}
			results[svcName] = ServiceUpdateResult{Image: image, LocalDigest: localSHAs[0], Error: "registryError"}
			continue
		}

		localSHA, updateAvail := matchRemoteDigest(localSHAs, remoteDigest)
		if runningOutdated {
			updateAvail = true
		}
		results[svcName] = ServiceUpdateResult{
			Image:           image,
			LocalDigest:     localSHA,
			RemoteDigest:    remoteDigest,
			UpdateAvailable: updateAvail,
		}
	}

	s.UpdateDetails = results
	hasUpdate := false
	for _, r := range results {
		if r.UpdateAvailable {
			hasUpdate = true
			break
		}
	}
	s.UpdateAvailable = &hasUpdate
	return results, nil
}

// runningServiceImageIDs returns a map of Compose service name -> immutable
// image ID ("sha256:...") for currently running containers in projectName.
func runningServiceImageIDs(ctx context.Context, projectName string) map[string]string {
	idsOut, err := exec.CommandContext(ctx, "docker", "ps", "-q",
		"--filter", "label=com.docker.compose.project="+projectName).Output()
	if err != nil {
		return nil
	}
	ids := strings.Fields(string(idsOut))
	if len(ids) == 0 {
		return nil
	}
	args := append([]string{"inspect", "--format", `{{index .Config.Labels "com.docker.compose.service"}}	{{.Image}}`}, ids...)
	inspOut, err := exec.CommandContext(ctx, "docker", args...).Output()
	if err != nil {
		return nil
	}
	return parseRunningServiceImages(inspOut)
}

func parseRunningServiceImages(raw []byte) map[string]string {
	out := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		svc := strings.TrimSpace(parts[0])
		imgID := strings.TrimSpace(parts[1])
		if svc != "" && imgID != "" {
			out[svc] = imgID
		}
	}
	return out
}

func parseLocalImageInspect(raw []byte) (imageID string, repoDigests []string) {
	trimmed := strings.TrimSpace(string(raw))
	parts := strings.SplitN(trimmed, "\t", 2)
	if len(parts) == 2 {
		return strings.TrimSpace(parts[0]), parseRepoDigestsJSON([]byte(parts[1]))
	}
	return "", parseRepoDigestsJSON(raw)
}

// parseRepoDigestsJSON extracts normalized sha256:... digests from Docker's
// `{{json .RepoDigests}}` output.
func parseRepoDigestsJSON(raw []byte) []string {
	var digests []string
	if err := json.Unmarshal(bytes.TrimSpace(raw), &digests); err != nil {
		return nil
	}
	out := make([]string, 0, len(digests))
	for _, d := range digests {
		d = strings.TrimSpace(d)
		if idx := strings.Index(d, "@"); idx >= 0 {
			d = d[idx+1:]
		}
		if d != "" {
			out = append(out, d)
		}
	}
	return out
}

// matchRemoteDigest reports whether remoteDigest matches any local digest.
func matchRemoteDigest(localSHAs []string, remoteDigest string) (localSHA string, updateAvailable bool) {
	if len(localSHAs) == 0 {
		return "", false
	}
	for _, sha := range localSHAs {
		if sha == remoteDigest {
			return sha, false
		}
	}
	return localSHAs[0], true
}
