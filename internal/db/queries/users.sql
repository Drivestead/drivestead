-- name: CountUsers :one
SELECT count(*) FROM users;

-- name: CreateUser :one
INSERT INTO users (username, email, password_hash, role, created_at, updated_at)
VALUES (@username, @email, @password_hash, @role, @now, @now)
RETURNING *;

-- name: GetUserByID :one
SELECT * FROM users WHERE id = ?;

-- name: GetUserByUsername :one
SELECT * FROM users WHERE username = ?;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = ?;

-- name: ListUsers :many
SELECT * FROM users ORDER BY username;

-- name: UpdateUserPassword :exec
UPDATE users SET password_hash = @password_hash, updated_at = @now WHERE id = @id;

-- name: UpdateUsername :exec
UPDATE users SET username = @username, updated_at = @now WHERE id = @id;

-- name: UpdateUserEmail :exec
UPDATE users SET email = @email, email_verified_at = @email_verified_at,
  -- changing the address invalidates email MFA until the new address is verified
  mfa_method = CASE WHEN mfa_method = 'email' THEN 'none' ELSE mfa_method END,
  updated_at = @now
WHERE id = @id;

-- name: MarkEmailVerified :exec
UPDATE users SET email_verified_at = @now, updated_at = @now WHERE id = @id AND email = @email;

-- name: UpdateUserSettings :one
UPDATE users SET
  distance_unit = @distance_unit,
  volume_unit = @volume_unit,
  economy_unit = @economy_unit,
  currency = @currency,
  timezone = @timezone,
  fuel_tracking = @fuel_tracking,
  reminder_lead_distance = @reminder_lead_distance,
  reminder_lead_days = @reminder_lead_days,
  reminder_overdue_distance = @reminder_overdue_distance,
  reminder_overdue_days = @reminder_overdue_days,
  notify_email = @notify_email,
  updated_at = @now
WHERE id = @id
RETURNING *;

-- name: SetUserDisabled :execrows
-- Refuses (0 rows) to remove the last active admin. The check is part of
-- the write and the database has one writer, so concurrent requests can't
-- both pass it.
UPDATE users SET disabled_at = @disabled_at, updated_at = @now
WHERE users.id = @id
  AND (@disabled_at IS NULL OR users.role <> 'admin' OR users.disabled_at IS NOT NULL
       OR EXISTS (SELECT 1 FROM users o WHERE o.role = 'admin' AND o.disabled_at IS NULL AND o.id <> @id));

-- name: SetUserRole :execrows
-- Refuses (0 rows) to remove the last active admin. The check is part of
-- the write and the database has one writer, so concurrent requests can't
-- both pass it.
UPDATE users SET role = @role, updated_at = @now
WHERE users.id = @id
  AND (@role = 'admin' OR users.role <> 'admin' OR users.disabled_at IS NOT NULL
       OR EXISTS (SELECT 1 FROM users o WHERE o.role = 'admin' AND o.disabled_at IS NULL AND o.id <> @id));

-- name: CountActiveAdmins :one
SELECT count(*) FROM users WHERE role = 'admin' AND disabled_at IS NULL;

-- name: DeleteUserReminders :exec
-- Reminders and service records restrict deleting their service type, which
-- makes the cascade from users fail. Remove both first, in the same
-- transaction as DeleteUser.
DELETE FROM reminders WHERE user_id = @user_id;

-- name: DeleteUserServiceRecords :exec
DELETE FROM service_records WHERE user_id = @user_id;

-- name: DeleteUser :execrows
-- Refuses (0 rows) to remove the last active admin. The check is part of
-- the write and the database has one writer, so concurrent requests can't
-- both pass it.
DELETE FROM users
WHERE users.id = @id
  AND (users.role <> 'admin' OR users.disabled_at IS NOT NULL
       OR EXISTS (SELECT 1 FROM users o WHERE o.role = 'admin' AND o.disabled_at IS NULL AND o.id <> @id));

-- name: SetMFA :exec
UPDATE users SET mfa_method = @mfa_method, totp_secret_enc = @totp_secret_enc, updated_at = @now
WHERE id = @id;

-- name: DeleteRecoveryCodes :exec
DELETE FROM recovery_codes WHERE user_id = ?;

-- name: InsertRecoveryCode :exec
INSERT INTO recovery_codes (user_id, code_hash, created_at) VALUES (?, ?, ?);

-- name: UseRecoveryCode :execrows
UPDATE recovery_codes SET used_at = @now
WHERE user_id = @user_id AND code_hash = @code_hash AND used_at IS NULL;

-- name: CountUnusedRecoveryCodes :one
SELECT count(*) FROM recovery_codes WHERE user_id = ? AND used_at IS NULL;

-- name: GetIdentity :one
SELECT * FROM user_identities WHERE provider = ? AND issuer = ? AND subject = ?;

-- name: CreateIdentity :exec
INSERT INTO user_identities (user_id, provider, issuer, subject, created_at) VALUES (?, ?, ?, ?, ?);

-- name: ListUserIdentities :many
SELECT * FROM user_identities WHERE user_id = ? ORDER BY id;

-- name: DeleteUserIdentity :execrows
DELETE FROM user_identities WHERE id = @id AND user_id = @user_id;

-- name: InsertAuthEvent :exec
INSERT INTO auth_events (user_id, username_attempted, event, detail, ip, user_agent, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: ListAuthEvents :many
SELECT auth_events.*, users.username AS username
FROM auth_events LEFT JOIN users ON users.id = auth_events.user_id
ORDER BY auth_events.id DESC LIMIT ?;

-- name: PruneAuthEvents :exec
DELETE FROM auth_events WHERE created_at < ?;

-- name: SetDefaultVehicle :exec
UPDATE users SET default_vehicle_id = @default_vehicle_id, updated_at = @now WHERE id = @id;
