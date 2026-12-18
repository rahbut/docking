package stacks

import (
	"testing"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/mount"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckPathAgainstMounts(t *testing.T) {
	t.Run("exact matching bind mount passes", func(t *testing.T) {
		mounts := []container.MountPoint{
			{Type: mount.TypeBind, Source: "/var/run/docker.sock", Destination: "/var/run/docker.sock"},
			{Type: mount.TypeBind, Source: "/opt/stacks", Destination: "/opt/stacks"},
		}
		assert.Nil(t, checkPathAgainstMounts("/opt/stacks", mounts))
		assert.Nil(t, checkPathAgainstMounts("/opt/stacks/jellyfin", mounts))
	})

	t.Run("matching parent bind mount passes", func(t *testing.T) {
		mounts := []container.MountPoint{
			{Type: mount.TypeBind, Source: "/srv", Destination: "/srv"},
		}
		assert.Nil(t, checkPathAgainstMounts("/srv/docker/media", mounts))
	})

	t.Run("mismatched bind mount is flagged with exact host path and fix", func(t *testing.T) {
		mounts := []container.MountPoint{
			{Type: mount.TypeBind, Source: "/srv/docker", Destination: "/opt/stacks"},
		}
		issue := checkPathAgainstMounts("/opt/stacks/media", mounts)
		require.NotNil(t, issue)
		assert.False(t, issue.Unmounted)
		assert.Equal(t, "/opt/stacks/media", issue.ContainerPath)
		assert.Equal(t, "/srv/docker/media", issue.HostPath)
		assert.Contains(t, issue.Message, "/srv/docker:/srv/docker")
		assert.Contains(t, issue.Message, "DOCKING_STACKS_DIR=/srv/docker")
	})

	t.Run("named volume mount is flagged", func(t *testing.T) {
		mounts := []container.MountPoint{
			{Type: mount.TypeVolume, Source: "/var/lib/docker/volumes/stacks/_data", Destination: "/opt/stacks"},
		}
		issue := checkPathAgainstMounts("/opt/stacks/app", mounts)
		require.NotNil(t, issue)
		assert.False(t, issue.Unmounted)
		assert.Equal(t, "/opt/stacks/app", issue.ContainerPath)
		assert.Equal(t, "/var/lib/docker/volumes/stacks/_data/app", issue.HostPath)
		assert.Contains(t, issue.Message, "volume mount")
	})

	t.Run("unmounted path is flagged", func(t *testing.T) {
		mounts := []container.MountPoint{
			{Type: mount.TypeBind, Source: "/var/run/docker.sock", Destination: "/var/run/docker.sock"},
		}
		issue := checkPathAgainstMounts("/opt/stacks", mounts)
		require.NotNil(t, issue)
		assert.True(t, issue.Unmounted)
		assert.Equal(t, "/opt/stacks", issue.ContainerPath)
		assert.Empty(t, issue.HostPath)
		assert.Contains(t, issue.Message, "DOCKING_STACKS_DIR=/opt/stacks")
	})

	t.Run("deepest mount takes precedence", func(t *testing.T) {
		mounts := []container.MountPoint{
			{Type: mount.TypeBind, Source: "/mnt", Destination: "/mnt"},
			{Type: mount.TypeBind, Source: "/srv/docker", Destination: "/mnt/stacks"},
		}
		issue := checkPathAgainstMounts("/mnt/stacks/media", mounts)
		require.NotNil(t, issue)
		assert.Equal(t, "/srv/docker/media", issue.HostPath)
	})
}

func TestExtractRelativeBindMounts(t *testing.T) {
	compose := `services:
  media:
    image: linuxserver/jellyfin:latest
    volumes:
      - ./config:/config
      - ../shared:/shared:ro
      - /mnt/media:/data/media
      - named_vol:/var/lib/data
      - type: bind
        source: ./cache
        target: /cache
      - type: bind
        source: /abs/path
        target: /abs
`
	rel := extractRelativeBindMounts(compose)
	assert.Equal(t, []string{
		"../shared:/shared:ro",
		"./cache:/cache",
		"./config:/config",
	}, rel)
}

func TestCheckExistingWorkingDir(t *testing.T) {
	assert.NoError(t, checkExistingWorkingDir("media", "/srv/docker/media", []string{"/srv/docker/media"}))
	assert.NoError(t, checkExistingWorkingDir("media", "/srv/docker/media/", []string{"/srv/docker/media"}))
	assert.NoError(t, checkExistingWorkingDir("media", "/srv/docker/media", nil))

	err := checkExistingWorkingDir("media", "/opt/stacks/media", []string{"/srv/docker/media"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "/srv/docker/media")
	assert.Contains(t, err.Error(), "/opt/stacks/media")
	assert.Contains(t, err.Error(), "Down")
}
