package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Drivestead/drivestead/internal/brand"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/mail"
)

// System setting keys.
const (
	settingSMTP         = "smtp"
	settingSMTPPassword = "smtp_password" // AES-GCM sealed
	settingAPIEnabled   = "api_enabled"
)

// mailer abstracts sending so tests can capture messages.
type mailer interface {
	Send(ctx context.Context, s mail.Settings, m mail.Message) error
}

type smtpMailer struct{}

func (smtpMailer) Send(ctx context.Context, s mail.Settings, m mail.Message) error {
	return mail.Send(ctx, s, m)
}

func (s *Server) smtpSettings(ctx context.Context) (mail.Settings, error) {
	var ms mail.Settings
	raw, err := s.db.R.GetSystemSetting(ctx, settingSMTP)
	if errors.Is(err, sql.ErrNoRows) {
		return ms, nil
	}
	if err != nil {
		return ms, err
	}
	if err := json.Unmarshal([]byte(raw), &ms); err != nil {
		return ms, err
	}
	if sealed, err := s.db.R.GetSystemSetting(ctx, settingSMTPPassword); err == nil {
		pw, err := s.box.Open(settingSMTPPassword, sealed)
		if err != nil {
			return ms, err
		}
		ms.Password = pw
	}
	return ms, nil
}

// emailConfigured reports whether outgoing email is available.
func (s *Server) emailConfigured(ctx context.Context) bool {
	ms, err := s.smtpSettings(ctx)
	return err == nil && ms.Enabled
}

// sendMail sends a message using the stored SMTP settings.
func (s *Server) sendMail(ctx context.Context, to, subject, body string) error {
	ms, err := s.smtpSettings(ctx)
	if err != nil {
		return err
	}
	return s.mail.Send(ctx, ms, mail.Message{To: to, Subject: subject, Body: body})
}

