package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLoad_StacksDirRequiresNamespace(t *testing.T) {
	t.Setenv("STACKS_DIR", "/some/other/tool/stacks")
	t.Setenv("DOCKING_STACKS_DIR", "")

	cfg := Load()
	assert.Equal(t, defaultStacksDir(), cfg.StacksDir, "un-namespaced STACKS_DIR must not affect Docking")

	t.Setenv("DOCKING_STACKS_DIR", "/srv/docker")
	cfg = Load()
	assert.Equal(t, "/srv/docker", cfg.StacksDir)
}
