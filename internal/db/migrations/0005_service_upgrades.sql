-- +goose Up
CREATE TABLE service_types (
  id          INTEGER PRIMARY KEY,
  user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name        TEXT NOT NULL COLLATE NOCASE CHECK (length(name) BETWEEN 1 AND 80),
  archived_at INTEGER,
  UNIQUE (user_id, name),
  UNIQUE (id, user_id)
) STRICT;

CREATE TABLE service_records (
  id              INTEGER PRIMARY KEY,
  user_id         INTEGER NOT NULL,
  vehicle_id      INTEGER NOT NULL,
  service_type_id INTEGER NOT NULL,
  service_date    TEXT NOT NULL CHECK (date(service_date) = service_date),
  odometer        INTEGER CHECK (odometer >= 0),
  performed_by    TEXT NOT NULL CHECK (performed_by IN ('diy','shop')),
  shop_name       TEXT,
  cost_cents      INTEGER NOT NULL DEFAULT 0 CHECK (cost_cents >= 0),
  notes           TEXT,
  created_at      INTEGER NOT NULL,
  updated_at      INTEGER NOT NULL,
  UNIQUE (id, user_id),
  UNIQUE (id, vehicle_id),
  FOREIGN KEY (vehicle_id, user_id)      REFERENCES vehicles(id, user_id)      ON DELETE CASCADE,
  FOREIGN KEY (service_type_id, user_id) REFERENCES service_types(id, user_id) ON DELETE RESTRICT
) STRICT;
CREATE INDEX service_records_vehicle ON service_records(vehicle_id, service_date);

CREATE TABLE service_parts (
  id                INTEGER PRIMARY KEY,
  user_id           INTEGER NOT NULL,
  service_record_id INTEGER NOT NULL,
  name              TEXT NOT NULL,
  brand             TEXT,
  part_number       TEXT,
  quantity          INTEGER NOT NULL DEFAULT 1 CHECK (quantity > 0),
  unit_cost_cents   INTEGER CHECK (unit_cost_cents >= 0),
  FOREIGN KEY (service_record_id, user_id) REFERENCES service_records(id, user_id) ON DELETE CASCADE
) STRICT;
CREATE INDEX service_parts_record ON service_parts(service_record_id);

CREATE TABLE upgrades (
  id               INTEGER PRIMARY KEY,
  user_id          INTEGER NOT NULL,
  vehicle_id       INTEGER NOT NULL,
  category         TEXT NOT NULL,
  name             TEXT NOT NULL,
  brand            TEXT,
  part_number      TEXT,
  cost_cents       INTEGER CHECK (cost_cents >= 0),
  status           TEXT NOT NULL CHECK (status IN ('planned','installed','removed')),
  install_date     TEXT CHECK (install_date IS NULL OR date(install_date) = install_date),
  install_odometer INTEGER CHECK (install_odometer >= 0),
  removed_date     TEXT CHECK (removed_date IS NULL OR date(removed_date) = removed_date),
  removed_odometer INTEGER CHECK (removed_odometer >= 0),
  notes            TEXT,
  created_at       INTEGER NOT NULL,
  updated_at       INTEGER NOT NULL,
  UNIQUE (id, vehicle_id),
  FOREIGN KEY (vehicle_id, user_id) REFERENCES vehicles(id, user_id) ON DELETE CASCADE
) STRICT;
CREATE INDEX upgrades_vehicle ON upgrades(vehicle_id, status);

-- +goose Down
DROP TABLE upgrades;
DROP TABLE service_parts;
DROP TABLE service_records;
DROP TABLE service_types;
