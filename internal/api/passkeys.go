package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"

	"github.com/rahbut/docking/internal/db"
)

// webauthnUser adapts db.User + stored credentials to webauthn.User.
type webauthnUser struct {
	user  *db.User
	creds []webauthn.Credential
}

func (u *webauthnUser) WebAuthnID() []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, uint64(u.user.ID))
	return b
}

func (u *webauthnUser) WebAuthnName() string        { return u.user.Username }
func (u *webauthnUser) WebAuthnDisplayName() string { return u.user.Username }
func (u *webauthnUser) WebAuthnCredentials() []webauthn.Credential {
	return u.creds
}

type pendingChallenge struct {
	session   *webauthn.SessionData
	userID    int64
	passkeyName string
	expiresAt time.Time
}

// webauthnChallengeStore holds short-lived (5 min) WebAuthn ceremonies in memory.
type webauthnChallengeStore struct {
	mu    sync.Mutex
	items map[string]pendingChallenge
}

var challenges = &webauthnChallengeStore{
	items: make(map[string]pendingChallenge),
}

func (c *webauthnChallengeStore) put(ch pendingChallenge) string {
	id := uuid.NewString()
	now := time.Now()
	c.mu.Lock()
	for k, v := range c.items {
		if now.After(v.expiresAt) {
			delete(c.items, k)
		}
	}
	c.items[id] = ch
	c.mu.Unlock()
	return id
}

func (c *webauthnChallengeStore) take(id string) (pendingChallenge, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch, ok := c.items[id]
	if !ok {
		return pendingChallenge{}, false
	}
	delete(c.items, id)
	if time.Now().After(ch.expiresAt) {
		return pendingChallenge{}, false
	}
	return ch, true
}

// buildWebAuthn derives the RPID and Origins from env config or the incoming
// request so Passkeys work seamlessly on localhost or behind any HTTPS reverse proxy.
func (s *Server) buildWebAuthn(r *http.Request) (*webauthn.WebAuthn, error) {
	rpID := strings.TrimSpace(s.Config.WebAuthnRPID)
	origins := s.Config.WebAuthnOrigins

	reqOrigin := strings.TrimSpace(r.Header.Get("Origin"))
	if reqOrigin == "" {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		host := r.Header.Get("X-Forwarded-Host")
		if host == "" {
			host = r.Host
		}
		if host != "" {
			reqOrigin = scheme + "://" + host
		}
	}

	if rpID == "" && reqOrigin != "" {
		if u, err := url.Parse(reqOrigin); err == nil {
			host := u.Hostname()
			if net.ParseIP(host) != nil {
				return nil, fmt.Errorf("passkeys require a domain name or localhost (WebAuthn cannot bind to raw IP %q)", host)
			}
			rpID = host
		}
	}
	if rpID == "" {
		rpID = "localhost"
	}

	if len(origins) == 0 && reqOrigin != "" {
		origins = []string{reqOrigin}
	}
	if len(origins) == 0 {
		origins = []string{"http://localhost:5002"}
	}

	return webauthn.New(&webauthn.Config{
		RPDisplayName: "Docking",
		RPID:          rpID,
		RPOrigins:     origins,
	})
}

func (s *Server) loadWebAuthnUser(ctx context.Context, user *db.User) (*webauthnUser, error) {
	recs, err := s.Store.ListPasskeysByUser(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	creds := make([]webauthn.Credential, 0, len(recs))
	for _, rec := range recs {
		var c webauthn.Credential
		if json.Unmarshal([]byte(rec.CredentialJSON), &c) == nil {
			creds = append(creds, c)
		}
	}
	return &webauthnUser{user: user, creds: creds}, nil
}

// ─── Passkey Management Handlers ──────────────────────────────────────────────

func (s *Server) handleListPasskeys(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r.Context())
	creds, err := s.Store.ListPasskeysByUser(r.Context(), user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"passkeys": creds})
}

func (s *Server) handleDeletePasskey(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r.Context())
	id := chi.URLParam(r, "id")
	if err := s.Store.DeletePasskey(r.Context(), id, user.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, "local", "passkey", id, "delete", "ok")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ─── Passkey Registration Ceremony ────────────────────────────────────────────

