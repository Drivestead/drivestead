-- Per-vehicle sharing. The vehicle_access view (migration 0009) is the only
-- place that decides who can reach which vehicle.

-- name: GetVehicleWithAccess :one
SELECT sqlc.embed(vehicles), CAST(a.level AS TEXT) AS level
FROM vehicle_access a JOIN vehicles ON vehicles.id = a.vehicle_id
WHERE a.vehicle_id = @vehicle_id AND a.user_id = @user_id
ORDER BY CASE a.level WHEN 'owner' THEN 0 WHEN 'log' THEN 1 ELSE 2 END
LIMIT 1;

-- name: ListAccessibleVehicles :many
SELECT sqlc.embed(vehicles), CAST(a.level AS TEXT) AS level, CAST(o.username AS TEXT) AS owner_username
FROM vehicle_access a
JOIN vehicles ON vehicles.id = a.vehicle_id
JOIN users o ON o.id = vehicles.user_id
WHERE a.user_id = ?
ORDER BY a.level <> 'owner', vehicles.archived_at IS NOT NULL, vehicles.year DESC, vehicles.make, vehicles.model;

-- name: ListVehicleSharedWith :many
-- Everyone other than the owner who can reach a vehicle (owner's view).
SELECT u.id, u.username, u.disabled_at, CAST(a.level AS TEXT) AS level
FROM vehicle_access a JOIN users u ON u.id = a.user_id
WHERE a.vehicle_id = @vehicle_id AND a.level <> 'owner'
ORDER BY u.username;

-- name: ListAccessibleFuelLogs :many
SELECT * FROM fuel_logs
WHERE vehicle_id IN (SELECT vehicle_id FROM vehicle_access WHERE vehicle_access.user_id = ?)
ORDER BY vehicle_id, filled_at, odometer, id;

-- name: ListAccessibleServiceRecords :many
SELECT service_records.*, service_types.name AS type_name
FROM service_records JOIN service_types ON service_types.id = service_records.service_type_id
WHERE service_records.vehicle_id IN (SELECT vehicle_id FROM vehicle_access WHERE vehicle_access.user_id = ?)
ORDER BY service_records.vehicle_id, service_records.service_date;

-- name: ListAccessibleServiceParts :many
SELECT service_parts.* FROM service_parts
JOIN service_records ON service_records.id = service_parts.service_record_id
WHERE service_records.vehicle_id IN (SELECT vehicle_id FROM vehicle_access WHERE vehicle_access.user_id = ?)
ORDER BY service_parts.service_record_id, service_parts.id;

-- name: ListAccessibleUpgrades :many
SELECT * FROM upgrades
WHERE vehicle_id IN (SELECT vehicle_id FROM vehicle_access WHERE vehicle_access.user_id = ?)
ORDER BY vehicle_id, id;

-- name: ListAccessibleReminders :many
SELECT * FROM reminders
WHERE vehicle_id IN (SELECT vehicle_id FROM vehicle_access WHERE vehicle_access.user_id = ?)
ORDER BY completed_at IS NOT NULL, vehicle_id, id;

-- Record references: find the vehicle and creator of a record by its ID so
-- the caller's access to that vehicle can be checked. Never returned to
-- clients directly.

-- name: FuelLogRef :one
SELECT vehicle_id, user_id, created_by FROM fuel_logs WHERE id = ?;

-- name: ServiceRecordRef :one
SELECT vehicle_id, user_id, created_by FROM service_records WHERE id = ?;

-- name: UpgradeRef :one
SELECT vehicle_id, user_id, created_by FROM upgrades WHERE id = ?;

-- name: ReminderRef :one
SELECT vehicle_id, user_id, created_by FROM reminders WHERE id = ?;

-- name: AttachmentRef :one
-- private = a receipt on an expense in a category that is not shared.
SELECT vehicle_id, user_id, created_by,
  CAST(EXISTS (SELECT 1 FROM expenses e JOIN expense_categories c ON c.id = e.category_id
               WHERE e.id = attachments.expense_id AND c.shared = 0) AS INTEGER) AS private
FROM attachments WHERE attachments.id = ?;

-- name: UsernamesByIDs :many
SELECT id, username FROM users WHERE id IN (sqlc.slice('ids'));

-- Admin: access policies and grants.

-- name: GetVehicleAccessPolicy :one
SELECT * FROM vehicle_access_policies WHERE user_id = ?;

-- name: ListVehicleAccessPolicies :many
SELECT p.user_id, p.mode, p.all_level,
  (SELECT count(*) FROM vehicle_grants g WHERE g.user_id = p.user_id) AS grant_count
FROM vehicle_access_policies p;

-- name: UpsertVehicleAccessPolicy :exec
INSERT INTO vehicle_access_policies (user_id, mode, all_level, updated_by, updated_at)
VALUES (@user_id, @mode, @all_level, @updated_by, @now)
ON CONFLICT (user_id) DO UPDATE SET mode = excluded.mode, all_level = excluded.all_level,
  updated_by = excluded.updated_by, updated_at = excluded.updated_at;

-- name: DeleteVehicleAccessPolicy :exec
DELETE FROM vehicle_access_policies WHERE user_id = ?;

-- name: ListVehicleGrants :many
SELECT * FROM vehicle_grants WHERE user_id = ? ORDER BY vehicle_id;

-- name: DeleteVehicleGrants :exec
DELETE FROM vehicle_grants WHERE user_id = ?;

-- name: InsertVehicleGrant :exec
INSERT INTO vehicle_grants (vehicle_id, user_id, level, granted_by, created_at)
VALUES (@vehicle_id, @user_id, @level, @granted_by, @now);

-- name: ListEffectiveSharedAccess :many
-- A user's access to vehicles they don't own, as the view computes it.
SELECT vehicle_id, CAST(level AS TEXT) AS level FROM vehicle_access
WHERE vehicle_access.user_id = ? AND level <> 'owner';

-- name: ListVehiclesForAdmin :many
-- Minimal vehicle list for choosing grants: no VIN, plate, prices or notes.
SELECT v.id, v.year, v.make, v.model, v.user_id, u.username AS owner_username, v.archived_at
FROM vehicles v JOIN users u ON u.id = v.user_id
ORDER BY u.username, v.year DESC, v.make, v.model;
