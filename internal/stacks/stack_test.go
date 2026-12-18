package stacks

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/mount"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStackSaveLoadValidate(t *testing.T) {
	dir := t.TempDir()

	s := New(dir, "demo-app", "services:\n  web:\n    image: nginx:alpine\n", "FOO=bar\n", true)
	require.NoError(t, s.Save(true))
	assert.True(t, s.DirExists())

	// Creating duplicate fails
	dup := New(dir, "demo-app", "services:\n  web:\n    image: nginx:alpine\n", "", true)
	assert.Error(t, dup.Save(true))

	// Load back
	loaded := New(dir, "demo-app", "", "", false)
	require.NoError(t, loaded.Load())
	assert.Contains(t, loaded.ComposeYAML, "nginx:alpine")
	assert.Equal(t, "FOO=bar\n", loaded.ComposeENV)

	// Invalid stack name rejected
	bad := New(dir, "../escape", "services: {}", "", true)
	assert.Error(t, bad.Validate())
}

func TestStackComposeOptions_GlobalEnv(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "global.env"), []byte("GLOBAL=1\n"), 0o644))

	s := New(dir, "app", "services:\n  web:\n    image: nginx\n", "LOCAL=1\n", true)
	require.NoError(t, s.Save(true))

	opts := s.ComposeOptions("up", "-d")
	assert.Equal(t, []string{"compose", "--env-file", "../global.env", "--env-file", "./.env", "up", "-d"}, opts)
}

func TestParseRepoDigestsAndMatch(t *testing.T) {
	shas := parseRepoDigestsJSON([]byte(`["networkstatic/iperf3@sha256:aaa","mirror.local/iperf3@sha256:bbb"]`))
	assert.Equal(t, []string{"sha256:aaa", "sha256:bbb"}, shas)

	local, avail := matchRemoteDigest(shas, "sha256:bbb")
	assert.Equal(t, "sha256:bbb", local)
	assert.False(t, avail)

	local, avail = matchRemoteDigest(shas, "sha256:ccc")
	assert.Equal(t, "sha256:aaa", local)
	assert.True(t, avail)

	assert.Empty(t, parseRepoDigestsJSON([]byte(`[]`)))
	assert.Empty(t, parseRepoDigestsJSON([]byte(`null`)))
}

func TestStackOutsideStacksDir(t *testing.T) {
	stacksDir := t.TempDir()
	otherDir := t.TempDir()
	composePath := filepath.Join(otherDir, "docker-compose.yml")
	require.NoError(t, os.WriteFile(composePath, []byte("services:\n  api:\n    image: alpine\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(otherDir, ".env"), []byte("KEY=val\n"), 0o644))

	dir, fn, ok := resolveConfigFile(composePath + ", /nonexistent/override.yml")
	require.True(t, ok)
	assert.Equal(t, otherDir, dir)
	assert.Equal(t, "docker-compose.yml", fn)

	s := New(stacksDir, "myproj", "", "", true)
	s.dir = dir
	s.ComposeFileName = fn
	require.NoError(t, s.Load())
	assert.True(t, s.IsManaged)
	assert.False(t, s.InStacksDir)
	assert.False(t, s.IsInStacksDir())
	assert.Contains(t, s.ComposeYAML, "alpine")
	assert.Equal(t, "KEY=val\n", s.ComposeENV)

	opts := s.ComposeOptions("up", "-d")
	assert.Equal(t, []string{"compose", "-p", "myproj", "-f", "docker-compose.yml", "up", "-d"}, opts)

	// Missing compose file falls back to -p <name>
	_, _, ok = resolveConfigFile("/definitely/does/not/exist/compose.yaml")
	assert.False(t, ok)
	orphan := New(stacksDir, "ghost", "", "", true)
	assert.Equal(t, []string{"compose", "-p", "ghost", "down"}, orphan.ComposeOptions("down"))
}

func TestStackServiceImages_Interpolation(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "global.env"), []byte(
		"# comment\nGLOBAL_TAG=v1.0\nIMMICH_VERSION=v1.120.0\n",
	), 0o644))

	compose := `services:
  ml:
    image: ghcr.io/immich-app/immich-machine-learning:${IMMICH_VERSION:-release}-rocm
  fallback:
    image: ghcr.io/immich-app/immich-server:${UNSET_VER:-release}
  from_global:
    image: alpine:${GLOBAL_TAG}
  literal_dollar:
    image: repo/app:v1$$2
  local_build:
    build: .
`
	// Stack .env overrides IMMICH_VERSION? No, empty/comment .env falls back to global.env
	s := New(dir, "immich-ml-rocm", compose, "# VARIABLE=value #comment\n", true)
	require.NoError(t, s.Save(true))

	imgs, err := s.ServiceImages()
	require.NoError(t, err)
	assert.Equal(t, "ghcr.io/immich-app/immich-machine-learning:v1.120.0-rocm", imgs["ml"])
	assert.Equal(t, "ghcr.io/immich-app/immich-server:release", imgs["fallback"])
	assert.Equal(t, "alpine:v1.0", imgs["from_global"])
	assert.Equal(t, "repo/app:v1$2", imgs["literal_dollar"])
	assert.Equal(t, "", imgs["local_build"])

	// Stack .env overrides global.env, and empty value triggers :- default
	s2 := New(dir, "immich-override", compose, "IMMICH_VERSION=\nGLOBAL_TAG='3.21'\n", true)
	require.NoError(t, s2.Save(true))
	imgs2, err := s2.ServiceImages()
	require.NoError(t, err)
	assert.Equal(t, "ghcr.io/immich-app/immich-machine-learning:release-rocm", imgs2["ml"])
	assert.Equal(t, "alpine:3.21", imgs2["from_global"])

	// Process env var overrides .env
	t.Setenv("IMMICH_VERSION", "v2.0.0")
	imgs3, err := s.ServiceImages()
	require.NoError(t, err)
	assert.Equal(t, "ghcr.io/immich-app/immich-machine-learning:v2.0.0-rocm", imgs3["ml"])
}

