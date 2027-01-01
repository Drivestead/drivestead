-- +goose Up
-- A user's highlight color. Additive: one column, and today's look for
-- everyone until they choose another.
ALTER TABLE users ADD COLUMN accent TEXT NOT NULL DEFAULT 'ink' CHECK (accent IN ('ink','blue','teal','indigo','purple','magenta'));

-- +goose Down
ALTER TABLE users DROP COLUMN accent;
