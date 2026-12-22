-- +goose Up
-- Receipt photos on fill-ups. Additive only: existing attachment rows are
-- untouched and get NULL. SQLite can't add table-level constraints with
-- ALTER TABLE, so two rules the other links get from the schema are enforced
-- in the app instead (internal/app/attachments.go): the fill-up must belong
-- to the same vehicle, and an attachment links to at most one record.
ALTER TABLE attachments ADD COLUMN fuel_log_id INTEGER REFERENCES fuel_logs(id) ON DELETE CASCADE;
CREATE INDEX attachments_fuel ON attachments(fuel_log_id) WHERE fuel_log_id IS NOT NULL;

-- +goose Down
DROP INDEX attachments_fuel;
ALTER TABLE attachments DROP COLUMN fuel_log_id;