func TestParseLocalImageInspectAndRunningServiceImages(t *testing.T) {
	imgID, digests := parseLocalImageInspect([]byte("sha256:newid123\t[\"ghcr.io/example/app@sha256:aaa111\"]\n"))
	assert.Equal(t, "sha256:newid123", imgID)
	assert.Equal(t, []string{"sha256:aaa111"}, digests)

	running := parseRunningServiceImages([]byte("core-person-index\tsha256:oldid999\nsql-server\tsha256:sqlid111\n"))
	assert.Equal(t, "sha256:oldid999", running["core-person-index"])
	assert.Equal(t, "sha256:sqlid111", running["sql-server"])
}

func TestSelfStackName_Fallbacks(t *testing.T) {
	t.Cleanup(resetSelfStackCache)

	t.Setenv("DOCKING_IS_CONTAINER", "0")
	t.Setenv("COMPOSE_PROJECT_NAME", "")
	resetSelfStackCache()
	assert.Equal(t, "docking", SelfStackName())

	t.Setenv("COMPOSE_PROJECT_NAME", "custom-docking")
	resetSelfStackCache()
	assert.Equal(t, "custom-docking", SelfStackName())

	s := New("/opt/stacks", "custom-docking", "", "", true)
	assert.True(t, s.IsSelf())
	other := New("/opt/stacks", "nginx", "", "", true)
	assert.False(t, other.IsSelf())
}

func TestParseContainerIDFromProc(t *testing.T) {
	id := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	mountinfo := "123 45 8:1 /var/lib/docker/containers/" + id + "/hostname /etc/hostname rw - ext4 /dev/sda1 rw\n"
	assert.Equal(t, id, parseContainerIDFromProc(mountinfo, ""))

	cgroup := "0::/system.slice/docker-" + id + ".scope\n"
	assert.Equal(t, id, parseContainerIDFromProc("", cgroup))
	assert.Equal(t, "", parseContainerIDFromProc("", "0::/\n"))
}

