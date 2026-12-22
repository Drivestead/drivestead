-- name: CreateDevice :one
INSERT INTO trusted_devices (user_id, name, token_hash, rotated_at, created_at, last_used_at, expires_at, last_ip, user_agent)
VALUES (@user_id, @name, @token_hash, @now, @now, @now, @expires_at, @last_ip, @user_agent)
RETURNING id;

-- name: GetDeviceByToken :one
SELECT sqlc.embed(trusted_devices), sqlc.embed(users)
FROM trusted_devices JOIN users ON users.id = trusted_devices.user_id
WHERE trusted_devices.token_hash = ?;

-- name: GetDeviceByPrevToken :one
SELECT sqlc.embed(trusted_devices), sqlc.embed(users)
FROM trusted_devices JOIN users ON users.id = trusted_devices.user_id
WHERE trusted_devices.prev_token_hash = ?;

-- name: RotateDevice :execrows
-- Compare-and-swap on the old hash: of two concurrent resumes, one wins.
UPDATE trusted_devices
SET prev_token_hash = token_hash, token_hash = @new_hash, rotated_at = @now,
    last_used_at = @now, last_ip = @last_ip, user_agent = @user_agent
WHERE id = @id AND token_hash = @old_hash;

-- name: TouchDevice :exec
UPDATE trusted_devices SET last_used_at = @now, last_ip = @last_ip
WHERE id = @id AND last_used_at < @now;

-- name: ListUserDevices :many
SELECT * FROM trusted_devices WHERE user_id = ? ORDER BY last_used_at DESC;

-- name: RenameDevice :execrows
UPDATE trusted_devices SET name = @name WHERE id = @id AND user_id = @user_id;

-- name: DeleteDevice :exec
DELETE FROM trusted_devices WHERE id = ?;

-- name: DeleteUserDevice :execrows
DELETE FROM trusted_devices WHERE id = @id AND user_id = @user_id;

-- name: DeleteUserDevices :execrows
DELETE FROM trusted_devices WHERE user_id = ?;

-- name: DeleteOtherUserDevices :execrows
DELETE FROM trusted_devices WHERE user_id = @user_id AND id != @keep_id;

-- name: PruneUserDevices :execrows
-- Keeps the most recently used @keep devices.
DELETE FROM trusted_devices WHERE id IN (
  SELECT d.id FROM trusted_devices d WHERE d.user_id = @user_id
  ORDER BY d.last_used_at DESC, d.id DESC LIMIT -1 OFFSET @keep
);

-- name: DeleteExpiredDevices :execrows
DELETE FROM trusted_devices WHERE expires_at < @now OR last_used_at < @idle_cutoff;

-- name: UnlinkSessionDevice :exec
UPDATE sessions SET device_id = NULL WHERE token_hash = ?;


-- name: GetDeviceByID :one
SELECT sqlc.embed(trusted_devices), sqlc.embed(users)
FROM trusted_devices JOIN users ON users.id = trusted_devices.user_id
WHERE trusted_devices.id = ?;
