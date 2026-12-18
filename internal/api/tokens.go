package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/rahbut/docking/internal/auth"
	"github.com/rahbut/docking/internal/db"
)

const apiTokenPrefix = "dk_"

func (s *Server) handleListAPITokens(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r.Context())
	tokens, err := s.Store.ListAPITokensByUser(r.Context(), user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": tokens})
}

func (s *Server) handleCreateAPIToken(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r.Context())
	var req struct {
		Name          string `json:"name"`
		ExpiresInDays int    `json:"expiresInDays"` // 0 = never expires
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "token name is required")
		return
	}

	secret, err := auth.GenerateToken(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate token")
		return
	}
	rawToken := apiTokenPrefix + secret
	displayPrefix := rawToken
	if len(displayPrefix) > 12 {
		displayPrefix = displayPrefix[:12] + "..."
	}

	var expiresAt *time.Time
	if req.ExpiresInDays > 0 {
		exp := time.Now().UTC().Add(time.Duration(req.ExpiresInDays) * 24 * time.Hour)
		expiresAt = &exp
	}

	rec := &db.APIToken{
		ID:          uuid.NewString(),
		UserID:      user.ID,
		Name:        name,
		TokenPrefix: displayPrefix,
		TokenHash:   auth.HashToken(rawToken),
		ExpiresAt:   expiresAt,
		CreatedAt:   time.Now().UTC(),
	}
	if err := s.Store.CreateAPIToken(r.Context(), rec); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.recordAudit(r.Context(), r, "local", "api_token", rec.Name, "create", "ok")
	writeJSON(w, http.StatusCreated, map[string]any{
		"token":  rawToken,
		"record": rec,
	})
}

func (s *Server) handleDeleteAPIToken(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r.Context())
	id := chi.URLParam(r, "id")
	if err := s.Store.DeleteAPIToken(r.Context(), id, user.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, "local", "api_token", id, "revoke", "ok")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
