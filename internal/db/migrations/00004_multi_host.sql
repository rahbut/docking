-- +goose Up
ALTER TABLE environments ADD COLUMN api_token TEXT NOT NULL DEFAULT '';
ALTER TABLE environments ADD COLUMN public_host TEXT NOT NULL DEFAULT '';
ALTER TABLE environments ADD COLUMN tls_skip_verify INTEGER NOT NULL DEFAULT 0;

-- +goose Down
-- SQLite down-migration for column drops (SQLite 3.35+)
ALTER TABLE environments DROP COLUMN tls_skip_verify;
ALTER TABLE environments DROP COLUMN public_host;
ALTER TABLE environments DROP COLUMN api_token;
