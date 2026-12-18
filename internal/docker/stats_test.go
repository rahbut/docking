package docker

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestComputeContainerStats_DeltaCPUAndRates(t *testing.T) {
	t0 := time.Date(2026, 12, 17, 15, 0, 0, 0, time.UTC)
	t1 := t0.Add(3 * time.Second)

	// First one-shot response has PreCPUStats == 0 (Docker API behavior)
	s0 := &container.StatsResponse{
		CPUStats: container.CPUStats{
			CPUUsage:    container.CPUUsage{TotalUsage: 1_000_000_000},
			SystemUsage: 100_000_000_000,
			OnlineCPUs:  4,
		},
		MemoryStats: container.MemoryStats{
			Usage: 150 * 1024 * 1024,
			Limit: 8 * 1024 * 1024 * 1024,
			Stats: map[string]uint64{"inactive_file": 50 * 1024 * 1024},
		},
		Networks: map[string]container.NetworkStats{
			"eth0": {RxBytes: 1_000_000, TxBytes: 500_000},
		},
		BlkioStats: container.BlkioStats{
			IoServiceBytesRecursive: []container.BlkioStatEntry{
				{Op: "Read", Value: 2_000_000},
				{Op: "Write", Value: 1_000_000},
			},
		},
	}

	first, prev := computeContainerStats("c1", s0, prevContainerSample{}, false, t0)
	// First sample without prior baseline or PreCPUStats reports 0% CPU rather than lifetime average
	assert.Equal(t, 0.0, first.CPUPct)
	assert.Equal(t, uint64(100*1024*1024), first.MemUsage)
	assert.Equal(t, uint64(1_000_000), first.NetRxBytes)
	assert.Equal(t, uint64(2_000_000), first.BlockReadBytes)
	assert.Equal(t, uint64(1_000_000), first.BlockWriteBytes)
	assert.Equal(t, 0.0, first.NetBytesPerSec)
	assert.Equal(t, 0.0, first.DiskBytesPerSec)

	// Second tick 3s later:
	// cpuDelta = 250_000_000, sysDelta = 10_000_000_000, onlineCPUs = 4
	// => (250M / 10B) * 4 * 100 = 10.0%
	// netDelta = 300_000 over 3s => 100_000 B/s
	// diskDelta = 600_000 over 3s => 200_000 B/s
	s1 := &container.StatsResponse{
		CPUStats: container.CPUStats{
			CPUUsage:    container.CPUUsage{TotalUsage: 1_250_000_000},
			SystemUsage: 110_000_000_000,
			OnlineCPUs:  4,
		},
		MemoryStats: s0.MemoryStats,
		Networks: map[string]container.NetworkStats{
			"eth0": {RxBytes: 1_200_000, TxBytes: 600_000},
		},
		BlkioStats: container.BlkioStats{
			IoServiceBytesRecursive: []container.BlkioStatEntry{
				{Op: "read", Value: 2_400_000},
				{Op: "write", Value: 1_200_000},
			},
		},
	}

	second, _ := computeContainerStats("c1", s1, prev, true, t1)
	assert.InDelta(t, 10.0, second.CPUPct, 0.001)
	assert.InDelta(t, 100_000.0, second.NetBytesPerSec, 0.01)
	assert.InDelta(t, 200_000.0, second.DiskBytesPerSec, 0.01)
	assert.Equal(t, uint64(2_400_000), second.BlockReadBytes)
	assert.Equal(t, uint64(1_200_000), second.BlockWriteBytes)
}

func TestEventHub_ReplaysStatsHistoryOnSubscribe(t *testing.T) {
	hub := &EventHub{
		subscribers:  make(map[chan SSEMessage]struct{}),
		lastStats:    make(map[string]ContainerStats),
		statsHistory: make([]map[string]ContainerStats, 0, maxStatsHistory),
	}

	for i := 0; i < maxStatsHistory+5; i++ {
		hub.recordStats(map[string]ContainerStats{
			"c1": {ContainerID: "c1", CPUPct: float64(i)},
		})
	}

	ch, unsub := hub.Subscribe()
	defer unsub()

	select {
	case msg := <-ch:
		assert.Equal(t, "stats.history", msg.Event)
		var history []map[string]ContainerStats
		require.NoError(t, json.Unmarshal(msg.Data, &history))
		require.Len(t, history, maxStatsHistory)
		// Oldest 5 samples were evicted, so history starts at 5 and ends at maxStatsHistory+4
		assert.Equal(t, 5.0, history[0]["c1"].CPUPct)
		assert.Equal(t, float64(maxStatsHistory+4), history[len(history)-1]["c1"].CPUPct)
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for stats.history replay")
	}
}
