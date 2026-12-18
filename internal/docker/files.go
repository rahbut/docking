package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/pkg/stdcopy"
)

const maxInlineFileBytes = 2 * 1024 * 1024 // 2 MiB max for in-browser editor

// cleanContainerPath normalizes a POSIX path inside a container or volume,
// preventing relative traversal escapes above root "/".
func cleanContainerPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return "/"
	}
	cleaned := path.Clean("/" + p)
	if !strings.HasPrefix(cleaned, "/") {
		return "/" + cleaned
	}
	return cleaned
}

// joinScopedPath safely joins a sub-path under a mount root inside a container.
func joinScopedPath(mountRoot, subPath string) string {
	root := cleanContainerPath(mountRoot)
	rel := strings.TrimPrefix(cleanContainerPath(subPath), "/")
	if rel == "" {
		return root
	}
	return path.Join(root, rel)
}

// ─── Container File Operations ────────────────────────────────────────────────

const listDirScript = `cd "$1" || exit 1
if command -v stat >/dev/null 2>&1 && stat -c '%A|%s|%Y|%n' . >/dev/null 2>&1; then
  for f in .[!.]* ..?* *; do
    [ -e "$f" ] || [ -L "$f" ] || continue
    stat -c '%A|%s|%Y|%n' -- "$f" 2>/dev/null || stat -c '%A|%s|%Y|%n' "$f" 2>/dev/null
  done
else
  ls -la
fi`

func (p *LocalDockerProvider) execOutput(ctx context.Context, containerID string, cmd []string) (string, error) {
	created, err := p.cli.ContainerExecCreate(ctx, containerID, container.ExecOptions{
		AttachStdout: true,
		AttachStderr: true,
		Tty:          false,
		Cmd:          cmd,
	})
	if err != nil {
		return "", err
	}
	resp, err := p.cli.ContainerExecAttach(ctx, created.ID, container.ExecStartOptions{Tty: false})
	if err != nil {
		return "", err
	}
	defer resp.Close()

	var stdout, stderr bytes.Buffer
	_, _ = stdcopy.StdCopy(&stdout, &stderr, resp.Reader)

	insp, err := p.cli.ContainerExecInspect(ctx, created.ID)
	if err == nil && insp.ExitCode != 0 {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = fmt.Sprintf("command exited with code %d", insp.ExitCode)
		}
		return "", fmt.Errorf("%s", msg)
	}
	return stdout.String(), nil
}

func (p *LocalDockerProvider) ListContainerFiles(ctx context.Context, id, dirPath string) ([]FileEntry, error) {
	cleanDir := cleanContainerPath(dirPath)
	out, err := p.execOutput(ctx, id, []string{"/bin/sh", "-c", listDirScript, "_", cleanDir})
	if err != nil {
		return nil, fmt.Errorf("list directory %s (requires a running container with /bin/sh): %w", cleanDir, err)
	}
	return parseDirListing(cleanDir, out), nil
}

