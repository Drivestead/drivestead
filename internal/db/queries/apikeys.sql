-- name: CreateAPIKey :one
INSERT INTO api_keys (user_id, name, prefix, key_hash, scope, expires_at, created_by, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: GetAPIKeyByPrefix :one
SELECT sqlc.embed(api_keys), sqlc.embed(users),
  CAST(EXISTS (SELECT 1 FROM assistant_keys a WHERE a.api_key_id = api_keys.id) AS INTEGER) AS assistant
FROM api_keys JOIN users ON users.id = api_keys.user_id
WHERE api_keys.prefix = ?;

-- name: MarkAssistantKey :exec
INSERT INTO assistant_keys (api_key_id) VALUES (?);

-- name: ListAPIKeys :many
SELECT api_keys.*, users.username AS username,
  CAST(EXISTS (SELECT 1 FROM assistant_keys a WHERE a.api_key_id = api_keys.id) AS INTEGER) AS assistant
FROM api_keys JOIN users ON users.id = api_keys.user_id
ORDER BY api_keys.revoked_at IS NOT NULL, api_keys.created_at DESC;

-- name: RevokeAPIKey :execrows
UPDATE api_keys SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL;

-- name: TouchAPIKey :exec
UPDATE api_keys SET last_used_at = ?, last_used_ip = ? WHERE id = ?;
