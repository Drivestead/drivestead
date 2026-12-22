-- +goose Up
-- Per-vehicle sharing. Additive only: new tables, a view and nullable columns.
-- No existing row is deleted or rewritten except the created_by backfill below.

-- How much of other users' vehicles a user can reach. No row = own vehicles
-- only (the default, deny by default). Only an admin can write this.
CREATE TABLE vehicle_access_policies (
  user_id    INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  mode       TEXT NOT NULL CHECK (mode IN ('all','specific')),
  all_level  TEXT CHECK (all_level IN ('view','log')),
  updated_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
  updated_at INTEGER NOT NULL,
  CHECK ((mode = 'all' AND all_level IS NOT NULL) OR (mode = 'specific' AND all_level IS NULL))
) STRICT;

-- Individual vehicle grants, used when the user's policy mode is 'specific'.
CREATE TABLE vehicle_grants (
  vehicle_id INTEGER NOT NULL REFERENCES vehicles(id) ON DELETE CASCADE,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  level      TEXT NOT NULL CHECK (level IN ('view','log')),
  granted_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (vehicle_id, user_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX vehicle_grants_user ON vehicle_grants(user_id);

-- The single source of truth for "who can reach which vehicle, at what
-- level". Every access check and every cross-vehicle list goes through it.
-- A user never appears twice for one vehicle: owners are excluded from the
-- grant and all-vehicles branches, and a policy has exactly one mode.
CREATE VIEW vehicle_access AS
  SELECT v.id AS vehicle_id, v.user_id AS user_id, 'owner' AS level
    FROM vehicles v
  UNION ALL
  SELECT g.vehicle_id, g.user_id, g.level
    FROM vehicle_grants g
    JOIN vehicle_access_policies p ON p.user_id = g.user_id AND p.mode = 'specific'
    JOIN vehicles v ON v.id = g.vehicle_id AND v.user_id <> g.user_id
  UNION ALL
  SELECT v.id, p.user_id, p.all_level
    FROM vehicle_access_policies p
    JOIN vehicles v ON v.user_id <> p.user_id
   WHERE p.mode = 'all';

-- Who logged each record. user_id stays the vehicle owner (the composite
-- foreign keys require it); created_by is the person who entered it.
-- NULL means the owner (rows written before this migration are backfilled;
-- a deleted user's rows fall back to NULL).
ALTER TABLE fuel_logs       ADD COLUMN created_by INTEGER REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE service_records ADD COLUMN created_by INTEGER REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE upgrades        ADD COLUMN created_by INTEGER REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE reminders       ADD COLUMN created_by INTEGER REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE attachments     ADD COLUMN created_by INTEGER REFERENCES users(id) ON DELETE SET NULL;

UPDATE fuel_logs       SET created_by = user_id WHERE created_by IS NULL;
UPDATE service_records SET created_by = user_id WHERE created_by IS NULL;
UPDATE upgrades        SET created_by = user_id WHERE created_by IS NULL;
UPDATE reminders       SET created_by = user_id WHERE created_by IS NULL;
UPDATE attachments     SET created_by = user_id WHERE created_by IS NULL;

CREATE INDEX fuel_logs_created_by ON fuel_logs(created_by, created_at);

-- +goose Down
-- The created_by columns stay: SQLite cannot drop a column that carries a
-- foreign key, and they are harmless to older code (nullable, unused).
DROP INDEX fuel_logs_created_by;
DROP VIEW vehicle_access;
DROP TABLE vehicle_grants;
DROP TABLE vehicle_access_policies;
