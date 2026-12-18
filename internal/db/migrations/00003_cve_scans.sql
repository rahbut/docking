-- +goose Up
CREATE TABLE IF NOT EXISTS cve_scans (
    environment_id   TEXT NOT NULL DEFAULT 'local',
    image_digest     TEXT NOT NULL,
    image_ref        TEXT NOT NULL,
    scanner          TEXT NOT NULL,
    critical_count   INTEGER NOT NULL DEFAULT 0,
    high_count       INTEGER NOT NULL DEFAULT 0,
    medium_count     INTEGER NOT NULL DEFAULT 0,
    low_count        INTEGER NOT NULL DEFAULT 0,
    fixable_critical INTEGER NOT NULL DEFAULT 0,
    fixable_high     INTEGER NOT NULL DEFAULT 0,
    findings_json    TEXT NOT NULL DEFAULT '[]',
    scanned_at       DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (environment_id, image_digest)
);
CREATE INDEX IF NOT EXISTS idx_cve_scans_scanned_at ON cve_scans(scanned_at DESC);

-- +goose Down
DROP TABLE IF EXISTS cve_scans;
