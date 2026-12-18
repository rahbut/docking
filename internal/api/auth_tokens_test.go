package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rahbut/docking/internal/config"
	"github.com/rahbut/docking/internal/db"
	"github.com/rahbut/docking/internal/docker"
	"github.com/rahbut/docking/internal/operations"
)

func TestAPITokensAndAuditFilter(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	defer store.Close()

	srv := &Server{
		Config:    &config.Config{},
		Store:     store,
		Ops:       operations.NewManager(),
		Providers: map[string]docker.EnvironmentProvider{},
		Hubs:      map[string]*docker.EventHub{},
		Version:   "test",
	}
	handler := srv.Router()

	// Setup admin
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup",
		bytes.NewBufferString(`{"username":"admin","password":"supersecretpassword"}`)))
	require.Equal(t, http.StatusCreated, rec.Code)
	cookie := rec.Result().Cookies()[0]

	// Create personal API token
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/tokens",
		bytes.NewBufferString(`{"name":"homepage-widget","expiresInDays":30}`))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusCreated, rec.Code)

	var created struct {
		Token  string      `json:"token"`
		Record db.APIToken `json:"record"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	assert.Contains(t, created.Token, "dk_")
	assert.Equal(t, "homepage-widget", created.Record.Name)

	// Authenticate using Bearer token (no cookie!)
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+created.Token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"admin"`)

	// Filter audit logs by resourceType=api_token
	req = httptest.NewRequest(http.MethodGet, "/api/v1/audit?resourceType=api_token&q=homepage", nil)
	req.Header.Set("Authorization", "Bearer "+created.Token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"homepage-widget"`)

	// Revoke token
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/auth/tokens/"+created.Record.ID, nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	// Revoked Bearer token is rejected
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+created.Token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestWebAuthnBeginAndRawIPGuard(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	defer store.Close()

	srv := &Server{
		Config:    &config.Config{},
		Store:     store,
		Ops:       operations.NewManager(),
		Providers: map[string]docker.EnvironmentProvider{},
		Hubs:      map[string]*docker.EventHub{},
		Version:   "test",
	}
	handler := srv.Router()

	// Setup admin
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup",
		bytes.NewBufferString(`{"username":"admin","password":"supersecretpassword"}`)))
	require.Equal(t, http.StatusCreated, rec.Code)
	cookie := rec.Result().Cookies()[0]

	// Valid localhost origin starts WebAuthn registration cleanly
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/webauthn/register/begin",
		bytes.NewBufferString(`{"name":"Laptop"}`))
	req.Header.Set("Origin", "http://localhost:5002")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"challengeId"`)

	// Raw IP origin returns clear helpful 400 error
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/webauthn/register/begin",
		bytes.NewBufferString(`{"name":"Laptop"}`))
	req.Header.Set("Origin", "http://192.168.1.50:5002")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "raw IP")
}
