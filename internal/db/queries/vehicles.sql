-- name: ListVehicles :many
SELECT * FROM vehicles WHERE user_id = ? ORDER BY archived_at IS NOT NULL, year DESC, make, model;

-- name: GetVehicle :one
SELECT * FROM vehicles WHERE id = @id AND user_id = @user_id;

-- name: CreateVehicle :one
INSERT INTO vehicles (user_id, year, make, model, trim, vin, plate, odometer_unit,
  purchase_date, purchase_price_cents, purchase_odometer, notes, created_at, updated_at)
VALUES (@user_id, @year, @make, @model, @trim, @vin, @plate, @odometer_unit,
  @purchase_date, @purchase_price_cents, @purchase_odometer, @notes, @now, @now)
RETURNING *;

-- name: UpdateVehicle :one
UPDATE vehicles SET
  year = @year, make = @make, model = @model, trim = @trim, vin = @vin, plate = @plate,
  odometer_unit = @odometer_unit, purchase_date = @purchase_date,
  purchase_price_cents = @purchase_price_cents, purchase_odometer = @purchase_odometer,
  notes = @notes, archived_at = @archived_at, updated_at = @now
WHERE id = @id AND user_id = @user_id
RETURNING *;

-- name: DeleteVehicle :execrows
DELETE FROM vehicles WHERE id = @id AND user_id = @user_id;

-- name: VehicleMaxOdometer :one
-- Highest odometer reading known for a vehicle, across every record type.
SELECT CAST(max(
  coalesce((SELECT max(odometer) FROM fuel_logs f WHERE f.vehicle_id = @vehicle_id AND f.user_id = @user_id), 0),
  coalesce((SELECT max(odometer) FROM service_records s WHERE s.vehicle_id = @vehicle_id AND s.user_id = @user_id), 0),
  coalesce((SELECT max(max(coalesce(install_odometer, 0), coalesce(removed_odometer, 0)))
            FROM upgrades u WHERE u.vehicle_id = @vehicle_id AND u.user_id = @user_id), 0),
  coalesce((SELECT max(odometer) FROM expenses e WHERE e.vehicle_id = @vehicle_id AND e.user_id = @user_id), 0),
  coalesce((SELECT purchase_odometer FROM vehicles v WHERE v.id = @vehicle_id AND v.user_id = @user_id), 0)
) AS INTEGER) AS max_odometer;

-- name: VehicleFuelOdometerReadings :many
-- Fuel-log odometer readings since a time, for mileage projection.
SELECT filled_at, CAST(odometer AS INTEGER) AS odometer
FROM fuel_logs
WHERE vehicle_id = @vehicle_id AND user_id = @user_id AND odometer IS NOT NULL AND filled_at >= @since_unix
ORDER BY filled_at DESC
LIMIT 2000; -- bounds work per request; the projection uses one reading per day

-- name: VehicleDatedOdometerReadings :many
-- Odometer readings from service records, upgrades, expenses and the purchase, dated
-- on or after a civil date, for mileage projection. At most 2000, newest first.
SELECT day, odometer FROM (
SELECT CAST(service_date AS TEXT) AS day, CAST(odometer AS INTEGER) AS odometer
FROM service_records s
WHERE s.vehicle_id = @vehicle_id AND s.user_id = @user_id AND s.odometer IS NOT NULL AND s.service_date >= @since_day
UNION ALL
SELECT CAST(install_date AS TEXT), CAST(install_odometer AS INTEGER)
FROM upgrades u
WHERE u.vehicle_id = @vehicle_id AND u.user_id = @user_id AND u.install_date IS NOT NULL
  AND u.install_odometer IS NOT NULL AND u.install_date >= @since_day
UNION ALL
SELECT CAST(removed_date AS TEXT), CAST(removed_odometer AS INTEGER)
FROM upgrades u
WHERE u.vehicle_id = @vehicle_id AND u.user_id = @user_id AND u.removed_date IS NOT NULL
  AND u.removed_odometer IS NOT NULL AND u.removed_date >= @since_day
UNION ALL
SELECT CAST(expense_date AS TEXT), CAST(odometer AS INTEGER)
FROM expenses e
WHERE e.vehicle_id = @vehicle_id AND e.user_id = @user_id AND e.odometer IS NOT NULL AND e.expense_date >= @since_day
UNION ALL
SELECT CAST(purchase_date AS TEXT), CAST(purchase_odometer AS INTEGER)
FROM vehicles v
WHERE v.id = @vehicle_id AND v.user_id = @user_id AND v.purchase_date IS NOT NULL
  AND v.purchase_odometer IS NOT NULL AND v.purchase_date >= @since_day
)
ORDER BY day DESC
LIMIT 2000;
