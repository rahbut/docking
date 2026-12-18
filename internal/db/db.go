// Package db handles SQLite initialization (modernc.org/sqlite, WAL mode),
// embedded goose migrations, and typed persistence queries.
// Setup pattern harvested from dockge/backend/db/db.go.
package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // CGO-free SQLite driver
)

//go:embed migrations/*.sql
var migrations embed.FS

// Store wraps the SQLite database connection and provides typed queries.
type Store struct {
	DB *sql.DB
}

// Open opens (or creates) the SQLite database at dbPath, applies WAL-mode
// pragmas, and runs any outstanding embedded goose migrations.
func Open(dbPath string) (*Store, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("db: create data dir: %w", err)
		}
	}

	sqlDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("db: open: %w", err)
	}

	// SQLite works best with a single writer connection.
	sqlDB.SetMaxOpenConns(1)

	pragmas := []string{
		"PRAGMA foreign_keys = ON",
		"PRAGMA journal_mode = WAL",
		"PRAGMA cache_size = -12000",
		"PRAGMA auto_vacuum = INCREMENTAL",
		"PRAGMA synchronous = NORMAL",
		"PRAGMA busy_timeout = 5000",
	}
	for _, p := range pragmas {
		if _, err := sqlDB.Exec(p); err != nil {
			_ = sqlDB.Close()
			return nil, fmt.Errorf("db: pragma %q: %w", p, err)
		}
	}

	goose.SetBaseFS(migrations)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("sqlite3"); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("db: goose dialect: %w", err)
	}
	if err := goose.Up(sqlDB, "migrations"); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("db: migrations: %w", err)
	}

	return &Store{DB: sqlDB}, nil
}

// Close closes the underlying database.
func (s *Store) Close() error {
	if s == nil || s.DB == nil {
		return nil
	}
	return s.DB.Close()
}

// ─── Settings ─────────────────────────────────────────────────────────────────

type Setting struct {
	Key       string    `json:"key"`
	Value     string    `json:"value"`
	Category  string    `json:"category"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (s *Store) GetSetting(ctx context.Context, key string) (string, error) {
	var val string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&val)
	return val, err
}

func (s *Store) UpsertSetting(ctx context.Context, key, value, category string) error {
	if category == "" {
		category = "general"
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO settings (key, value, category, updated_at)
		VALUES (?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(key) DO UPDATE SET
			value = excluded.value,
			category = excluded.category,
			updated_at = CURRENT_TIMESTAMP`,
		key, value, category)
	return err
}

// ─── Users ────────────────────────────────────────────────────────────────────

type User struct {
	ID           int64     `json:"id"`
	Username     string    `json:"username"`
	PasswordHash string    `json:"-"`
	Role         string    `json:"role"`
	Active       bool      `json:"active"`
	CreatedAt    time.Time `json:"createdAt"`
}

func (s *Store) CountUsers(ctx context.Context) (int64, error) {
	var n int64
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(id) FROM users`).Scan(&n)
	return n, err
}

func (s *Store) CreateUser(ctx context.Context, username, passwordHash, role string) (*User, error) {
	if role == "" {
		role = "admin"
	}
	res, err := s.DB.ExecContext(ctx,
		`INSERT INTO users (username, password_hash, role, active) VALUES (?, ?, ?, 1)`,
		username, passwordHash, role)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.GetUserByID(ctx, id)
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	var u User
	var active int
	err := s.DB.QueryRowContext(ctx,
		`SELECT id, username, password_hash, role, active, created_at FROM users WHERE username = ? AND active = 1 LIMIT 1`,
		username).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &active, &u.CreatedAt)
	if err != nil {
		return nil, err
	}
	u.Active = active == 1
	return &u, nil
}

func (s *Store) GetUserByID(ctx context.Context, id int64) (*User, error) {
	var u User
	var active int
	err := s.DB.QueryRowContext(ctx,
		`SELECT id, username, password_hash, role, active, created_at FROM users WHERE id = ? LIMIT 1`,
		id).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &active, &u.CreatedAt)
	if err != nil {
		return nil, err
	}
	u.Active = active == 1
	return &u, nil
}

func (s *Store) UpdateUserPassword(ctx context.Context, userID int64, passwordHash string) error {
	_, err := s.DB.ExecContext(ctx,
		`UPDATE users SET password_hash = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		passwordHash, userID)
	return err
}

