-- +goose Up
-- Whether a user keeps archived vehicles out of sight. Additive: one column,
-- off for everyone until they turn it on.
ALTER TABLE users ADD COLUMN hide_archived INTEGER NOT NULL DEFAULT 0 CHECK (hide_archived IN (0,1));

-- +goose Down
ALTER TABLE users DROP COLUMN hide_archived;
