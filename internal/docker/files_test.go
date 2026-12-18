package docker

import (
	"archive/tar"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCleanAndScopedPaths(t *testing.T) {
	assert.Equal(t, "/", cleanContainerPath(""))
	assert.Equal(t, "/", cleanContainerPath("/"))
	assert.Equal(t, "/etc/hosts", cleanContainerPath("etc/hosts"))
	assert.Equal(t, "/etc/hosts", cleanContainerPath("/../../etc/hosts"))
	assert.Equal(t, "/vol/config/app.yml", joinScopedPath("/vol", "/../../config/app.yml"))
	assert.Equal(t, "/vol", joinScopedPath("/vol", "/"))
}

func TestParseDirListing_StatAndLsFallback(t *testing.T) {
	statOut := `drwxr-xr-x|4096|1700000000|config
-rw-r--r--|128|1700000100|my app.yaml
lrwxrwxrwx|7|1700000200|current
`
	entries := parseDirListing("/app", statOut)
	require.Len(t, entries, 3)
	// Directories sorted first
	assert.Equal(t, "config", entries[0].Name)
	assert.True(t, entries[0].IsDir)
	assert.Equal(t, "/app/config", entries[0].Path)

	assert.Equal(t, "current", entries[1].Name)
	assert.True(t, entries[1].IsLink)

	assert.Equal(t, "my app.yaml", entries[2].Name)
	assert.Equal(t, int64(128), entries[2].Size)

	lsOut := `total 12
drwxr-xr-x 2 root root 4096 Dec 17 10:00 .
drwxr-xr-x 2 root root 4096 Dec 17 10:00 ..
drwxr-xr-x 2 root root 4096 Dec 17 10:00 sub
-rw-r--r-- 1 root root  512 Dec 17 10:00 hello.txt
`
	lsEntries := parseDirListing("/", lsOut)
	require.Len(t, lsEntries, 2)
	assert.Equal(t, "sub", lsEntries[0].Name)
	assert.True(t, lsEntries[0].IsDir)
	assert.Equal(t, "hello.txt", lsEntries[1].Name)
	assert.Equal(t, int64(512), lsEntries[1].Size)
}

func TestBuildSingleFileTar(t *testing.T) {
	buf, err := buildSingleFileTar("config.yaml", []byte("key: value\n"), 0o644)
	require.NoError(t, err)

	tr := tar.NewReader(buf)
	hdr, err := tr.Next()
	require.NoError(t, err)
	assert.Equal(t, "config.yaml", hdr.Name)
	assert.Equal(t, int64(11), hdr.Size)
	body, err := io.ReadAll(tr)
	require.NoError(t, err)
	assert.Equal(t, "key: value\n", string(body))
}

func TestIsBinaryBytes(t *testing.T) {
	assert.False(t, isBinaryBytes([]byte("hello world\nutf8: ✓")))
	assert.True(t, isBinaryBytes([]byte{0x89, 0x50, 0x4e, 0x47, 0x00, 0x01}))
}
