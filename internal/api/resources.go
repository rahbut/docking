package api

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/rahbut/docking/internal/docker"
)

// ─── Images ───────────────────────────────────────────────────────────────────

func (s *Server) handleListImages(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	imgs, err := provider.ListImages(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"images": imgs})
}

func (s *Server) handleInspectImage(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	id := unescapeParam(r, "id")
	detail, err := provider.InspectImage(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handlePullImage(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	var req struct {
		Image string `json:"image"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	op, err := provider.PullImage(s.Ops, req.Image)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, provider.ID(), "image", req.Image, "pull", "ok")
	writeJSON(w, http.StatusAccepted, map[string]any{"operationId": op.ID, "operation": op.Snapshot()})
}

func (s *Server) handleRemoveImage(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	id := unescapeParam(r, "id")
	force := r.URL.Query().Get("force") == "true"
	if err := provider.RemoveImage(r.Context(), id, force); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, provider.ID(), "image", id, "remove", "ok")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePruneImages(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	var req struct {
		All bool `json:"all"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	res, err := provider.PruneImages(r.Context(), req.All)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	action := "prune"
	if req.All {
		action = "prune_all"
	}
	s.recordAudit(r.Context(), r, provider.ID(), "image", "", action, "ok")
	writeJSON(w, http.StatusOK, res)
}

// ─── Volumes ──────────────────────────────────────────────────────────────────

func (s *Server) handleListVolumes(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	vols, err := provider.ListVolumes(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"volumes": vols})
}

func (s *Server) handleInspectVolume(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	name := chi.URLParam(r, "name")
	detail, err := provider.InspectVolume(r.Context(), name)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleCreateVolume(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	var req struct {
		Name   string            `json:"name"`
		Driver string            `json:"driver"`
		Labels map[string]string `json:"labels"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	vol, err := provider.CreateVolume(r.Context(), req.Name, req.Driver, req.Labels)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, provider.ID(), "volume", vol.Name, "create", "ok")
	writeJSON(w, http.StatusCreated, map[string]any{"volume": vol})
}

func (s *Server) handleRemoveVolume(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	name := chi.URLParam(r, "name")
	force := r.URL.Query().Get("force") == "true"
	if err := provider.RemoveVolume(r.Context(), name, force); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, provider.ID(), "volume", name, "remove", "ok")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePruneVolumes(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	var req struct {
		All bool `json:"all"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	res, err := provider.PruneVolumes(r.Context(), req.All)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	action := "prune"
	if req.All {
		action = "prune_all"
	}
	s.recordAudit(r.Context(), r, provider.ID(), "volume", "", action, "ok")
	writeJSON(w, http.StatusOK, res)
}

// ─── Networks ─────────────────────────────────────────────────────────────────

func (s *Server) handleListNetworks(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	nets, err := provider.ListNetworks(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"networks": nets})
}

func (s *Server) handleInspectNetwork(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	detail, err := provider.InspectNetwork(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleCreateNetwork(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	var req docker.CreateNetworkRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	netObj, err := provider.CreateNetwork(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, provider.ID(), "network", netObj.Name, "create", "ok")
	writeJSON(w, http.StatusCreated, map[string]any{"network": netObj})
}

func (s *Server) handleRemoveNetwork(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	if err := provider.RemoveNetwork(r.Context(), id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, provider.ID(), "network", id, "remove", "ok")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleConnectNetwork(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	var req struct {
		ContainerID string `json:"containerId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ContainerID == "" {
		writeError(w, http.StatusBadRequest, "containerId is required")
		return
	}
	if err := provider.ConnectNetwork(r.Context(), id, req.ContainerID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, provider.ID(), "network", id, "connect", "ok")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleDisconnectNetwork(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	var req struct {
		ContainerID string `json:"containerId"`
		Force       bool   `json:"force"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ContainerID == "" {
		writeError(w, http.StatusBadRequest, "containerId is required")
		return
	}
	if err := provider.DisconnectNetwork(r.Context(), id, req.ContainerID, req.Force); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, provider.ID(), "network", id, "disconnect", "ok")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePruneNetworks(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	res, err := provider.PruneNetworks(r.Context())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, provider.ID(), "network", "", "prune", "ok")
	writeJSON(w, http.StatusOK, res)
}

// ─── Container Resources ──────────────────────────────────────────────────────

func (s *Server) handleUpdateContainerResources(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	var req docker.ContainerResourceUpdate
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := provider.UpdateContainerResources(r.Context(), id, req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, provider.ID(), "container", id, "update_resources", "ok")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
