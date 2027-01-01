-- name: CreateAttachment :one
INSERT INTO attachments (user_id, vehicle_id, service_record_id, upgrade_id, expense_id, fuel_log_id, issue_id, kind, storage_key,
  mime_type, original_name, size_bytes, sha256, width, height, has_thumb, created_by, created_at)
VALUES (@user_id, @vehicle_id, @service_record_id, @upgrade_id, @expense_id, @fuel_log_id, @issue_id, @kind, @storage_key,
  @mime_type, @original_name, @size_bytes, @sha256, @width, @height, @has_thumb, @created_by, @now)
RETURNING *;

-- name: GetAttachment :one
SELECT * FROM attachments WHERE id = @id AND user_id = @user_id;

-- name: ListVehicleAttachments :many
SELECT * FROM attachments
WHERE vehicle_id = @vehicle_id AND user_id = @user_id
ORDER BY is_cover DESC, created_at DESC;

-- name: ListServiceAttachments :many
SELECT * FROM attachments WHERE service_record_id = @service_record_id AND user_id = @user_id ORDER BY created_at;

-- name: ListUpgradeAttachments :many
SELECT * FROM attachments WHERE upgrade_id = @upgrade_id AND user_id = @user_id ORDER BY created_at;

-- name: ListExpenseAttachments :many
SELECT * FROM attachments WHERE expense_id = @expense_id AND user_id = @user_id ORDER BY created_at;

-- name: ListFuelAttachments :many
SELECT * FROM attachments WHERE fuel_log_id = @fuel_log_id AND user_id = @user_id ORDER BY created_at;

-- name: ListVehicleFuelReceipts :many
-- Receipts on a vehicle's fill-ups, to mark them in the fuel log.
SELECT id, fuel_log_id, has_thumb FROM attachments
WHERE vehicle_id = @vehicle_id AND user_id = @user_id AND fuel_log_id IS NOT NULL
ORDER BY created_at;

-- name: DeleteAttachment :execrows
DELETE FROM attachments WHERE id = @id AND user_id = @user_id;

-- name: ClearCover :exec
UPDATE attachments SET is_cover = 0 WHERE vehicle_id = @vehicle_id AND user_id = @user_id AND is_cover = 1;

-- name: SetCover :execrows
UPDATE attachments SET is_cover = 1
WHERE id = @id AND user_id = @user_id AND kind = 'photo'
  AND service_record_id IS NULL AND upgrade_id IS NULL AND expense_id IS NULL AND fuel_log_id IS NULL AND issue_id IS NULL;

-- name: SetFirstCover :execrows
-- A vehicle's own photo becomes its cover when it has none. One statement, so
-- it never replaces a cover, however uploads overlap.
UPDATE attachments SET is_cover = 1
WHERE attachments.id = @id AND attachments.user_id = @user_id AND attachments.kind = 'photo'
  AND attachments.service_record_id IS NULL AND attachments.upgrade_id IS NULL AND attachments.expense_id IS NULL
  AND attachments.fuel_log_id IS NULL AND attachments.issue_id IS NULL
  AND NOT EXISTS (SELECT 1 FROM attachments c WHERE c.vehicle_id = attachments.vehicle_id AND c.is_cover = 1);

-- name: CoverForVehicles :many
SELECT id, vehicle_id FROM attachments WHERE user_id = ? AND is_cover = 1;

-- name: AllStorageKeys :many
SELECT storage_key FROM attachments;

-- name: UserStorageBytes :one
-- Stored files charged to a user: everything on the vehicles they own.
SELECT CAST(
  (SELECT COALESCE(SUM(a.size_bytes), 0) FROM attachments a WHERE a.user_id = @user_id) +
  (SELECT COALESCE(SUM(df.size_bytes), 0) FROM document_files df WHERE df.user_id = @user_id)
AS INTEGER);