// parseDirListing parses either our `stat -c '%A|%s|%Y|%n'` output or `ls -la` fallback.
func parseDirListing(dirPath, raw string) []FileEntry {
	entries := make([]FileEntry, 0)
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "total ") {
			continue
		}

		if parts := strings.SplitN(line, "|", 4); len(parts) == 4 && len(parts[0]) >= 10 {
			mode := parts[0]
			size, _ := strconv.ParseInt(parts[1], 10, 64)
			ts, _ := strconv.ParseInt(parts[2], 10, 64)
			name := parts[3]
			if name == "." || name == ".." || name == "" {
				continue
			}
			entries = append(entries, FileEntry{
				Name:    name,
				Path:    path.Join(dirPath, name),
				IsDir:   strings.HasPrefix(mode, "d"),
				IsLink:  strings.HasPrefix(mode, "l"),
				Size:    size,
				Mode:    mode,
				ModTime: time.Unix(ts, 0).UTC(),
			})
			continue
		}

		// Fallback: parse `ls -la` columns: mode links owner group size mon day time/yr name...
		fields := strings.Fields(line)
		if len(fields) < 9 {
			continue
		}
		mode := fields[0]
		size, _ := strconv.ParseInt(fields[4], 10, 64)
		name := strings.Join(fields[8:], " ")
		if idx := strings.Index(name, " -> "); idx >= 0 {
			name = name[:idx]
		}
		if name == "." || name == ".." || name == "" {
			continue
		}
		entries = append(entries, FileEntry{
			Name:   name,
			Path:   path.Join(dirPath, name),
			IsDir:  strings.HasPrefix(mode, "d"),
			IsLink: strings.HasPrefix(mode, "l"),
			Size:   size,
			Mode:   mode,
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return entries
}

func (p *LocalDockerProvider) ReadContainerFile(ctx context.Context, id, filePath string) (*FileContent, error) {
	cleanPath := cleanContainerPath(filePath)
	rc, _, size, err := p.DownloadContainerFile(ctx, id, cleanPath)
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	limited := io.LimitReader(rc, maxInlineFileBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}

	truncated := false
	if len(data) > maxInlineFileBytes {
		data = data[:maxInlineFileBytes]
		truncated = true
	}

	isBin := isBinaryBytes(data)
	content := ""
	if !isBin {
		content = string(data)
	}
	return &FileContent{
		Path:      cleanPath,
		Content:   content,
		Size:      size,
		IsBinary:  isBin,
		Truncated: truncated,
	}, nil
}

func (p *LocalDockerProvider) DownloadContainerFile(ctx context.Context, id, filePath string) (io.ReadCloser, string, int64, error) {
	cleanPath := cleanContainerPath(filePath)
	reader, stat, err := p.cli.CopyFromContainer(ctx, id, cleanPath)
	if err != nil {
		return nil, "", 0, err
	}
	if stat.Mode.IsDir() {
		_ = reader.Close()
		return nil, "", 0, fmt.Errorf("%s is a directory", cleanPath)
	}

	tr := tar.NewReader(reader)
	hdr, err := tr.Next()
	if err != nil {
		_ = reader.Close()
		return nil, "", 0, fmt.Errorf("extract tar entry: %w", err)
	}
	if hdr.Typeflag == tar.TypeDir {
		_ = reader.Close()
		return nil, "", 0, fmt.Errorf("%s is a directory", cleanPath)
	}

	return &tarEntryReadCloser{Reader: tr, closer: reader}, path.Base(cleanPath), hdr.Size, nil
}

type tarEntryReadCloser struct {
	io.Reader
	closer io.Closer
}

func (t *tarEntryReadCloser) Close() error {
	return t.closer.Close()
}

func (p *LocalDockerProvider) WriteContainerFile(ctx context.Context, id, filePath string, data []byte) error {
	cleanPath := cleanContainerPath(filePath)
	if cleanPath == "/" {
		return fmt.Errorf("cannot overwrite root directory")
	}
	parentDir := path.Dir(cleanPath)
	baseName := path.Base(cleanPath)

	tarBuf, err := buildSingleFileTar(baseName, data, 0o644)
	if err != nil {
		return err
	}
	return p.cli.CopyToContainer(ctx, id, parentDir, tarBuf, container.CopyToContainerOptions{
		AllowOverwriteDirWithFile: false,
	})
}

func (p *LocalDockerProvider) DeleteContainerFile(ctx context.Context, id, targetPath string) error {
	cleanPath := cleanContainerPath(targetPath)
	if cleanPath == "/" {
		return fmt.Errorf("refusing to delete root directory")
	}
	_, err := p.execOutput(ctx, id, []string{"/bin/sh", "-c", `rm -rf -- "$1"`, "_", cleanPath})
	return err
}

func buildSingleFileTar(filename string, data []byte, mode int64) (*bytes.Buffer, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	hdr := &tar.Header{
		Name:    filename,
		Mode:    mode,
		Size:    int64(len(data)),
		ModTime: time.Now().UTC(),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return nil, err
	}
	if _, err := tw.Write(data); err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return &buf, nil
}

func isBinaryBytes(data []byte) bool {
	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	if bytes.IndexByte(sample, 0) >= 0 {
		return true
	}
	return !utf8.Valid(sample)
}

// ─── Volume File Operations (Docker-native, works non-root & in containers) ───

// findMountedContainer checks if any running container already mounts volumeName.
func (p *LocalDockerProvider) findMountedContainer(ctx context.Context, volumeName string) (containerID, mountDest string, found bool) {
	containers, err := p.cli.ContainerList(ctx, container.ListOptions{All: false})
	if err != nil {
		return "", "", false
	}
	for _, c := range containers {
		for _, m := range c.Mounts {
			if m.Type == "volume" && m.Name == volumeName && m.Destination != "" {
				return c.ID, m.Destination, true
			}
		}
	}
	return "", "", false
}

// ensureHelperImage finds a lightweight already-local image (busybox/alpine)
// or pulls busybox:latest on demand for browsing unmounted volumes.
func (p *LocalDockerProvider) ensureHelperImage(ctx context.Context) (string, error) {
	candidates := []string{"busybox:latest", "busybox:musl", "alpine:latest", "alpine"}
	imgs, err := p.cli.ImageList(ctx, image.ListOptions{})
	if err == nil {
		for _, cand := range candidates {
			for _, img := range imgs {
				for _, tag := range img.RepoTags {
					if tag == cand || strings.HasPrefix(tag, cand+":") {
						return tag, nil
					}
				}
			}
		}
	}
	// Pull tiny busybox (~4MB) if none is locally cached.
	rc, err := p.cli.ImagePull(ctx, "docker.io/library/busybox:latest", image.PullOptions{})
	if err != nil {
		return "", fmt.Errorf("pull helper image for unmounted volume: %w", err)
	}
	defer rc.Close()
	_, _ = io.Copy(io.Discard, rc)
	return "docker.io/library/busybox:latest", nil
}

// withVolumeHelper creates a short-lived container mounting volumeName at /vol,
// runs fn(containerID, "/vol"), and removes the helper container afterward.
func (p *LocalDockerProvider) withVolumeHelper(ctx context.Context, volumeName string, start bool, fn func(cid, mountRoot string) error) error {
	if cid, dest, ok := p.findMountedContainer(ctx, volumeName); ok {
		return fn(cid, dest)
	}

	helperImg, err := p.ensureHelperImage(ctx)
	if err != nil {
		return err
	}

	cmd := []string{"/bin/sh", "-c", "sleep 60"}
	created, err := p.cli.ContainerCreate(ctx,
		&container.Config{
			Image: helperImg,
			Cmd:   cmd,
		},
		&container.HostConfig{
			Mounts: []mount.Mount{
				{
					Type:   mount.TypeVolume,
					Source: volumeName,
					Target: "/vol",
				},
			},
		},
		nil, nil, "",
	)
	if err != nil {
		return fmt.Errorf("create volume helper container: %w", err)
	}
	defer func() {
		rmCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = p.cli.ContainerRemove(rmCtx, created.ID, container.RemoveOptions{Force: true})
	}()

	if start {
		if err := p.cli.ContainerStart(ctx, created.ID, container.StartOptions{}); err != nil {
			return fmt.Errorf("start volume helper container: %w", err)
		}
	}

	return fn(created.ID, "/vol")
}

func (p *LocalDockerProvider) ListVolumeFiles(ctx context.Context, name, dirPath string) ([]FileEntry, error) {
	cleanRel := cleanContainerPath(dirPath)
	var entries []FileEntry
	err := p.withVolumeHelper(ctx, name, true, func(cid, mountRoot string) error {
		target := joinScopedPath(mountRoot, cleanRel)
		raw, err := p.ListContainerFiles(ctx, cid, target)
		if err != nil {
			return err
		}
		// Re-base entry paths back to volume-relative "/" paths.
		for i := range raw {
			raw[i].Path = path.Join(cleanRel, raw[i].Name)
		}
		entries = raw
		return nil
	})
	return entries, err
}

func (p *LocalDockerProvider) ReadVolumeFile(ctx context.Context, name, filePath string) (*FileContent, error) {
	cleanRel := cleanContainerPath(filePath)
	var fc *FileContent
	err := p.withVolumeHelper(ctx, name, false, func(cid, mountRoot string) error {
		var rerr error
		fc, rerr = p.ReadContainerFile(ctx, cid, joinScopedPath(mountRoot, cleanRel))
		if fc != nil {
			fc.Path = cleanRel
		}
		return rerr
	})
	return fc, err
}

func (p *LocalDockerProvider) DownloadVolumeFile(ctx context.Context, name, filePath string) (io.ReadCloser, string, int64, error) {
	cleanRel := cleanContainerPath(filePath)
	if cid, dest, ok := p.findMountedContainer(ctx, name); ok {
		return p.DownloadContainerFile(ctx, cid, joinScopedPath(dest, cleanRel))
	}

	// For unmounted volumes, buffer into memory up to a clean download stream
	// so the ephemeral helper container can be removed immediately.
	var data []byte
	var filename string
	err := p.withVolumeHelper(ctx, name, false, func(cid, mountRoot string) error {
		rc, fn, _, rerr := p.DownloadContainerFile(ctx, cid, joinScopedPath(mountRoot, cleanRel))
		if rerr != nil {
			return rerr
		}
		defer rc.Close()
		filename = fn
		data, rerr = io.ReadAll(rc)
		return rerr
	})
	if err != nil {
		return nil, "", 0, err
	}
	return io.NopCloser(bytes.NewReader(data)), filename, int64(len(data)), nil
}

func (p *LocalDockerProvider) WriteVolumeFile(ctx context.Context, name, filePath string, data []byte) error {
	cleanRel := cleanContainerPath(filePath)
	if cleanRel == "/" {
		return fmt.Errorf("cannot overwrite volume root")
	}
	return p.withVolumeHelper(ctx, name, false, func(cid, mountRoot string) error {
		return p.WriteContainerFile(ctx, cid, joinScopedPath(mountRoot, cleanRel), data)
	})
}

func (p *LocalDockerProvider) DeleteVolumeFile(ctx context.Context, name, targetPath string) error {
	cleanRel := cleanContainerPath(targetPath)
	if cleanRel == "/" {
		return fmt.Errorf("refusing to delete volume root")
	}
	return p.withVolumeHelper(ctx, name, true, func(cid, mountRoot string) error {
		return p.DeleteContainerFile(ctx, cid, joinScopedPath(mountRoot, cleanRel))
	})
}
