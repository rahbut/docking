package operations

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestManager_StartAndReplay(t *testing.T) {
	mgr := NewManager()

	op := mgr.Start("local", "myapp", "deploy", func(ctx context.Context, out io.Writer) error {
		_, _ = io.WriteString(out, "step 1\n")
		_, _ = io.WriteString(out, "step 2\n")
		return nil
	})

	select {
	case <-op.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("operation timed out")
	}

	got, ok := mgr.Get(op.ID)
	require.True(t, ok)
	snap := got.Snapshot()
	assert.Equal(t, StatusSucceeded, snap.Status)
	assert.NotNil(t, snap.FinishedAt)

	initial, _, _, unsub := got.Subscribe()
	defer unsub()
	assert.Equal(t, "step 1\nstep 2\n", initial)
}

func TestManager_FailureRecorded(t *testing.T) {
	mgr := NewManager()

	op := mgr.Start("local", "broken", "pull", func(ctx context.Context, out io.Writer) error {
		return errors.New("pull failed")
	})

	<-op.Done()
	snap := op.Snapshot()
	assert.Equal(t, StatusFailed, snap.Status)
	assert.Equal(t, "pull failed", snap.Error)
}
