-- +goose Up
CREATE TABLE fuel_logs (
  id                   INTEGER PRIMARY KEY,
  user_id              INTEGER NOT NULL,
  vehicle_id           INTEGER NOT NULL,
  filled_at            INTEGER NOT NULL,                        -- Unix seconds UTC
  odometer             INTEGER CHECK (odometer >= 0),           -- vehicle's odometer_unit
  trip_distance_tenths INTEGER CHECK (trip_distance_tenths > 0),-- trip meter, tenths of odometer_unit
  volume_milli         INTEGER NOT NULL CHECK (volume_milli > 0),   -- thousandths of volume_unit
  volume_unit          TEXT    NOT NULL CHECK (volume_unit IN ('gal_us','l')),
  price_per_unit_mills INTEGER NOT NULL CHECK (price_per_unit_mills > 0),
  total_cost_cents     INTEGER NOT NULL CHECK (total_cost_cents >= 0),
  is_full              INTEGER NOT NULL CHECK (is_full IN (0,1)),
  missed_previous      INTEGER NOT NULL DEFAULT 0 CHECK (missed_previous IN (0,1)),
  station              TEXT,
  fuel_grade           TEXT,
  notes                TEXT,
  created_at           INTEGER NOT NULL,
  updated_at           INTEGER NOT NULL,
  CHECK (odometer IS NOT NULL OR trip_distance_tenths IS NOT NULL),
  FOREIGN KEY (vehicle_id, user_id) REFERENCES vehicles(id, user_id) ON DELETE CASCADE
) STRICT;
CREATE UNIQUE INDEX fuel_logs_vehicle_odo ON fuel_logs(vehicle_id, odometer) WHERE odometer IS NOT NULL;
CREATE INDEX fuel_logs_vehicle_time ON fuel_logs(vehicle_id, filled_at);
CREATE INDEX fuel_logs_user_time    ON fuel_logs(user_id, filled_at);

-- Remembered free-text values for quick selection on the fill-up form.
CREATE TABLE fuel_stations (
  id           INTEGER PRIMARY KEY,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name         TEXT NOT NULL COLLATE NOCASE CHECK (length(name) BETWEEN 1 AND 120),
  last_used_at INTEGER NOT NULL,
  UNIQUE (user_id, name)
) STRICT;

CREATE TABLE fuel_grades (
  id           INTEGER PRIMARY KEY,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name         TEXT NOT NULL COLLATE NOCASE CHECK (length(name) BETWEEN 1 AND 60),
  last_used_at INTEGER NOT NULL,
  UNIQUE (user_id, name)
) STRICT;

-- +goose Down
DROP TABLE fuel_grades;
DROP TABLE fuel_stations;
DROP TABLE fuel_logs;
