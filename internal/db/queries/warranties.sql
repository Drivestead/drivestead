-- Warranties, with the record each one covers (for display).

-- name: ListAccessibleWarranties :many
SELECT sqlc.embed(warranties),
  CAST(COALESCE(st.name, u.name, '') AS TEXT) AS record_name,
  CAST(COALESCE(sr.service_date, u.install_date, '') AS TEXT) AS record_date,
  CAST(COALESCE(u.status, '') AS TEXT) AS upgrade_status
FROM warranties
LEFT JOIN service_records sr ON sr.id = warranties.service_record_id
LEFT JOIN service_types st ON st.id = sr.service_type_id
LEFT JOIN upgrades u ON u.id = warranties.upgrade_id
WHERE warranties.vehicle_id IN (SELECT vehicle_id FROM vehicle_access WHERE vehicle_access.user_id = ?)
ORDER BY warranties.vehicle_id, warranties.id;

-- name: ListAllWarranties :many
-- For the notification job; notices go to the vehicle owner.
SELECT sqlc.embed(warranties), CAST(COALESCE(u.status, '') AS TEXT) AS upgrade_status
FROM warranties LEFT JOIN upgrades u ON u.id = warranties.upgrade_id
ORDER BY warranties.user_id, warranties.vehicle_id, warranties.id;

-- name: GetWarranty :one
SELECT * FROM warranties WHERE id = @id AND user_id = @user_id;

-- name: WarrantyRef :one
-- For the access check: a warranty follows the record it covers, so whoever
-- may change that record may change its warranties.
SELECT warranties.vehicle_id, warranties.user_id,
  COALESCE(sr.created_by, u.created_by) AS created_by
FROM warranties
LEFT JOIN service_records sr ON sr.id = warranties.service_record_id
LEFT JOIN upgrades u ON u.id = warranties.upgrade_id
WHERE warranties.id = ?;

-- name: CountVehicleWarranties :one
SELECT count(*) FROM warranties WHERE vehicle_id = ?;

-- name: CreateWarranty :one
INSERT INTO warranties (user_id, vehicle_id, service_record_id, upgrade_id, name, end_date, end_odometer, notes,
  push_notified_state, email_notified_state, created_at, updated_at)
VALUES (@user_id, @vehicle_id, @service_record_id, @upgrade_id, @name, @end_date, @end_odometer, @notes,
  @push_notified_state, @email_notified_state, @now, @now)
RETURNING *;

-- name: UpdateWarranty :one
UPDATE warranties SET service_record_id = @service_record_id, upgrade_id = @upgrade_id, name = @name,
  end_date = @end_date, end_odometer = @end_odometer, notes = @notes,
  push_notified_state = @push_notified_state, email_notified_state = @email_notified_state, updated_at = @now
WHERE id = @id AND user_id = @user_id
RETURNING *;

-- name: DeleteWarranty :execrows
DELETE FROM warranties WHERE id = @id AND user_id = @user_id;

-- name: SetWarrantyPushNotified :exec
UPDATE warranties SET push_notified_state = ? WHERE id = ?;

-- name: SetWarrantyEmailNotified :exec
UPDATE warranties SET email_notified_state = ? WHERE id = ?;
