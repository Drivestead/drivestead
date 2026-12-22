-- +goose Up
CREATE TABLE vehicles (
  id                   INTEGER PRIMARY KEY,
  user_id              INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  year                 INTEGER CHECK (year BETWEEN 1886 AND 2100),
  make                 TEXT NOT NULL,
  model                TEXT NOT NULL,
  trim                 TEXT,
  vin                  TEXT CHECK (vin IS NULL OR length(vin) BETWEEN 1 AND 17),
  plate                TEXT,
  odometer_unit        TEXT NOT NULL DEFAULT 'mi' CHECK (odometer_unit IN ('mi','km')),
  purchase_date        TEXT CHECK (purchase_date IS NULL OR date(purchase_date) = purchase_date),
  purchase_price_cents INTEGER CHECK (purchase_price_cents >= 0),
  purchase_odometer    INTEGER CHECK (purchase_odometer >= 0),
  notes                TEXT,
  archived_at          INTEGER,
  created_at           INTEGER NOT NULL,
  updated_at           INTEGER NOT NULL,
  UNIQUE (id, user_id)
) STRICT;
CREATE UNIQUE INDEX vehicles_user_vin ON vehicles(user_id, vin) WHERE vin IS NOT NULL;

-- +goose Down
DROP TABLE vehicles;
