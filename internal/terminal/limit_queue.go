// Package terminal provides PTY terminal management and bounded scrollback buffers.
// LimitQueue is harvested from dockge/backend/terminal/limit_queue.go.
package terminal

import (
	"strings"
	"sync"
)

// LimitQueue is a fixed-capacity, thread-safe FIFO ring buffer of strings.
// When the buffer is full the oldest entry is evicted.
type LimitQueue struct {
	mu       sync.RWMutex
	items    []string
	capacity int
	start    int
	count    int
}

// NewLimitQueue creates a new LimitQueue with the given capacity.
func NewLimitQueue(capacity int) *LimitQueue {
	if capacity <= 0 {
		capacity = 1
	}
	return &LimitQueue{
		items:    make([]string, capacity),
		capacity: capacity,
	}
}

// Push appends an item, evicting the oldest entry if full.
func (q *LimitQueue) Push(item string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.count == q.capacity {
		q.items[q.start] = item
		q.start = (q.start + 1) % q.capacity
	} else {
		q.items[(q.start+q.count)%q.capacity] = item
		q.count++
	}
}

// Len returns the number of items currently stored.
func (q *LimitQueue) Len() int {
	q.mu.RLock()
	defer q.mu.RUnlock()
	return q.count
}

// Snapshot returns a copy of all buffered items in insertion order.
func (q *LimitQueue) Snapshot() []string {
	q.mu.RLock()
	defer q.mu.RUnlock()
	out := make([]string, q.count)
	for i := 0; i < q.count; i++ {
		out[i] = q.items[(q.start+i)%q.capacity]
	}
	return out
}

// Join concatenates all buffered strings in insertion order.
func (q *LimitQueue) Join() string {
	q.mu.RLock()
	defer q.mu.RUnlock()
	if q.count == 0 {
		return ""
	}
	var sb strings.Builder
	for i := 0; i < q.count; i++ {
		sb.WriteString(q.items[(q.start+i)%q.capacity])
	}
	return sb.String()
}
