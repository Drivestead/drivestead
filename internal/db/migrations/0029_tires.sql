-- Tires and the wheels they are on. Add-only: no existing table or row is
-- changed. Money stays in the service record a tire is linked to (price_cents
-- only says how that record is shared out), and a wheel's cost stays with its
-- upgrade, so nothing is counted twice.

-- +goose Up
CREATE TABLE tire_sets (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL,                     -- vehicle owner
  vehicle_id INTEGER NOT NULL,
  name       TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
  kind       TEXT CHECK (kind IN ('all_season','summer','winter','all_terrain','other')),
  stored_at  TEXT,
  notes      TEXT,
  -- Who entered it, for per-vehicle sharing. NULL = the owner.
  created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  UNIQUE (id, vehicle_id),
  FOREIGN KEY (vehicle_id, user_id) REFERENCES vehicles(id, user_id) ON DELETE CASCADE
) STRICT;
CREATE INDEX tire_sets_vehicle ON tire_sets(vehicle_id);

-- One row per kind of wheel; staggered wheels are two.
CREATE TABLE wheels (
  id                  INTEGER PRIMARY KEY,
  user_id             INTEGER NOT NULL,
  vehicle_id          INTEGER NOT NULL,
  brand               TEXT,
  model               TEXT,
  diameter_hundredths INTEGER CHECK (diameter_hundredths > 0),  -- of an inch
  width_hundredths    INTEGER CHECK (width_hundredths > 0),
  offset_mm           INTEGER CHECK (offset_mm BETWEEN -200 AND 200),
  bolt_pattern        TEXT,
  finish              TEXT,
  upgrade_id          INTEGER REFERENCES upgrades(id) ON DELETE SET NULL,
  created_by          INTEGER REFERENCES users(id) ON DELETE SET NULL,
  created_at          INTEGER NOT NULL,
  updated_at          INTEGER NOT NULL,
  CHECK (brand IS NOT NULL OR model IS NOT NULL),
  FOREIGN KEY (vehicle_id, user_id) REFERENCES vehicles(id, user_id) ON DELETE CASCADE
) STRICT;
CREATE INDEX wheels_vehicle ON wheels(vehicle_id);
CREATE INDEX wheels_upgrade ON wheels(upgrade_id) WHERE upgrade_id IS NOT NULL;

CREATE TABLE tires (
  id                   INTEGER PRIMARY KEY,
  vehicle_id           INTEGER NOT NULL,
  set_id               INTEGER NOT NULL,
  brand                TEXT NOT NULL,
  model                TEXT,
  size                 TEXT NOT NULL,
  -- Week and year off the sidewall, as printed: '4826'.
  date_code            TEXT CHECK (date_code GLOB '[0-5][0-9][0-9][0-9]' AND substr(date_code, 1, 2) BETWEEN '01' AND '53'),
  directional          INTEGER NOT NULL DEFAULT 0 CHECK (directional IN (0,1)),
  -- Tread in thousandths of a millimeter.
  new_depth_um         INTEGER CHECK (new_depth_um > 0),
  replace_at_um        INTEGER NOT NULL DEFAULT 3175 CHECK (replace_at_um >= 0),
  age_check_years      INTEGER NOT NULL DEFAULT 6 CHECK (age_check_years BETWEEN 1 AND 20),
  wheel_id             INTEGER REFERENCES wheels(id) ON DELETE SET NULL,
  bought_service_id    INTEGER REFERENCES service_records(id) ON DELETE SET NULL,
  -- This tire's part of that record. NULL = an even share of what is left.
  price_cents          INTEGER CHECK (price_cents >= 0),
  retired_on           TEXT CHECK (date(retired_on) = retired_on),
  -- What was last sent about it. 'overdue' = worn, sent after the age notice.
  push_notified_state  TEXT CHECK (push_notified_state IN ('upcoming','due','overdue')),
  email_notified_state TEXT CHECK (email_notified_state IN ('upcoming','due','overdue')),
  UNIQUE (id, vehicle_id),
  FOREIGN KEY (set_id, vehicle_id) REFERENCES tire_sets(id, vehicle_id) ON DELETE CASCADE
) STRICT;
CREATE INDEX tires_vehicle ON tires(vehicle_id);
CREATE INDEX tires_set ON tires(set_id);
CREATE INDEX tires_wheel ON tires(wheel_id) WHERE wheel_id IS NOT NULL;
CREATE INDEX tires_service ON tires(bought_service_id) WHERE bought_service_id IS NOT NULL;

-- Where a tire has been, and from when to when. Rotating ends one row and
-- starts the next.
CREATE TABLE tire_fits (
  id                INTEGER PRIMARY KEY,
  vehicle_id        INTEGER NOT NULL,
  tire_id           INTEGER NOT NULL,
  position          TEXT NOT NULL CHECK (length(position) BETWEEN 1 AND 24), -- the app checks the names
  on_date           TEXT NOT NULL CHECK (date(on_date) = on_date),
  on_odometer       INTEGER NOT NULL CHECK (on_odometer >= 0),
  off_date          TEXT CHECK (date(off_date) = off_date),
  off_odometer      INTEGER CHECK (off_odometer >= on_odometer),
  service_record_id INTEGER REFERENCES service_records(id) ON DELETE SET NULL,
  created_by        INTEGER REFERENCES users(id) ON DELETE SET NULL,
  CHECK ((off_date IS NULL) = (off_odometer IS NULL)),
  FOREIGN KEY (tire_id, vehicle_id) REFERENCES tires(id, vehicle_id) ON DELETE CASCADE
) STRICT;
CREATE INDEX tire_fits_vehicle ON tire_fits(vehicle_id);
CREATE INDEX tire_fits_all ON tire_fits(tire_id);
CREATE INDEX tire_fits_service ON tire_fits(service_record_id) WHERE service_record_id IS NOT NULL;
-- One tire in a position, and one position for a tire, at a time.
CREATE UNIQUE INDEX tire_fits_position ON tire_fits(vehicle_id, position) WHERE off_date IS NULL;
CREATE UNIQUE INDEX tire_fits_tire ON tire_fits(tire_id) WHERE off_date IS NULL;

