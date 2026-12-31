-- name: CreateImportBatch :one
INSERT INTO import_batches (user_id, source, file_name, file_sha256, fuel_count, service_count, upgrade_count,
  skipped_count, error_count, created_at, vehicle_count, expense_count, reminder_count, warranty_count)
VALUES (@user_id, @source, @file_name, @file_sha256, @fuel_count, @service_count, @upgrade_count,
  @skipped_count, @error_count, @now, @vehicle_count, @expense_count, @reminder_count, @warranty_count)
RETURNING *;

-- name: AddImportRecord :exec
INSERT INTO import_records (batch_id, user_id, entity, entity_id) VALUES (?, ?, ?, ?);

-- name: ListImportBatches :many
SELECT import_batches.*,
  (SELECT count(*) FROM import_records WHERE import_records.batch_id = import_batches.id)
    + (SELECT count(*) FROM import_extra_records WHERE import_extra_records.batch_id = import_batches.id
      AND entity <> 'category') AS remaining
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
    WHERE import_records.batch_id = @batch_id AND import_records.user_id = @user_id AND entity = 'fuel')
  OR attachments.expense_id IN (SELECT entity_id FROM import_extra_records
    WHERE import_extra_records.batch_id = @batch_id AND import_extra_records.user_id = @user_id AND entity = 'expense'));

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

-- name: AddImportExtraRecord :exec
INSERT INTO import_extra_records (batch_id, user_id, entity, entity_id) VALUES (?, ?, ?, ?);

-- name: UndoImportExpenses :execrows
DELETE FROM expenses WHERE expenses.user_id = @user_id AND expenses.id IN (
  SELECT entity_id FROM import_extra_records WHERE batch_id = @batch_id AND import_extra_records.user_id = @user_id AND entity = 'expense');

-- name: UndoImportReminders :execrows
DELETE FROM reminders WHERE reminders.user_id = @user_id AND reminders.id IN (
  SELECT entity_id FROM import_extra_records WHERE batch_id = @batch_id AND import_extra_records.user_id = @user_id AND entity = 'reminder');

-- name: UndoImportWarranties :execrows
DELETE FROM warranties WHERE warranties.user_id = @user_id AND warranties.id IN (
  SELECT entity_id FROM import_extra_records WHERE batch_id = @batch_id AND import_extra_records.user_id = @user_id AND entity = 'warranty');

-- name: UndoImportVehicles :execrows
-- Only vehicles that hold nothing: deleting one takes everything on it along,
-- and what was added after the import must not be lost. Run after the rows of
-- the import itself are gone.
DELETE FROM vehicles WHERE vehicles.user_id = @user_id AND vehicles.id IN (
    SELECT entity_id FROM import_extra_records WHERE batch_id = @batch_id AND import_extra_records.user_id = @user_id AND entity = 'vehicle')
  AND NOT EXISTS (SELECT 1 FROM fuel_logs x WHERE x.vehicle_id = vehicles.id)
  AND NOT EXISTS (SELECT 1 FROM service_records x WHERE x.vehicle_id = vehicles.id)
  AND NOT EXISTS (SELECT 1 FROM upgrades x WHERE x.vehicle_id = vehicles.id)
  AND NOT EXISTS (SELECT 1 FROM expenses x WHERE x.vehicle_id = vehicles.id)
  AND NOT EXISTS (SELECT 1 FROM expense_recurrences x WHERE x.vehicle_id = vehicles.id)
  AND NOT EXISTS (SELECT 1 FROM reminders x WHERE x.vehicle_id = vehicles.id)
  AND NOT EXISTS (SELECT 1 FROM warranties x WHERE x.vehicle_id = vehicles.id)
  AND NOT EXISTS (SELECT 1 FROM documents x WHERE x.vehicle_id = vehicles.id)
  AND NOT EXISTS (SELECT 1 FROM tire_sets x WHERE x.vehicle_id = vehicles.id)
  AND NOT EXISTS (SELECT 1 FROM wheels x WHERE x.vehicle_id = vehicles.id)
  AND NOT EXISTS (SELECT 1 FROM issues x WHERE x.vehicle_id = vehicles.id)
  AND NOT EXISTS (SELECT 1 FROM attachments x WHERE x.vehicle_id = vehicles.id);

-- name: ArchiveImportedVehicle :exec
UPDATE vehicles SET archived_at = @now WHERE id = @id AND user_id = @user_id;

-- name: CompleteImportedReminder :exec
UPDATE reminders SET completed_at = @now WHERE id = @id AND user_id = @user_id;

-- name: UndoImportCategories :execrows
-- Run after the imported expenses are gone.
DELETE FROM expense_categories WHERE expense_categories.user_id = @user_id AND expense_categories.id IN (
    SELECT entity_id FROM import_extra_records WHERE batch_id = @batch_id AND import_extra_records.user_id = @user_id AND entity = 'category')
  AND NOT EXISTS (SELECT 1 FROM expenses x WHERE x.category_id = expense_categories.id)
  AND NOT EXISTS (SELECT 1 FROM expense_recurrences x WHERE x.category_id = expense_categories.id);
