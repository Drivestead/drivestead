-- +goose Up
-- Imports from other apps (Fuelly, LubeLogger). Additive only: no existing
-- table is altered. import_records remembers which rows an import created so
-- the import can be undone; dedupe compares content against current data
-- and needs no stored fingerprint.
CREATE TABLE import_batches (
  id            INTEGER PRIMARY KEY,
  user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  source        TEXT    NOT NULL CHECK (length(source) BETWEEN 1 AND 40),
  file_name     TEXT    NOT NULL CHECK (length(file_name) BETWEEN 1 AND 200),
  file_sha256   TEXT    NOT NULL CHECK (length(file_sha256) = 64),
  fuel_count    INTEGER NOT NULL DEFAULT 0 CHECK (fuel_count >= 0),
  service_count INTEGER NOT NULL DEFAULT 0 CHECK (service_count >= 0),
  upgrade_count INTEGER NOT NULL DEFAULT 0 CHECK (upgrade_count >= 0),
  skipped_count INTEGER NOT NULL DEFAULT 0 CHECK (skipped_count >= 0), -- duplicates
  error_count   INTEGER NOT NULL DEFAULT 0 CHECK (error_count >= 0),
  created_at    INTEGER NOT NULL,
  undone_at     INTEGER,
  UNIQUE (id, user_id)
) STRICT;
CREATE INDEX import_batches_user ON import_batches(user_id, created_at);

CREATE TABLE import_records (
  batch_id  INTEGER NOT NULL,
  user_id   INTEGER NOT NULL,
  entity    TEXT    NOT NULL CHECK (entity IN ('fuel','service','upgrade')),
  entity_id INTEGER NOT NULL,
  PRIMARY KEY (entity, entity_id),
  FOREIGN KEY (batch_id, user_id) REFERENCES import_batches(id, user_id) ON DELETE CASCADE
) STRICT;
CREATE INDEX import_records_batch ON import_records(batch_id);

-- When an imported row is deleted any other way (by hand, or with its
-- vehicle), forget it here too. SQLite can reuse the highest rowid after a
-- delete, so a stale entry could otherwise point at a newer, unrelated row
-- and an undo would delete it.
-- +goose StatementBegin
CREATE TRIGGER import_records_fuel_gone AFTER DELETE ON fuel_logs BEGIN
  DELETE FROM import_records WHERE entity = 'fuel' AND entity_id = old.id;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER import_records_service_gone AFTER DELETE ON service_records BEGIN
  DELETE FROM import_records WHERE entity = 'service' AND entity_id = old.id;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER import_records_upgrade_gone AFTER DELETE ON upgrades BEGIN
  DELETE FROM import_records WHERE entity = 'upgrade' AND entity_id = old.id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER import_records_upgrade_gone;
DROP TRIGGER import_records_service_gone;
DROP TRIGGER import_records_fuel_gone;
DROP TABLE import_records;
DROP TABLE import_batches;
