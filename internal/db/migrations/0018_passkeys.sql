-- Passkeys (WebAuthn), optional per user. Password plus second factor stays
-- as the fallback. Additive: one new table, no existing data changes.

-- +goose Up
CREATE TABLE passkeys (
  id            INTEGER PRIMARY KEY,
  user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  -- Random ID the authenticator stores instead of a name; one per user.
  user_handle   BLOB NOT NULL,
  credential_id BLOB NOT NULL UNIQUE,
  data          TEXT NOT NULL,  -- public key, counter and flags (JSON)
  name          TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
  created_at    INTEGER NOT NULL,
  last_used_at  INTEGER
) STRICT;
CREATE INDEX passkeys_user ON passkeys(user_id);
CREATE INDEX passkeys_handle ON passkeys(user_handle);

-- +goose Down
DROP TABLE passkeys;
