package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
)

// prepareSSE applies reverse-proxy-safe Server-Sent Events headers.
func prepareSSE(w http.ResponseWriter) (http.Flusher, bool) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return nil, false
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	return flusher, true
}

func (s *Server) handleEnvEventsSSE(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	hub, exists := s.Hubs[provider.ID()]
	if !exists {
		writeError(w, http.StatusServiceUnavailable, "event hub unavailable")
		return
	}

	flusher, ok := prepareSSE(w)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	ch, unsub := hub.Subscribe()
	defer unsub()

	_, _ = fmt.Fprintf(w, "event: connected\ndata: {\"environmentId\":%q}\n\n", provider.ID())
	flusher.Flush()

	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-keepalive.C:
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		case msg := <-ch:
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", msg.Event, msg.Data)
			flusher.Flush()
		}
	}
}

func (s *Server) handleListOperations(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"operations": s.Ops.List()})
}

func (s *Server) handleGetOperation(w http.ResponseWriter, r *http.Request) {
	opID := chi.URLParam(r, "opId")
	op, ok := s.Ops.Get(opID)
	if !ok {
		writeError(w, http.StatusNotFound, "operation not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"operation": op.Snapshot()})
}

func (s *Server) handleStreamOperation(w http.ResponseWriter, r *http.Request) {
	opID := chi.URLParam(r, "opId")
	op, ok := s.Ops.Get(opID)
	if !ok {
		writeError(w, http.StatusNotFound, "operation not found")
		return
	}

	flusher, ok := prepareSSE(w)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	initial, stream, done, unsub := op.Subscribe()
	defer unsub()

	// Replay buffered output immediately
	if initial != "" {
		payload, _ := json.Marshal(map[string]string{"chunk": initial})
		_, _ = fmt.Fprintf(w, "event: output\ndata: %s\n\n", payload)
		flusher.Flush()
	}

	// If already completed, send done event immediately
	select {
	case <-done:
		snap, _ := json.Marshal(op.Snapshot())
		_, _ = fmt.Fprintf(w, "event: done\ndata: %s\n\n", snap)
		flusher.Flush()
		return
	default:
	}

	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-keepalive.C:
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		case chunk := <-stream:
			payload, _ := json.Marshal(map[string]string{"chunk": chunk})
			_, _ = fmt.Fprintf(w, "event: output\ndata: %s\n\n", payload)
			flusher.Flush()
		case <-done:
			// Drain remaining queued chunks
			for {
				select {
				case chunk := <-stream:
					payload, _ := json.Marshal(map[string]string{"chunk": chunk})
					_, _ = fmt.Fprintf(w, "event: output\ndata: %s\n\n", payload)
					flusher.Flush()
				default:
					snap, _ := json.Marshal(op.Snapshot())
					_, _ = fmt.Fprintf(w, "event: done\ndata: %s\n\n", snap)
					flusher.Flush()
					return
				}
			}
		}
	}
}
