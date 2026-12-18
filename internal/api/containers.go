package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/rahbut/docking/internal/terminal"
)

func (s *Server) handleListContainers(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	all := r.URL.Query().Get("all") != "false"
	containers, err := provider.ListContainers(r.Context(), all)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// Merge latest live stats snapshot if available
	if hub, exists := s.Hubs[provider.ID()]; exists {
		stats := hub.LatestStats()
		for i := range containers {
			if st, ok := stats[containers[i].ID]; ok {
				containers[i].CPUPct = st.CPUPct
				containers[i].MemUsage = st.MemUsage
				containers[i].MemLimit = st.MemLimit
				containers[i].MemPct = st.MemPct
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{"containers": containers})
}

func (s *Server) handleInspectContainer(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	detail, err := provider.InspectContainer(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleRemoveContainer(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	force := r.URL.Query().Get("force") == "true"
	if err := provider.RemoveContainer(r.Context(), id, force); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, provider.ID(), "container", id, "remove", "ok")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleContainerAction(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	action := chi.URLParam(r, "action")

	var err error
	switch action {
	case "start":
		err = provider.StartContainer(r.Context(), id)
	case "stop":
		err = provider.StopContainer(r.Context(), id)
	case "restart":
		err = provider.RestartContainer(r.Context(), id)
	case "pause":
		err = provider.PauseContainer(r.Context(), id)
	case "unpause":
		err = provider.UnpauseContainer(r.Context(), id)
	default:
		writeError(w, http.StatusBadRequest, "unsupported container action")
		return
	}

	if err != nil {
		s.recordAudit(r.Context(), r, provider.ID(), "container", id, action, "error")
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, provider.ID(), "container", id, action, "ok")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleContainerLogs(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	tail := r.URL.Query().Get("tail")
	if tail == "" {
		tail = "200"
	}
	follow := r.URL.Query().Get("follow") == "true"

	if !follow {
		var buf bytes.Buffer
		if err := provider.StreamContainerLogs(r.Context(), id, tail, false, &buf); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"logs": buf.String()})
		return
	}

	flusher, ok := prepareSSE(w)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	writer := &sseLineWriter{w: w, flusher: flusher}
	_ = provider.StreamContainerLogs(r.Context(), id, tail, true, writer)
	_, _ = fmt.Fprint(w, "event: end\ndata: {}\n\n")
	flusher.Flush()
}

type sseLineWriter struct {
	w       http.ResponseWriter
	flusher http.Flusher
}

func (sw *sseLineWriter) Write(p []byte) (int, error) {
	payload, err := json.Marshal(map[string]string{"chunk": string(p)})
	if err != nil {
		return 0, err
	}
	if _, err := fmt.Fprintf(sw.w, "event: log\ndata: %s\n\n", payload); err != nil {
		return 0, err
	}
	sw.flusher.Flush()
	return len(p), nil
}

func (s *Server) handleContainerExecWS(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	shell := strings.TrimSpace(r.URL.Query().Get("shell"))
	var cmd []string
	if shell != "" {
		cmd = []string{shell}
	}

	execSess, err := provider.ExecContainer(r.Context(), id, cmd)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.recordAudit(r.Context(), r, provider.ID(), "container", id, "exec", "ok")

	_ = terminal.BridgeWebSocket(w, r, &terminal.PTYSession{
		Reader: execSess.Reader,
		Writer: execSess.Writer,
		Resize: execSess.Resize,
		Close:  execSess.Close,
	})
}
