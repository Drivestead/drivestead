-- +goose Up
-- Instance metadata (instance_id, created_at). Written by the app, never by users.
CREATE TABLE app_meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
) STRICT;

-- Admin-editable system settings (SMTP, API access, ...). Values are JSON or plain text;
-- secret values are stored encrypted (AES-256-GCM) by the application.
CREATE TABLE system_settings (
  key        TEXT PRIMARY KEY,
  value      TEXT NOT NULL,
  updated_at INTEGER NOT NULL,
  updated_by INTEGER
) STRICT;

-- +goose Down
DROP TABLE system_settings;
DROP TABLE app_meta;
