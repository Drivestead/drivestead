-- name: ListServiceTypes :many
SELECT * FROM service_types WHERE user_id = ? ORDER BY archived_at IS NOT NULL, name;

-- name: GetServiceType :one
SELECT * FROM service_types WHERE id = @id AND user_id = @user_id;

-- name: CreateServiceType :one
INSERT INTO service_types (user_id, name) VALUES (?, ?) RETURNING *;

-- name: UpdateServiceType :one
UPDATE service_types SET name = @name, archived_at = @archived_at
WHERE id = @id AND user_id = @user_id RETURNING *;

-- name: DeleteUnusedServiceType :execrows
DELETE FROM service_types WHERE service_types.id = @id AND service_types.user_id = @user_id
  AND NOT EXISTS (SELECT 1 FROM service_records WHERE service_records.service_type_id = service_types.id)
  AND NOT EXISTS (SELECT 1 FROM reminders WHERE reminders.service_type_id = service_types.id);

-- name: ListServiceRecords :many
SELECT service_records.*, service_types.name AS type_name
FROM service_records JOIN service_types ON service_types.id = service_records.service_type_id
WHERE service_records.vehicle_id = @vehicle_id AND service_records.user_id = @user_id
ORDER BY service_records.service_date DESC, service_records.id DESC;

-- name: ListAllServiceRecords :many
SELECT service_records.*, service_types.name AS type_name
FROM service_records JOIN service_types ON service_types.id = service_records.service_type_id
WHERE service_records.user_id = ?
ORDER BY service_records.vehicle_id, service_records.service_date;

-- name: GetServiceRecord :one
SELECT service_records.*, service_types.name AS type_name
FROM service_records JOIN service_types ON service_types.id = service_records.service_type_id
WHERE service_records.id = @id AND service_records.user_id = @user_id;

-- name: CreateServiceRecord :one
INSERT INTO service_records (user_id, vehicle_id, service_type_id, service_date, odometer,
  performed_by, shop_name, cost_cents, notes, is_repair, created_by, created_at, updated_at)
VALUES (@user_id, @vehicle_id, @service_type_id, @service_date, @odometer,
  @performed_by, @shop_name, @cost_cents, @notes, @is_repair, @created_by, @now, @now)
RETURNING *;

-- name: UpdateServiceRecord :one
UPDATE service_records SET
  service_type_id = @service_type_id, service_date = @service_date, odometer = @odometer,
  performed_by = @performed_by, shop_name = @shop_name, cost_cents = @cost_cents,
  notes = @notes, is_repair = COALESCE(sqlc.narg(is_repair), is_repair), updated_at = @now
WHERE id = @id AND user_id = @user_id
RETURNING *;

-- name: DeleteServiceRecord :execrows
DELETE FROM service_records WHERE id = @id AND user_id = @user_id;

-- name: ListServiceParts :many
SELECT * FROM service_parts WHERE service_record_id = @service_record_id AND user_id = @user_id ORDER BY id;

-- name: ListAllServiceParts :many
SELECT * FROM service_parts WHERE user_id = ? ORDER BY service_record_id, id;

-- name: CreateServicePart :exec
INSERT INTO service_parts (user_id, service_record_id, name, brand, part_number, quantity, unit_cost_cents)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: DeleteServiceParts :exec
DELETE FROM service_parts WHERE service_record_id = @service_record_id AND user_id = @user_id;