func TestBuildSiblingContainerConfig_Mounts(t *testing.T) {
	// 1. Standard matching mount (/opt/stacks:/opt/stacks)
	mounts := []container.MountPoint{
		{Type: mount.TypeBind, Source: "/var/run/docker.sock", Destination: "/var/run/docker.sock"},
		{Type: mount.TypeBind, Source: "/opt/stacks", Destination: "/opt/stacks"},
	}
	cfg, hostCfg := buildSiblingContainerConfig(
		"ghcr.io/rahbut/docking:latest",
		[]string{"compose", "up", "-d", "--remove-orphans"},
		"/opt/stacks/docking",
		mounts,
	)
	assert.Equal(t, "ghcr.io/rahbut/docking:latest", cfg.Image)
	assert.Equal(t, []string{"/usr/local/bin/docker"}, []string(cfg.Entrypoint))
	assert.Equal(t, []string{"compose", "up", "-d", "--remove-orphans"}, []string(cfg.Cmd))
	assert.Equal(t, "/opt/stacks/docking", cfg.WorkingDir)
	assert.True(t, hostCfg.AutoRemove)
	assert.Equal(t, []string{
		"/var/run/docker.sock:/var/run/docker.sock",
		"/opt/stacks:/opt/stacks",
	}, hostCfg.Binds)

	// 2. Remapped host path (/srv/docker/stacks -> /opt/stacks) & custom socket source
	remapped := []container.MountPoint{
		{Type: mount.TypeBind, Source: "/run/docker.sock", Destination: "/var/run/docker.sock"},
		{Type: mount.TypeBind, Source: "/srv/docker/stacks", Destination: "/opt/stacks"},
	}
	cfg2, hostCfg2 := buildSiblingContainerConfig(
		"sha256:abc123",
		[]string{"compose", "up", "-d", "--remove-orphans"},
		"/opt/stacks/docking",
		remapped,
	)
	assert.Equal(t, "/srv/docker/stacks/docking", cfg2.WorkingDir)
	assert.Equal(t, []string{
		"/run/docker.sock:/var/run/docker.sock",
		"/srv/docker/stacks:/srv/docker/stacks",
	}, hostCfg2.Binds)

	// 3. Fallback when mounts are empty
	cfg3, hostCfg3 := buildSiblingContainerConfig(
		"docking:latest",
		[]string{"compose", "up", "-d"},
		"/opt/stacks/docking",
		nil,
	)
	assert.Equal(t, "/opt/stacks/docking", cfg3.WorkingDir)
	assert.Equal(t, []string{
		"/var/run/docker.sock:/var/run/docker.sock",
		"/opt/stacks:/opt/stacks",
	}, hostCfg3.Binds)
}

func TestWithBeforeSelfRestart(t *testing.T) {
	called := false
	ctx := WithBeforeSelfRestart(context.Background(), func() { called = true })
	fn := beforeSelfRestartFromContext(ctx)
	require.NotNil(t, fn)
	fn()
	assert.True(t, called)
	assert.Nil(t, beforeSelfRestartFromContext(context.Background()))
}

