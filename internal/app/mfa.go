package app

import (
	"context"
	"fmt"
	"net/http"

	"github.com/Drivestead/drivestead/internal/auth"
	"github.com/Drivestead/drivestead/internal/brand"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
)

const recoveryCodeCount = 10

// handleTOTPBegin starts TOTP enrolment. The secret is kept in memory until
// the user proves they've saved it by entering a valid code.
func (s *Server) handleTOTPBegin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	p := principal(r)
	if !s.reauth(w, r, in.Password, "password") {
		return
	}
	secret, err := auth.NewTOTPSecret()
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.challenges.delUserKind(p.User.ID, "totp_enroll")
	id := s.challenges.put(&challenge{kind: "totp_enroll", userID: p.User.ID, secret: secret})
	httpx.JSON(w, http.StatusOK, map[string]string{
		"enrollment": id,
		"secret":     secret,
		"uri":        auth.TOTPURI(brand.Name, p.User.Username, secret),
	})
}

// handleTOTPConfirm finishes enrolment and returns fresh recovery codes.
func (s *Server) handleTOTPConfirm(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enrollment string `json:"enrollment"`
		Code       string `json:"code"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	p := principal(r)
	c := s.challenges.get(in.Enrollment, "totp_enroll")
	if c == nil || c.userID != p.User.ID {
		httpx.FieldErrors(w, map[string]string{"code": "enrolment expired; start again"})
		return
	}
	last, live := s.challenges.attempt(in.Enrollment)
	if !live {
		httpx.FieldErrors(w, map[string]string{"code": "enrolment expired; start again"})
		return
	}
	if !auth.VerifyTOTP(p.User.ID, c.secret, in.Code, s.now()) {
		if last {
			s.challenges.del(in.Enrollment)
		}
		httpx.FieldErrors(w, map[string]string{"code": "incorrect code; check your device clock"})
		return
	}
	sealed, err := s.box.Seal("totp", c.secret)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if err := s.signOutOtherSessions(r, p); err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.challenges.del(in.Enrollment)
	codes, err := s.setMFA(r.Context(), p.User.ID, "totp", &sealed)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	_ = s.signOutOtherSessions(r, p) // logged; the first pass succeeded
	s.audit(r, &p.User.ID, p.User.Username, "totp_enabled", "")
	s.twoFactorNotice(r, p.User, "Signing in now asks for a code from an authenticator app.")
	httpx.JSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
}

// handleEmailMFAEnable switches the account to emailed codes. Requires a
// verified address and configured SMTP.
func (s *Server) handleEmailMFAEnable(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	p := principal(r)
	if !s.reauth(w, r, in.Password, "password") {
		return
	}
	if p.User.Email == nil || p.User.EmailVerifiedAt == nil {
		httpx.FieldErrors(w, map[string]string{"email": "add and verify an email address first"})
		return
	}
	if !s.emailConfigured(r.Context()) {
		httpx.Error(w, http.StatusServiceUnavailable, "email is not configured by the administrator")
		return
	}
	if err := s.signOutOtherSessions(r, p); err != nil {
		s.dbErr(w, r, err)
		return
	}
	codes, err := s.setMFA(r.Context(), p.User.ID, "email", nil)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	_ = s.signOutOtherSessions(r, p) // logged; the first pass succeeded
	s.audit(r, &p.User.ID, p.User.Username, "email_mfa_enabled", "")
	s.twoFactorNotice(r, p.User, "Signing in now asks for a code sent to this address.")
	httpx.JSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
}

func (s *Server) handleMFADisable(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	p := principal(r)
	if !s.reauth(w, r, in.Password, "password") {
		return
	}
	if err := s.signOutOtherSessions(r, p); err != nil {
		s.dbErr(w, r, err)
		return
	}
	if _, err := s.setMFA(r.Context(), p.User.ID, "none", nil); err != nil {
		s.dbErr(w, r, err)
		return
	}
	_ = s.signOutOtherSessions(r, p) // logged; the first pass succeeded
	s.audit(r, &p.User.ID, p.User.Username, "mfa_disabled", p.User.MfaMethod)
	s.twoFactorNotice(r, p.User, "Two-factor sign-in was turned off. The password alone is now enough to sign in.")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRegenerateRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	p := principal(r)
	if p.User.MfaMethod == "none" {
		badRequest(w, "two-factor authentication is not enabled")
		return
	}
	if !s.reauth(w, r, in.Password, "password") {
		return
	}
	var codes []string
	err := s.db.Tx(r.Context(), func(q *store.Queries) error {
		var err error
		codes, err = s.replaceRecoveryCodes(r.Context(), q, p.User.ID)
		return err
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.audit(r, &p.User.ID, p.User.Username, "recovery_codes_regenerated", "")
	httpx.JSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
}

func (s *Server) handleMFAStatus(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	n, err := s.db.R.CountUnusedRecoveryCodes(r.Context(), p.User.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"method":              p.User.MfaMethod,
		"recovery_codes_left": n,
		"email_available":     s.emailConfigured(r.Context()),
		"email_verified":      p.User.EmailVerifiedAt != nil,
	})
}

// setMFA switches method and (for anything but "none") issues new recovery codes.
func (s *Server) setMFA(ctx context.Context, userID int64, method string, secretEnc *string) ([]string, error) {
	var codes []string
	err := s.db.Tx(ctx, func(q *store.Queries) error {
		if err := q.SetMFA(ctx, store.SetMFAParams{MfaMethod: method, TotpSecretEnc: secretEnc, Now: s.unix(), ID: userID}); err != nil {
			return err
		}
		if method == "none" {
			return q.DeleteRecoveryCodes(ctx, userID)
		}
		var err error
		codes, err = s.replaceRecoveryCodes(ctx, q, userID)
		return err
	})
	return codes, err
}

func (s *Server) replaceRecoveryCodes(ctx context.Context, q *store.Queries, userID int64) ([]string, error) {
	if err := q.DeleteRecoveryCodes(ctx, userID); err != nil {
		return nil, err
	}
	codes := make([]string, recoveryCodeCount)
	for i := range codes {
		codes[i] = auth.NewRecoveryCode()
		if err := q.InsertRecoveryCode(ctx, store.InsertRecoveryCodeParams{
			UserID: userID, CodeHash: auth.HashToken(auth.NormalizeRecoveryCode(codes[i])), CreatedAt: s.unix(),
		}); err != nil {
			return nil, fmt.Errorf("store recovery code: %w", err)
		}
	}
	return codes, nil
}

// signOutOtherSessions ends every other session and forgets every other
// trusted device around a change to the account's sign-in factors (OWASP
// ASVS: changing authentication factors should terminate other sessions),
// keeping the current one. Handlers call it before the change, so a failure
// stops it with nothing altered, and again after, to catch a sign-in that
// slipped in between.
func (s *Server) signOutOtherSessions(r *http.Request, p *Principal) error {
	_, _, err := s.signOutOthers(r.Context(), p)
	return err
}
