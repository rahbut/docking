package scanner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"

	"github.com/rahbut/docking/internal/stacks"
)

// Runner executes vulnerability scans via local CLI or ephemeral Docker containers.
type Runner struct {
	dockerHost string
}

func NewRunner(dockerHost string) *Runner {
	return &Runner{dockerHost: dockerHost}
}

func (r *Runner) dockerClient() (*client.Client, error) {
	opts := []client.Opt{
		client.FromEnv,
		client.WithAPIVersionNegotiation(),
	}
	if r.dockerHost != "" {
		opts = append(opts, client.WithHost(r.dockerHost))
	}
	return client.NewClientWithOpts(opts...)
}

func (r *Runner) cliPath(engine Engine) string {
	bin := "grype"
	if engine == EngineTrivy {
		bin = "trivy"
	}
	p, err := exec.LookPath(bin)
	if err != nil {
		return ""
	}
	return p
}

// Status inspects whether the configured scanner is immediately available
// locally (CLI binary or cached Docker image).
func (r *Runner) Status(ctx context.Context, engine Engine, mode Mode) Status {
	if engine != EngineTrivy {
		engine = EngineGrype
	}
	if mode == "" {
		mode = ModeAuto
	}
	imgRef, approxMB := ScannerImage(engine)
	st := Status{
		Engine:   engine,
		Mode:     mode,
		Image:    imgRef,
		ApproxMB: approxMB,
		Via:      "not_pulled",
	}

	if mode == ModeAuto || mode == ModeCLI {
		if r.cliPath(engine) != "" {
			st.Ready = true
			st.Via = "cli"
			return st
		}
		if mode == ModeCLI {
			return st
		}
	}

	cli, err := r.dockerClient()
	if err != nil {
		return st
	}
	defer cli.Close()

	if _, err := cli.ImageInspect(ctx, imgRef); err == nil {
		st.Ready = true
		st.Via = "docker"
	}
	return st
}

// PullScannerImage pulls the configured scanner image via a PTY so live Docker
// layer progress bars stream cleanly into OperationTerminal.
func (r *Runner) PullScannerImage(ctx context.Context, engine Engine, out io.Writer) error {
	imgRef, approxMB := ScannerImage(engine)
	_, _ = fmt.Fprintf(out, "\x1b[38;5;111m▶ Pulling %s scanner image (~%d MB compressed, cached for future scans)...\x1b[0m\r\n", engine, approxMB)
	return runPTYCommand(ctx, out, "docker", "pull", imgRef)
}

// ResolveImageDigest looks up the canonical local image digest (RepoDigest or ID)
// so SQLite cache keys stay aligned with exact image content.
func (r *Runner) ResolveImageDigest(ctx context.Context, imageRef string) (digest string, displayRef string, err error) {
	digest, _, displayRef, err = r.ResolveImageIdentity(ctx, imageRef)
	return digest, displayRef, err
}

// ResolveImageIdentity returns the canonical RepoDigest (or ID), the local
// Docker image ID (immutable even after a tag is overwritten by pull), and a
// human-friendly display reference.
func (r *Runner) ResolveImageIdentity(ctx context.Context, imageRef string) (digest string, imageID string, displayRef string, err error) {
	cli, err := r.dockerClient()
	if err != nil {
		return "", "", imageRef, err
	}
	defer cli.Close()

	insp, err := cli.ImageInspect(ctx, imageRef)
	if err != nil {
		return "", "", imageRef, err
	}
	displayRef = imageRef
	if len(insp.RepoTags) > 0 && (strings.HasPrefix(imageRef, "sha256:") || len(imageRef) == 64) {
		displayRef = insp.RepoTags[0]
	}
	for _, rd := range insp.RepoDigests {
		if idx := strings.Index(rd, "@"); idx >= 0 {
			return rd[idx+1:], insp.ID, displayRef, nil
		}
	}
	return insp.ID, insp.ID, displayRef, nil
}

// ScanImage scans imageRef using the configured engine & mode, streaming human
// progress to out and returning a normalized ScanReport.
func (r *Runner) ScanImage(ctx context.Context, engine Engine, mode Mode, imageRef string, out io.Writer) (*ScanReport, error) {
	if engine != EngineTrivy {
		engine = EngineGrype
	}
	if mode == "" {
		mode = ModeAuto
	}

	digest, displayRef, err := r.ResolveImageDigest(ctx, imageRef)
	if err != nil {
		return nil, fmt.Errorf("inspect local image %q: %w", imageRef, err)
	}

	var jsonBytes []byte
	useCLI := (mode == ModeCLI || mode == ModeAuto) && r.cliPath(engine) != ""
	if mode == ModeCLI && !useCLI {
		return nil, fmt.Errorf("%s CLI binary not found on PATH", engine)
	}

	if useCLI {
		_, _ = fmt.Fprintf(out, "\x1b[38;5;111m▶ Scanning %s via local %s CLI...\x1b[0m\r\n", displayRef, engine)
		jsonBytes, err = r.scanViaCLI(ctx, engine, displayRef, out)
	} else {
		jsonBytes, err = r.scanViaEphemeralContainer(ctx, engine, displayRef, out)
	}
	if err != nil {
		return nil, err
	}

	var report *ScanReport
	if engine == EngineTrivy {
		report, err = ParseTrivyJSON(jsonBytes, displayRef, digest)
	} else {
		report, err = ParseGrypeJSON(jsonBytes, displayRef, digest)
	}
	if err != nil {
		return nil, err
	}

	_, _ = fmt.Fprintf(out,
		"\x1b[32m✓ %s scanned:\x1b[0m %d Critical, %d High, %d Medium, %d Low\r\n",
		displayRef, report.CriticalCount, report.HighCount, report.MediumCount, report.LowCount,
	)
	return report, nil
}

