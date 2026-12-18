package docker

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

// SSEMessage is an encoded Server-Sent Event broadcast to connected clients.
type SSEMessage struct {
	Event string
	Data  []byte
}

const (
	statsSampleInterval = 3 * time.Second
	maxStatsHistory     = 40 // 40 x 3s = 2 minutes of server-side sparkline history
)

// EventHub multiplexes a single EnvironmentProvider's Docker /events stream
// and throttled live container stats across all connected SSE clients.
type EventHub struct {
	provider EnvironmentProvider

	mu           sync.RWMutex
	subscribers  map[chan SSEMessage]struct{}
	lastStats    map[string]ContainerStats
	statsHistory []map[string]ContainerStats
}

// NewEventHub starts background watchers for Docker events and container stats.
func NewEventHub(ctx context.Context, provider EnvironmentProvider) *EventHub {
	h := &EventHub{
		provider:     provider,
		subscribers:  make(map[chan SSEMessage]struct{}),
		lastStats:    make(map[string]ContainerStats),
		statsHistory: make([]map[string]ContainerStats, 0, maxStatsHistory),
	}
	go h.watchEventsLoop(ctx)
	go h.statsLoop(ctx)
	return h
}

// Subscribe registers a new SSE listener and returns its message channel plus
// an unsubscribe function.
func (h *EventHub) Subscribe() (<-chan SSEMessage, func()) {
	ch := make(chan SSEMessage, 64)
	h.mu.Lock()
	h.subscribers[ch] = struct{}{}
	historyCopy := make([]map[string]ContainerStats, len(h.statsHistory))
	copy(historyCopy, h.statsHistory)
	statsCopy := make(map[string]ContainerStats, len(h.lastStats))
	for k, v := range h.lastStats {
		statsCopy[k] = v
	}
	h.mu.Unlock()

	// Replay server-side stats history immediately so sparklines open with a
	// populated 2-minute window instead of starting flat.
	if len(historyCopy) > 0 {
		if data, err := json.Marshal(historyCopy); err == nil {
			ch <- SSEMessage{Event: "stats.history", Data: data}
		}
	} else if len(statsCopy) > 0 {
		if data, err := json.Marshal(statsCopy); err == nil {
			ch <- SSEMessage{Event: "stats", Data: data}
		}
	}

	return ch, func() {
		h.mu.Lock()
		delete(h.subscribers, ch)
		h.mu.Unlock()
	}
}

// LatestStats returns a copy of the most recently collected stats map.
func (h *EventHub) LatestStats() map[string]ContainerStats {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make(map[string]ContainerStats, len(h.lastStats))
	for k, v := range h.lastStats {
		out[k] = v
	}
	return out
}

// StatsHistory returns a shallow copy of the rolling 2-minute stats history.
func (h *EventHub) StatsHistory() []map[string]ContainerStats {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]map[string]ContainerStats, len(h.statsHistory))
	copy(out, h.statsHistory)
	return out
}

// Broadcast sends a named SSE event to all currently connected subscribers.
func (h *EventHub) Broadcast(eventName string, payload any) {
	h.broadcast(eventName, payload)
}

func (h *EventHub) broadcast(eventName string, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	msg := SSEMessage{Event: eventName, Data: data}
	h.mu.RLock()
	for ch := range h.subscribers {
		select {
		case ch <- msg:
		default:
			// Drop if client is falling behind.
		}
	}
	h.mu.RUnlock()
}

func (h *EventHub) watchEventsLoop(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		evts, errs := h.provider.WatchEvents(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case err, ok := <-errs:
				if !ok || err != nil {
					if err != nil && ctx.Err() == nil {
						log.Warn().Err(err).Str("env", h.provider.ID()).Msg("docker events stream ended, reconnecting")
					}
					goto reconnect
				}
			case evt, ok := <-evts:
				if !ok {
					goto reconnect
				}
				h.broadcast("docker.event", evt)
			}
		}
	reconnect:
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func (h *EventHub) recordStats(stats map[string]ContainerStats) {
	h.mu.Lock()
	h.lastStats = stats
	if len(h.statsHistory) >= maxStatsHistory {
		copy(h.statsHistory, h.statsHistory[1:])
		h.statsHistory[maxStatsHistory-1] = stats
	} else {
		h.statsHistory = append(h.statsHistory, stats)
	}
	hasSubs := len(h.subscribers) > 0
	h.mu.Unlock()

	if hasSubs {
		h.broadcast("stats", stats)
	}
}

func (h *EventHub) statsLoop(ctx context.Context) {
	// Warm the delta baseline on startup (first one-shot sample establishes
	// prevStats so the first recorded tick 3s later already has real CPU%).
	_, _ = h.provider.CollectStats(ctx)

	ticker := time.NewTicker(statsSampleInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			stats, err := h.provider.CollectStats(ctx)
			if err != nil {
				continue
			}
			h.recordStats(stats)
		}
	}
}
