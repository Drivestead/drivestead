package app

import (
	"bytes"
	"encoding/json"
	"html"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/brand"
	"github.com/Drivestead/drivestead/internal/httpx"
)

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

func writeJSON(w http.ResponseWriter, v any) { httpx.JSON(w, http.StatusOK, v) }

// routes registers every endpoint. Access levels:
//
//	public       no auth (health, login, setup, SSO callbacks)
//	accessUser   browser session or API key (API keys: read scope = GET only)
//	accessSessionOnly  browser session only (account/security settings)
//	accessAdmin  browser session of an admin (system settings, users, keys, backup)
func (s *Server) routes(mux *http.ServeMux) {
	user := func(h http.HandlerFunc) http.HandlerFunc { return s.authed(accessUser, h) }
	sess := func(h http.HandlerFunc) http.HandlerFunc { return s.authed(accessSessionOnly, h) }
	admin := func(h http.HandlerFunc) http.HandlerFunc { return s.authed(accessAdmin, h) }

	// AI assistants (mcp.go). Its own switch and its own kind of key; every
	// method is routed here so that none falls through to the frontend.
	mux.HandleFunc(mcpPath, s.handleMCP)

	// Sign-in for AI apps (oauth.go). Public, and 404 while switched off.
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.handleResourceMetadata)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource"+mcpPath, s.handleResourceMetadata)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.handleAuthServerMetadata)
	mux.HandleFunc("POST /oauth/register", s.handleOAuthRegister)
	mux.HandleFunc("GET /oauth/authorize", s.handleOAuthAuthorize)
	mux.HandleFunc("POST /oauth/token", s.handleOAuthToken)
	mux.HandleFunc("POST /oauth/revoke", s.handleOAuthRevoke)
	// Unknown ones are 404s, never the SPA.
	mux.HandleFunc("/oauth/", func(w http.ResponseWriter, _ *http.Request) { notFound(w) })
	mux.HandleFunc("/.well-known/", func(w http.ResponseWriter, _ *http.Request) { notFound(w) })

	// Health (also reachable outside the base path, see Handler).
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /readyz", s.handleReadyz)

	// Public auth.
	mux.HandleFunc("GET /api/auth/config", s.handleAuthConfig)
	mux.HandleFunc("GET /api/auth/me", s.handleMe)
	mux.HandleFunc("POST /api/auth/setup", s.handleSetup)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/login/mfa", s.handleLoginMFA)
	mux.HandleFunc("GET /api/auth/oidc/login", s.handleOIDCLogin)
	mux.HandleFunc("GET /api/auth/oidc/callback", s.handleOIDCCallback)
	mux.HandleFunc("GET /api/auth/saml/metadata", s.handleSAMLMetadata)
	mux.HandleFunc("GET /api/auth/saml/login", s.handleSAMLLogin)
	mux.HandleFunc("POST /api/auth/saml/acs", s.handleSAMLACS)
	mux.HandleFunc("POST /api/auth/device/resume", s.handleDeviceResume)
	mux.HandleFunc("POST /api/auth/passkey/begin", s.handlePasskeyLoginBegin)
	mux.HandleFunc("POST /api/auth/passkey/finish", s.handlePasskeyLoginFinish)

	// Account (session only).
	mux.HandleFunc("POST /api/auth/logout", sess(s.handleLogout))
	mux.HandleFunc("POST /api/account/password", sess(s.handleChangePassword))
	mux.HandleFunc("POST /api/account/username", sess(s.handleChangeUsername))
	mux.HandleFunc("POST /api/account/email", sess(s.handleChangeEmail))
	mux.HandleFunc("GET /api/account/email/verification", sess(s.handleVerificationStatus))
	mux.HandleFunc("POST /api/account/email/resend", sess(s.handleResendVerification))
	mux.HandleFunc("POST /api/account/email/verify", sess(s.handleVerifyEmail))
	mux.HandleFunc("PUT /api/account/preferences", sess(s.handlePutPrefs))
	mux.HandleFunc("GET /api/account/sessions", sess(s.handleListSessions))
	mux.HandleFunc("POST /api/account/sessions/revoke-others", sess(s.handleRevokeOtherSessions))
	mux.HandleFunc("GET /api/account/devices", sess(s.handleListDevices))
	mux.HandleFunc("PATCH /api/account/devices/{id}", sess(s.handleRenameDevice))
	mux.HandleFunc("DELETE /api/account/devices/{id}", sess(s.handleRevokeDevice))
	mux.HandleFunc("POST /api/account/devices/revoke-all", sess(s.handleRevokeAllDevices))
	mux.HandleFunc("GET /api/account/passkeys", sess(s.handleListPasskeys))
	mux.HandleFunc("POST /api/account/passkeys/register/begin", sess(s.handlePasskeyRegisterBegin))
	mux.HandleFunc("POST /api/account/passkeys/register/finish", sess(s.handlePasskeyRegisterFinish))
	mux.HandleFunc("PATCH /api/account/passkeys/{id}", sess(s.handleRenamePasskey))
	mux.HandleFunc("DELETE /api/account/passkeys/{id}", sess(s.handleDeletePasskey))
	mux.HandleFunc("GET /api/account/notifications", sess(s.handleGetNotifications))
	mux.HandleFunc("PUT /api/account/notifications", sess(s.handlePutNotifications))
	mux.HandleFunc("GET /api/account/push", sess(s.handlePushStatus))
	mux.HandleFunc("POST /api/account/push/subscriptions", sess(s.handlePushSubscribe))
	mux.HandleFunc("POST /api/account/push/confirm", sess(s.handlePushConfirm))
	mux.HandleFunc("DELETE /api/account/push/subscriptions/{id}", sess(s.handlePushDelete))
	mux.HandleFunc("POST /api/account/push/subscriptions/{id}/test", sess(s.handlePushTest))
	mux.HandleFunc("GET /api/account/mfa", sess(s.handleMFAStatus))
	mux.HandleFunc("POST /api/account/mfa/totp/begin", sess(s.handleTOTPBegin))
	mux.HandleFunc("POST /api/account/mfa/totp/confirm", sess(s.handleTOTPConfirm))
	mux.HandleFunc("POST /api/account/mfa/email/enable", sess(s.handleEmailMFAEnable))
	mux.HandleFunc("POST /api/account/mfa/disable", sess(s.handleMFADisable))
	mux.HandleFunc("POST /api/account/mfa/recovery-codes", sess(s.handleRegenerateRecoveryCodes))
	mux.HandleFunc("GET /api/account/identities", sess(s.handleListIdentities))
	mux.HandleFunc("DELETE /api/account/identities/{id}", sess(s.handleUnlinkIdentity))
	mux.HandleFunc("POST /api/account/identities/link", sess(s.handleLinkIdentityConfirm))

	mux.HandleFunc("GET /api/oauth/consent", sess(s.handleGetConsent))
	mux.HandleFunc("POST /api/oauth/consent", sess(s.handlePostConsent))
	mux.HandleFunc("POST /api/oauth/consent/passkey/begin", sess(s.handleConsentPasskeyBegin))
	mux.HandleFunc("POST /api/oauth/consent/passkey/finish", sess(s.handleConsentPasskeyFinish))
	mux.HandleFunc("GET /api/account/apps", sess(s.handleListApps))
	mux.HandleFunc("DELETE /api/account/apps/{id}", sess(s.handleDisconnectApp))

	// Data (session or API key).
	mux.HandleFunc("GET /api/me", user(s.handleWhoAmI))
	mux.HandleFunc("GET /api/dashboard", user(s.handleDashboard))
	mux.HandleFunc("GET /api/search", user(s.handleSearch))
	mux.HandleFunc("GET /api/vehicles", user(s.handleListVehicles))
	mux.HandleFunc("POST /api/vehicles", user(s.handleCreateVehicle))
	mux.HandleFunc("GET /api/vehicles/{id}", user(s.handleGetVehicle))
	mux.HandleFunc("PUT /api/vehicles/{id}", user(s.handleUpdateVehicle))
	mux.HandleFunc("DELETE /api/vehicles/{id}", user(s.handleDeleteVehicle))

	mux.HandleFunc("GET /api/vehicles/{id}/attachments", user(s.handleListAttachments))
	mux.HandleFunc("POST /api/vehicles/{id}/attachments", user(s.handleUpload))
	mux.HandleFunc("GET /api/attachments/{id}/file", user(s.handleServeAttachment(false)))
	mux.HandleFunc("GET /api/attachments/{id}/thumb", user(s.handleServeAttachment(true)))
	mux.HandleFunc("POST /api/attachments/{id}/cover", user(s.handleSetCover))
	mux.HandleFunc("DELETE /api/attachments/{id}", user(s.handleDeleteAttachment))

	mux.HandleFunc("GET /api/documents", user(s.handleListDocuments))
	mux.HandleFunc("GET /api/vehicles/{id}/documents", user(s.handleListVehicleDocuments))
	mux.HandleFunc("POST /api/vehicles/{id}/documents", user(s.handleCreateDocument))
	mux.HandleFunc("GET /api/documents/{id}", user(s.handleGetDocument))
	mux.HandleFunc("PUT /api/documents/{id}", user(s.handleUpdateDocument))
	mux.HandleFunc("DELETE /api/documents/{id}", user(s.handleDeleteDocument))
	mux.HandleFunc("POST /api/documents/{id}/files", user(s.handleUploadDocumentFile))
	mux.HandleFunc("GET /api/document-files/{id}/file", user(s.handleServeDocumentFile(false)))
	mux.HandleFunc("GET /api/document-files/{id}/thumb", user(s.handleServeDocumentFile(true)))
	mux.HandleFunc("DELETE /api/document-files/{id}", user(s.handleDeleteDocumentFile))

	mux.HandleFunc("GET /api/fuel/defaults", user(s.handleFuelDefaults))
	mux.HandleFunc("PUT /api/fuel/default-vehicle", user(s.handleSetDefaultVehicle))
	mux.HandleFunc("GET /api/vehicles/{id}/fuel", user(s.handleListFuel))
	mux.HandleFunc("POST /api/vehicles/{id}/fuel", user(s.handleCreateFuel))
	mux.HandleFunc("PUT /api/fuel/{id}", user(s.handleUpdateFuel))
	mux.HandleFunc("POST /api/vehicles/{id}/economy-alert/dismiss", user(s.handleDismissEconomyAlert))
	mux.HandleFunc("DELETE /api/fuel/{id}", user(s.handleDeleteFuel))
	mux.HandleFunc("DELETE /api/fuel/stations/{id}", user(s.handleDeleteStation))
	mux.HandleFunc("DELETE /api/fuel/grades/{id}", user(s.handleDeleteGrade))

	mux.HandleFunc("GET /api/service-types", user(s.handleListServiceTypes))
	mux.HandleFunc("POST /api/service-types", user(s.handleCreateServiceType))
	mux.HandleFunc("PUT /api/service-types/{id}", user(s.handleUpdateServiceType))
	mux.HandleFunc("DELETE /api/service-types/{id}", user(s.handleDeleteServiceType))
	mux.HandleFunc("GET /api/vehicles/{id}/service", user(s.handleListService))
	mux.HandleFunc("POST /api/vehicles/{id}/service", user(s.handleCreateService))
	mux.HandleFunc("PUT /api/service/{id}", user(s.handleUpdateService))
	mux.HandleFunc("DELETE /api/service/{id}", user(s.handleDeleteService))

	mux.HandleFunc("GET /api/vehicles/{id}/upgrades", user(s.handleListUpgrades))
	mux.HandleFunc("POST /api/vehicles/{id}/upgrades", user(s.handleCreateUpgrade))
	mux.HandleFunc("PUT /api/upgrades/{id}", user(s.handleUpdateUpgrade))
	mux.HandleFunc("DELETE /api/upgrades/{id}", user(s.handleDeleteUpgrade))

	mux.HandleFunc("GET /api/expense-categories", user(s.handleListExpenseCategories))
	mux.HandleFunc("POST /api/expense-categories", user(s.handleCreateExpenseCategory))
	mux.HandleFunc("PUT /api/expense-categories/{id}", user(s.handleUpdateExpenseCategory))
	mux.HandleFunc("GET /api/vehicles/{id}/expenses", user(s.handleListExpenses))
	mux.HandleFunc("POST /api/vehicles/{id}/expenses", user(s.handleCreateExpense))
	mux.HandleFunc("PUT /api/expenses/{id}", user(s.handleUpdateExpense))
	mux.HandleFunc("DELETE /api/expenses/{id}", user(s.handleDeleteExpense))
	mux.HandleFunc("POST /api/vehicles/{id}/expense-recurrences", user(s.handleCreateRecurrence))
	mux.HandleFunc("PUT /api/expense-recurrences/{id}", user(s.handleUpdateRecurrence))
	mux.HandleFunc("DELETE /api/expense-recurrences/{id}", user(s.handleDeleteRecurrence))

	mux.HandleFunc("GET /api/reminders", user(s.handleListReminders))
	mux.HandleFunc("GET /api/vehicles/{id}/reminders", user(s.handleListReminders))
	mux.HandleFunc("POST /api/vehicles/{id}/reminders", user(s.handleCreateReminder))
	mux.HandleFunc("PUT /api/reminders/{id}", user(s.handleUpdateReminder))
	mux.HandleFunc("POST /api/reminders/{id}/complete", user(s.handleCompleteReminder))
	mux.HandleFunc("DELETE /api/reminders/{id}", user(s.handleDeleteReminder))

	mux.HandleFunc("GET /api/warranties", user(s.handleListWarranties))
	mux.HandleFunc("GET /api/vehicles/{id}/warranties", user(s.handleListWarranties))
	mux.HandleFunc("POST /api/vehicles/{id}/warranties", user(s.handleCreateWarranty))
	mux.HandleFunc("PUT /api/warranties/{id}", user(s.handleUpdateWarranty))
	mux.HandleFunc("DELETE /api/warranties/{id}", user(s.handleDeleteWarranty))

	mux.HandleFunc("GET /api/issues", user(s.handleListIssues))
	mux.HandleFunc("GET /api/vehicles/{id}/issues", user(s.handleListIssues))
	mux.HandleFunc("POST /api/vehicles/{id}/issues", user(s.handleCreateIssue))
	mux.HandleFunc("PUT /api/issues/{id}", user(s.handleUpdateIssue))
	mux.HandleFunc("DELETE /api/issues/{id}", user(s.handleDeleteIssue))
	mux.HandleFunc("GET /api/vehicles/{id}/timeline", user(s.handleTimeline))
	mux.HandleFunc("GET /api/tires/schedule", user(s.handleTireSchedule))
	mux.HandleFunc("GET /api/vehicles/{id}/tires", user(s.handleGetTires))
	mux.HandleFunc("POST /api/vehicles/{id}/tire-sets", user(s.handleCreateTireSet))
	mux.HandleFunc("PUT /api/tire-sets/{id}", user(s.handleUpdateTireSet))
	mux.HandleFunc("POST /api/tire-sets/{id}/retire", user(s.handleRetireTireSet))
	mux.HandleFunc("DELETE /api/tire-sets/{id}", user(s.handleDeleteTireSet))
	mux.HandleFunc("DELETE /api/tires/{id}", user(s.handleDeleteTire))
	mux.HandleFunc("POST /api/vehicles/{id}/tire-changes", user(s.handleTireChange))
	mux.HandleFunc("POST /api/vehicles/{id}/tire-changes/undo", user(s.handleUndoTireChange))
	mux.HandleFunc("POST /api/vehicles/{id}/tread", user(s.handleSaveTread))
	mux.HandleFunc("POST /api/vehicles/{id}/tread/delete", user(s.handleDeleteTread))
	mux.HandleFunc("PUT /api/wheels/{id}", user(s.handleUpdateWheel))
	mux.HandleFunc("DELETE /api/wheels/{id}", user(s.handleDeleteWheel))

	mux.HandleFunc("GET /api/export/{kind}", user(s.handleExportCSV))
	mux.HandleFunc("GET /api/insights/fuel-prices", user(s.handleFuelPrices))
	mux.HandleFunc("GET /api/insights/year", user(s.handleYearReview))
	mux.HandleFunc("GET /api/vehicles/{id}/history.pdf", user(s.handleHistoryPDF))
	mux.HandleFunc("POST /api/import/preview", user(s.handleImportPreview))
	mux.HandleFunc("GET /api/import/schema", user(s.handleImportSchema))
	mux.HandleFunc("GET /api/import/template", user(s.handleImportTemplate))
	mux.HandleFunc("POST /api/import/commit", user(s.handleImportCommit))
	mux.HandleFunc("GET /api/imports", user(s.handleListImports))
	mux.HandleFunc("DELETE /api/imports/{id}", user(s.handleUndoImport))

	mux.HandleFunc("GET /api/reports", user(s.handleListReports))
	mux.HandleFunc("POST /api/reports", user(s.handleCreateReport))
	mux.HandleFunc("POST /api/reports/preview", user(s.handlePreviewReport))
	mux.HandleFunc("GET /api/reports/{id}", user(s.handleGetReport))
	mux.HandleFunc("PUT /api/reports/{id}", user(s.handleUpdateReport))
	mux.HandleFunc("DELETE /api/reports/{id}", user(s.handleDeleteReport))
	mux.HandleFunc("POST /api/reports/{id}/send", user(s.handleSendReport))
	mux.HandleFunc("GET /api/reports/{id}/runs", user(s.handleListReportRuns))
	mux.HandleFunc("GET /api/report-runs/{id}", user(s.handleGetReportRun))
	mux.HandleFunc("GET /api/report-runs/{id}/csv", user(s.handleReportRunCSV))

	// Admin. Actions marked "step-up" also need a recent password re-entry
	// (see stepup.go); the handlers enforce it.
	mux.HandleFunc("GET /api/admin/step-up", admin(s.handleStepUpStatus))
	mux.HandleFunc("POST /api/admin/step-up", admin(s.handleStepUp))
	mux.HandleFunc("POST /api/admin/step-up/passkey/begin", admin(s.handlePasskeyStepUpBegin))
	mux.HandleFunc("POST /api/admin/step-up/passkey/finish", admin(s.handlePasskeyStepUpFinish))
	mux.HandleFunc("GET /api/admin/settings", admin(s.handleGetSystemSettings))
	mux.HandleFunc("PUT /api/admin/settings/smtp", admin(s.handlePutSMTP)) // step-up
	mux.HandleFunc("POST /api/admin/settings/smtp/test", admin(s.handleTestSMTP))
	mux.HandleFunc("PUT /api/admin/settings/api", admin(s.handlePutAPIEnabled)) // step-up
	mux.HandleFunc("PUT /api/admin/settings/features", admin(s.handlePutFeature))
	mux.HandleFunc("PUT /api/admin/settings/mcp", admin(s.handlePutMCPEnabled))       // step-up
	mux.HandleFunc("PUT /api/admin/settings/app-signin", admin(s.handlePutAppSignin)) // step-up
	mux.HandleFunc("GET /api/admin/updates", admin(s.handleGetUpdates))
	mux.HandleFunc("PUT /api/admin/updates", admin(s.handlePutUpdates))
	mux.HandleFunc("POST /api/admin/updates/dismiss", admin(s.handleDismissUpdate))
	mux.HandleFunc("GET /api/admin/apps", admin(s.handleAdminListApps))
	mux.HandleFunc("DELETE /api/admin/apps/{id}", admin(s.handleAdminDisconnectApp))
	mux.HandleFunc("GET /api/admin/users", admin(s.handleAdminListUsers))
	mux.HandleFunc("POST /api/admin/users", admin(s.handleAdminCreateUser))        // step-up
	mux.HandleFunc("PATCH /api/admin/users/{id}", admin(s.handleAdminUpdateUser))  // step-up unless only disabling
	mux.HandleFunc("DELETE /api/admin/users/{id}", admin(s.handleAdminDeleteUser)) // step-up
	mux.HandleFunc("GET /api/admin/users/{id}/vehicle-access", admin(s.handleAdminGetVehicleAccess))
	mux.HandleFunc("PUT /api/admin/users/{id}/vehicle-access", admin(s.handleAdminPutVehicleAccess)) // step-up when adding access
	mux.HandleFunc("GET /api/admin/api-keys", admin(s.handleListAPIKeys))
	mux.HandleFunc("POST /api/admin/api-keys", admin(s.handleCreateAPIKey)) // step-up
	mux.HandleFunc("DELETE /api/admin/api-keys/{id}", admin(s.handleRevokeAPIKey))
	mux.HandleFunc("GET /api/admin/audit", admin(s.handleAuditLog))
	mux.HandleFunc("GET /api/admin/audit/filters", admin(s.handleAuditFilters))
	mux.HandleFunc("GET /api/admin/audit/settings", admin(s.handleGetAuditSettings))
	mux.HandleFunc("PUT /api/admin/audit/settings", admin(s.handlePutAuditSettings)) // step-up
	mux.HandleFunc("GET /api/admin/audit/export", admin(s.handleAuditExport))        // step-up
	mux.HandleFunc("GET /api/admin/proxy-check", admin(s.handleProxyCheck))
	mux.HandleFunc("GET /api/admin/system", admin(s.handleSystemStats))
	mux.HandleFunc("POST /api/admin/system/integrity-check", admin(s.handleIntegrityCheck))
	mux.HandleFunc("GET /api/admin/backup", admin(s.handleBackupDownload))  // step-up
	mux.HandleFunc("POST /api/admin/restore", admin(s.handleRestoreUpload)) // step-up
	mux.HandleFunc("GET /api/admin/backups", admin(s.handleListBackups))
	mux.HandleFunc("POST /api/admin/backups", admin(s.handleCreateBackup))
	mux.HandleFunc("PUT /api/admin/settings/backup", admin(s.handlePutBackupSettings))           // step-up
	mux.HandleFunc("GET /api/admin/backups/{name}/download", admin(s.handleDownloadLocalBackup)) // step-up
	mux.HandleFunc("POST /api/admin/backups/{name}/verify", admin(s.handleVerifyLocalBackup))
	mux.HandleFunc("POST /api/admin/backups/{name}/restore", admin(s.handleRestoreLocalBackup)) // step-up
	mux.HandleFunc("DELETE /api/admin/backups/{name}", admin(s.handleDeleteLocalBackup))        // step-up
	mux.HandleFunc("POST /api/admin/backups/{name}/upload", admin(s.handleUploadBackup))
	mux.HandleFunc("GET /api/admin/backups/remote", admin(s.handleGetRemote))
	mux.HandleFunc("PUT /api/admin/settings/backup-remote", admin(s.handlePutRemote)) // step-up
	mux.HandleFunc("POST /api/admin/backups/remote/test", admin(s.handleTestRemote))  // step-up
	mux.HandleFunc("GET /api/admin/backups/remote/copies", admin(s.handleListRemoteCopies))
	mux.HandleFunc("POST /api/admin/backups/remote/copies/{name}/restore", admin(s.handleRestoreRemote)) // step-up

	// API description for integrations.
	mux.HandleFunc("GET /api/openapi.yaml", s.handleOpenAPI)

	// Unknown API paths are JSON 404s, never the SPA.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { notFound(w) })

	// Frontend.
	mux.Handle("/", s.spaHandler())
}

