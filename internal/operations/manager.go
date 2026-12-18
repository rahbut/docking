// Package operations manages long-running async jobs (deploy, pull, down,
// restart, update, prune, scan) with a server-side ring buffer so clients can
// attach, refresh, or switch tabs mid-operation and replay output over SSE.
package operations

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rahbut/docking/internal/terminal"
)

type Status string

const (
	StatusRunning   Status = "running"
	StatusSucceeded Status = "succeeded"
	StatusFailed    Status = "failed"
	StatusBlocked   Status = "blocked"
)

// BlockedError signals that an operation halted intentionally due to a policy
// gate (e.g. Safe-Pull CVE threshold) rather than an execution failure.
type BlockedError struct {
	Reason   string
	Metadata any
}

func (e *BlockedError) Error() string { return e.Reason }

const defaultBufferLines = 2000

// Operation represents a single async background task with buffered output.
type Operation struct {
	ID            string     `json:"id"`
	EnvironmentID string     `json:"environmentId"`
	Target        string     `json:"target"`
	Action        string     `json:"action"`
	Status        Status     `json:"status"`
	Error         string     `json:"error,omitempty"`
	Metadata      any        `json:"metadata,omitempty"`
	StartedAt     time.Time  `json:"startedAt"`
	FinishedAt    *time.Time `json:"finishedAt,omitempty"`

	mu          sync.RWMutex
	buffer      *terminal.LimitQueue
	subscribers map[chan string]struct{}
	done        chan struct{}
}

// Snapshot returns a JSON-safe copy of the operation metadata.
type Snapshot struct {
	ID            string     `json:"id"`
	EnvironmentID string     `json:"environmentId"`
	Target        string     `json:"target"`
	Action        string     `json:"action"`
	Status        Status     `json:"status"`
	Error         string     `json:"error,omitempty"`
	Metadata      any        `json:"metadata,omitempty"`
	StartedAt     time.Time  `json:"startedAt"`
	FinishedAt    *time.Time `json:"finishedAt,omitempty"`
}

func (o *Operation) Snapshot() Snapshot {
	o.mu.RLock()
	defer o.mu.RUnlock()
	return Snapshot{
		ID:            o.ID,
		EnvironmentID: o.EnvironmentID,
		Target:        o.Target,
		Action:        o.Action,
		Status:        o.Status,
		Error:         o.Error,
		Metadata:      o.Metadata,
		StartedAt:     o.StartedAt,
		FinishedAt:    o.FinishedAt,
	}
}

// SetMetadata attaches structured metadata to the operation snapshot (e.g.
// self-update restart signaling).
func (o *Operation) SetMetadata(meta any) {
	o.mu.Lock()
	o.Metadata = meta
	o.mu.Unlock()
}

// Write implements io.Writer so exec.Cmd stdout/stderr can stream directly into
// the operation ring buffer and all live SSE subscribers.
func (o *Operation) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	chunk := string(p)
	o.Append(chunk)
	return len(p), nil
}

// Append adds an output chunk to the ring buffer and broadcasts to subscribers.
func (o *Operation) Append(chunk string) {
	o.mu.Lock()
	o.buffer.Push(chunk)
	for ch := range o.subscribers {
		select {
		case ch <- chunk:
		default:
			// Drop if subscriber is severely stalled to avoid blocking command output.
		}
	}
	o.mu.Unlock()
}

// Subscribe returns the buffered output snapshot, a live stream channel, a done
// channel closed when the operation completes, and an unsubscribe callback.
func (o *Operation) Subscribe() (initial string, stream <-chan string, done <-chan struct{}, unsubscribe func()) {
	ch := make(chan string, 256)
	o.mu.Lock()
	initial = o.buffer.Join()
	o.subscribers[ch] = struct{}{}
	o.mu.Unlock()

	return initial, ch, o.done, func() {
		o.mu.Lock()
		delete(o.subscribers, ch)
		o.mu.Unlock()
	}
}

// Done returns a channel that closes when the operation finishes.
func (o *Operation) Done() <-chan struct{} {
	return o.done
}

func (o *Operation) finish(err error) {
	now := time.Now().UTC()
	o.mu.Lock()
	var errChunk string
	var blockedErr *BlockedError
	if errors.As(err, &blockedErr) {
		o.Status = StatusBlocked
		o.Error = blockedErr.Reason
		o.Metadata = blockedErr.Metadata
		errChunk = fmt.Sprintf("\r\n\x1b[33m[blocked] %s\x1b[0m\r\n", blockedErr.Reason)
		o.buffer.Push(errChunk)
	} else if err != nil {
		o.Status = StatusFailed
		o.Error = err.Error()
		errChunk = fmt.Sprintf("\r\n\x1b[31m[error] %s\x1b[0m\r\n", err.Error())
		o.buffer.Push(errChunk)
	} else {
		o.Status = StatusSucceeded
	}
	o.FinishedAt = &now
	for ch := range o.subscribers {
		if errChunk != "" {
			select {
			case ch <- errChunk:
			default:
			}
		}
	}
	close(o.done)
	o.mu.Unlock()
}

// Manager tracks active and recently completed operations.
type Manager struct {
	mu  sync.RWMutex
	ops map[string]*Operation
}

// NewManager creates an Operation Manager with periodic cleanup of old completed ops.
func NewManager() *Manager {
	m := &Manager{
		ops: make(map[string]*Operation),
	}
	go m.reapLoop()
	return m
}

// Start launches fn asynchronously in a goroutine, providing an io.Writer for
// live stdout/stderr output. Returns the Operation immediately.
func (m *Manager) Start(envID, target, action string, fn func(ctx context.Context, out io.Writer) error) *Operation {
	op := &Operation{
		ID:            uuid.NewString(),
		EnvironmentID: envID,
		Target:        target,
		Action:        action,
		Status:        StatusRunning,
		StartedAt:     time.Now().UTC(),
		buffer:        terminal.NewLimitQueue(defaultBufferLines),
		subscribers:   make(map[chan string]struct{}),
		done:          make(chan struct{}),
	}

	m.mu.Lock()
	m.ops[op.ID] = op
	m.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		err := fn(ctx, op)
		op.finish(err)
	}()

	return op
}

// Get retrieves an operation by ID.
func (m *Manager) Get(id string) (*Operation, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	op, ok := m.ops[id]
	return op, ok
}

// FindRunning returns the first currently running operation matching envID,
// action (if non-empty), and target (if non-empty).
func (m *Manager) FindRunning(envID, action, target string) (*Operation, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, op := range m.ops {
		snap := op.Snapshot()
		if snap.Status != StatusRunning {
			continue
		}
		if envID != "" && snap.EnvironmentID != envID {
			continue
		}
		if action != "" && snap.Action != action {
			continue
		}
		if target != "" && snap.Target != target {
			continue
		}
		return op, true
	}
	return nil, false
}

// List returns snapshots of all tracked operations.
func (m *Manager) List() []Snapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Snapshot, 0, len(m.ops))
	for _, op := range m.ops {
		out = append(out, op.Snapshot())
	}
	return out
}

func (m *Manager) reapLoop() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		cutoff := time.Now().UTC().Add(-30 * time.Minute)
		m.mu.Lock()
		for id, op := range m.ops {
			snap := op.Snapshot()
			if snap.FinishedAt != nil && snap.FinishedAt.Before(cutoff) {
				delete(m.ops, id)
			}
		}
		m.mu.Unlock()
	}
}
