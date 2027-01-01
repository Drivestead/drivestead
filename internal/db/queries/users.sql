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
  -- changing the account's email switch resets the economy alert to follow it
  economy_alert_email = CASE WHEN notify_email <> @notify_email THEN NULL ELSE economy_alert_email END,
  notify_email = @notify_email,
  hide_archived = @hide_archived,
  home_vehicles = @home_vehicles,
  accent = @accent,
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
INSERT INTO auth_events (user_id, username_attempted, event, detail, ip, user_agent, created_at, vehicle_id, vehicle_name)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- One page of the audit log, newest first. A zero or empty filter is off.
-- "activity" is every "<record>.<action>" event plus the two import events;
-- "security" is everything else. A deleted user or vehicle has no id any
-- more, so it is filtered by the name kept on the entry.
-- name: ListAuditEvents :many
SELECT auth_events.*, users.username AS username
FROM auth_events LEFT JOIN users ON users.id = auth_events.user_id
WHERE (CAST(@before_id AS INTEGER) = 0 OR auth_events.id < CAST(@before_id AS INTEGER))
  AND (CAST(@category AS TEXT) = ''
    OR (CAST(@category AS TEXT) = 'activity') =
       (instr(auth_events.event, '.') > 0 OR auth_events.event IN ('import_committed', 'import_undone')))
  AND (CAST(@by_user_id AS INTEGER) = 0 OR auth_events.user_id = CAST(@by_user_id AS INTEGER))
  AND (CAST(@by_user_name AS TEXT) = ''
    OR (auth_events.user_id IS NULL AND auth_events.username_attempted = CAST(@by_user_name AS TEXT)))
  AND (CAST(@by_vehicle_id AS INTEGER) = 0 OR auth_events.vehicle_id = CAST(@by_vehicle_id AS INTEGER))
  AND (CAST(@by_vehicle_name AS TEXT) = ''
    OR (auth_events.vehicle_id IS NULL AND auth_events.vehicle_name = CAST(@by_vehicle_name AS TEXT)))
  AND (CAST(@search AS TEXT) = ''
    OR instr(lower(auth_events.event || ' ' || coalesce(users.username, auth_events.username_attempted, '') || ' ' ||
         coalesce(auth_events.ip, '') || ' ' || coalesce(auth_events.detail, '') || ' ' ||
         coalesce(auth_events.vehicle_name, '')), lower(CAST(@search AS TEXT))) > 0)
ORDER BY auth_events.id DESC LIMIT @page_size;

-- Names for the user filter: accounts with entries, then names that only
-- survive on the entries of deleted accounts. Failed sign-ins are left out,
-- so names that strangers typed don't fill the list.
-- name: ListAuditUsers :many
SELECT DISTINCT auth_events.user_id,
  CAST(coalesce(users.username, auth_events.username_attempted, '') AS TEXT) AS name
FROM auth_events LEFT JOIN users ON users.id = auth_events.user_id
WHERE auth_events.user_id IS NOT NULL
   OR (auth_events.username_attempted IS NOT NULL
       AND auth_events.event NOT IN ('login_fail', 'sso_fail', 'setup_token_invalid', 'locked'))
ORDER BY name
LIMIT 500;

-- name: ListAuditVehicles :many
SELECT DISTINCT auth_events.vehicle_id,
  CAST(coalesce(
    CASE WHEN vehicles.id IS NULL THEN auth_events.vehicle_name
         ELSE trim(coalesce(vehicles.year || ' ', '') || vehicles.make || ' ' || vehicles.model) END, '') AS TEXT) AS name
FROM auth_events LEFT JOIN vehicles ON vehicles.id = auth_events.vehicle_id
WHERE auth_events.vehicle_id IS NOT NULL OR auth_events.vehicle_name IS NOT NULL
ORDER BY name
LIMIT 500;

-- Before an account is deleted: keep its name on entries that only had its id.
-- name: NameAuthEvents :exec
UPDATE auth_events SET username_attempted = @name
WHERE user_id = @user_id AND username_attempted IS NULL;

-- name: PruneAuthEvents :execrows
DELETE FROM auth_events WHERE created_at < ?;

-- name: CountAuthEvents :one
SELECT COUNT(*) FROM auth_events;

-- name: CountRecentSecurityEvents :one
SELECT COUNT(*) FROM auth_events
WHERE created_at >= ? AND instr(event, '.') = 0 AND event NOT IN ('import_committed', 'import_undone');

-- Enforces the size limit: everyday entries go first (deletions after other
-- changes), then security events older than protected_since. Newer security
-- events are never removed for size.
-- name: TrimAuthEvents :execrows
DELETE FROM auth_events WHERE id IN (
  SELECT e.id FROM auth_events e
  WHERE instr(e.event, '.') > 0 OR e.event IN ('import_committed', 'import_undone')
     OR e.created_at < CAST(@protected_since AS INTEGER)
  ORDER BY CASE
      WHEN e.event LIKE '%.delete' THEN 1
      WHEN instr(e.event, '.') > 0 OR e.event IN ('import_committed', 'import_undone') THEN 0
      ELSE 2 END,
    e.id
  LIMIT @excess
);

-- name: SetDefaultVehicle :exec
UPDATE users SET default_vehicle_id = @default_vehicle_id, updated_at = @now WHERE id = @id;

-- name: ListSignInIPs :many
SELECT DISTINCT ip FROM auth_events
WHERE user_id = @user_id AND event = 'login_ok' AND created_at > @since AND ip IS NOT NULL;
