// Package docker defines the EnvironmentProvider abstraction (ready for
// multi-host Phase 4) and implements LocalDockerProvider over the Docker
// Engine Go SDK and file-first /opt/stacks Compose CLI.
package docker

import (
	"bufio"
	"context"
	"io"
	"time"

	"github.com/rahbut/docking/internal/operations"
	"github.com/rahbut/docking/internal/stacks"
)

// HostInfo summarizes the Docker host engine and capacity.
type HostInfo struct {
	EnvironmentID     string `json:"environmentId"`
	Name              string `json:"name"`
	DockerVersion     string `json:"dockerVersion"`
	OperatingSystem   string `json:"operatingSystem"`
	KernelVersion     string `json:"kernelVersion"`
	Architecture      string `json:"architecture"`
	CPUs              int    `json:"cpus"`
	MemoryBytes       int64  `json:"memoryBytes"`
	DiskTotalBytes    uint64 `json:"diskTotalBytes,omitempty"`
	DiskUsedBytes     uint64 `json:"diskUsedBytes,omitempty"`
	DiskUsedPct       float64 `json:"diskUsedPct,omitempty"`
	DiskPath          string `json:"diskPath,omitempty"`
	ContainersTotal   int    `json:"containersTotal"`
	ContainersRunning int    `json:"containersRunning"`
	ContainersPaused  int    `json:"containersPaused"`
	ContainersStopped int    `json:"containersStopped"`
	ImagesTotal       int                      `json:"imagesTotal"`
	Connected         bool                     `json:"connected"`
	Error             string                   `json:"error,omitempty"`
	StacksMountIssue  *stacks.StacksMountIssue `json:"stacksMountIssue,omitempty"`
}

// PortMapping describes a published or exposed container port.
type PortMapping struct {
	IP          string `json:"ip,omitempty"`
	PrivatePort uint16 `json:"privatePort"`
	PublicPort  uint16 `json:"publicPort,omitempty"`
	Type        string `json:"type"`
}

// ContainerSummary is the list-view representation of a Docker container.
type ContainerSummary struct {
	ID        string            `json:"id"`
	ShortID   string            `json:"shortId"`
	Name      string            `json:"name"`
	Image     string            `json:"image"`
	ImageID   string            `json:"imageId"`
	State     string            `json:"state"`
	Status    string            `json:"status"`
	Health    string            `json:"health,omitempty"`
	Created   time.Time         `json:"created"`
	Ports     []PortMapping     `json:"ports"`
	Stack     string            `json:"stack,omitempty"`
	Service   string            `json:"service,omitempty"`
	Labels    map[string]string `json:"labels,omitempty"`
	CPUPct    float64           `json:"cpuPct,omitempty"`
	MemUsage  uint64            `json:"memUsage,omitempty"`
	MemLimit  uint64            `json:"memLimit,omitempty"`
	MemPct    float64           `json:"memPct,omitempty"`
}

// ContainerDetail wraps full inspect output with convenience fields.
type ContainerDetail struct {
	Summary ContainerSummary `json:"summary"`
	Raw     any              `json:"raw"`
}

// ContainerStats holds a single live CPU, memory, network, and disk telemetry point.
type ContainerStats struct {
	ContainerID     string    `json:"containerId"`
	CPUPct          float64   `json:"cpuPct"`
	MemUsage        uint64    `json:"memUsage"`
	MemLimit        uint64    `json:"memLimit"`
	MemPct          float64   `json:"memPct"`
	NetRxBytes      uint64    `json:"netRxBytes"`
	NetTxBytes      uint64    `json:"netTxBytes"`
	NetBytesPerSec  float64   `json:"netBytesPerSec"`
	BlockReadBytes  uint64    `json:"blockReadBytes"`
	BlockWriteBytes uint64    `json:"blockWriteBytes"`
	DiskBytesPerSec float64   `json:"diskBytesPerSec"`
	Timestamp       time.Time `json:"timestamp"`
}

// DockerEvent is a normalized real-time Docker Engine event emitted over SSE.
type DockerEvent struct {
	Type       string            `json:"type"`
	Action     string            `json:"action"`
	ActorID    string            `json:"actorId"`
	ActorName  string            `json:"actorName,omitempty"`
	Stack      string            `json:"stack,omitempty"`
	Attributes map[string]string `json:"attributes,omitempty"`
	Time       time.Time         `json:"time"`
}

