package db

import (
	"context"
	"strings"
	"time"
)

// CVEScanRecord caches a normalized Trivy/Grype vulnerability scan keyed by
// image SHA256 digest.
type CVEScanRecord struct {
	EnvironmentID   string    `json:"environmentId"`
	ImageDigest     string    `json:"imageDigest"`
	ImageRef        string    `json:"imageRef"`
	Scanner         string    `json:"scanner"`
	CriticalCount   int       `json:"criticalCount"`
	HighCount       int       `json:"highCount"`
	MediumCount     int       `json:"mediumCount"`
	LowCount        int       `json:"lowCount"`
	FixableCritical int       `json:"fixableCritical"`
	FixableHigh     int       `json:"fixableHigh"`
	FindingsJSON    string    `json:"-"`
	ScannedAt       time.Time `json:"scannedAt"`
}

func (s *Store) UpsertCVEScan(ctx context.Context, rec CVEScanRecord) error {
	if rec.EnvironmentID == "" {
		rec.EnvironmentID = "local"
	}
	if rec.FindingsJSON == "" {
		rec.FindingsJSON = "[]"
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// If a tag (e.g. ghcr.io/org/app:latest) now points to a new digest, drop
	// superseded scan rows for the same tag so stale CVE counts don't linger.
	if rec.ImageRef != "" && !strings.HasPrefix(rec.ImageRef, "sha256:") {
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM cve_scans
			WHERE environment_id = ? AND image_ref = ? AND image_digest != ?`,
			rec.EnvironmentID, rec.ImageRef, rec.ImageDigest,
		); err != nil {
			return err
		}
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO cve_scans (
			environment_id, image_digest, image_ref, scanner,
			critical_count, high_count, medium_count, low_count,
			fixable_critical, fixable_high, findings_json, scanned_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(environment_id, image_digest) DO UPDATE SET
			image_ref = excluded.image_ref,
			scanner = excluded.scanner,
			critical_count = excluded.critical_count,
			high_count = excluded.high_count,
			medium_count = excluded.medium_count,
			low_count = excluded.low_count,
			fixable_critical = excluded.fixable_critical,
			fixable_high = excluded.fixable_high,
			findings_json = excluded.findings_json,
			scanned_at = CURRENT_TIMESTAMP`,
		rec.EnvironmentID, rec.ImageDigest, rec.ImageRef, rec.Scanner,
		rec.CriticalCount, rec.HighCount, rec.MediumCount, rec.LowCount,
		rec.FixableCritical, rec.FixableHigh, rec.FindingsJSON,
	); err != nil {
		return err
	}

	return tx.Commit()
}

// DeleteCVEScansByDigests removes stale cached scan records for the given digests.
func (s *Store) DeleteCVEScansByDigests(ctx context.Context, envID string, digests []string) error {
	if len(digests) == 0 {
		return nil
	}
	if envID == "" {
		envID = "local"
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `DELETE FROM cve_scans WHERE environment_id = ? AND image_digest = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, d := range digests {
		if _, err := stmt.ExecContext(ctx, envID, d); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) GetCVEScanByDigest(ctx context.Context, envID, digest string) (*CVEScanRecord, error) {
	var r CVEScanRecord
	err := s.DB.QueryRowContext(ctx, `
		SELECT environment_id, image_digest, image_ref, scanner,
		       critical_count, high_count, medium_count, low_count,
		       fixable_critical, fixable_high, findings_json, scanned_at
		FROM cve_scans
		WHERE environment_id = ? AND image_digest = ?
		LIMIT 1`, envID, digest).Scan(
		&r.EnvironmentID, &r.ImageDigest, &r.ImageRef, &r.Scanner,
		&r.CriticalCount, &r.HighCount, &r.MediumCount, &r.LowCount,
		&r.FixableCritical, &r.FixableHigh, &r.FindingsJSON, &r.ScannedAt,
	)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Store) ListCVEScans(ctx context.Context, envID string) ([]CVEScanRecord, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT environment_id, image_digest, image_ref, scanner,
		       critical_count, high_count, medium_count, low_count,
		       fixable_critical, fixable_high, scanned_at
		FROM cve_scans
		WHERE environment_id = ?
		ORDER BY critical_count DESC, high_count DESC, scanned_at DESC`, envID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]CVEScanRecord, 0)
	for rows.Next() {
		var r CVEScanRecord
		if err := rows.Scan(
			&r.EnvironmentID, &r.ImageDigest, &r.ImageRef, &r.Scanner,
			&r.CriticalCount, &r.HighCount, &r.MediumCount, &r.LowCount,
			&r.FixableCritical, &r.FixableHigh, &r.ScannedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