// ─── Sessions ─────────────────────────────────────────────────────────────────

type Session struct {
	ID        string    `json:"id"`
	UserID    int64     `json:"userId"`
	TokenHash string    `json:"-"`
	IPAddress string    `json:"ipAddress"`
	UserAgent string    `json:"userAgent"`
	ExpiresAt time.Time `json:"expiresAt"`
	CreatedAt time.Time `json:"createdAt"`
}

func (s *Store) CreateSession(ctx context.Context, sess *Session) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO sessions (id, user_id, token_hash, ip_address, user_agent, expires_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.UserID, sess.TokenHash, sess.IPAddress, sess.UserAgent, sess.ExpiresAt.UTC())
	return err
}

func (s *Store) GetSessionWithUser(ctx context.Context, tokenHash string) (*Session, *User, error) {
	var sess Session
	var u User
	var active int
	err := s.DB.QueryRowContext(ctx, `
		SELECT s.id, s.user_id, s.token_hash, s.ip_address, s.user_agent, s.expires_at, s.created_at,
		       u.id, u.username, u.password_hash, u.role, u.active, u.created_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND u.active = 1
		LIMIT 1`, tokenHash).Scan(
		&sess.ID, &sess.UserID, &sess.TokenHash, &sess.IPAddress, &sess.UserAgent, &sess.ExpiresAt, &sess.CreatedAt,
		&u.ID, &u.Username, &u.PasswordHash, &u.Role, &active, &u.CreatedAt,
	)
	if err != nil {
		return nil, nil, err
	}
	u.Active = active == 1
	if time.Now().UTC().After(sess.ExpiresAt.UTC()) {
		_ = s.DeleteSessionByTokenHash(ctx, tokenHash)
		return nil, nil, sql.ErrNoRows
	}
	return &sess, &u, nil
}

