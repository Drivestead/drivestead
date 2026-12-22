-- name: ListReports :many
SELECT * FROM reports WHERE user_id = ? ORDER BY name COLLATE NOCASE, id;

-- name: GetReport :one
SELECT * FROM reports WHERE id = @id AND user_id = @user_id;

-- name: CountReports :one
SELECT count(*) FROM reports WHERE user_id = ?;

-- name: CreateReport :one
INSERT INTO reports (user_id, name, metrics, vehicle_scope, period_kind, period_days, compare_previous, per_vehicle,
  frequency, day_of_week, day_of_month, send_hour, attach_csv, enabled, next_run_at, created_at, updated_at)
VALUES (@user_id, @name, @metrics, @vehicle_scope, @period_kind, @period_days, @compare_previous, @per_vehicle,
  @frequency, @day_of_week, @day_of_month, @send_hour, @attach_csv, @enabled, @next_run_at, @now, @now)
RETURNING *;

-- name: UpdateReport :one
UPDATE reports SET
  name = @name, metrics = @metrics, vehicle_scope = @vehicle_scope, period_kind = @period_kind, period_days = @period_days,
  compare_previous = @compare_previous, per_vehicle = @per_vehicle, frequency = @frequency, day_of_week = @day_of_week,
  day_of_month = @day_of_month, send_hour = @send_hour, attach_csv = @attach_csv, enabled = @enabled,
  next_run_at = @next_run_at, updated_at = @now
WHERE id = @id AND user_id = @user_id
RETURNING *;

-- name: DeleteReport :execrows
DELETE FROM reports WHERE id = @id AND user_id = @user_id;

-- name: ListReportVehicleIDs :many
SELECT vehicle_id FROM report_vehicles WHERE report_id = ? ORDER BY vehicle_id;

-- name: ListUserReportVehicles :many
SELECT report_vehicles.report_id, report_vehicles.vehicle_id
FROM report_vehicles JOIN reports ON reports.id = report_vehicles.report_id
WHERE reports.user_id = ?
ORDER BY report_vehicles.report_id, report_vehicles.vehicle_id;

-- name: ClearReportVehicles :exec
DELETE FROM report_vehicles WHERE report_id = ?;

-- name: AddReportVehicle :exec
INSERT INTO report_vehicles (report_id, vehicle_id) VALUES (?, ?);

-- name: ListDueReports :many
SELECT * FROM reports WHERE next_run_at IS NOT NULL AND next_run_at <= @now AND enabled = 1
ORDER BY next_run_at, id LIMIT 100;

-- name: ClaimReportRun :execrows
-- Moves next_run_at forward before the report is generated, so a crash or a
-- second instance can never send the same scheduled report twice.
UPDATE reports SET next_run_at = @new_next_run_at, last_run_at = @now
WHERE id = @id AND next_run_at = @old_next_run_at;

-- name: SetReportLastRun :exec
UPDATE reports SET last_run_at = @now WHERE id = @id AND user_id = @user_id;

-- name: SetReportNextRun :exec
UPDATE reports SET next_run_at = @next_run_at WHERE id = @id AND user_id = @user_id;

-- name: CreateReportRun :one
INSERT INTO report_runs (report_id, user_id, period_start, period_end, source, status, result_json, error, created_at)
VALUES (@report_id, @user_id, @period_start, @period_end, @source, @status, @result_json, @error, @now)
RETURNING id;

-- name: ListReportRuns :many
SELECT id, report_id, period_start, period_end, source, status, result_json, error, created_at
FROM report_runs WHERE report_id = @report_id AND user_id = @user_id
ORDER BY id DESC LIMIT 100;

-- name: LastReportRunStatuses :many
SELECT r.report_id, r.status, r.created_at FROM report_runs r
WHERE r.user_id = @user_id AND r.id = (SELECT max(x.id) FROM report_runs x WHERE x.report_id = r.report_id);

-- name: GetReportRun :one
SELECT * FROM report_runs WHERE id = @id AND user_id = @user_id;

-- name: PruneReportRuns :exec
DELETE FROM report_runs WHERE report_runs.report_id = @report_id AND report_runs.id NOT IN (
  SELECT k.id FROM report_runs k WHERE k.report_id = @report_id ORDER BY k.id DESC LIMIT @keep
);
