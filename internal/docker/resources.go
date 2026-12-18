package docker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/api/types/volume"

	"github.com/rahbut/docking/internal/operations"
	"github.com/rahbut/docking/internal/stacks"
)

// ─── Container Resource Updates ───────────────────────────────────────────────

func (p *LocalDockerProvider) UpdateContainerResources(ctx context.Context, id string, req ContainerResourceUpdate) error {
	updateCfg := container.UpdateConfig{}
	if req.CPUs != nil && *req.CPUs >= 0 {
		updateCfg.NanoCPUs = int64(*req.CPUs * 1e9)
	}
	if req.MemoryBytes != nil && *req.MemoryBytes >= 0 {
		updateCfg.Memory = *req.MemoryBytes
		// Set MemorySwap to -1 (unlimited swap) when updating Memory so Docker
		// doesn't reject lowering memory below existing MemorySwap.
		if *req.MemoryBytes > 0 {
			updateCfg.MemorySwap = -1
		}
	}
	if req.RestartPolicy != "" {
		updateCfg.RestartPolicy = container.RestartPolicy{
			Name:              container.RestartPolicyMode(req.RestartPolicy),
			MaximumRetryCount: req.MaxRetryCount,
		}
	}
	_, err := p.cli.ContainerUpdate(ctx, id, updateCfg)
	return err
}

// ─── Images ───────────────────────────────────────────────────────────────────

func (p *LocalDockerProvider) ListImages(ctx context.Context) ([]ImageSummary, error) {
	imgs, err := p.cli.ImageList(ctx, image.ListOptions{All: false})
	if err != nil {
		return nil, err
	}

	// Map imageID -> container names so we can show clear "In Use" / "Unused" indicators.
	usedBy := make(map[string][]string)
	if containers, err := p.cli.ContainerList(ctx, container.ListOptions{All: true}); err == nil {
		for _, c := range containers {
			name := c.ID
			if len(c.Names) > 0 {
				name = strings.TrimPrefix(c.Names[0], "/")
			}
			usedBy[c.ImageID] = append(usedBy[c.ImageID], name)
		}
	}

	out := make([]ImageSummary, 0, len(imgs))
	for _, img := range imgs {
		shortID := strings.TrimPrefix(img.ID, "sha256:")
		if len(shortID) > 12 {
			shortID = shortID[:12]
		}
		tags := img.RepoTags
		dangling := len(tags) == 0 || (len(tags) == 1 && tags[0] == "<none>:<none>")
		if dangling {
			tags = []string{"<dangling>"}
		}
		ctrs := usedBy[img.ID]
		if ctrs == nil {
			ctrs = []string{}
		}
		sort.Strings(ctrs)

		out = append(out, ImageSummary{
			ID:         img.ID,
			ShortID:    shortID,
			RepoTags:   tags,
			Digests:    img.RepoDigests,
			Size:       img.Size,
			Created:    time.Unix(img.Created, 0).UTC(),
			Containers: ctrs,
			InUse:      len(ctrs) > 0,
			Dangling:   dangling,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].InUse != out[j].InUse {
			return out[i].InUse
		}
		return out[i].Size > out[j].Size
	})
	return out, nil
}

func (p *LocalDockerProvider) InspectImage(ctx context.Context, id string) (*ImageDetail, error) {
	insp, err := p.cli.ImageInspect(ctx, id)
	if err != nil {
		return nil, err
	}
	hist, _ := p.cli.ImageHistory(ctx, id)

	layers := make([]ImageLayer, 0, len(hist))
	for _, h := range hist {
		layers = append(layers, ImageLayer{
			ID:        strings.TrimPrefix(h.ID, "sha256:"),
			Created:   time.Unix(h.Created, 0).UTC(),
			CreatedBy: strings.TrimSpace(h.CreatedBy),
			Size:      h.Size,
			Comment:   h.Comment,
		})
	}

	shortID := strings.TrimPrefix(insp.ID, "sha256:")
	if len(shortID) > 12 {
		shortID = shortID[:12]
	}
	tags := insp.RepoTags
	dangling := len(tags) == 0
	if dangling {
		tags = []string{"<dangling>"}
	}
	var created time.Time
	if t, err := time.Parse(time.RFC3339Nano, insp.Created); err == nil {
		created = t.UTC()
	}

	return &ImageDetail{
		Summary: ImageSummary{
			ID:         insp.ID,
			ShortID:    shortID,
			RepoTags:   tags,
			Digests:    insp.RepoDigests,
			Size:       insp.Size,
			Created:    created,
			Containers: []string{},
			Dangling:   dangling,
		},
		Layers: layers,
		Raw:    insp,
	}, nil
}

func (p *LocalDockerProvider) PullImage(ops *operations.Manager, ref string) (*operations.Operation, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, fmt.Errorf("image reference is required")
	}

	op := ops.Start(p.id, ref, "pull-image", func(ctx context.Context, out io.Writer) error {
		cmd := exec.CommandContext(ctx, "docker", "pull", ref)
		cmd.Env = append(os.Environ(), "TERM=xterm-256color")
		_, _ = fmt.Fprintf(out, "\x1b[38;5;111m$ docker pull %s\x1b[0m\r\n", ref)

		ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{
			Rows: stacks.ComposePTYRows,
			Cols: stacks.ComposePTYCols,
		})
		if err != nil {
			cmd.Stdout = out
			cmd.Stderr = out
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
	})
	return op, nil
}

