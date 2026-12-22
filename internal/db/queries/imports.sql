-- name: CreateImportBatch :one
INSERT INTO import_batches (user_id, source, file_name, file_sha256, fuel_count, service_count, upgrade_count,
  skipped_count, error_count, created_at)
VALUES (@user_id, @source, @file_name, @file_sha256, @fuel_count, @service_count, @upgrade_count,
  @skipped_count, @error_count, @now)
RETURNING *;

-- name: AddImportRecord :exec
INSERT INTO import_records (batch_id, user_id, entity, entity_id) VALUES (?, ?, ?, ?);

-- name: ListImportBatches :many
SELECT import_batches.*,
  (SELECT count(*) FROM import_records WHERE import_records.batch_id = import_batches.id) AS remaining
FROM import_batches WHERE import_batches.user_id = ? ORDER BY import_batches.created_at DESC, import_batches.id DESC LIMIT 50;

-- name: GetImportBatch :one
SELECT * FROM import_batches WHERE id = @id AND user_id = @user_id;

-- name: ImportedAttachmentKeys :many
-- Files attached (after the import) to records an import created.
SELECT attachments.storage_key FROM attachments
WHERE attachments.user_id = @user_id AND (
  attachments.service_record_id IN (SELECT entity_id FROM import_records
    WHERE import_records.batch_id = @batch_id AND import_records.user_id = @user_id AND entity = 'service')
  OR attachments.upgrade_id IN (SELECT entity_id FROM import_records
    WHERE import_records.batch_id = @batch_id AND import_records.user_id = @user_id AND entity = 'upgrade')
  OR attachments.fuel_log_id IN (SELECT entity_id FROM import_records
    WHERE import_records.batch_id = @batch_id AND import_records.user_id = @user_id AND entity = 'fuel'));

-- name: UndoImportFuel :execrows
DELETE FROM fuel_logs WHERE fuel_logs.user_id = @user_id AND fuel_logs.id IN (
  SELECT entity_id FROM import_records WHERE batch_id = @batch_id AND import_records.user_id = @user_id AND entity = 'fuel');

-- name: UndoImportService :execrows
DELETE FROM service_records WHERE service_records.user_id = @user_id AND service_records.id IN (
  SELECT entity_id FROM import_records WHERE batch_id = @batch_id AND import_records.user_id = @user_id AND entity = 'service');

-- name: UndoImportUpgrades :execrows
DELETE FROM upgrades WHERE upgrades.user_id = @user_id AND upgrades.id IN (
  SELECT entity_id FROM import_records WHERE batch_id = @batch_id AND import_records.user_id = @user_id AND entity = 'upgrade');

-- name: MarkImportUndone :exec
UPDATE import_batches SET undone_at = @now WHERE id = @id AND user_id = @user_id;

-- name: ImportedServiceTypes :many
SELECT DISTINCT service_types.id, service_types.name FROM import_records
JOIN service_records ON service_records.id = import_records.entity_id AND import_records.entity = 'service'
JOIN service_types ON service_types.id = service_records.service_type_id
WHERE import_records.batch_id = @batch_id AND import_records.user_id = @user_id;
