-- +goose Up
-- Remembered ("trusted") devices: an opt-in, long-lived device token that
-- can start a new session when the current one lapses. Only SHA-256 hashes
-- of the random tokens are stored. Additive only: no existing data changes.
CREATE TABLE trusted_devices (
  id              INTEGER PRIMARY KEY,
  user_id         INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name            TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
  token_hash      BLOB NOT NULL UNIQUE,  -- SHA-256 of the current device token
  prev_token_hash BLOB,                  -- the token it replaced: brief overlap, then theft signal
  rotated_at      INTEGER NOT NULL,
  created_at      INTEGER NOT NULL,
  last_used_at    INTEGER NOT NULL,
  expires_at      INTEGER NOT NULL,      -- absolute limit; idle limit is last_used_at + config
  last_ip         TEXT,
  user_agent      TEXT
) STRICT;
CREATE INDEX trusted_devices_user ON trusted_devices(user_id);
CREATE INDEX trusted_devices_prev ON trusted_devices(prev_token_hash) WHERE prev_token_hash IS NOT NULL;

-- Sessions started on (or resumed by) a trusted device. Revoking the device
-- ends its sessions through the cascade.
ALTER TABLE sessions ADD COLUMN device_id INTEGER REFERENCES trusted_devices(id) ON DELETE CASCADE;
CREATE INDEX sessions_device ON sessions(device_id) WHERE device_id IS NOT NULL;

-- +goose Down
-- SQLite cannot drop a column that carries a foreign key, so rebuild
-- sessions without it. Device-linked sessions are dropped with the devices.
CREATE TABLE sessions_v7 (
  token_hash   BLOB PRIMARY KEY,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  csrf_token   TEXT NOT NULL,
  auth_method  TEXT NOT NULL DEFAULT 'password',
  created_at   INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,
  expires_at   INTEGER NOT NULL,
  ip           TEXT,
  user_agent   TEXT
) STRICT, WITHOUT ROWID;
INSERT INTO sessions_v7 (token_hash, user_id, csrf_token, auth_method, created_at, last_seen_at, expires_at, ip, user_agent)
  SELECT token_hash, user_id, csrf_token, auth_method, created_at, last_seen_at, expires_at, ip, user_agent
  FROM sessions WHERE device_id IS NULL;
DROP TABLE sessions;
ALTER TABLE sessions_v7 RENAME TO sessions;
CREATE INDEX sessions_user    ON sessions(user_id);
CREATE INDEX sessions_expires ON sessions(expires_at);
DROP TABLE trusted_devices;
