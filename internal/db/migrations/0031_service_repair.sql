-- +goose Up
-- Whether a service record is a repair, something that broke, rather than
-- maintenance. Additive: one column. Records from before are maintenance.
ALTER TABLE service_records ADD COLUMN is_repair INTEGER NOT NULL DEFAULT 0 CHECK (is_repair IN (0,1));

-- +goose Down
ALTER TABLE service_records DROP COLUMN is_repair;
