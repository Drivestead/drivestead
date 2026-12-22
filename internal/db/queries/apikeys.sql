-- name: CreateAPIKey :one
INSERT INTO api_keys (user_id, name, prefix, key_hash, scope, expires_at, created_by, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: GetAPIKeyByPrefix :one
SELECT sqlc.embed(api_keys), sqlc.embed(users)
FROM api_keys JOIN users ON users.id = api_keys.user_id
WHERE api_keys.prefix = ?;

-- name: ListAPIKeys :many
SELECT api_keys.*, users.username AS username
FROM api_keys JOIN users ON users.id = api_keys.user_id
ORDER BY api_keys.revoked_at IS NOT NULL, api_keys.created_at DESC;

-- name: RevokeAPIKey :execrows
UPDATE api_keys SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL;

-- name: TouchAPIKey :exec
UPDATE api_keys SET last_used_at = ?, last_used_ip = ? WHERE id = ?;
