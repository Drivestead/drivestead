-- Tires and wheels. Every query here is for one vehicle; the handlers resolve
-- the caller's access to it first (see access.go).

-- name: ListTireSets :many
SELECT * FROM tire_sets WHERE vehicle_id = @vehicle_id AND user_id = @user_id ORDER BY id;

-- name: ListTires :many
SELECT tires.* FROM tires JOIN tire_sets s ON s.id = tires.set_id
WHERE tires.vehicle_id = @vehicle_id AND s.user_id = @user_id ORDER BY tires.id;

-- name: ListTireFits :many
SELECT * FROM tire_fits WHERE vehicle_id = ? ORDER BY on_date, on_odometer, id;

-- name: ListTireReadings :many
SELECT * FROM tire_readings WHERE vehicle_id = ? ORDER BY measured_on, odometer, id;

-- name: ListWheels :many
SELECT sqlc.embed(wheels), u.name AS upgrade_name,
  CAST(COALESCE((SELECT a.id FROM attachments a WHERE a.upgrade_id = u.id AND a.has_thumb = 1 ORDER BY a.kind = 'photo' DESC, a.id LIMIT 1), 0) AS INTEGER) AS photo_id
FROM wheels LEFT JOIN upgrades u ON u.id = wheels.upgrade_id
WHERE wheels.vehicle_id = @vehicle_id AND wheels.user_id = @user_id ORDER BY wheels.id;

-- name: ListTireServices :many
-- The service records that tires were bought with, or were moved on.
SELECT id, service_date, cost_cents FROM service_records r
WHERE r.vehicle_id = @vehicle_id AND r.user_id = @user_id
  AND (r.id IN (SELECT bought_service_id FROM tires t WHERE t.vehicle_id = @vehicle_id)
    OR r.id IN (SELECT service_record_id FROM tire_fits f WHERE f.vehicle_id = @vehicle_id));

-- name: VehiclesWithTiresOn :many
-- Vehicles in use with a tire on, for the schedule entry and its alerts.
SELECT DISTINCT v.id, v.user_id FROM vehicles v JOIN tire_fits f ON f.vehicle_id = v.id
WHERE f.off_date IS NULL AND v.archived_at IS NULL ORDER BY v.id;

-- name: TireSetRef :one
SELECT vehicle_id, user_id, created_by FROM tire_sets WHERE id = ?;

-- name: TireRef :one
SELECT s.vehicle_id, s.user_id, s.created_by FROM tires t JOIN tire_sets s ON s.id = t.set_id WHERE t.id = ?;

-- name: WheelRef :one
SELECT vehicle_id, user_id, created_by FROM wheels WHERE id = ?;

-- name: CreateTireSet :one
INSERT INTO tire_sets (user_id, vehicle_id, name, kind, stored_at, notes, created_by, created_at, updated_at)
VALUES (@user_id, @vehicle_id, @name, @kind, @stored_at, @notes, @created_by, @now, @now) RETURNING *;

-- name: UpdateTireSet :exec
UPDATE tire_sets SET name = @name, kind = @kind, stored_at = @stored_at, notes = @notes, updated_at = @now
WHERE id = @id AND vehicle_id = @vehicle_id;

-- name: StoreTireSet :exec
UPDATE tire_sets SET stored_at = @stored_at, updated_at = @now WHERE id = @id AND vehicle_id = @vehicle_id;

-- name: DeleteTireSet :execrows
DELETE FROM tire_sets WHERE id = @id AND vehicle_id = @vehicle_id;

-- name: CreateTire :one
INSERT INTO tires (vehicle_id, set_id, brand, model, size, date_code, directional, new_depth_um, replace_at_um,
  age_check_years, wheel_id, bought_service_id, price_cents, retired_on)
VALUES (@vehicle_id, @set_id, @brand, @model, @size, @date_code, @directional, @new_depth_um, @replace_at_um,
  @age_check_years, @wheel_id, @bought_service_id, @price_cents, @retired_on) RETURNING *;

-- name: UpdateTire :exec
UPDATE tires SET brand = @brand, model = @model, size = @size, date_code = @date_code, directional = @directional,
  new_depth_um = @new_depth_um, replace_at_um = @replace_at_um, age_check_years = @age_check_years,
  wheel_id = @wheel_id, bought_service_id = @bought_service_id, price_cents = @price_cents
WHERE id = @id AND vehicle_id = @vehicle_id;

-- name: RetireTire :exec
UPDATE tires SET retired_on = @retired_on WHERE id = @id AND vehicle_id = @vehicle_id;

-- name: DeleteTire :execrows
DELETE FROM tires WHERE id = @id AND vehicle_id = @vehicle_id;

-- name: SetTirePushNotified :exec
UPDATE tires SET push_notified_state = ? WHERE id = ?;

-- name: SetTireEmailNotified :exec
UPDATE tires SET email_notified_state = ? WHERE id = ?;

-- name: CreateTireFit :exec
INSERT INTO tire_fits (vehicle_id, tire_id, position, on_date, on_odometer, service_record_id, created_by)
VALUES (@vehicle_id, @tire_id, @position, @on_date, @on_odometer, @service_record_id, @created_by);

-- name: EndTireFit :exec
UPDATE tire_fits SET off_date = @off_date, off_odometer = @off_odometer WHERE id = @id AND vehicle_id = @vehicle_id;

-- name: ReopenTireFit :exec
UPDATE tire_fits SET off_date = NULL, off_odometer = NULL WHERE id = @id AND vehicle_id = @vehicle_id;

-- name: DeleteTireFit :exec
DELETE FROM tire_fits WHERE id = @id AND vehicle_id = @vehicle_id;

-- name: SaveTireReading :exec
INSERT INTO tire_readings (vehicle_id, tire_id, measured_on, odometer, depth_um, inner_um, center_um, outer_um, created_by)
VALUES (@vehicle_id, @tire_id, @measured_on, @odometer, @depth_um, @inner_um, @center_um, @outer_um, @created_by)
ON CONFLICT (tire_id, measured_on, odometer) DO UPDATE SET
  depth_um = excluded.depth_um, inner_um = excluded.inner_um, center_um = excluded.center_um, outer_um = excluded.outer_um;

-- name: DeleteTireReading :exec
DELETE FROM tire_readings WHERE id = @id AND vehicle_id = @vehicle_id;

-- name: CreateWheel :one
INSERT INTO wheels (user_id, vehicle_id, brand, model, diameter_hundredths, width_hundredths, offset_mm, bolt_pattern,
  finish, upgrade_id, created_by, created_at, updated_at)
VALUES (@user_id, @vehicle_id, @brand, @model, @diameter_hundredths, @width_hundredths, @offset_mm, @bolt_pattern,
  @finish, @upgrade_id, @created_by, @now, @now) RETURNING *;

-- name: UpdateWheel :exec
UPDATE wheels SET brand = @brand, model = @model, diameter_hundredths = @diameter_hundredths,
  width_hundredths = @width_hundredths, offset_mm = @offset_mm, bolt_pattern = @bolt_pattern, finish = @finish,
  upgrade_id = @upgrade_id, updated_at = @now
WHERE id = @id AND vehicle_id = @vehicle_id;

-- name: DeleteWheel :execrows
DELETE FROM wheels WHERE id = @id AND vehicle_id = @vehicle_id;