// ExecSession represents an interactive PTY attached to a running container.
type ExecSession struct {
	Reader *bufio.Reader
	Writer io.Writer
	Resize func(ctx context.Context, rows, cols uint) error
	Close  func() error
}

// StackAction enumerates supported async Compose stack actions.
type StackAction string

const (
	StackActionDeploy  StackAction = "deploy"
	StackActionStop    StackAction = "stop"
	StackActionRestart StackAction = "restart"
	StackActionDown    StackAction = "down"
	StackActionPull    StackAction = "pull"
	StackActionUpdate  StackAction = "update"
	StackActionDelete  StackAction = "delete"
)

// ImageSummary is the calm list-view representation of a local Docker image.
type ImageSummary struct {
	ID         string    `json:"id"`
	ShortID    string    `json:"shortId"`
	RepoTags   []string  `json:"repoTags"`
	Digests    []string  `json:"digests,omitempty"`
	Size       int64     `json:"size"`
	Created    time.Time `json:"created"`
	Containers []string  `json:"containers"`
	InUse      bool      `json:"inUse"`
	Dangling   bool      `json:"dangling"`
}

// ImageLayer represents one build/history layer of an image.
type ImageLayer struct {
	ID        string    `json:"id"`
	Created   time.Time `json:"created"`
	CreatedBy string    `json:"createdBy"`
	Size      int64     `json:"size"`
	Comment   string    `json:"comment,omitempty"`
}

// ImageDetail combines image summary, layer history, and raw inspect metadata.
type ImageDetail struct {
	Summary ImageSummary `json:"summary"`
	Layers  []ImageLayer `json:"layers"`
	Raw     any          `json:"raw"`
}