CREATE TABLE tire_readings (
  id          INTEGER PRIMARY KEY,
  vehicle_id  INTEGER NOT NULL,
  tire_id     INTEGER NOT NULL,
  measured_on TEXT NOT NULL CHECK (date(measured_on) = measured_on),
  odometer    INTEGER NOT NULL CHECK (odometer >= 0),
  depth_um    INTEGER NOT NULL CHECK (depth_um >= 0),  -- the lowest, when three were taken
  inner_um    INTEGER CHECK (inner_um >= 0),
  center_um   INTEGER CHECK (center_um >= 0),
  outer_um    INTEGER CHECK (outer_um >= 0),
  created_by  INTEGER REFERENCES users(id) ON DELETE SET NULL,
  UNIQUE (tire_id, measured_on, odometer),
  FOREIGN KEY (tire_id, vehicle_id) REFERENCES tires(id, vehicle_id) ON DELETE CASCADE
) STRICT;
CREATE INDEX tire_readings_vehicle ON tire_readings(vehicle_id);

-- The links above are plain references, so that deleting the record only
-- blanks the link (a composite SET NULL would blank vehicle_id too). These
-- keep them on the same vehicle.
-- +goose StatementBegin
CREATE TRIGGER tires_wheel_id_insert BEFORE INSERT ON tires
WHEN NEW.wheel_id IS NOT NULL
BEGIN
  SELECT RAISE(ABORT, 'tires wheel_id is on another vehicle')
  WHERE NOT EXISTS (SELECT 1 FROM wheels x WHERE x.id = NEW.wheel_id AND x.vehicle_id = NEW.vehicle_id);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER tires_wheel_id_update BEFORE UPDATE OF wheel_id, vehicle_id ON tires
WHEN NEW.wheel_id IS NOT NULL
BEGIN
  SELECT RAISE(ABORT, 'tires wheel_id is on another vehicle')
  WHERE NOT EXISTS (SELECT 1 FROM wheels x WHERE x.id = NEW.wheel_id AND x.vehicle_id = NEW.vehicle_id);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER tires_bought_service_id_insert BEFORE INSERT ON tires
WHEN NEW.bought_service_id IS NOT NULL
BEGIN
  SELECT RAISE(ABORT, 'tires bought_service_id is on another vehicle')
  WHERE NOT EXISTS (SELECT 1 FROM service_records x WHERE x.id = NEW.bought_service_id AND x.vehicle_id = NEW.vehicle_id);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER tires_bought_service_id_update BEFORE UPDATE OF bought_service_id, vehicle_id ON tires
WHEN NEW.bought_service_id IS NOT NULL
BEGIN
  SELECT RAISE(ABORT, 'tires bought_service_id is on another vehicle')
  WHERE NOT EXISTS (SELECT 1 FROM service_records x WHERE x.id = NEW.bought_service_id AND x.vehicle_id = NEW.vehicle_id);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER tire_fits_service_record_id_insert BEFORE INSERT ON tire_fits
WHEN NEW.service_record_id IS NOT NULL
BEGIN
  SELECT RAISE(ABORT, 'tire_fits service_record_id is on another vehicle')
  WHERE NOT EXISTS (SELECT 1 FROM service_records x WHERE x.id = NEW.service_record_id AND x.vehicle_id = NEW.vehicle_id);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER tire_fits_service_record_id_update BEFORE UPDATE OF service_record_id, vehicle_id ON tire_fits
WHEN NEW.service_record_id IS NOT NULL
BEGIN
  SELECT RAISE(ABORT, 'tire_fits service_record_id is on another vehicle')
  WHERE NOT EXISTS (SELECT 1 FROM service_records x WHERE x.id = NEW.service_record_id AND x.vehicle_id = NEW.vehicle_id);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER wheels_upgrade_id_insert BEFORE INSERT ON wheels
WHEN NEW.upgrade_id IS NOT NULL
BEGIN
  SELECT RAISE(ABORT, 'wheels upgrade_id is on another vehicle')
  WHERE NOT EXISTS (SELECT 1 FROM upgrades x WHERE x.id = NEW.upgrade_id AND x.vehicle_id = NEW.vehicle_id);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER wheels_upgrade_id_update BEFORE UPDATE OF upgrade_id, vehicle_id ON wheels
WHEN NEW.upgrade_id IS NOT NULL
BEGIN
  SELECT RAISE(ABORT, 'wheels upgrade_id is on another vehicle')
  WHERE NOT EXISTS (SELECT 1 FROM upgrades x WHERE x.id = NEW.upgrade_id AND x.vehicle_id = NEW.vehicle_id);
END;
-- +goose StatementEnd

-- +goose Down
DROP TABLE tire_readings;
DROP TABLE tire_fits;
DROP TABLE tires;
DROP TABLE wheels;
DROP TABLE tire_sets;
