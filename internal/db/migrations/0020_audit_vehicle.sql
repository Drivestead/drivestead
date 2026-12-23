-- The audit log can be filtered by vehicle. Additive: two columns and an
-- index; existing entries keep no vehicle. vehicle_id is cleared when the
-- vehicle goes (SQLite can reuse the id), and vehicle_name stays.

-- +goose Up
ALTER TABLE auth_events ADD COLUMN vehicle_id INTEGER REFERENCES vehicles(id) ON DELETE SET NULL;
ALTER TABLE auth_events ADD COLUMN vehicle_name TEXT;
CREATE INDEX auth_events_vehicle ON auth_events(vehicle_id) WHERE vehicle_id IS NOT NULL;

-- +goose Down
DROP INDEX auth_events_vehicle;
ALTER TABLE auth_events DROP COLUMN vehicle_id;
ALTER TABLE auth_events DROP COLUMN vehicle_name;
