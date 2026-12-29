-- name: ListFuelLogs :many
SELECT * FROM fuel_logs WHERE vehicle_id = @vehicle_id AND user_id = @user_id ORDER BY filled_at, odometer, id;

-- name: ListAllFuelLogs :many
SELECT * FROM fuel_logs WHERE user_id = ? ORDER BY vehicle_id, filled_at, odometer, id;

-- name: GetFuelLog :one
SELECT * FROM fuel_logs WHERE id = @id AND user_id = @user_id;

-- name: CreateFuelLog :one
INSERT INTO fuel_logs (user_id, vehicle_id, filled_at, odometer, trip_distance_tenths, volume_milli, volume_unit,
  price_per_unit_mills, total_cost_cents, is_full, missed_previous, unusual, station, fuel_grade, notes, created_by, created_at, updated_at)
VALUES (@user_id, @vehicle_id, @filled_at, @odometer, @trip_distance_tenths, @volume_milli, @volume_unit,
  @price_per_unit_mills, @total_cost_cents, @is_full, @missed_previous, @unusual, @station, @fuel_grade, @notes, @created_by, @now, @now)
RETURNING *;

-- name: UpdateFuelLog :one
UPDATE fuel_logs SET
  filled_at = @filled_at, odometer = @odometer, trip_distance_tenths = @trip_distance_tenths, volume_milli = @volume_milli, volume_unit = @volume_unit,
  price_per_unit_mills = @price_per_unit_mills, total_cost_cents = @total_cost_cents,
  is_full = @is_full, missed_previous = @missed_previous, unusual = @unusual, station = @station, fuel_grade = @fuel_grade, notes = @notes,
  updated_at = @now
WHERE id = @id AND user_id = @user_id
RETURNING *;

-- name: DeleteFuelLog :execrows
DELETE FROM fuel_logs WHERE id = @id AND user_id = @user_id;

-- name: LastFuelLog :one
-- The most recent fill-up this person entered, used to default the vehicle on the fill-up form.
SELECT * FROM fuel_logs WHERE coalesce(created_by, user_id) = ? ORDER BY created_at DESC, id DESC LIMIT 1;

-- name: LatestFuelLogForVehicle :one
SELECT * FROM fuel_logs WHERE vehicle_id = @vehicle_id AND user_id = @user_id
ORDER BY filled_at DESC, id DESC LIMIT 1;

-- name: ListFuelStations :many
SELECT * FROM fuel_stations WHERE user_id = ? ORDER BY last_used_at DESC, name;

-- name: UpsertFuelStation :exec
INSERT INTO fuel_stations (user_id, name, last_used_at) VALUES (?, ?, ?)
ON CONFLICT (user_id, name) DO UPDATE SET last_used_at = max(last_used_at, excluded.last_used_at);

-- name: DeleteFuelStation :execrows
DELETE FROM fuel_stations WHERE id = @id AND user_id = @user_id;

-- name: ListFuelGrades :many
SELECT * FROM fuel_grades WHERE user_id = ? ORDER BY last_used_at DESC, name;

-- name: UpsertFuelGrade :exec
INSERT INTO fuel_grades (user_id, name, last_used_at) VALUES (?, ?, ?)
ON CONFLICT (user_id, name) DO UPDATE SET last_used_at = max(last_used_at, excluded.last_used_at);

-- name: DeleteFuelGrade :execrows
DELETE FROM fuel_grades WHERE id = @id AND user_id = @user_id;
