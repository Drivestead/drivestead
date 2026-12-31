-- Issues: a problem noticed on a vehicle, open until it is fixed. Add-only: no
-- existing row is changed; attachments gains one nullable column so that an
-- issue can have photos.

-- +goose Up
CREATE TABLE issues (
  id                INTEGER PRIMARY KEY,
  user_id           INTEGER NOT NULL,               -- vehicle owner
  vehicle_id        INTEGER NOT NULL,
  title             TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 120),
  notes             TEXT,
  priority          TEXT NOT NULL DEFAULT 'normal' CHECK (priority IN ('low','normal','high')),
  noticed_on        TEXT NOT NULL CHECK (date(noticed_on) = noticed_on),
  odometer          INTEGER CHECK (odometer >= 0),
  -- NULL while the issue is open.
  fixed_on          TEXT CHECK (fixed_on IS NULL OR date(fixed_on) = fixed_on),
  -- The service that fixed it, if any. Deleting that record keeps the issue fixed.
  service_record_id INTEGER REFERENCES service_records(id) ON DELETE SET NULL,
  -- Who entered it, for per-vehicle sharing. NULL = the owner.
  created_by        INTEGER REFERENCES users(id) ON DELETE SET NULL,
  created_at        INTEGER NOT NULL,
  updated_at        INTEGER NOT NULL,
  CHECK (service_record_id IS NULL OR fixed_on IS NOT NULL),
  FOREIGN KEY (vehicle_id, user_id) REFERENCES vehicles(id, user_id) ON DELETE CASCADE
) STRICT;
CREATE INDEX issues_vehicle ON issues(vehicle_id);
CREATE INDEX issues_service ON issues(service_record_id) WHERE service_record_id IS NOT NULL;

-- +goose StatementBegin
CREATE TRIGGER issues_service_record_id_insert BEFORE INSERT ON issues
WHEN NEW.service_record_id IS NOT NULL
BEGIN
  SELECT RAISE(ABORT, 'issues service_record_id is on another vehicle')
  WHERE NOT EXISTS (SELECT 1 FROM service_records x WHERE x.id = NEW.service_record_id AND x.vehicle_id = NEW.vehicle_id);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER issues_service_record_id_update BEFORE UPDATE OF service_record_id, vehicle_id ON issues
WHEN NEW.service_record_id IS NOT NULL
BEGIN
  SELECT RAISE(ABORT, 'issues service_record_id is on another vehicle')
  WHERE NOT EXISTS (SELECT 1 FROM service_records x WHERE x.id = NEW.service_record_id AND x.vehicle_id = NEW.vehicle_id);
END;
-- +goose StatementEnd

ALTER TABLE attachments ADD COLUMN issue_id INTEGER REFERENCES issues(id) ON DELETE CASCADE;
CREATE INDEX attachments_issue ON attachments(issue_id) WHERE issue_id IS NOT NULL;

-- As for expense_id (migration 0012): same owner, same vehicle, one parent
-- record, never a cover photo.
-- +goose StatementBegin
CREATE TRIGGER attachments_issue_insert BEFORE INSERT ON attachments
WHEN NEW.issue_id IS NOT NULL
BEGIN
  SELECT RAISE(ABORT, 'attachment issue_id invalid')
  WHERE NEW.service_record_id IS NOT NULL OR NEW.upgrade_id IS NOT NULL OR NEW.expense_id IS NOT NULL
     OR NEW.fuel_log_id IS NOT NULL OR NEW.is_cover = 1
     OR NOT EXISTS (SELECT 1 FROM issues i
                    WHERE i.id = NEW.issue_id AND i.vehicle_id = NEW.vehicle_id AND i.user_id = NEW.user_id);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER attachments_issue_update
BEFORE UPDATE OF issue_id, vehicle_id, user_id, service_record_id, upgrade_id, expense_id, fuel_log_id, is_cover ON attachments
WHEN NEW.issue_id IS NOT NULL
BEGIN
  SELECT RAISE(ABORT, 'attachment issue_id invalid')
  WHERE NEW.service_record_id IS NOT NULL OR NEW.upgrade_id IS NOT NULL OR NEW.expense_id IS NOT NULL
     OR NEW.fuel_log_id IS NOT NULL OR NEW.is_cover = 1
     OR NOT EXISTS (SELECT 1 FROM issues i
                    WHERE i.id = NEW.issue_id AND i.vehicle_id = NEW.vehicle_id AND i.user_id = NEW.user_id);
END;
-- +goose StatementEnd

-- +goose Down
-- Down migrations are never run in production (upgrades are forward-only).
-- attachments keeps a now-unused issue_id column (see 0012).
DROP TRIGGER attachments_issue_update;
DROP TRIGGER attachments_issue_insert;
DROP INDEX attachments_issue;
DROP TABLE issues;
