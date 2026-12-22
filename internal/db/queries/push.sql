-- name: CreatePushSubscription :one
INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, name, session_hash, device_id, created_at)
VALUES (@user_id, @endpoint, @p256dh, @auth, @name, @session_hash, @device_id, @now)
RETURNING id;

-- name: DeletePushByEndpoint :exec
DELETE FROM push_subscriptions WHERE endpoint = ?;

-- name: ListUserPush :many
SELECT * FROM push_subscriptions WHERE user_id = ? ORDER BY created_at DESC, id DESC;

-- name: GetUserPush :one
SELECT * FROM push_subscriptions WHERE id = @id AND user_id = @user_id;

-- name: ConfirmPush :execrows
-- Refreshes an existing subscription's link to the caller's session. It never
-- creates one, so a removed subscription stays removed.
UPDATE push_subscriptions SET session_hash = @session_hash, device_id = @device_id
WHERE endpoint = @endpoint AND user_id = @user_id;

-- name: PushSucceeded :exec
UPDATE push_subscriptions SET last_success_at = @now WHERE id = @id;

-- name: DeletePush :exec
DELETE FROM push_subscriptions WHERE id = ?;

-- name: DeleteUserPushByID :execrows
DELETE FROM push_subscriptions WHERE id = @id AND user_id = @user_id;

-- name: DeleteUserPush :exec
DELETE FROM push_subscriptions WHERE user_id = ?;

-- name: DeleteSessionPush :exec
DELETE FROM push_subscriptions WHERE session_hash = ?;

-- name: DeleteOtherUserPush :exec
-- "Sign out other devices": keep only the current session's and device's.
DELETE FROM push_subscriptions
WHERE user_id = @user_id
  AND (session_hash IS NULL OR session_hash <> @session_hash)
  AND (device_id IS NULL OR device_id <> @keep_device);

-- name: UnlinkPushDevice :exec
-- Keeps the current browser's notifications when its own trusted device is
-- forgotten and the session stays signed in.
UPDATE push_subscriptions SET device_id = NULL WHERE session_hash = ?;

-- name: PruneUserPush :exec
DELETE FROM push_subscriptions WHERE id IN (
  SELECT p.id FROM push_subscriptions p WHERE p.user_id = @user_id
  ORDER BY p.created_at DESC, p.id DESC LIMIT -1 OFFSET @keep
);
