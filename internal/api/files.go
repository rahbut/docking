package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"

	"github.com/go-chi/chi/v5"
)

const maxUploadBytes = 50 * 1024 * 1024 // 50 MiB upload cap

// ─── Container Files ──────────────────────────────────────────────────────────

func (s *Server) handleGetContainerFiles(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	filePath := r.URL.Query().Get("path")
	if filePath == "" {
		filePath = "/"
	}
	action := r.URL.Query().Get("action")

	switch action {
	case "read":
		fc, err := provider.ReadContainerFile(r.Context(), id, filePath)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, fc)

	case "download":
		rc, filename, size, err := provider.DownloadContainerFile(r.Context(), id, filePath)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		defer rc.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
		if size > 0 {
			w.Header().Set("Content-Length", fmt.Sprintf("%d", size))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, rc)

	default:
		entries, err := provider.ListContainerFiles(r.Context(), id, filePath)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"path":    path.Clean("/" + filePath),
			"entries": entries,
		})
	}
}

func (s *Server) handlePutContainerFiles(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	targetPath, data, err := extractFileUploadOrJSON(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := provider.WriteContainerFile(r.Context(), id, targetPath, data); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, provider.ID(), "container_file", id+":"+targetPath, "write", "ok")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": targetPath, "size": len(data)})
}

func (s *Server) handleDeleteContainerFiles(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	targetPath := r.URL.Query().Get("path")
	if targetPath == "" || targetPath == "/" {
		writeError(w, http.StatusBadRequest, "valid file path is required")
		return
	}
	if err := provider.DeleteContainerFile(r.Context(), id, targetPath); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, provider.ID(), "container_file", id+":"+targetPath, "delete", "ok")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ─── Volume Files ─────────────────────────────────────────────────────────────

func (s *Server) handleGetVolumeFiles(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	name := chi.URLParam(r, "name")
	filePath := r.URL.Query().Get("path")
	if filePath == "" {
		filePath = "/"
	}
	action := r.URL.Query().Get("action")

	switch action {
	case "read":
		fc, err := provider.ReadVolumeFile(r.Context(), name, filePath)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, fc)

	case "download":
		rc, filename, size, err := provider.DownloadVolumeFile(r.Context(), name, filePath)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		defer rc.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
		if size > 0 {
			w.Header().Set("Content-Length", fmt.Sprintf("%d", size))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, rc)

	default:
		entries, err := provider.ListVolumeFiles(r.Context(), name, filePath)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"path":    path.Clean("/" + filePath),
			"entries": entries,
		})
	}
}

func (s *Server) handlePutVolumeFiles(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	name := chi.URLParam(r, "name")
	targetPath, data, err := extractFileUploadOrJSON(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := provider.WriteVolumeFile(r.Context(), name, targetPath, data); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, provider.ID(), "volume_file", name+":"+targetPath, "write", "ok")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": targetPath, "size": len(data)})
}

func (s *Server) handleDeleteVolumeFiles(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	name := chi.URLParam(r, "name")
	targetPath := r.URL.Query().Get("path")
	if targetPath == "" || targetPath == "/" {
		writeError(w, http.StatusBadRequest, "valid file path is required")
		return
	}
	if err := provider.DeleteVolumeFile(r.Context(), name, targetPath); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, provider.ID(), "volume_file", name+":"+targetPath, "delete", "ok")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// extractFileUploadOrJSON accepts either a JSON text-edit body `{ "content": "..." }`
// or a multipart/form-data file upload (`file` field + optional `dir` query param).
func extractFileUploadOrJSON(r *http.Request) (string, []byte, error) {
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
			return "", nil, fmt.Errorf("parse multipart upload: %w", err)
		}
		file, hdr, err := r.FormFile("file")
		if err != nil {
			return "", nil, fmt.Errorf("missing file field: %w", err)
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, maxUploadBytes+1))
		if err != nil {
			return "", nil, err
		}
		if len(data) > maxUploadBytes {
			return "", nil, fmt.Errorf("file exceeds 50 MiB limit")
		}
		dir := r.URL.Query().Get("path")
		if dir == "" {
			dir = "/"
		}
		return path.Join(path.Clean("/"+dir), path.Base(hdr.Filename)), data, nil
	}

	targetPath := r.URL.Query().Get("path")
	if targetPath == "" || targetPath == "/" {
		return "", nil, fmt.Errorf("path query parameter is required")
	}
	var req struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxUploadBytes)).Decode(&req); err != nil {
		return "", nil, fmt.Errorf("invalid request body: %w", err)
	}
	return path.Clean("/" + targetPath), []byte(req.Content), nil
}
