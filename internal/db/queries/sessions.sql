-- name: CreateSession :exec
INSERT INTO sessions (token_hash, user_id, csrf_token, auth_method, created_at, last_seen_at, expires_at, ip, user_agent, device_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetSessionWithUser :one
SELECT sqlc.embed(sessions), sqlc.embed(users)
FROM sessions JOIN users ON users.id = sessions.user_id
WHERE sessions.token_hash = ?;

-- name: TouchSession :exec
UPDATE sessions SET last_seen_at = ? WHERE token_hash = ?;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = ?;

-- name: DeleteUserSessions :exec
DELETE FROM sessions WHERE user_id = ?;

-- name: DeleteOtherUserSessions :execrows
DELETE FROM sessions WHERE user_id = ? AND token_hash != ?;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE expires_at < @now OR last_seen_at < @idle_cutoff;

-- name: ListUserSessions :many
SELECT * FROM sessions WHERE user_id = ? ORDER BY last_seen_at DESC;
