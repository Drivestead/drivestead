-- Which channels each kind of alert uses, per user. Add-only. A missing row
-- means the default, which matches the behavior before this table existed.

-- +goose Up
CREATE TABLE notification_prefs (
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind    TEXT NOT NULL CHECK (kind IN ('service','document','warranty','backup')),
  email   INTEGER NOT NULL CHECK (email IN (0,1)),
  push    INTEGER NOT NULL CHECK (push IN (0,1)),
  PRIMARY KEY (user_id, kind)
) STRICT;

-- +goose Down
DROP TABLE notification_prefs;
