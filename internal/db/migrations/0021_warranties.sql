-- Warranties on a vehicle, a service record or an upgrade, ending on a date,
-- an odometer reading, or whichever comes first. Add-only: no existing table
-- is touched.
--
-- user_id is always the vehicle owner. The composite keys keep a warranty on
-- the same vehicle as the record it covers, and remove it with that record.

-- +goose Up
CREATE TABLE warranties (
  id                   INTEGER PRIMARY KEY,
  user_id              INTEGER NOT NULL,
  vehicle_id           INTEGER NOT NULL,
  service_record_id    INTEGER,
  upgrade_id           INTEGER,
  name                 TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
  end_date             TEXT CHECK (end_date IS NULL OR date(end_date) = end_date),
  end_odometer         INTEGER CHECK (end_odometer >= 0),
  notes                TEXT,
  push_notified_state  TEXT CHECK (push_notified_state IN ('upcoming','due','overdue')),
  email_notified_state TEXT CHECK (email_notified_state IN ('upcoming','due','overdue')),
  created_at           INTEGER NOT NULL,
  updated_at           INTEGER NOT NULL,
  CHECK (end_date IS NOT NULL OR end_odometer IS NOT NULL),
  CHECK (service_record_id IS NULL OR upgrade_id IS NULL),
  FOREIGN KEY (vehicle_id, user_id)           REFERENCES vehicles(id, user_id)           ON DELETE CASCADE,
  FOREIGN KEY (service_record_id, vehicle_id) REFERENCES service_records(id, vehicle_id) ON DELETE CASCADE,
  FOREIGN KEY (upgrade_id, vehicle_id)        REFERENCES upgrades(id, vehicle_id)        ON DELETE CASCADE
) STRICT;
CREATE INDEX warranties_vehicle ON warranties(vehicle_id);
CREATE INDEX warranties_service ON warranties(service_record_id) WHERE service_record_id IS NOT NULL;
CREATE INDEX warranties_upgrade ON warranties(upgrade_id) WHERE upgrade_id IS NOT NULL;

-- +goose Down
DROP TABLE warranties;