// VolumeSummary represents a Docker volume plus which containers mount it.
type VolumeSummary struct {
	Name       string            `json:"name"`
	Driver     string            `json:"driver"`
	Mountpoint string            `json:"mountpoint"`
	Scope      string            `json:"scope"`
	CreatedAt  string            `json:"createdAt,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
	Containers []string          `json:"containers"`
	InUse      bool              `json:"inUse"`
	Anonymous  bool              `json:"anonymous"`
}

// VolumeDetail wraps full volume inspect data.
type VolumeDetail struct {
	Summary VolumeSummary `json:"summary"`
	Raw     any           `json:"raw"`
}

// NetworkContainer summarizes a container attached to a Docker network.
type NetworkContainer struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	IPv4Address string `json:"ipv4Address,omitempty"`
	IPv6Address string `json:"ipv6Address,omitempty"`
	MacAddress  string `json:"macAddress,omitempty"`
}

// NetworkSummary represents a Docker network in the list view.
type NetworkSummary struct {
	ID         string             `json:"id"`
	ShortID    string             `json:"shortId"`
	Name       string             `json:"name"`
	Driver     string             `json:"driver"`
	Scope      string             `json:"scope"`
	Internal   bool               `json:"internal"`
	Attachable bool               `json:"attachable"`
	Subnet     string             `json:"subnet,omitempty"`
	Gateway    string             `json:"gateway,omitempty"`
	Containers []NetworkContainer `json:"containers"`
	BuiltIn    bool               `json:"builtIn"`
	Created    time.Time          `json:"created"`
}

// NetworkDetail wraps full network inspect data.
type NetworkDetail struct {
	Summary NetworkSummary `json:"summary"`
	Raw     any            `json:"raw"`
}

// CreateNetworkRequest holds parameters for creating a Docker network.
type CreateNetworkRequest struct {
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	Subnet     string `json:"subnet,omitempty"`
	Gateway    string `json:"gateway,omitempty"`
	Internal   bool   `json:"internal"`
	Attachable bool   `json:"attachable"`
}

// PruneResult summarizes a Docker prune operation.
type PruneResult struct {
	DeletedCount   int    `json:"deletedCount"`
	SpaceReclaimed uint64 `json:"spaceReclaimed"`
}

// ContainerResourceUpdate configures in-place container CPU, memory, and restart policy.
type ContainerResourceUpdate struct {
	CPUs            *float64 `json:"cpus,omitempty"`
	MemoryBytes     *int64   `json:"memoryBytes,omitempty"`
	RestartPolicy   string   `json:"restartPolicy,omitempty"` // "", "no", "always", "unless-stopped", "on-failure"
	MaxRetryCount   int      `json:"maxRetryCount,omitempty"`
}

// FileEntry represents a single file, directory, or symlink in a container or volume.
type FileEntry struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	IsDir   bool      `json:"isDir"`
	IsLink  bool      `json:"isLink"`
	Size    int64     `json:"size"`
	Mode    string    `json:"mode"`
	ModTime time.Time `json:"modTime"`
}

// FileContent holds the text preview/edit payload for a container or volume file.
type FileContent struct {
	Path      string `json:"path"`
	Content   string `json:"content"`
	Size      int64  `json:"size"`
	IsBinary  bool   `json:"isBinary"`
	Truncated bool   `json:"truncated"`
}

// EnvironmentProvider is the multi-host seam scoped by environment_id from day 1.
type EnvironmentProvider interface {
	ID() string
	StacksDir() string
	Info(ctx context.Context) (HostInfo, error)

	// Containers
	ListContainers(ctx context.Context, all bool) ([]ContainerSummary, error)
	InspectContainer(ctx context.Context, id string) (*ContainerDetail, error)
	StartContainer(ctx context.Context, id string) error
	StopContainer(ctx context.Context, id string) error
	RestartContainer(ctx context.Context, id string) error
	PauseContainer(ctx context.Context, id string) error
	UnpauseContainer(ctx context.Context, id string) error
	RemoveContainer(ctx context.Context, id string, force bool) error
	UpdateContainerResources(ctx context.Context, id string, req ContainerResourceUpdate) error
	StreamContainerLogs(ctx context.Context, id string, tail string, follow bool, dst io.Writer) error
	ExecContainer(ctx context.Context, id string, cmd []string) (*ExecSession, error)

	// Container & Volume Files
	ListContainerFiles(ctx context.Context, id, dirPath string) ([]FileEntry, error)
	ReadContainerFile(ctx context.Context, id, filePath string) (*FileContent, error)
	DownloadContainerFile(ctx context.Context, id, filePath string) (io.ReadCloser, string, int64, error)
	WriteContainerFile(ctx context.Context, id, filePath string, data []byte) error
	DeleteContainerFile(ctx context.Context, id, targetPath string) error

	ListVolumeFiles(ctx context.Context, name, dirPath string) ([]FileEntry, error)
	ReadVolumeFile(ctx context.Context, name, filePath string) (*FileContent, error)
	DownloadVolumeFile(ctx context.Context, name, filePath string) (io.ReadCloser, string, int64, error)
	WriteVolumeFile(ctx context.Context, name, filePath string, data []byte) error
	DeleteVolumeFile(ctx context.Context, name, targetPath string) error

	// Images
	ListImages(ctx context.Context) ([]ImageSummary, error)
	InspectImage(ctx context.Context, id string) (*ImageDetail, error)
	PullImage(ops *operations.Manager, ref string) (*operations.Operation, error)
	RemoveImage(ctx context.Context, id string, force bool) error
	PruneImages(ctx context.Context, all bool) (PruneResult, error)

	// Volumes
	ListVolumes(ctx context.Context) ([]VolumeSummary, error)
	InspectVolume(ctx context.Context, name string) (*VolumeDetail, error)
	CreateVolume(ctx context.Context, name, driver string, labels map[string]string) (*VolumeSummary, error)
	RemoveVolume(ctx context.Context, name string, force bool) error
	PruneVolumes(ctx context.Context, all bool) (PruneResult, error)

	// Networks
	ListNetworks(ctx context.Context) ([]NetworkSummary, error)
	InspectNetwork(ctx context.Context, id string) (*NetworkDetail, error)
	CreateNetwork(ctx context.Context, req CreateNetworkRequest) (*NetworkSummary, error)
	RemoveNetwork(ctx context.Context, id string) error
	ConnectNetwork(ctx context.Context, networkID, containerID string) error
	DisconnectNetwork(ctx context.Context, networkID, containerID string, force bool) error
	PruneNetworks(ctx context.Context) (PruneResult, error)

	// Events & Stats
	WatchEvents(ctx context.Context) (<-chan DockerEvent, <-chan error)
	CollectStats(ctx context.Context) (map[string]ContainerStats, error)

	// File-first Compose Stacks
	ListStacks(ctx context.Context) ([]*stacks.Stack, error)
	GetStack(ctx context.Context, name string) (*stacks.Stack, error)
	SaveStack(ctx context.Context, name, composeYAML, composeENV string, isCreate bool) (*stacks.Stack, error)
	RunStackAction(ops *operations.Manager, name string, action StackAction, onSuccess ...func(ctx context.Context)) (*operations.Operation, error)
	CheckStackUpdates(ctx context.Context, name string) (map[string]stacks.ServiceUpdateResult, error)
}
