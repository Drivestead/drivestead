-- name: ListReminders :many
SELECT * FROM reminders WHERE user_id = ? ORDER BY completed_at IS NOT NULL, vehicle_id, id;

-- name: ListVehicleReminders :many
SELECT * FROM reminders WHERE vehicle_id = @vehicle_id AND user_id = @user_id
ORDER BY completed_at IS NOT NULL, id;

-- name: GetReminder :one
SELECT * FROM reminders WHERE id = @id AND user_id = @user_id;

-- name: CreateReminder :one
INSERT INTO reminders (user_id, vehicle_id, title, service_type_id, due_mode, due_odometer, due_date,
  interval_distance, interval_months, notes, created_by, created_at, updated_at)
VALUES (@user_id, @vehicle_id, @title, @service_type_id, @due_mode, @due_odometer, @due_date,
  @interval_distance, @interval_months, @notes, @created_by, @now, @now)
RETURNING *;

-- name: UpdateReminder :one
UPDATE reminders SET
  title = @title, service_type_id = @service_type_id, due_mode = @due_mode,
  due_odometer = @due_odometer, due_date = @due_date, interval_distance = @interval_distance,
  interval_months = @interval_months, notes = @notes, completed_at = @completed_at,
  last_notified_state = @last_notified_state, updated_at = @now
WHERE id = @id AND user_id = @user_id
RETURNING *;

-- name: DeleteReminder :execrows
DELETE FROM reminders WHERE id = @id AND user_id = @user_id;

-- name: OpenRemindersForServiceType :many
SELECT * FROM reminders
WHERE vehicle_id = @vehicle_id AND user_id = @user_id AND service_type_id = @service_type_id
  AND completed_at IS NULL;

-- name: ListOpenRemindersAllUsers :many
SELECT * FROM reminders WHERE completed_at IS NULL ORDER BY user_id, vehicle_id;

-- name: SetReminderNotified :exec
UPDATE reminders SET last_notified_state = ?, last_notified_at = ? WHERE id = ?;

-- name: SetReminderEmailNotified :exec
UPDATE reminders SET email_notified_state = ?, email_notified_at = ? WHERE id = ?;
