-- +goose Up
CREATE TABLE users (
  id                        INTEGER PRIMARY KEY,
  username                  TEXT NOT NULL UNIQUE COLLATE NOCASE
                              CHECK (length(username) BETWEEN 3 AND 64),
  email                     TEXT COLLATE NOCASE CHECK (email IS NULL OR length(email) BETWEEN 3 AND 254),
  email_verified_at         INTEGER,
  -- PHC string ($argon2id$...). '!' = no local password (SSO-only account).
  password_hash             TEXT NOT NULL,
  role                      TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('admin','user')),
  mfa_method                TEXT NOT NULL DEFAULT 'none' CHECK (mfa_method IN ('none','totp','email')),
  totp_secret_enc           TEXT,   -- AES-GCM encrypted base32 secret
  distance_unit             TEXT NOT NULL DEFAULT 'mi'     CHECK (distance_unit IN ('mi','km')),
  volume_unit               TEXT NOT NULL DEFAULT 'gal_us' CHECK (volume_unit IN ('gal_us','l')),
  economy_unit              TEXT NOT NULL DEFAULT 'mpg_us' CHECK (economy_unit IN ('mpg_us','l_100km','km_l')),
  currency                  TEXT NOT NULL DEFAULT 'USD'    CHECK (length(currency) = 3),
  timezone                  TEXT NOT NULL DEFAULT 'UTC',
  fuel_tracking             TEXT NOT NULL DEFAULT 'odometer' CHECK (fuel_tracking IN ('odometer','trip')),
  reminder_lead_distance    INTEGER NOT NULL DEFAULT 500 CHECK (reminder_lead_distance >= 0),
  reminder_lead_days        INTEGER NOT NULL DEFAULT 14  CHECK (reminder_lead_days >= 0),
  reminder_overdue_distance INTEGER NOT NULL DEFAULT 500 CHECK (reminder_overdue_distance >= 0),
  reminder_overdue_days     INTEGER NOT NULL DEFAULT 14  CHECK (reminder_overdue_days >= 0),
  notify_email              INTEGER NOT NULL DEFAULT 1 CHECK (notify_email IN (0,1)),
  disabled_at               INTEGER,
  created_at                INTEGER NOT NULL,
  updated_at                INTEGER NOT NULL
) STRICT;
CREATE UNIQUE INDEX users_email ON users(email) WHERE email IS NOT NULL;

-- External identities (OIDC / SAML) linked to a local user.
CREATE TABLE user_identities (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  provider   TEXT NOT NULL CHECK (provider IN ('oidc','saml')),
  issuer     TEXT NOT NULL,
  subject    TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  UNIQUE (provider, issuer, subject)
) STRICT;
CREATE INDEX user_identities_user ON user_identities(user_id);

CREATE TABLE sessions (
  token_hash   BLOB PRIMARY KEY,   -- SHA-256 of the cookie token; the raw token is never stored
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  csrf_token   TEXT NOT NULL,
  auth_method  TEXT NOT NULL DEFAULT 'password',
  created_at   INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,
  expires_at   INTEGER NOT NULL,
  ip           TEXT,
  user_agent   TEXT
) STRICT, WITHOUT ROWID;
CREATE INDEX sessions_user    ON sessions(user_id);
CREATE INDEX sessions_expires ON sessions(expires_at);

CREATE TABLE recovery_codes (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  code_hash  BLOB NOT NULL,       -- SHA-256; codes carry 80 bits of entropy
  used_at    INTEGER,
  created_at INTEGER NOT NULL,
  UNIQUE (user_id, code_hash)
) STRICT;

CREATE TABLE auth_events (
  id                 INTEGER PRIMARY KEY,
  user_id            INTEGER REFERENCES users(id) ON DELETE SET NULL,
  username_attempted TEXT,
  event              TEXT NOT NULL,
  detail             TEXT,
  ip                 TEXT,
  user_agent         TEXT,
  created_at         INTEGER NOT NULL
) STRICT;
CREATE INDEX auth_events_time ON auth_events(created_at);

CREATE TABLE api_keys (
  id           INTEGER PRIMARY KEY,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,  -- the key acts as this user
  name         TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
  prefix       TEXT NOT NULL UNIQUE,  -- public lookup id, shown in the UI
  key_hash     BLOB NOT NULL,         -- SHA-256 of the secret part
  scope        TEXT NOT NULL CHECK (scope IN ('read','write')),
  expires_at   INTEGER NOT NULL,
  created_by   INTEGER REFERENCES users(id) ON DELETE SET NULL,
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER,
  last_used_ip TEXT,
  revoked_at   INTEGER
) STRICT;

-- +goose Down
DROP TABLE api_keys;
DROP TABLE auth_events;
DROP TABLE recovery_codes;
DROP TABLE sessions;
DROP TABLE user_identities;
DROP TABLE users;
