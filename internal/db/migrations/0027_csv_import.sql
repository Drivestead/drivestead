-- Importing vehicles, other expenses, scheduled services and warranties from
-- CSV. Additive only: new columns with defaults, one new table and triggers.

-- +goose Up
ALTER TABLE import_batches ADD COLUMN vehicle_count INTEGER NOT NULL DEFAULT 0 CHECK (vehicle_count >= 0);
ALTER TABLE import_batches ADD COLUMN expense_count INTEGER NOT NULL DEFAULT 0 CHECK (expense_count >= 0);
ALTER TABLE import_batches ADD COLUMN reminder_count INTEGER NOT NULL DEFAULT 0 CHECK (reminder_count >= 0);
ALTER TABLE import_batches ADD COLUMN warranty_count INTEGER NOT NULL DEFAULT 0 CHECK (warranty_count >= 0);

-- Like import_records, for the record types that table's CHECK doesn't allow
-- (changing it would mean rebuilding the table).
CREATE TABLE import_extra_records (
  batch_id  INTEGER NOT NULL,
  user_id   INTEGER NOT NULL,
  -- 'category' is an expense category the import created; undo drops it again
  -- if nothing uses it.
  entity    TEXT    NOT NULL CHECK (entity IN ('vehicle','expense','reminder','warranty','category')),
  entity_id INTEGER NOT NULL,
  PRIMARY KEY (entity, entity_id),
  FOREIGN KEY (batch_id, user_id) REFERENCES import_batches(id, user_id) ON DELETE CASCADE
) STRICT;
CREATE INDEX import_extra_records_batch ON import_extra_records(batch_id);

-- +goose StatementBegin
CREATE TRIGGER import_records_vehicle_gone AFTER DELETE ON vehicles BEGIN
  DELETE FROM import_extra_records WHERE entity = 'vehicle' AND entity_id = old.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER import_records_expense_gone AFTER DELETE ON expenses BEGIN
  DELETE FROM import_extra_records WHERE entity = 'expense' AND entity_id = old.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER import_records_reminder_gone AFTER DELETE ON reminders BEGIN
  DELETE FROM import_extra_records WHERE entity = 'reminder' AND entity_id = old.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER import_records_warranty_gone AFTER DELETE ON warranties BEGIN
  DELETE FROM import_extra_records WHERE entity = 'warranty' AND entity_id = old.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER import_records_category_gone AFTER DELETE ON expense_categories BEGIN
  DELETE FROM import_extra_records WHERE entity = 'category' AND entity_id = old.id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER import_records_category_gone;
DROP TRIGGER import_records_vehicle_gone;
DROP TRIGGER import_records_expense_gone;
DROP TRIGGER import_records_reminder_gone;
DROP TRIGGER import_records_warranty_gone;
DROP TABLE import_extra_records;
ALTER TABLE import_batches DROP COLUMN vehicle_count;
ALTER TABLE import_batches DROP COLUMN expense_count;
ALTER TABLE import_batches DROP COLUMN reminder_count;
ALTER TABLE import_batches DROP COLUMN warranty_count;
