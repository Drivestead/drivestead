-- Documents are always addressed with the vehicle owner's user_id, which the
-- handler takes from the vehicle after the access check.

-- name: CreateDocument :one
INSERT INTO documents (user_id, vehicle_id, doc_type, label, number, issuer, issued_on, expires_on,
  remind_days, notes, created_at, updated_at)
VALUES (@user_id, @vehicle_id, @doc_type, @label, @number, @issuer, @issued_on, @expires_on,
  @remind_days, @notes, @now, @now)
RETURNING *;

-- name: GetDocumentByID :one
-- Unscoped lookup: the caller must run the vehicle access check on the
-- returned vehicle_id before using the row.
SELECT * FROM documents WHERE id = ?;

-- name: ListVehicleDocuments :many
SELECT * FROM documents WHERE vehicle_id = @vehicle_id AND user_id = @user_id
ORDER BY expires_on IS NULL, expires_on, id;

-- name: UpdateDocument :one
-- last_notified_state is reset by the caller when the expiry date changes,
-- so a renewed document starts a fresh notice cycle.
UPDATE documents SET
  doc_type = @doc_type, label = @label, number = @number, issuer = @issuer, issued_on = @issued_on,
  expires_on = @expires_on, remind_days = @remind_days, notes = @notes,
  last_notified_state = @last_notified_state, last_notified_at = @last_notified_at, updated_at = @now
WHERE id = @id AND user_id = @user_id
RETURNING *;

-- name: DeleteDocument :execrows
DELETE FROM documents WHERE id = @id AND user_id = @user_id;

-- name: ListExpiringDocumentsAllUsers :many
SELECT * FROM documents WHERE expires_on IS NOT NULL ORDER BY user_id, vehicle_id, expires_on;

-- name: SetDocumentNotified :exec
UPDATE documents SET last_notified_state = ?, last_notified_at = ? WHERE id = ?;

-- name: CreateDocumentFile :one
-- Inserts only while the document has fewer than @max_files files; no row
-- (sql.ErrNoRows) means the limit was reached. The single write connection
-- serialises this check with the insert.
INSERT INTO document_files (document_id, user_id, storage_key, mime_type, original_name, size_bytes,
  sha256, width, height, has_thumb, created_at)
SELECT @document_id, @user_id, @storage_key, @mime_type, @original_name, @size_bytes,
  @sha256, @width, @height, @has_thumb, @now
WHERE (SELECT count(*) FROM document_files df WHERE df.document_id = @document_id) < @max_files
RETURNING *;

-- name: GetDocumentFileByID :one
-- Unscoped: the caller checks access to the document's vehicle.
SELECT f.*, d.vehicle_id FROM document_files f JOIN documents d ON d.id = f.document_id WHERE f.id = ?;

-- name: ListDocumentFiles :many
SELECT * FROM document_files WHERE document_id = ? ORDER BY id;

-- name: ListVehicleDocumentFiles :many
SELECT f.* FROM document_files f JOIN documents d ON d.id = f.document_id
WHERE d.vehicle_id = @vehicle_id AND d.user_id = @user_id ORDER BY f.document_id, f.id;

-- name: ListUserDocumentFileKeys :many
SELECT storage_key FROM document_files WHERE user_id = ?;

-- name: DeleteDocumentFile :execrows
DELETE FROM document_files WHERE id = @id AND user_id = @user_id;

-- name: SetDocumentEmailNotified :exec
UPDATE documents SET email_notified_state = ?, email_notified_at = ? WHERE id = ?;
