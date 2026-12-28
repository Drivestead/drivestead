-- +goose Up
-- Sign-in for AI apps (OAuth 2.1). Codes and tokens are stored as hashes.
CREATE TABLE oauth_clients (
  id            TEXT PRIMARY KEY,
  name          TEXT NOT NULL,
  redirect_uris TEXT NOT NULL, -- JSON array
  created_at    INTEGER NOT NULL,
  approved_at   INTEGER        -- set once allowed; last seen with an approval
) STRICT;

CREATE TABLE oauth_grants (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  client_id     TEXT NOT NULL REFERENCES oauth_clients(id) ON DELETE CASCADE,
  redirect_host TEXT NOT NULL,
  created_at    INTEGER NOT NULL,
  activated_at  INTEGER,         -- the app collected its tokens
  last_used_at  INTEGER,
  expires_at    INTEGER NOT NULL
) STRICT;
CREATE INDEX oauth_grants_user ON oauth_grants(user_id);

CREATE TABLE oauth_codes (
  hash         BLOB PRIMARY KEY,
  grant_id     INTEGER NOT NULL REFERENCES oauth_grants(id) ON DELETE CASCADE,
  redirect_uri TEXT NOT NULL,
  challenge    TEXT NOT NULL,
  expires_at   INTEGER NOT NULL,
  used_at      INTEGER
) STRICT;
CREATE INDEX oauth_codes_grant ON oauth_codes(grant_id);

CREATE TABLE oauth_tokens (
  hash       BLOB PRIMARY KEY,
  grant_id   INTEGER NOT NULL REFERENCES oauth_grants(id) ON DELETE CASCADE,
  kind       TEXT NOT NULL CHECK (kind IN ('access', 'refresh')),
  expires_at INTEGER NOT NULL,
  used_at    INTEGER
) STRICT;
CREATE INDEX oauth_tokens_grant ON oauth_tokens(grant_id);

-- +goose Down
DROP TABLE oauth_tokens;
DROP TABLE oauth_codes;
DROP TABLE oauth_grants;
DROP TABLE oauth_clients;