func (s *Store) DeleteSessionByTokenHash(ctx context.Context, tokenHash string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

func (s *Store) PruneExpiredSessions(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= CURRENT_TIMESTAMP`)
	return err
}

// ─── Environments ─────────────────────────────────────────────────────────────

type Environment struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Kind          string    `json:"kind"` // "local" | "remote"
	Endpoint      string    `json:"endpoint"`
	StacksDir     string    `json:"stacksDir"`
	APIToken      string    `json:"-"`
	HasToken      bool      `json:"hasToken"`
	PublicHost    string    `json:"publicHost"`
	TLSSkipVerify bool      `json:"tlsSkipVerify"`
	IsDefault     bool      `json:"isDefault"`
	CreatedAt     time.Time `json:"createdAt"`
}

func scanEnvironment(row interface{ Scan(dest ...any) error }) (Environment, error) {
	var e Environment
	var isDef, skipTLS int
	err := row.Scan(
		&e.ID, &e.Name, &e.Kind, &e.Endpoint, &e.StacksDir,
		&e.APIToken, &e.PublicHost, &skipTLS, &isDef, &e.CreatedAt,
	)
	if err != nil {
		return e, err
	}
	e.HasToken = e.APIToken != ""
	e.TLSSkipVerify = skipTLS == 1
	e.IsDefault = isDef == 1
	return e, nil
}

func (s *Store) ListEnvironments(ctx context.Context) ([]Environment, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, name, kind, endpoint, stacks_dir, api_token, public_host, tls_skip_verify, is_default, created_at
		FROM environments ORDER BY is_default DESC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Environment, 0)
	for rows.Next() {
		e, err := scanEnvironment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) GetEnvironment(ctx context.Context, id string) (*Environment, error) {
	row := s.DB.QueryRowContext(ctx, `
		SELECT id, name, kind, endpoint, stacks_dir, api_token, public_host, tls_skip_verify, is_default, created_at
		FROM environments WHERE id = ? LIMIT 1`, id)
	e, err := scanEnvironment(row)
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func (s *Store) CreateEnvironment(ctx context.Context, env *Environment) (*Environment, error) {
	if env.Kind == "" {
		env.Kind = "remote"
	}
	if env.StacksDir == "" {
		env.StacksDir = "/opt/stacks"
	}
	skipTLS := 0
	if env.TLSSkipVerify {
		skipTLS = 1
	}
	isDef := 0
	if env.IsDefault {
		isDef = 1
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO environments
			(id, name, kind, endpoint, stacks_dir, api_token, public_host, tls_skip_verify, is_default)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		env.ID, env.Name, env.Kind, env.Endpoint, env.StacksDir,
		env.APIToken, env.PublicHost, skipTLS, isDef)
	if err != nil {
		return nil, err
	}
	return s.GetEnvironment(ctx, env.ID)
}

func (s *Store) UpdateEnvironment(ctx context.Context, env *Environment, updateToken bool) (*Environment, error) {
	skipTLS := 0
	if env.TLSSkipVerify {
		skipTLS = 1
	}
	if updateToken {
		_, err := s.DB.ExecContext(ctx, `
			UPDATE environments
			SET name = ?, endpoint = ?, stacks_dir = ?, api_token = ?, public_host = ?, tls_skip_verify = ?
			WHERE id = ?`,
			env.Name, env.Endpoint, env.StacksDir, env.APIToken, env.PublicHost, skipTLS, env.ID)
		if err != nil {
			return nil, err
		}
	} else {
		_, err := s.DB.ExecContext(ctx, `
			UPDATE environments
			SET name = ?, endpoint = ?, stacks_dir = ?, public_host = ?, tls_skip_verify = ?
			WHERE id = ?`,
			env.Name, env.Endpoint, env.StacksDir, env.PublicHost, skipTLS, env.ID)
		if err != nil {
			return nil, err
		}
	}
	return s.GetEnvironment(ctx, env.ID)
}

func (s *Store) DeleteEnvironment(ctx context.Context, id string) error {
	if id == "local" {
		return fmt.Errorf("cannot delete local environment")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM image_update_cache WHERE environment_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM cve_scans WHERE environment_id = ?`, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM environments WHERE id = ? AND kind != 'local'`, id)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return sql.ErrNoRows
	}
	return tx.Commit()
}

// ─── Image Update Cache ───────────────────────────────────────────────────────

type ImageUpdateRecord struct {
	EnvironmentID   string    `json:"environmentId"`
	StackName       string    `json:"stackName"`
	ServiceName     string    `json:"serviceName"`
	Image           string    `json:"image"`
	LocalDigest     string    `json:"localDigest"`
	RemoteDigest    string    `json:"remoteDigest"`
	UpdateAvailable bool      `json:"updateAvailable"`
	Error           string    `json:"error,omitempty"`
	CheckedAt       time.Time `json:"checkedAt"`
}

func (s *Store) UpsertImageUpdate(ctx context.Context, rec ImageUpdateRecord) error {
	ua := 0
	if rec.UpdateAvailable {
		ua = 1
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO image_update_cache
			(environment_id, stack_name, service_name, image, local_digest, remote_digest, update_available, error, checked_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(environment_id, stack_name, service_name) DO UPDATE SET
			image = excluded.image,
			local_digest = excluded.local_digest,
			remote_digest = excluded.remote_digest,
			update_available = excluded.update_available,
			error = excluded.error,
			checked_at = CURRENT_TIMESTAMP`,
		rec.EnvironmentID, rec.StackName, rec.ServiceName, rec.Image,
		rec.LocalDigest, rec.RemoteDigest, ua, rec.Error)
	return err
}