func TestMergeComposeList_DeduplicatesRenamedProject(t *testing.T) {
	stacksDir := t.TempDir()
	dockingDir := filepath.Join(stacksDir, "docking")
	require.NoError(t, os.MkdirAll(dockingDir, 0o755))
	composePath := filepath.Join(dockingDir, "docker-compose.yaml")
	require.NoError(t, os.WriteFile(composePath, []byte("services:\n  docking-agent:\n    image: docking:latest\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(stacksDir, "global.env"), []byte("FOO=bar\n"), 0o644))

	// Simulate initial FS scan finding folder "docking" as created
	diskStack := New(stacksDir, "docking", "", "", true)
	diskStack.dir = dockingDir
	diskStack.ComposeFileName = "docker-compose.yaml"
	diskStack.ConfigFilePath = composePath
	diskStack.IsManaged = true
	diskStack.InStacksDir = true
	diskStack.Status = StatusCreated

	byName := map[string]*Stack{"docking": diskStack}

	// Simulate `docker compose ls` reporting project "docking-agent" pointing at the same file
	mergeComposeList(stacksDir, byName, []composeLSItem{
		{
			Name:        "docking-agent",
			Status:      "running(1)",
			ConfigFiles: composePath,
		},
	})

	assert.Len(t, byName, 1, "phantom created folder entry should be replaced by live compose project")
	assert.NotContains(t, byName, "docking")
	agent := byName["docking-agent"]
	require.NotNil(t, agent)
	assert.Equal(t, StatusRunning, agent.Status)
	assert.True(t, agent.IsManaged)
	assert.Equal(t, dockingDir, agent.Path())
	assert.Equal(t, "docker-compose.yaml", agent.ComposeFileName)

	// ComposeOptions should pin -p docking-agent -f docker-compose.yaml AND keep ../global.env
	opts := agent.ComposeOptions("up", "-d")
	assert.Equal(t, []string{"compose", "-p", "docking-agent", "-f", "docker-compose.yaml", "--env-file", "../global.env", "up", "-d"}, opts)
}

func TestMergeComposeList_KeepsBothWhenBothActiveInComposeLS(t *testing.T) {
	stacksDir := t.TempDir()
	dockingDir := filepath.Join(stacksDir, "docking")
	require.NoError(t, os.MkdirAll(dockingDir, 0o755))
	composePath := filepath.Join(dockingDir, "docker-compose.yaml")
	require.NoError(t, os.WriteFile(composePath, []byte("services:\n  app:\n    image: alpine\n"), 0o644))

	diskStack := New(stacksDir, "docking", "", "", true)
	diskStack.dir = dockingDir
	diskStack.ComposeFileName = "docker-compose.yaml"
	diskStack.ConfigFilePath = composePath
	diskStack.IsManaged = true
	diskStack.Status = StatusCreated

	byName := map[string]*Stack{"docking": diskStack}
	mergeComposeList(stacksDir, byName, []composeLSItem{
		{Name: "docking-agent", Status: "running(1)", ConfigFiles: composePath},
		{Name: "docking", Status: "exited(1)", ConfigFiles: composePath},
	})

	assert.Len(t, byName, 2)
	assert.Equal(t, StatusRunning, byName["docking-agent"].Status)
	assert.Equal(t, StatusExited, byName["docking"].Status)
}

func TestReadComposeTopLevelName(t *testing.T) {
	dir := t.TempDir()
	p1 := filepath.Join(dir, "compose.yaml")
	require.NoError(t, os.WriteFile(p1, []byte("name: docking-agent\nservices:\n  app:\n    image: alpine\n"), 0o644))
	assert.Equal(t, "docking-agent", readComposeTopLevelName(p1))

	p2 := filepath.Join(dir, "other.yaml")
	require.NoError(t, os.WriteFile(p2, []byte("services:\n  app:\n    image: alpine\n"), 0o644))
	assert.Equal(t, "", readComposeTopLevelName(p2))
}

func TestListStacks_BackupFolderDuplicateNameDoesNotClobberCanonical(t *testing.T) {
	stacksDir := t.TempDir()

	// Both a-backup, jellyfin, and jellyfin-bak declare `name: jellyfin`
	for _, folder := range []string{"a-backup", "jellyfin", "jellyfin-bak"} {
		d := filepath.Join(stacksDir, folder)
		require.NoError(t, os.MkdirAll(d, 0o755))
		require.NoError(t, os.WriteFile(
			filepath.Join(d, "docker-compose.yaml"),
			[]byte("name: jellyfin\nservices:\n  app:\n    image: alpine\n"),
			0o644,
		))
	}

	// Simulate scan + merge directly (without requiring live docker daemon)
	list, err := ListStacks(context.Background(), stacksDir)
	require.NoError(t, err)

	byName := make(map[string]*Stack, len(list))
	for _, s := range list {
		byName[s.Name] = s
	}

	require.Contains(t, byName, "jellyfin")
	assert.Equal(t, filepath.Join(stacksDir, "jellyfin"), byName["jellyfin"].Path(),
		"canonical folder must win over backup folders with duplicate top-level name")
	assert.Contains(t, byName, "a-backup")
	assert.Contains(t, byName, "jellyfin-bak")

	// Live docker compose ls ConfigFiles must also win if a project runs from another folder
	mergeComposeList(stacksDir, byName, []composeLSItem{
		{
			Name:        "jellyfin",
			Status:      "running(1)",
			ConfigFiles: filepath.Join(stacksDir, "jellyfin", "docker-compose.yaml"),
		},
	})
	assert.Equal(t, filepath.Join(stacksDir, "jellyfin"), byName["jellyfin"].Path())
	assert.Equal(t, StatusRunning, byName["jellyfin"].Status)
}

func TestStatusConvert(t *testing.T) {
	assert.Equal(t, StatusRunning, StatusConvert("running(1)"))
	assert.Equal(t, StatusPartial, StatusConvert("running(1), exited(1)"))
	assert.Equal(t, StatusPartial, StatusConvert("created(1), running(1)"))
	assert.Equal(t, StatusPartial, StatusConvert("restarting(1), running(2)"))
	assert.Equal(t, StatusExited, StatusConvert("exited(2)"))
	assert.Equal(t, StatusCreated, StatusConvert("created(1)"))
	assert.Equal(t, StatusUnknown, StatusConvert(""))
}
