-- Totals for the admin System page. Counts and sums only: nothing here may
-- return another user's records.

-- name: SystemRecordCounts :one
SELECT
  CAST((SELECT COUNT(*) FROM users) AS INTEGER) AS users,
  CAST((SELECT COUNT(*) FROM users WHERE disabled_at IS NOT NULL) AS INTEGER) AS users_disabled,
  CAST((SELECT COUNT(*) FROM vehicles) AS INTEGER) AS vehicles,
  CAST((SELECT COUNT(*) FROM fuel_logs) AS INTEGER) AS fuel_logs,
  CAST((SELECT COUNT(*) FROM service_records) AS INTEGER) AS service_records,
  CAST((SELECT COUNT(*) FROM upgrades) AS INTEGER) AS upgrades,
  CAST((SELECT COUNT(*) FROM expenses) AS INTEGER) AS expenses,
  CAST((SELECT COUNT(*) FROM documents) AS INTEGER) AS documents,
  CAST((SELECT COUNT(*) FROM reminders) AS INTEGER) AS reminders,
  CAST((SELECT COUNT(*) FROM reports) AS INTEGER) AS reports,
  CAST((SELECT COUNT(*) FROM auth_events) AS INTEGER) AS audit_events;

-- name: SystemFileTotals :one
SELECT
  CAST((SELECT COUNT(*) FROM attachments WHERE kind = 'photo') AS INTEGER) AS photos,
  CAST((SELECT COUNT(*) FROM attachments WHERE kind = 'receipt') AS INTEGER) AS receipts,
  CAST((SELECT COUNT(*) FROM document_files) AS INTEGER) AS document_files,
  CAST((SELECT COALESCE(SUM(size_bytes), 0) FROM attachments)
     + (SELECT COALESCE(SUM(size_bytes), 0) FROM document_files) AS INTEGER) AS total_bytes;

-- name: SystemActivityCounts :one
SELECT
  CAST((SELECT COUNT(*) FROM sessions s
        WHERE s.expires_at > @now AND s.last_seen_at > @session_idle_cutoff) AS INTEGER) AS active_sessions,
  CAST((SELECT COUNT(*) FROM trusted_devices d
        WHERE d.expires_at > @now AND d.last_used_at > @device_idle_cutoff) AS INTEGER) AS remembered_devices,
  CAST((SELECT COUNT(*) FROM api_keys k
        WHERE k.revoked_at IS NULL AND k.expires_at > @now) AS INTEGER) AS api_keys_active,
  CAST((SELECT COUNT(*) FROM api_keys k
        WHERE k.revoked_at IS NULL AND k.expires_at > @now AND k.expires_at <= @expiring_before) AS INTEGER) AS api_keys_expiring,
  CAST((SELECT COUNT(*) FROM auth_events e
        WHERE e.created_at >= @since_day AND e.event IN ('login_fail','mfa_fail','sso_fail')) AS INTEGER) AS failed_sign_ins_day,
  CAST((SELECT COUNT(*) FROM auth_events e
        WHERE e.created_at >= @since_week AND e.event IN ('login_fail','mfa_fail','sso_fail')) AS INTEGER) AS failed_sign_ins_week,
  CAST((SELECT COUNT(*) FROM auth_events e
        WHERE e.created_at >= @since_week AND e.event = 'locked') AS INTEGER) AS lockouts_week;