func (s *Store) DeleteStackImageUpdates(ctx context.Context, envID, stackName string) error {
	_, err := s.DB.ExecContext(ctx,
		`DELETE FROM image_update_cache WHERE environment_id = ? AND stack_name = ?`,
		envID, stackName)
	return err
}

func (s *Store) ReplaceStackImageUpdates(ctx context.Context, envID, stackName string, records []ImageUpdateRecord) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM image_update_cache WHERE environment_id = ? AND stack_name = ?`,
		envID, stackName); err != nil {
		return err
	}

	for _, rec := range records {
		ua := 0
		if rec.UpdateAvailable {
			ua = 1
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO image_update_cache
				(environment_id, stack_name, service_name, image, local_digest, remote_digest, update_available, error, checked_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)`,
			envID, stackName, rec.ServiceName, rec.Image,
			rec.LocalDigest, rec.RemoteDigest, ua, rec.Error); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (s *Store) GetStackImageUpdates(ctx context.Context, envID, stackName string) ([]ImageUpdateRecord, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT environment_id, stack_name, service_name, image, local_digest, remote_digest, update_available, error, checked_at
		FROM image_update_cache
		WHERE environment_id = ? AND stack_name = ?`, envID, stackName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ImageUpdateRecord
	for rows.Next() {
		var r ImageUpdateRecord
		var ua int
		if err := rows.Scan(&r.EnvironmentID, &r.StackName, &r.ServiceName, &r.Image,
			&r.LocalDigest, &r.RemoteDigest, &ua, &r.Error, &r.CheckedAt); err != nil {
			return nil, err
		}
		r.UpdateAvailable = ua == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetAllStackUpdateSummary(ctx context.Context, envID string) (map[string]bool, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT stack_name, MAX(update_available)
		FROM image_update_cache
		WHERE environment_id = ?
		GROUP BY stack_name`, envID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	res := make(map[string]bool)
	for rows.Next() {
		var name string
		var hasUpdate int
		if err := rows.Scan(&name, &hasUpdate); err != nil {
			return nil, err
		}
		res[name] = hasUpdate == 1
	}
	return res, rows.Err()
}

// ─── Audit Logs ───────────────────────────────────────────────────────────────

type AuditLog struct {
	ID            int64     `json:"id"`
	CreatedAt     time.Time `json:"createdAt"`
	ActorUserID   *int64    `json:"actorUserId,omitempty"`
	ActorUsername string    `json:"actorUsername"`
	IPAddress     string    `json:"ipAddress"`
	EnvironmentID string    `json:"environmentId"`
	ResourceType  string    `json:"resourceType"`
	ResourceID    string    `json:"resourceId"`
	Action        string    `json:"action"`
	Outcome       string    `json:"outcome"`
	Metadata      string    `json:"metadata"`
}

func (s *Store) InsertAuditLog(ctx context.Context, entry AuditLog) error {
	if entry.EnvironmentID == "" {
		entry.EnvironmentID = "local"
	}
	if entry.Outcome == "" {
		entry.Outcome = "ok"
	}
	if entry.Metadata == "" {
		entry.Metadata = "{}"
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO audit_logs
			(actor_user_id, actor_username, ip_address, environment_id, resource_type, resource_id, action, outcome, metadata)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ActorUserID, entry.ActorUsername, entry.IPAddress, entry.EnvironmentID,
		entry.ResourceType, entry.ResourceID, entry.Action, entry.Outcome, entry.Metadata)
	return err
}

func (s *Store) ListAuditLogs(ctx context.Context, limit int) ([]AuditLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, created_at, actor_user_id, actor_username, ip_address, environment_id,
		       resource_type, resource_id, action, outcome, metadata
		FROM audit_logs
		ORDER BY id DESC
		LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditLog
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
