-- name: GetMeta :one
SELECT value FROM app_meta WHERE key = ?;

-- name: SetMeta :exec
INSERT INTO app_meta (key, value) VALUES (?, ?)
ON CONFLICT (key) DO UPDATE SET value = excluded.value;

-- name: GetSystemSetting :one
SELECT value FROM system_settings WHERE key = ?;

-- name: SetSystemSetting :exec
INSERT INTO system_settings (key, value, updated_at, updated_by) VALUES (?, ?, ?, ?)
ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at,
  updated_by = excluded.updated_by;

-- name: DeleteSystemSetting :exec
DELETE FROM system_settings WHERE key = ?;
