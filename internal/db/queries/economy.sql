-- name: GetEconomyAlert :one
SELECT * FROM economy_alerts WHERE vehicle_id = ?;

-- name: CreateEconomyAlert :exec
INSERT INTO economy_alerts (vehicle_id, raised_at, push_owed, email_owed)
VALUES (@vehicle_id, @raised_at, 1, 1)
ON CONFLICT (vehicle_id) DO NOTHING;

-- name: DeleteEconomyAlert :exec
DELETE FROM economy_alerts WHERE vehicle_id = ?;

-- name: DismissEconomyAlert :execrows
UPDATE economy_alerts SET dismissed_at = @dismissed_at, push_owed = 0, email_owed = 0
WHERE vehicle_id = @vehicle_id AND dismissed_at IS NULL;

-- name: SetEconomyAlertOwed :exec
UPDATE economy_alerts SET push_owed = @push_owed, email_owed = @email_owed WHERE vehicle_id = @vehicle_id;

-- name: ListOwedEconomyAlerts :many
SELECT e.vehicle_id, e.raised_at, e.push_owed, e.email_owed, v.user_id
FROM economy_alerts e JOIN vehicles v ON v.id = e.vehicle_id
WHERE e.push_owed = 1 OR e.email_owed = 1
ORDER BY v.user_id, e.vehicle_id;

-- name: SetEconomyAlertSettings :exec
UPDATE users SET economy_alert = @economy_alert, economy_alert_pct = @economy_alert_pct, updated_at = @now WHERE id = @id;

-- name: SetEconomyAlertChannels :exec
UPDATE users SET economy_alert_email = @economy_alert_email, economy_alert_push = @economy_alert_push, updated_at = @now WHERE id = @id;
