-- name: CreatePasskey :one
INSERT INTO passkeys (user_id, user_handle, credential_id, data, name, created_at)
VALUES (@user_id, @user_handle, @credential_id, @data, @name, @now)
RETURNING id;

-- name: ListUserPasskeys :many
SELECT * FROM passkeys WHERE user_id = ? ORDER BY created_at, id;

-- name: PasskeyOwner :one
SELECT user_id FROM passkeys WHERE user_handle = ? LIMIT 1;

-- name: UsePasskey :exec
UPDATE passkeys SET data = @data, last_used_at = @now WHERE credential_id = @credential_id AND user_id = @user_id;

-- name: RenamePasskey :execrows
UPDATE passkeys SET name = @name WHERE id = @id AND user_id = @user_id;

-- name: DeleteUserPasskey :execrows
DELETE FROM passkeys WHERE id = @id AND user_id = @user_id;

-- name: DeleteUserPasskeys :execrows
DELETE FROM passkeys WHERE user_id = ?;