func (p *LocalDockerProvider) RemoveImage(ctx context.Context, id string, force bool) error {
	_, err := p.cli.ImageRemove(ctx, id, image.RemoveOptions{
		Force:         force,
		PruneChildren: true,
	})
	return err
}

func (p *LocalDockerProvider) PruneImages(ctx context.Context, all bool) (PruneResult, error) {
	f := filters.NewArgs()
	if all {
		// In Docker API, dangling=false means prune ALL unused images, not just untagged ones.
		f.Add("dangling", "false")
	} else {
		f.Add("dangling", "true")
	}
	report, err := p.cli.ImagesPrune(ctx, f)
	if err != nil {
		return PruneResult{}, err
	}
	return PruneResult{
		DeletedCount:   len(report.ImagesDeleted),
		SpaceReclaimed: report.SpaceReclaimed,
	}, nil
}

// ─── Volumes ──────────────────────────────────────────────────────────────────

const anonymousVolumeLabel = "com.docker.volume.anonymous"

func isAnonymousVolume(labels map[string]string) bool {
	_, ok := labels[anonymousVolumeLabel]
	return ok
}

func (p *LocalDockerProvider) ListVolumes(ctx context.Context) ([]VolumeSummary, error) {
	resp, err := p.cli.VolumeList(ctx, volume.ListOptions{})
	if err != nil {
		return nil, err
	}

	usedBy := make(map[string][]string)
	if containers, err := p.cli.ContainerList(ctx, container.ListOptions{All: true}); err == nil {
		for _, c := range containers {
			cname := c.ID
			if len(c.Names) > 0 {
				cname = strings.TrimPrefix(c.Names[0], "/")
			}
			for _, m := range c.Mounts {
				if m.Type == "volume" && m.Name != "" {
					usedBy[m.Name] = append(usedBy[m.Name], cname)
				}
			}
		}
	}

	out := make([]VolumeSummary, 0, len(resp.Volumes))
	for _, v := range resp.Volumes {
		ctrs := usedBy[v.Name]
		if ctrs == nil {
			ctrs = []string{}
		}
		sort.Strings(ctrs)
		out = append(out, VolumeSummary{
			Name:       v.Name,
			Driver:     v.Driver,
			Mountpoint: v.Mountpoint,
			Scope:      v.Scope,
			CreatedAt:  v.CreatedAt,
			Labels:     v.Labels,
			Containers: ctrs,
			InUse:      len(ctrs) > 0,
			Anonymous:  isAnonymousVolume(v.Labels),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].InUse != out[j].InUse {
			return out[i].InUse
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func (p *LocalDockerProvider) InspectVolume(ctx context.Context, name string) (*VolumeDetail, error) {
	v, err := p.cli.VolumeInspect(ctx, name)
	if err != nil {
		return nil, err
	}
	return &VolumeDetail{
		Summary: VolumeSummary{
			Name:       v.Name,
			Driver:     v.Driver,
			Mountpoint: v.Mountpoint,
			Scope:      v.Scope,
			CreatedAt:  v.CreatedAt,
			Labels:     v.Labels,
			Containers: []string{},
			Anonymous:  isAnonymousVolume(v.Labels),
		},
		Raw: v,
	}, nil
}

func (p *LocalDockerProvider) CreateVolume(ctx context.Context, name, driver string, labels map[string]string) (*VolumeSummary, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("volume name is required")
	}
	if driver == "" {
		driver = "local"
	}
	v, err := p.cli.VolumeCreate(ctx, volume.CreateOptions{
		Name:   name,
		Driver: driver,
		Labels: labels,
	})
	if err != nil {
		return nil, err
	}
	return &VolumeSummary{
		Name:       v.Name,
		Driver:     v.Driver,
		Mountpoint: v.Mountpoint,
		Scope:      v.Scope,
		CreatedAt:  v.CreatedAt,
		Labels:     v.Labels,
		Containers: []string{},
		Anonymous:  isAnonymousVolume(v.Labels),
	}, nil
}

func (p *LocalDockerProvider) RemoveVolume(ctx context.Context, name string, force bool) error {
	return p.cli.VolumeRemove(ctx, name, force)
}

func (p *LocalDockerProvider) PruneVolumes(ctx context.Context, all bool) (PruneResult, error) {
	f := filters.NewArgs()
	if all {
		f.Add("all", "true")
	}
	report, err := p.cli.VolumesPrune(ctx, f)
	if err != nil {
		return PruneResult{}, err
	}
	return PruneResult{
		DeletedCount:   len(report.VolumesDeleted),
		SpaceReclaimed: report.SpaceReclaimed,
	}, nil
}

// ─── Networks ─────────────────────────────────────────────────────────────────

var builtInNetworks = map[string]bool{
	"bridge": true,
	"host":   true,
	"none":   true,
}

func (p *LocalDockerProvider) ListNetworks(ctx context.Context) ([]NetworkSummary, error) {
	nets, err := p.cli.NetworkList(ctx, network.ListOptions{})
	if err != nil {
		return nil, err
	}

	out := make([]NetworkSummary, 0, len(nets))
	for _, n := range nets {
		// Inspect each network briefly so attached containers are always populated
		// (NetworkList omits Containers in newer Docker API versions).
		insp, err := p.cli.NetworkInspect(ctx, n.ID, network.InspectOptions{})
		if err == nil {
			out = append(out, networkInspectToSummary(insp))
			continue
		}
		shortID := n.ID
		if len(shortID) > 12 {
			shortID = shortID[:12]
		}
		subnet, gw := extractIPAM(n.IPAM)
		out = append(out, NetworkSummary{
			ID:         n.ID,
			ShortID:    shortID,
			Name:       n.Name,
			Driver:     n.Driver,
			Scope:      n.Scope,
			Internal:   n.Internal,
			Attachable: n.Attachable,
			Subnet:     subnet,
			Gateway:    gw,
			Containers: []NetworkContainer{},
			BuiltIn:    builtInNetworks[n.Name],
			Created:    n.Created,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].BuiltIn != out[j].BuiltIn {
			return !out[i].BuiltIn
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func networkInspectToSummary(n network.Inspect) NetworkSummary {
	shortID := n.ID
	if len(shortID) > 12 {
		shortID = shortID[:12]
	}
	subnet, gw := extractIPAM(n.IPAM)
	ctrs := make([]NetworkContainer, 0, len(n.Containers))
	for cid, ep := range n.Containers {
		ctrs = append(ctrs, NetworkContainer{
			ID:          cid,
			Name:        ep.Name,
			IPv4Address: ep.IPv4Address,
			IPv6Address: ep.IPv6Address,
			MacAddress:  ep.MacAddress,
		})
	}
	sort.Slice(ctrs, func(i, j int) bool { return ctrs[i].Name < ctrs[j].Name })
	return NetworkSummary{
		ID:         n.ID,
		ShortID:    shortID,
		Name:       n.Name,
		Driver:     n.Driver,
		Scope:      n.Scope,
		Internal:   n.Internal,
		Attachable: n.Attachable,
		Subnet:     subnet,
		Gateway:    gw,
		Containers: ctrs,
		BuiltIn:    builtInNetworks[n.Name],
		Created:    n.Created,
	}
}

func extractIPAM(ipam network.IPAM) (subnet, gateway string) {
	if len(ipam.Config) > 0 {
		subnet = ipam.Config[0].Subnet
		gateway = ipam.Config[0].Gateway
	}
	return
}

func (p *LocalDockerProvider) InspectNetwork(ctx context.Context, id string) (*NetworkDetail, error) {
	insp, err := p.cli.NetworkInspect(ctx, id, network.InspectOptions{Verbose: true})
	if err != nil {
		return nil, err
	}
	return &NetworkDetail{
		Summary: networkInspectToSummary(insp),
		Raw:     insp,
	}, nil
}

func (p *LocalDockerProvider) CreateNetwork(ctx context.Context, req CreateNetworkRequest) (*NetworkSummary, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, fmt.Errorf("network name is required")
	}
	driver := req.Driver
	if driver == "" {
		driver = "bridge"
	}
	opts := network.CreateOptions{
		Driver:     driver,
		Internal:   req.Internal,
		Attachable: req.Attachable,
	}
	if req.Subnet != "" || req.Gateway != "" {
		opts.IPAM = &network.IPAM{
			Config: []network.IPAMConfig{
				{
					Subnet:  strings.TrimSpace(req.Subnet),
					Gateway: strings.TrimSpace(req.Gateway),
				},
			},
		}
	}
	created, err := p.cli.NetworkCreate(ctx, name, opts)
	if err != nil {
		return nil, err
	}
	insp, err := p.cli.NetworkInspect(ctx, created.ID, network.InspectOptions{})
	if err != nil {
		return &NetworkSummary{ID: created.ID, Name: name, Driver: driver, Containers: []NetworkContainer{}}, nil
	}
	summary := networkInspectToSummary(insp)
	return &summary, nil
}

func (p *LocalDockerProvider) RemoveNetwork(ctx context.Context, id string) error {
	return p.cli.NetworkRemove(ctx, id)
}

func (p *LocalDockerProvider) ConnectNetwork(ctx context.Context, networkID, containerID string) error {
	return p.cli.NetworkConnect(ctx, networkID, containerID, nil)
}

func (p *LocalDockerProvider) DisconnectNetwork(ctx context.Context, networkID, containerID string, force bool) error {
	return p.cli.NetworkDisconnect(ctx, networkID, containerID, force)
}

func (p *LocalDockerProvider) PruneNetworks(ctx context.Context) (PruneResult, error) {
	report, err := p.cli.NetworksPrune(ctx, filters.NewArgs())
	if err != nil {
		return PruneResult{}, err
	}
	return PruneResult{
		DeletedCount: len(report.NetworksDeleted),
	}, nil
}
