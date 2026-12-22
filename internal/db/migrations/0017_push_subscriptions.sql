-- Web push: one row per browser or installed app that turned notifications
-- on. Additive: one new table, no existing data changes.

-- +goose Up
CREATE TABLE push_subscriptions (
  id              INTEGER PRIMARY KEY,
  user_id         INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  -- The browser's push address. Only known push services are accepted.
  endpoint        TEXT NOT NULL UNIQUE CHECK (length(endpoint) BETWEEN 1 AND 1000),
  p256dh          TEXT NOT NULL,  -- the browser's public key
  auth            TEXT NOT NULL,  -- the browser's authentication secret
  name            TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
  -- The session that last confirmed this subscription (SHA-256 of its token),
  -- so signing out, or out of other devices, ends the right notifications.
  session_hash    BLOB,
  -- Forgetting a trusted device ends its notifications too.
  device_id       INTEGER REFERENCES trusted_devices(id) ON DELETE CASCADE,
  created_at      INTEGER NOT NULL,
  last_success_at INTEGER
) STRICT;
CREATE INDEX push_subscriptions_user ON push_subscriptions(user_id);
CREATE INDEX push_subscriptions_device ON push_subscriptions(device_id) WHERE device_id IS NOT NULL;

-- +goose Down
DROP TABLE push_subscriptions;