func (s *Server) handleWebAuthnRegisterBegin(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r.Context())
	wa, err := s.buildWebAuthn(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var req struct {
		Name string `json:"name"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	passkeyName := strings.TrimSpace(req.Name)
	if passkeyName == "" {
		passkeyName = "Passkey"
	}

	waUser, err := s.loadWebAuthnUser(r.Context(), user)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	exclude := make([]protocol.CredentialDescriptor, 0, len(waUser.creds))
	for _, c := range waUser.creds {
		exclude = append(exclude, c.Descriptor())
	}

	creation, session, err := wa.BeginRegistration(
		waUser,
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementPreferred),
		webauthn.WithExclusions(exclude),
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	challengeID := challenges.put(pendingChallenge{
		session:     session,
		userID:      user.ID,
		passkeyName: passkeyName,
		expiresAt:   time.Now().Add(5 * time.Minute),
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"challengeId": challengeID,
		"options":     creation,
	})
}

func (s *Server) handleWebAuthnRegisterFinish(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r.Context())
	wa, err := s.buildWebAuthn(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var envelope struct {
		ChallengeID string          `json:"challengeId"`
		Name        string          `json:"name"`
		Response    json.RawMessage `json:"response"`
	}
	if err := json.NewDecoder(r.Body).Decode(&envelope); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	ch, ok := challenges.take(envelope.ChallengeID)
	if !ok || ch.userID != user.ID {
		writeError(w, http.StatusBadRequest, "registration challenge expired or invalid")
		return
	}

	waUser, err := s.loadWebAuthnUser(r.Context(), user)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	parsed, err := protocol.ParseCredentialCreationResponseBytes(envelope.Response)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("parse attestation: %v", err))
		return
	}

	cred, err := wa.CreateCredential(waUser, *ch.session, parsed)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("verify passkey: %v", err))
		return
	}

	credJSON, err := json.Marshal(cred)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	name := strings.TrimSpace(envelope.Name)
	if name == "" {
		name = ch.passkeyName
	}

	rec := &db.PasskeyRecord{
		ID:             base64.RawURLEncoding.EncodeToString(cred.ID),
		UserID:         user.ID,
		Name:           name,
		CredentialJSON: string(credJSON),
		CreatedAt:      time.Now().UTC(),
	}
	if err := s.Store.SavePasskey(r.Context(), rec); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.recordAudit(r.Context(), r, "local", "passkey", rec.Name, "register", "ok")
	writeJSON(w, http.StatusCreated, map[string]any{"passkey": rec})
}

// ─── Passkey Passwordless Login Ceremony ──────────────────────────────────────

func (s *Server) handleWebAuthnLoginBegin(w http.ResponseWriter, r *http.Request) {
	wa, err := s.buildWebAuthn(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	assertion, session, err := wa.BeginDiscoverableLogin()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	challengeID := challenges.put(pendingChallenge{
		session:   session,
		expiresAt: time.Now().Add(5 * time.Minute),
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"challengeId": challengeID,
		"options":     assertion,
	})
}

func (s *Server) handleWebAuthnLoginFinish(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wa, err := s.buildWebAuthn(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var envelope struct {
		ChallengeID string          `json:"challengeId"`
		Response    json.RawMessage `json:"response"`
	}
	if err := json.NewDecoder(r.Body).Decode(&envelope); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	ch, ok := challenges.take(envelope.ChallengeID)
	if !ok {
		writeError(w, http.StatusBadRequest, "login challenge expired or invalid")
		return
	}

	parsed, err := protocol.ParseCredentialRequestResponseBytes(envelope.Response)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("parse assertion: %v", err))
		return
	}

	var matchedUser *db.User
	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		if len(userHandle) != 8 {
			return nil, fmt.Errorf("invalid user handle")
		}
		uid := int64(binary.BigEndian.Uint64(userHandle))
		u, err := s.Store.GetUserByID(ctx, uid)
		if err != nil || !u.Active {
			return nil, fmt.Errorf("user not found")
		}
		waUser, err := s.loadWebAuthnUser(ctx, u)
		if err != nil {
			return nil, err
		}
		for _, c := range waUser.creds {
			if bytes.Equal(c.ID, rawID) {
				matchedUser = u
				return waUser, nil
			}
		}
		return nil, fmt.Errorf("credential not registered")
	}

	_, cred, err := wa.ValidatePasskeyLogin(handler, *ch.session, parsed)
	if err != nil || matchedUser == nil {
		_ = s.Store.InsertAuditLog(ctx, db.AuditLog{
			IPAddress:    clientIP(r),
			ResourceType: "auth",
			Action:       "passkey_login",
			Outcome:      "denied",
		})
		writeError(w, http.StatusUnauthorized, "passkey verification failed")
		return
	}

	// Persist updated sign count & last_used_at
	if cred != nil {
		if updatedJSON, err := json.Marshal(cred); err == nil {
			credID := base64.RawURLEncoding.EncodeToString(cred.ID)
			_ = s.Store.UpdatePasskeyCredential(ctx, credID, string(updatedJSON))
		}
	}

	if err := s.issueSessionCookie(w, r, matchedUser); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create session")
		return
	}

	_ = s.Store.InsertAuditLog(ctx, db.AuditLog{
		ActorUserID:   &matchedUser.ID,
		ActorUsername: matchedUser.Username,
		IPAddress:     clientIP(r),
		ResourceType:  "auth",
		ResourceID:    matchedUser.Username,
		Action:        "passkey_login",
		Outcome:       "ok",
	})

	writeJSON(w, http.StatusOK, map[string]any{"user": matchedUser})
}