// handleWhoAmI identifies the caller (useful for API-key clients).
func (s *Server) handleWhoAmI(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	out := map[string]any{"user": toUserDTO(p.User)}
	if p.APIKey != nil {
		out["api_key"] = map[string]any{"name": p.APIKey.Name, "scope": p.APIKey.Scope, "expires_at": p.APIKey.ExpiresAt}
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	if err := s.db.Read.PingContext(r.Context()); err != nil {
		httpx.JSON(w, http.StatusServiceUnavailable, map[string]string{"status": "database unavailable"})
		return
	}
	ok, err := s.db.MigrationsCurrent(r.Context())
	if err != nil || !ok {
		httpx.JSON(w, http.StatusServiceUnavailable, map[string]string{"status": "migrations pending"})
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

// spaHandler serves the embedded frontend. index.html gets the base path
// injected into <base href> at startup, so the SPA works under a sub-path
// without any inline script (strict CSP stays intact).
func (s *Server) spaHandler() http.Handler {
	index, err := fs.ReadFile(s.web, "index.html")
	if err != nil {
		index = []byte("<!doctype html><title>" + brand.Name + "</title><p>Frontend not built. Run <code>make web</code>.</p>")
	}
	base := html.EscapeString(s.cfg.BasePath() + "/")
	index = bytes.Replace(index, []byte(`<base href="/" />`), []byte(`<base href="`+base+`" />`), 1)
	index = bytes.Replace(index, []byte(`<base href="/">`), []byte(`<base href="`+base+`">`), 1)
	started := time.Now()
	files := http.FileServerFS(s.web)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			httpx.Error(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		p := path.Clean("/" + r.URL.Path)
		name := strings.TrimPrefix(p, "/")
		if name != "" && name != "index.html" {
			if st, err := fs.Stat(s.web, name); err == nil && !st.IsDir() {
				switch {
				case strings.HasPrefix(name, "assets/"):
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				case name == "sw.js":
					w.Header().Set("Cache-Control", "no-cache")
					w.Header().Set("Service-Worker-Allowed", s.cfg.BasePath()+"/")
				default:
					w.Header().Set("Cache-Control", "public, max-age=3600")
				}
				r2 := r.Clone(r.Context())
				r2.URL.Path = p
				files.ServeHTTP(w, r2)
				return
			}
			if path.Ext(name) != "" {
				http.NotFound(w, r) // missing asset: don't mask with index.html
				return
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeContent(w, r, "index.html", started, bytes.NewReader(index))
	})
}
