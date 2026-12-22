-- +goose Up
-- The vehicle a user wants preselected on the fill-up form. Additive: one
-- nullable column, NULL for everyone until they choose. Deleting the vehicle
-- clears it. Whether the user may still use it (shared access, archived) is
-- checked when it is read, not stored.
ALTER TABLE users ADD COLUMN default_vehicle_id INTEGER REFERENCES vehicles(id) ON DELETE SET NULL;

-- +goose Down
-- SQLite can't drop a column that has a foreign key. It stays: nullable and
-- unused by older code.
SELECT 1;
