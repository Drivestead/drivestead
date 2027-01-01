/** What an audit event's code means, in words. The export keeps the codes. */
const WORDS: Record<string, string> = {
  login_ok: "Signed in", login_fail: "Sign-in failed", logout: "Signed out", locked: "Account locked", mfa_fail: "Two-factor code wrong",
  reauth_fail: "Password check failed", step_up: "Password confirmed", sso_fail: "Single sign-on failed", sso_linked: "Single sign-on linked", sso_unlinked: "Single sign-on unlinked",
  session_revoked: "Session ended", device_trusted: "Device remembered", device_revoked: "Device forgotten", device_expired: "Remembered device expired", device_token_reuse: "Device token reused",
  password_change: "Password changed", password_reset: "Password reset", username_change: "Username changed", email_change: "Email changed", email_verified: "Email verified",
  totp_enabled: "Authenticator app turned on", email_mfa_enabled: "Email codes turned on", mfa_disabled: "Two-factor turned off", mfa_reset: "Two-factor reset",
  recovery_codes_regenerated: "New recovery codes", recovery_code_used: "Recovery code used", passkey_added: "Passkey added", passkey_removed: "Passkey removed",
  push_enabled: "Push turned on", push_removed: "Push turned off", app_connected: "App connected", app_disconnected: "App disconnected",
  user_created: "User added", user_deleted: "User deleted", user_disabled: "User disabled", user_enabled: "User enabled", role_change: "Role changed",
  admin_created: "First admin created", setup_token_invalid: "Wrong setup token", vehicle_access_changed: "Vehicle access changed",
  api_key_created: "API key created", api_key_revoked: "API key revoked", audit_exported: "Audit log exported", audit_settings_changed: "Audit settings changed",
  backup_deleted: "Backup deleted", backup_downloaded: "Backup downloaded", backup_fetched: "Backup fetched", backup_remote_tested: "Cloud storage tested",
  backup_remote_test_failed: "Cloud storage test failed", restore_staged: "Restore prepared", integrity_check: "Integrity check",
};
const THINGS: Record<string, string> = { create: "added", update: "changed", delete: "deleted" };

/** Codes like "fuel.delete" read "Fuel deleted"; anything unlisted loses its underscores. */
export function auditWords(event: string): string {
  if (WORDS[event]) return WORDS[event];
  const [thing, verb] = event.split(".");
  const text = [thing, verb && (THINGS[verb] ?? verb)].filter(Boolean).join(" ").replaceAll("_", " ");
  return text.charAt(0).toUpperCase() + text.slice(1);
}
