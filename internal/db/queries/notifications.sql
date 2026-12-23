-- name: ListNotificationPrefs :many
SELECT * FROM notification_prefs WHERE user_id = ? ORDER BY kind;

-- name: UpsertNotificationPref :exec
INSERT INTO notification_prefs (user_id, kind, email, push) VALUES (@user_id, @kind, @email, @push)
ON CONFLICT (user_id, kind) DO UPDATE SET email = excluded.email, push = excluded.push;

-- name: SetAllNotificationEmail :exec
-- Keeps the older single email switch working for the reminder kinds.
UPDATE notification_prefs SET email = @email WHERE user_id = @user_id AND kind IN ('service','document','warranty');
