package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/rahbut/docking/internal/auth"
	"github.com/rahbut/docking/internal/db"
)

type ctxKey string

const userCtxKey ctxKey = "docking_user"

func currentUser(ctx context.Context) *db.User {
	u, _ := ctx.Value(userCtxKey).(*db.User)
	return u
}

func (s *Server) isAgentMode() bool {
	return s.Config != nil && strings.TrimSpace(s.Config.AgentToken) != ""
}

func (s *Server) rejectInAgentMode(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.isAgentMode() {
			writeError(w, http.StatusForbidden, "interactive login is disabled in headless agent mode")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := s.authenticateRequest(r)
		if u == nil {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		ctx := context.WithValue(r.Context(), userCtxKey, u)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) authenticateRequest(r *http.Request) *db.User {
	// 1. Bearer token: headless Agent Token OR Personal API Token (`dk_...`)
	if authz := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(authz, "Bearer ") {
		raw := strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))

		// Headless agent mode static token (constant-time compare)
		if s.isAgentMode() {
			expected := strings.TrimSpace(s.Config.AgentToken)
			if len(raw) == len(expected) && subtle.ConstantTimeCompare([]byte(raw), []byte(expected)) == 1 {
				actor := strings.TrimSpace(r.Header.Get("X-Docking-Actor"))
				if actor == "" || len(actor) > 64 {
					actor = "agent"
				}
				return &db.User{
					ID:       0,
					Username: actor,
					Role:     "admin",
					Active:   true,
				}
			}
			// In headless agent mode, reject other tokens/cookies strictly
			return nil
		}

		if strings.HasPrefix(raw, apiTokenPrefix) {
			tok, u, err := s.Store.GetAPITokenWithUser(r.Context(), auth.HashToken(raw))
			if err == nil && u != nil {
				go func(id string) {
					_ = s.Store.TouchAPITokenUsed(context.Background(), id)
				}(tok.ID)
				return u
			}
			return nil
		}
	}

	// Headless agent mode does not allow cookie sessions
	if s.isAgentMode() {
		return nil
	}

	// 2. HTTP-only session cookie
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil || cookie.Value == "" {
		return nil
	}
	tokenHash := auth.HashToken(cookie.Value)
	_, u, err := s.Store.GetSessionWithUser(r.Context(), tokenHash)
	if err != nil {
		return nil
	}
	return u
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	if s.isAgentMode() {
		u := s.authenticateRequest(r)
		writeJSON(w, http.StatusOK, map[string]any{
			"agentMode":     true,
			"needsSetup":    false,
			"authenticated": u != nil,
			"hasPasskeys":   false,
			"user":          u,
		})
		return
	}
	count, err := s.Store.CountUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	passkeyCount, _ := s.Store.CountPasskeys(r.Context())
	u := s.authenticateRequest(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"agentMode":     false,
		"needsSetup":    count == 0,
		"authenticated": u != nil,
		"hasPasskeys":   passkeyCount > 0,
		"user":          u,
	})
}

type credentialsRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	count, err := s.Store.CountUsers(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if count > 0 {
		writeError(w, http.StatusConflict, "initial setup has already been completed")
		return
	}

	var req credentialsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if len(req.Username) < 2 || len(req.Password) < 8 {
		writeError(w, http.StatusBadRequest, "username must be >= 2 chars and password >= 8 chars")
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to hash password")
		return
	}

	user, err := s.Store.CreateUser(ctx, req.Username, hash, "admin")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if err := s.issueSessionCookie(w, r, user); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create session")
		return
	}

	_ = s.Store.InsertAuditLog(ctx, db.AuditLog{
		ActorUserID:   &user.ID,
		ActorUsername: user.Username,
		IPAddress:     clientIP(r),
		ResourceType:  "auth",
		ResourceID:    user.Username,
		Action:        "setup",
		Outcome:       "ok",
	})

	writeJSON(w, http.StatusCreated, map[string]any{"user": user})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req credentialsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.Username = strings.TrimSpace(req.Username)

	user, err := s.Store.GetUserByUsername(ctx, req.Username)
	if err != nil || !auth.VerifyPassword(user.PasswordHash, req.Password) {
		_ = s.Store.InsertAuditLog(ctx, db.AuditLog{
			ActorUsername: req.Username,
			IPAddress:     clientIP(r),
			ResourceType:  "auth",
			Action:        "login",
			Outcome:       "denied",
		})
		writeError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}

	if err := s.issueSessionCookie(w, r, user); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create session")
		return
	}

	_ = s.Store.InsertAuditLog(ctx, db.AuditLog{
		ActorUserID:   &user.ID,
		ActorUsername: user.Username,
		IPAddress:     clientIP(r),
		ResourceType:  "auth",
		ResourceID:    user.Username,
		Action:        "login",
		Outcome:       "ok",
	})

	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookieName); err == nil && cookie.Value != "" {
		_ = s.Store.DeleteSessionByTokenHash(r.Context(), auth.HashToken(cookie.Value))
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.Config.CookieSecure,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"user": currentUser(r.Context())})
}

func (s *Server) issueSessionCookie(w http.ResponseWriter, r *http.Request, user *db.User) error {
	rawToken, err := auth.GenerateToken(32)
	if err != nil {
		return err
	}
	expires := time.Now().UTC().Add(14 * 24 * time.Hour)
	err = s.Store.CreateSession(r.Context(), &db.Session{
		ID:        uuid.NewString(),
		UserID:    user.ID,
		TokenHash: auth.HashToken(rawToken),
		IPAddress: clientIP(r),
		UserAgent: r.UserAgent(),
		ExpiresAt: expires,
	})
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    rawToken,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.Config.CookieSecure || r.TLS != nil,
	})
	return nil
}
