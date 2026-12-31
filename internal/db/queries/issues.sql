-- Issues, with the service that fixed each one (for display).

-- name: ListAccessibleIssues :many
-- Open ones first, then the most recently fixed.
SELECT sqlc.embed(issues),
  CAST(COALESCE(st.name, '') AS TEXT) AS service_name,
  CAST(COALESCE(sr.service_date, '') AS TEXT) AS service_date,
  CAST((SELECT count(*) FROM attachments a WHERE a.issue_id = issues.id) AS INTEGER) AS files
FROM issues
LEFT JOIN service_records sr ON sr.id = issues.service_record_id
LEFT JOIN service_types st ON st.id = sr.service_type_id
WHERE issues.vehicle_id IN (SELECT vehicle_id FROM vehicle_access WHERE vehicle_access.user_id = ?)
ORDER BY issues.fixed_on IS NOT NULL, issues.fixed_on DESC,
  CASE issues.priority WHEN 'high' THEN 0 WHEN 'normal' THEN 1 ELSE 2 END, issues.noticed_on DESC, issues.id DESC;

-- name: GetIssue :one
SELECT * FROM issues WHERE id = @id AND user_id = @user_id;

-- name: IssueRef :one
SELECT vehicle_id, user_id, created_by FROM issues WHERE id = ?;

-- name: CountVehicleIssues :one
SELECT count(*) FROM issues WHERE vehicle_id = ?;

-- name: CreateIssue :one
INSERT INTO issues (user_id, vehicle_id, title, notes, priority, noticed_on, odometer, fixed_on, service_record_id,
  created_by, created_at, updated_at)
VALUES (@user_id, @vehicle_id, @title, @notes, @priority, @noticed_on, @odometer, @fixed_on, @service_record_id,
  @created_by, @now, @now)
RETURNING *;

-- name: UpdateIssue :execrows
UPDATE issues SET title = @title, notes = @notes, priority = @priority, noticed_on = @noticed_on, odometer = @odometer,
  fixed_on = @fixed_on, service_record_id = @service_record_id, updated_at = @now
WHERE id = @id AND user_id = @user_id;

-- name: FixIssue :execrows
-- Closes an open issue with the service that fixed it.
UPDATE issues SET fixed_on = @fixed_on, service_record_id = @service_record_id, updated_at = @now
WHERE id = @id AND vehicle_id = @vehicle_id AND user_id = @user_id AND fixed_on IS NULL;

-- name: DeleteIssue :execrows
DELETE FROM issues WHERE id = @id AND user_id = @user_id;

-- name: ListIssueAttachments :many
SELECT * FROM attachments WHERE issue_id = @issue_id AND user_id = @user_id ORDER BY created_at;