func (r *Runner) scanViaCLI(ctx context.Context, engine Engine, imageRef string, out io.Writer) ([]byte, error) {
	var cmd *exec.Cmd
	if engine == EngineTrivy {
		cmd = exec.CommandContext(ctx, "trivy", "image", "--format", "json", "--scanners", "vuln", imageRef)
	} else {
		cmd = exec.CommandContext(ctx, "grype", "docker:"+imageRef, "-o", "json")
	}
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &crlfWriter{w: out}
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s scan failed: %w", engine, err)
	}
	return stdout.Bytes(), nil
}

func (r *Runner) scanViaEphemeralContainer(ctx context.Context, engine Engine, imageRef string, out io.Writer) ([]byte, error) {
	cli, err := r.dockerClient()
	if err != nil {
		return nil, err
	}
	defer cli.Close()

	scannerImg, approxMB := ScannerImage(engine)
	if _, err := cli.ImageInspect(ctx, scannerImg); err != nil {
		_, _ = fmt.Fprintf(out, "\x1b[33mℹ Scanner image %s not cached locally (~%d MB) — pulling once...\x1b[0m\r\n", scannerImg, approxMB)
		if pullErr := r.PullScannerImage(ctx, engine, out); pullErr != nil {
			return nil, fmt.Errorf("pull scanner image %s: %w", scannerImg, pullErr)
		}
	}

	var (
		cmd        []string
		env        []string
		cacheVol   string
		cacheMount string
	)

	if engine == EngineTrivy {
		cacheVol = "docking-trivy-cache"
		cacheMount = "/root/.cache"
		cmd = []string{"image", "--format", "json", "--scanners", "vuln", imageRef}
	} else {
		cacheVol = "docking-grype-cache"
		cacheMount = "/cache"
		env = []string{"GRYPE_DB_CACHE_DIR=/cache", "GRYPE_CHECK_FOR_APP_UPDATE=false"}
		cmd = []string{"docker:" + imageRef, "-o", "json"}
	}

	_, _ = fmt.Fprintf(out, "\x1b[38;5;111m▶ Starting ephemeral %s container for %s (cache: %s)...\x1b[0m\r\n", engine, imageRef, cacheVol)

	created, err := cli.ContainerCreate(ctx,
		&container.Config{
			Image: scannerImg,
			Cmd:   cmd,
			Env:   env,
			Tty:   false,
		},
		&container.HostConfig{
			AutoRemove: false,
			Binds: []string{
				"/var/run/docker.sock:/var/run/docker.sock:ro",
			},
			Mounts: []mount.Mount{
				{
					Type:   mount.TypeVolume,
					Source: cacheVol,
					Target: cacheMount,
				},
			},
		},
		nil, nil, "",
	)
	if err != nil {
		return nil, fmt.Errorf("create ephemeral %s container: %w", engine, err)
	}
	defer func() {
		rmCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = cli.ContainerRemove(rmCtx, created.ID, container.RemoveOptions{Force: true})
	}()

	attachResp, err := cli.ContainerAttach(ctx, created.ID, container.AttachOptions{
		Stream: true,
		Stdout: true,
		Stderr: true,
	})
	if err != nil {
		return nil, fmt.Errorf("attach %s container: %w", engine, err)
	}
	defer attachResp.Close()

	if err := cli.ContainerStart(ctx, created.ID, container.StartOptions{}); err != nil {
		return nil, fmt.Errorf("start %s container: %w", engine, err)
	}

	var stdout bytes.Buffer
	copyDone := make(chan error, 1)
	go func() {
		_, cerr := stdcopy.StdCopy(&stdout, &crlfWriter{w: out}, attachResp.Reader)
		copyDone <- cerr
	}()

	statusCh, errCh := cli.ContainerWait(ctx, created.ID, container.WaitConditionNotRunning)
	var exitCode int64
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case werr := <-errCh:
		if werr != nil {
			return nil, fmt.Errorf("wait %s container: %w", engine, werr)
		}
	case st := <-statusCh:
		exitCode = st.StatusCode
	}

	<-copyDone

	if exitCode != 0 {
		return nil, fmt.Errorf("%s container exited with code %d", engine, exitCode)
	}
	return stdout.Bytes(), nil
}

// crlfWriter converts bare \n into \r\n for clean xterm.js rendering.
type crlfWriter struct {
	w io.Writer
}

func (c *crlfWriter) Write(p []byte) (int, error) {
	if c.w == nil {
		return len(p), nil
	}
	normalized := bytes.ReplaceAll(p, []byte("\r\n"), []byte("\n"))
	normalized = bytes.ReplaceAll(normalized, []byte("\n"), []byte("\r\n"))
	_, err := c.w.Write(normalized)
	return len(p), err
}

func runPTYCommand(ctx context.Context, out io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{
		Rows: stacks.ComposePTYRows,
		Cols: stacks.ComposePTYCols,
	})
	if err != nil {
		cmd.Stdout = &crlfWriter{w: out}
		cmd.Stderr = &crlfWriter{w: out}
		return cmd.Run()
	}
	defer ptmx.Close()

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
			if errors.Is(rerr, io.EOF) || errors.Is(rerr, syscall.EIO) {
				break
			}
			break
		}
	}
	return cmd.Wait()
}
