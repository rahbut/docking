package db

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// ─── Personal API Tokens ──────────────────────────────────────────────────────

type APIToken struct {
	ID          string     `json:"id"`
	UserID      int64      `json:"userId"`
	Name        string     `json:"name"`
	TokenPrefix string     `json:"tokenPrefix"`
	TokenHash   string     `json:"-"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	LastUsedAt  *time.Time `json:"lastUsedAt,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
}

func (s *Store) CreateAPIToken(ctx context.Context, tok *APIToken) error {
	var exp any
	if tok.ExpiresAt != nil {
		exp = tok.ExpiresAt.UTC()
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO api_tokens (id, user_id, name, token_prefix, token_hash, expires_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		tok.ID, tok.UserID, tok.Name, tok.TokenPrefix, tok.TokenHash, exp)
	return err
}

func (s *Store) ListAPITokensByUser(ctx context.Context, userID int64) ([]APIToken, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, user_id, name, token_prefix, expires_at, last_used_at, created_at
		FROM api_tokens
		WHERE user_id = ?
		ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]APIToken, 0)
	for rows.Next() {
		var t APIToken
		var exp, last sql.NullTime
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.TokenPrefix, &exp, &last, &t.CreatedAt); err != nil {
			return nil, err
		}
		if exp.Valid {
			v := exp.Time.UTC()
			t.ExpiresAt = &v
		}
		if last.Valid {
			v := last.Time.UTC()
			t.LastUsedAt = &v
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) GetAPITokenWithUser(ctx context.Context, tokenHash string) (*APIToken, *User, error) {
	var t APIToken
	var u User
	var active int
	var exp, last sql.NullTime
	err := s.DB.QueryRowContext(ctx, `
		SELECT t.id, t.user_id, t.name, t.token_prefix, t.token_hash, t.expires_at, t.last_used_at, t.created_at,
		       u.id, u.username, u.password_hash, u.role, u.active, u.created_at
		FROM api_tokens t
		JOIN users u ON u.id = t.user_id
		WHERE t.token_hash = ? AND u.active = 1
		LIMIT 1`, tokenHash).Scan(
		&t.ID, &t.UserID, &t.Name, &t.TokenPrefix, &t.TokenHash, &exp, &last, &t.CreatedAt,
		&u.ID, &u.Username, &u.PasswordHash, &u.Role, &active, &u.CreatedAt,
	)
	if err != nil {
		return nil, nil, err
	}
	u.Active = active == 1
	if exp.Valid {
		v := exp.Time.UTC()
		t.ExpiresAt = &v
		if time.Now().UTC().After(v) {
			return nil, nil, sql.ErrNoRows
		}
	}
	if last.Valid {
		v := last.Time.UTC()
		t.LastUsedAt = &v
	}
	return &t, &u, nil
}

func (s *Store) TouchAPITokenUsed(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = CURRENT_TIMESTAMP WHERE id = ?`, id)
	return err
}

func (s *Store) DeleteAPIToken(ctx context.Context, id string, userID int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM api_tokens WHERE id = ? AND user_id = ?`, id, userID)
	return err
}

// ─── WebAuthn Passkey Credentials ─────────────────────────────────────────────

type PasskeyRecord struct {
	ID             string     `json:"id"`
	UserID         int64      `json:"userId"`
	Name           string     `json:"name"`
	CredentialJSON string     `json:"-"`
	LastUsedAt     *time.Time `json:"lastUsedAt,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
}

func (s *Store) CountPasskeys(ctx context.Context) (int64, error) {
	var n int64
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(id) FROM webauthn_credentials`).Scan(&n)
	return n, err
}

func (s *Store) SavePasskey(ctx context.Context, rec *PasskeyRecord) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO webauthn_credentials (id, user_id, name, credential_json)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			credential_json = excluded.credential_json,
			last_used_at = CURRENT_TIMESTAMP`,
		rec.ID, rec.UserID, rec.Name, rec.CredentialJSON)
	return err
}

func (s *Store) UpdatePasskeyCredential(ctx context.Context, id, credJSON string) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE webauthn_credentials
		SET credential_json = ?, last_used_at = CURRENT_TIMESTAMP
		WHERE id = ?`, credJSON, id)
	return err
}

func (s *Store) ListPasskeysByUser(ctx context.Context, userID int64) ([]PasskeyRecord, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, user_id, name, credential_json, last_used_at, created_at
		FROM webauthn_credentials
		WHERE user_id = ?
		ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]PasskeyRecord, 0)
	for rows.Next() {
		var p PasskeyRecord
		var last sql.NullTime
		if err := rows.Scan(&p.ID, &p.UserID, &p.Name, &p.CredentialJSON, &last, &p.CreatedAt); err != nil {
			return nil, err
		}
		if last.Valid {
			v := last.Time.UTC()
			p.LastUsedAt = &v
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) DeletePasskey(ctx context.Context, id string, userID int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM webauthn_credentials WHERE id = ? AND user_id = ?`, id, userID)
	return err
}

// ─── Filtered Audit Logs ──────────────────────────────────────────────────────

type AuditFilter struct {
	Query         string
	EnvironmentID string
	ResourceType  string
	Outcome       string
	Limit         int
}

func (s *Store) SearchAuditLogs(ctx context.Context, f AuditFilter) ([]AuditLog, error) {
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 150
	}

	var where []string
	var args []any

	if envID := strings.TrimSpace(f.EnvironmentID); envID != "" {
		where = append(where, "environment_id = ?")
		args = append(args, envID)
	}
	if rt := strings.TrimSpace(f.ResourceType); rt != "" {
		where = append(where, "resource_type = ?")
		args = append(args, rt)
	}
	if oc := strings.TrimSpace(f.Outcome); oc != "" {
		where = append(where, "outcome = ?")
		args = append(args, oc)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + q + "%"
		where = append(where, "(actor_username LIKE ? OR environment_id LIKE ? OR resource_type LIKE ? OR resource_id LIKE ? OR action LIKE ? OR ip_address LIKE ?)")
		args = append(args, like, like, like, like, like, like)
	}

	query := `
		SELECT id, created_at, actor_user_id, actor_username, ip_address, environment_id,
		       resource_type, resource_id, action, outcome, metadata
		FROM audit_logs`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]AuditLog, 0)
	for rows.Next() {
		var a AuditLog
		if err := rows.Scan(&a.ID, &a.CreatedAt, &a.ActorUserID, &a.ActorUsername, &a.IPAddress,
			&a.EnvironmentID, &a.ResourceType, &a.ResourceID, &a.Action, &a.Outcome, &a.Metadata); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
