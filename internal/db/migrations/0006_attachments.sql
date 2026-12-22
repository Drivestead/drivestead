-- +goose Up
CREATE TABLE attachments (
  id                INTEGER PRIMARY KEY,
  user_id           INTEGER NOT NULL,
  vehicle_id        INTEGER NOT NULL,
  service_record_id INTEGER,
  upgrade_id        INTEGER,
  kind              TEXT NOT NULL CHECK (kind IN ('photo','receipt')),
  storage_key       TEXT NOT NULL UNIQUE,
  mime_type         TEXT NOT NULL CHECK (mime_type IN ('image/jpeg','image/png','application/pdf')),
  original_name     TEXT,
  size_bytes        INTEGER NOT NULL CHECK (size_bytes > 0),
  sha256            TEXT NOT NULL,
  width             INTEGER,
  height            INTEGER,
  has_thumb         INTEGER NOT NULL DEFAULT 0 CHECK (has_thumb IN (0,1)),
  is_cover          INTEGER NOT NULL DEFAULT 0 CHECK (is_cover IN (0,1)),
  created_at        INTEGER NOT NULL,
  FOREIGN KEY (vehicle_id, user_id)           REFERENCES vehicles(id, user_id)           ON DELETE CASCADE,
  FOREIGN KEY (service_record_id, vehicle_id) REFERENCES service_records(id, vehicle_id) ON DELETE CASCADE,
  FOREIGN KEY (upgrade_id, vehicle_id)        REFERENCES upgrades(id, vehicle_id)        ON DELETE CASCADE,
  CHECK (service_record_id IS NULL OR upgrade_id IS NULL),
  CHECK (is_cover = 0 OR (kind = 'photo' AND service_record_id IS NULL AND upgrade_id IS NULL))
) STRICT;
CREATE UNIQUE INDEX attachments_one_cover ON attachments(vehicle_id) WHERE is_cover = 1;
CREATE INDEX attachments_vehicle ON attachments(vehicle_id);
CREATE INDEX attachments_user ON attachments(user_id);
CREATE INDEX attachments_service ON attachments(service_record_id) WHERE service_record_id IS NOT NULL;
CREATE INDEX attachments_upgrade ON attachments(upgrade_id) WHERE upgrade_id IS NOT NULL;

-- +goose Down
DROP TABLE attachments;
