-- name: ListUpgrades :many
SELECT * FROM upgrades WHERE vehicle_id = @vehicle_id AND user_id = @user_id
ORDER BY CASE status WHEN 'planned' THEN 1 WHEN 'installed' THEN 0 ELSE 2 END, install_date DESC, id DESC;

-- name: ListAllUpgrades :many
SELECT * FROM upgrades WHERE user_id = ? ORDER BY vehicle_id, id;

-- name: GetUpgrade :one
SELECT * FROM upgrades WHERE id = @id AND user_id = @user_id;

-- name: CreateUpgrade :one
INSERT INTO upgrades (user_id, vehicle_id, category, name, brand, part_number, cost_cents, status,
  install_date, install_odometer, removed_date, removed_odometer, notes, created_by, created_at, updated_at)
VALUES (@user_id, @vehicle_id, @category, @name, @brand, @part_number, @cost_cents, @status,
  @install_date, @install_odometer, @removed_date, @removed_odometer, @notes, @created_by, @now, @now)
RETURNING *;

-- name: UpdateUpgrade :one
UPDATE upgrades SET
  category = @category, name = @name, brand = @brand, part_number = @part_number,
  cost_cents = @cost_cents, status = @status, install_date = @install_date,
  install_odometer = @install_odometer, removed_date = @removed_date,
  removed_odometer = @removed_odometer, notes = @notes, updated_at = @now
WHERE id = @id AND user_id = @user_id
RETURNING *;

-- name: DeleteUpgrade :execrows
DELETE FROM upgrades WHERE id = @id AND user_id = @user_id;

-- name: UpgradeCategories :many
SELECT DISTINCT category FROM upgrades WHERE user_id = ? ORDER BY category;
