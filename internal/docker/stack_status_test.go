package docker

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/rahbut/docking/internal/stacks"
)

func TestReconcileStackStatuses(t *testing.T) {
	list := []*stacks.Stack{
		{Name: "jellyfin", Status: stacks.StatusCreated},
		{Name: "immich", Status: stacks.StatusCreated},
		{Name: "iperf3", Status: stacks.StatusCreated},
		{Name: "unstarted", Status: stacks.StatusCreated},
	}

	containers := []ContainerSummary{
		// Running container omitted by `docker compose ls` (e.g. missing oneoff=False label)
		{Name: "jellyfin", Stack: "jellyfin", State: "running"},
		// One-off exited container must not downgrade a running stack to partial
		{Name: "jellyfin-run-1", Stack: "jellyfin", State: "exited", Labels: map[string]string{"com.docker.compose.oneoff": "True"}},
		// Partial stack
		{Name: "immich-server", Stack: "immich", State: "running"},
		{Name: "immich-ml", Stack: "immich", State: "exited"},
		// Exited stack
		{Name: "iperf3", Stack: "iperf3", State: "exited"},
	}

	reconcileStackStatuses(list, containers)

	assert.Equal(t, stacks.StatusRunning, list[0].Status)
	assert.Equal(t, stacks.StatusPartial, list[1].Status)
	assert.Equal(t, stacks.StatusExited, list[2].Status)
	assert.Equal(t, stacks.StatusCreated, list[3].Status)
}
