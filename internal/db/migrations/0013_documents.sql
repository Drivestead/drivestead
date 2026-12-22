-- +goose Up
-- Vehicle documents (registration, insurance card, inspection, ...) with an
-- optional expiry date that feeds the reminder emails. Add-only: no existing
-- table is touched.
--
-- user_id is always the vehicle owner (the composite FK enforces it), so a
-- future per-vehicle sharing grant only changes who may read, not the rows.
CREATE TABLE documents (
  id                  INTEGER PRIMARY KEY,
  user_id             INTEGER NOT NULL,
  vehicle_id          INTEGER NOT NULL,
  doc_type            TEXT NOT NULL CHECK (doc_type IN ('registration','insurance','inspection','emissions','title','warranty','other')),
  label               TEXT CHECK (label IS NULL OR length(label) BETWEEN 1 AND 120),
  number              TEXT CHECK (number IS NULL OR length(number) BETWEEN 1 AND 80),
  issuer              TEXT CHECK (issuer IS NULL OR length(issuer) BETWEEN 1 AND 120),
  issued_on           TEXT CHECK (issued_on IS NULL OR date(issued_on) = issued_on),
  expires_on          TEXT CHECK (expires_on IS NULL OR date(expires_on) = expires_on),
  remind_days         INTEGER CHECK (remind_days IS NULL OR remind_days BETWEEN 1 AND 365),
  notes               TEXT,
  last_notified_state TEXT CHECK (last_notified_state IN ('upcoming','due','overdue')),
  last_notified_at    INTEGER,
  created_at          INTEGER NOT NULL,
  updated_at          INTEGER NOT NULL,
  CHECK (issued_on IS NULL OR expires_on IS NULL OR issued_on <= expires_on),
  UNIQUE (id, user_id),
  FOREIGN KEY (vehicle_id, user_id) REFERENCES vehicles(id, user_id) ON DELETE CASCADE
) STRICT;
CREATE INDEX documents_vehicle ON documents(vehicle_id);
CREATE INDEX documents_user_expiry ON documents(user_id, expires_on) WHERE expires_on IS NOT NULL;

-- Files (photo or PDF) of a document: front and back of a card, or pages.
-- Stored in the same uploads folder and layout as attachments, so backups
-- and restores carry them with no format change.
CREATE TABLE document_files (
  id            INTEGER PRIMARY KEY,
  document_id   INTEGER NOT NULL,
  user_id       INTEGER NOT NULL,
  storage_key   TEXT NOT NULL UNIQUE,
  mime_type     TEXT NOT NULL CHECK (mime_type IN ('image/jpeg','image/png','application/pdf')),
  original_name TEXT,
  size_bytes    INTEGER NOT NULL CHECK (size_bytes > 0),
  sha256        TEXT NOT NULL,
  width         INTEGER,
  height        INTEGER,
  has_thumb     INTEGER NOT NULL DEFAULT 0 CHECK (has_thumb IN (0,1)),
  created_at    INTEGER NOT NULL,
  FOREIGN KEY (document_id, user_id) REFERENCES documents(id, user_id) ON DELETE CASCADE
) STRICT;
CREATE INDEX document_files_document ON document_files(document_id);
CREATE INDEX document_files_user ON document_files(user_id);

-- +goose Down
DROP TABLE document_files;
DROP TABLE documents;
