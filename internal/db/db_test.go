package db

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAndQueries(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "docking.db")
	store, err := Open(dbPath)
	require.NoError(t, err)
	defer store.Close()

	ctx := context.Background()

	// Default environment seeded
	envs, err := store.ListEnvironments(ctx)
	require.NoError(t, err)
	require.Len(t, envs, 1)
	assert.Equal(t, "local", envs[0].ID)

	// Users & sessions
	count, err := store.CountUsers(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(0), count)

	u, err := store.CreateUser(ctx, "admin", "hash123", "admin")
	require.NoError(t, err)
	assert.Equal(t, "admin", u.Username)

	err = store.CreateSession(ctx, &Session{
		ID:        "sess-1",
		UserID:    u.ID,
		TokenHash: "tokhash-1",
		IPAddress: "127.0.0.1",
		ExpiresAt: time.Now().UTC().Add(time.Hour),
	})
	require.NoError(t, err)

	sess, foundUser, err := store.GetSessionWithUser(ctx, "tokhash-1")
	require.NoError(t, err)
	assert.Equal(t, "sess-1", sess.ID)
	assert.Equal(t, "admin", foundUser.Username)

	// Settings
	require.NoError(t, store.UpsertSetting(ctx, "theme", "dark", "ui"))
	v, err := store.GetSetting(ctx, "theme")
	require.NoError(t, err)
	assert.Equal(t, "dark", v)

	// Image update cache replace & delete
	require.NoError(t, store.UpsertImageUpdate(ctx, ImageUpdateRecord{
		EnvironmentID:   "local",
		StackName:       "iperf3",
		ServiceName:     "oldsvc",
		Image:           "networkstatic/iperf3",
		LocalDigest:     "sha256:old",
		RemoteDigest:    "sha256:new",
		UpdateAvailable: true,
	}))
	require.NoError(t, store.ReplaceStackImageUpdates(ctx, "local", "iperf3", []ImageUpdateRecord{
		{
			EnvironmentID:   "local",
			StackName:       "iperf3",
			ServiceName:     "iperf3",
			Image:           "networkstatic/iperf3",
			LocalDigest:     "sha256:new",
			RemoteDigest:    "sha256:new",
			UpdateAvailable: false,
		},
	}))
	rows, err := store.GetStackImageUpdates(ctx, "local", "iperf3")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "iperf3", rows[0].ServiceName)
	assert.False(t, rows[0].UpdateAvailable)

	summary, err := store.GetAllStackUpdateSummary(ctx, "local")
	require.NoError(t, err)
	assert.False(t, summary["iperf3"])

	require.NoError(t, store.DeleteStackImageUpdates(ctx, "local", "iperf3"))
	rows, err = store.GetStackImageUpdates(ctx, "local", "iperf3")
	require.NoError(t, err)
	assert.Empty(t, rows)

	// Multi-host Environment CRUD
	created, err := store.CreateEnvironment(ctx, &Environment{
		ID:            "nas",
		Name:          "Home NAS",
		Kind:          "remote",
		Endpoint:      "http://192.168.1.50:5002",
		StacksDir:     "/mnt/stacks",
		APIToken:      "secret-agent-token",
		PublicHost:    "nas.lan",
		TLSSkipVerify: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "nas", created.ID)
	assert.True(t, created.HasToken)
	assert.Equal(t, "secret-agent-token", created.APIToken)
	assert.Equal(t, "nas.lan", created.PublicHost)
	assert.True(t, created.TLSSkipVerify)

	// Updating without token preserves existing secret
	created.Name = "NAS Updated"
	created.APIToken = ""
	updated, err := store.UpdateEnvironment(ctx, created, false)
	require.NoError(t, err)
	assert.Equal(t, "NAS Updated", updated.Name)
	assert.Equal(t, "secret-agent-token", updated.APIToken)
	assert.True(t, updated.HasToken)

	// Cannot delete local environment
	assert.Error(t, store.DeleteEnvironment(ctx, "local"))

	// Audit log filtering by environmentId
	require.NoError(t, store.InsertAuditLog(ctx, AuditLog{
		ActorUsername: "admin",
		EnvironmentID: "nas",
		ResourceType:  "stack",
		ResourceID:    "media",
		Action:        "deploy",
		Outcome:       "ok",
	}))
	nasLogs, err := store.SearchAuditLogs(ctx, AuditFilter{EnvironmentID: "nas"})
	require.NoError(t, err)
	require.Len(t, nasLogs, 1)
	assert.Equal(t, "nas", nasLogs[0].EnvironmentID)

	// Delete remote environment
	require.NoError(t, store.DeleteEnvironment(ctx, "nas"))
	_, err = store.GetEnvironment(ctx, "nas")
	assert.Error(t, err)
}