func (s *Server) apiEnabled(ctx context.Context) (bool, error) {
	v, err := s.db.R.GetSystemSetting(ctx, settingAPIEnabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return v == "true", err
}

// --- admin handlers ---

type smtpSettingsDTO struct {
	mail.Settings
	PasswordSet bool    `json:"password_set"`
	Password    *string `json:"password,omitempty"` // write-only; null/absent = keep
}

func (s *Server) handleGetSystemSettings(w http.ResponseWriter, r *http.Request) {
	ms, err := s.smtpSettings(r.Context())
	if err != nil {
		s.log.Error("load smtp settings", "err", err)
	}
	apiOn, _ := s.apiEnabled(r.Context())
	mcpOn, _ := s.mcpEnabled(r.Context())
	appSigninOn, _ := s.appSigninEnabled(r.Context())
	httpx.JSON(w, http.StatusOK, map[string]any{
		"smtp":                smtpSettingsDTO{Settings: ms, PasswordSet: ms.Password != ""},
		"api_enabled":         apiOn,
		"mcp_enabled":         mcpOn,
		"mcp_url":             s.mcpResource(),
		"app_signin_enabled":  appSigninOn,
		"app_signin_possible": s.appSigninPossible(),
		"sso": map[string]any{
			"oidc_enabled":           s.cfg.OIDC.Enabled(),
			"saml_enabled":           s.cfg.SAML.Enabled(),
			"password_login_enabled": !s.cfg.DisablePasswordLogin,
		},
		"version": Version,
	})
}

func (s *Server) handlePutSMTP(w http.ResponseWriter, r *http.Request) {
	var in smtpSettingsDTO
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	// Step-up: the SMTP server receives every sign-in and verification code.
	if !s.requireStepUp(w, r) {
		return
	}
	if in.TLSMode == "" {
		in.TLSMode = mail.TLSStartTLS
	}
	if err := in.Settings.Validate(); err != nil {
		httpx.FieldErrors(w, map[string]string{"smtp": err.Error()})
		return
	}
	// The stored password goes wherever these point, so changing one needs it
	// typed again (as cloud backup settings do).
	if in.Password == nil {
		old, err := s.smtpSettings(r.Context())
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		if old.Password != "" && (!strings.EqualFold(old.Host, in.Host) || old.Port != in.Port ||
			old.TLSMode != in.TLSMode || (in.SkipVerify && !old.SkipVerify)) {
			badRequest(w, "enter the SMTP password again (or remove it) when changing the host, port or security")
			return
		}
	}
	in.Settings.Password = ""
	raw, _ := json.Marshal(in.Settings)
	actor := uid(r)
	now := s.unix()
	err := s.db.Tx(r.Context(), func(q *store.Queries) error {
		if err := q.SetSystemSetting(r.Context(), store.SetSystemSettingParams{
			Key: settingSMTP, Value: string(raw), UpdatedAt: now, UpdatedBy: &actor}); err != nil {
			return err
		}
		if in.Password != nil {
			if *in.Password == "" {
				return q.DeleteSystemSetting(r.Context(), settingSMTPPassword)
			}
			sealed, err := s.box.Seal(settingSMTPPassword, *in.Password)
			if err != nil {
				return err
			}
			return q.SetSystemSetting(r.Context(), store.SetSystemSettingParams{
				Key: settingSMTPPassword, Value: sealed, UpdatedAt: now, UpdatedBy: &actor})
		}
		return nil
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.audit(r, &actor, "", "smtp_settings_changed", "")
	s.handleGetSystemSettings(w, r)
}

func (s *Server) handleTestSMTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		To string `json:"to"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if !mail.ValidAddress(in.To) {
		httpx.FieldErrors(w, map[string]string{"to": "enter a valid email address"})
		return
	}
	if !s.sensitiveLimiter.Allow("smtp-test") {
		httpx.Error(w, http.StatusTooManyRequests, "too many test emails; wait a minute")
		return
	}
	err := s.sendMail(r.Context(), in.To, brand.Name+" test email",
		"This is a test message from your "+brand.Name+" instance.\n\nIf you received it, email delivery works.\n")
	if err != nil {
		// The SMTP error is shown to the admin to help them fix settings; it
		// never contains the password.
		httpx.Error(w, http.StatusBadGateway, "sending failed: "+err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"status": "sent"})
}

func (s *Server) handlePutAPIEnabled(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	// Turning the API off reduces access and stays instant.
	if in.Enabled && !s.requireStepUp(w, r) {
		return
	}
	actor := uid(r)
	v := "false"
	if in.Enabled {
		v = "true"
	}
	if err := s.db.W.SetSystemSetting(r.Context(), store.SetSystemSettingParams{
		Key: settingAPIEnabled, Value: v, UpdatedAt: s.unix(), UpdatedBy: &actor}); err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.audit(r, &actor, "", "api_access_"+map[bool]string{true: "enabled", false: "disabled"}[in.Enabled], "")
	httpx.JSON(w, http.StatusOK, map[string]bool{"api_enabled": in.Enabled})
}

func (s *Server) handlePutMCPEnabled(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	// Turning it off reduces access and stays instant.
	if in.Enabled && !s.requireStepUp(w, r) {
		return
	}
	actor := uid(r)
	signinWasOn := false
	if err := s.db.Tx(r.Context(), func(q *store.Queries) error {
		set := func(key, value string) error {
			return q.SetSystemSetting(r.Context(), store.SetSystemSettingParams{
				Key: key, Value: value, UpdatedAt: s.unix(), UpdatedBy: &actor})
		}
		if err := set(settingMCPEnabled, strconv.FormatBool(in.Enabled)); err != nil || in.Enabled {
			return err
		}
		// App sign-in goes off too, so that turning assistants back on
		// doesn't reopen it unasked.
		v, err := q.GetSystemSetting(r.Context(), settingAppSignin)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		signinWasOn = v == "true"
		return set(settingAppSignin, "false")
	}); err != nil {
		s.dbErr(w, r, err)
		return
	}
	event := "assistant_access_disabled"
	if in.Enabled {
		event = "assistant_access_enabled"
	}
	s.audit(r, &actor, "", event, "")
	if signinWasOn {
		s.audit(r, &actor, "", "app_signin_disabled", "with AI assistants")
	}
	httpx.JSON(w, http.StatusOK, map[string]bool{"mcp_enabled": in.Enabled})
}

func (s *Server) handlePutAppSignin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	// Turning it off reduces access and stays instant. Connected apps are
	// paused, not removed.
	if in.Enabled {
		if !s.requireStepUp(w, r) {
			return
		}
		if !s.appSigninPossible() {
			httpx.Error(w, http.StatusUnprocessableEntity, "apps can sign in only when the app's address starts with https://")
			return
		}
		on, err := s.mcpEnabled(r.Context())
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		if !on {
			httpx.Error(w, http.StatusConflict, "turn on AI assistants first")
			return
		}
	}
	actor := uid(r)
	if err := s.db.W.SetSystemSetting(r.Context(), store.SetSystemSettingParams{
		Key: settingAppSignin, Value: strconv.FormatBool(in.Enabled), UpdatedAt: s.unix(), UpdatedBy: &actor}); err != nil {
		s.dbErr(w, r, err)
		return
	}
	event := "app_signin_disabled"
	if in.Enabled {
		event = "app_signin_enabled"
	}
	s.audit(r, &actor, "", event, "")
	httpx.JSON(w, http.StatusOK, map[string]bool{"app_signin_enabled": in.Enabled})
}
