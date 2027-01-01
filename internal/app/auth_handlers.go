package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/auth"
	"github.com/Drivestead/drivestead/internal/brand"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/mail"
)

var usernameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]{2,63}$`)

func validUsername(u string) bool { return usernameRe.MatchString(u) }

// userDTO is the user as returned to its owner or an admin.
type userDTO struct {
	ID                      int64   `json:"id"`
	Username                string  `json:"username"`
	Email                   *string `json:"email"`
	EmailVerified           bool    `json:"email_verified"`
	Role                    string  `json:"role"`
	MFAMethod               string  `json:"mfa_method"`
	HasPassword             bool    `json:"has_password"`
	DistanceUnit            string  `json:"distance_unit"`
	VolumeUnit              string  `json:"volume_unit"`
	EconomyUnit             string  `json:"economy_unit"`
	Currency                string  `json:"currency"`
	Timezone                string  `json:"timezone"`
	FuelTracking            string  `json:"fuel_tracking"`
	ReminderLeadDistance    int64   `json:"reminder_lead_distance"`
	ReminderLeadDays        int64   `json:"reminder_lead_days"`
	ReminderOverdueDistance int64   `json:"reminder_overdue_distance"`
	ReminderOverdueDays     int64   `json:"reminder_overdue_days"`
	NotifyEmail             bool    `json:"notify_email"`
	HideArchived            bool    `json:"hide_archived"`
	HomeVehicles            string  `json:"home_vehicles"`
	Accent                  string  `json:"accent"`
	Disabled                bool    `json:"disabled"`
	CreatedAt               int64   `json:"created_at"`
	// VehicleAccess is set in the admin user list only.
	VehicleAccess *vehicleAccessSummary `json:"vehicle_access,omitempty"`
}

func toUserDTO(u store.User) userDTO {
	return userDTO{
		ID: u.ID, Username: u.Username, Email: u.Email, EmailVerified: u.EmailVerifiedAt != nil,
		Role: u.Role, MFAMethod: u.MfaMethod, HasPassword: u.PasswordHash != auth.NoPassword,
		DistanceUnit: u.DistanceUnit, VolumeUnit: u.VolumeUnit, EconomyUnit: u.EconomyUnit,
		Currency: u.Currency, Timezone: u.Timezone, FuelTracking: u.FuelTracking,
		ReminderLeadDistance: u.ReminderLeadDistance, ReminderLeadDays: u.ReminderLeadDays,
		ReminderOverdueDistance: u.ReminderOverdueDistance, ReminderOverdueDays: u.ReminderOverdueDays,
		NotifyEmail: u.NotifyEmail == 1, HideArchived: u.HideArchived == 1, HomeVehicles: u.HomeVehicles, Accent: u.Accent,
		Disabled: u.DisabledAt != nil, CreatedAt: u.CreatedAt,
	}
}

// handleAuthConfig is public: it tells the login page what to show.
func (s *Server) handleAuthConfig(w http.ResponseWriter, r *http.Request) {
	n, err := s.db.R.CountUsers(r.Context())
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	resp := map[string]any{
		"needs_setup":            n == 0,
		"password_login_enabled": !s.cfg.DisablePasswordLogin,
		"remember_device":        s.cfg.RememberDevice,
		"passkeys":               s.passkeysEnabled(),
		"oidc":                   nil,
		"saml":                   nil,
		"source_url":             s.cfg.SourceURL,
		// How long an emailed code stays valid, so screens can say so.
		"email_code_ttl_seconds": int(challengeTTL / time.Second),
	}
	if s.cfg.OIDC.Enabled() {
		resp["oidc"] = map[string]string{"name": s.cfg.OIDC.DisplayName}
	}
	if s.cfg.SAML.Enabled() {
		resp["saml"] = map[string]string{"name": s.cfg.SAML.DisplayName}
	}
	httpx.JSON(w, http.StatusOK, resp)
}

// handleMe returns the signed-in user and the CSRF token for this session.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	p := s.authenticateSession(w, r)
	if p == nil {
		httpx.Error(w, http.StatusUnauthorized, "not signed in")
		return
	}
	hidden, err := hiddenFeatures(r.Context(), s.db.R)
	if err != nil {
		s.log.Error("load hidden features", "err", err)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"user":        toUserDTO(p.User),
		"csrf_token":  p.Session.CsrfToken,
		"version":     Version,
		"auth_method": p.Session.AuthMethod,
		"email_ready": s.emailConfigured(r.Context()),
		// The administration pages are closed until the admin adds a second factor.
		"admin_needs_2fa": s.adminNeeds2FA(p),
		// Left out of the menus; see features.go.
		"hidden_features": hidden,
	})
}

// --- first-run setup ---

// EnsureSetupToken creates the first-run token if no account exists. The
// token is returned so the caller can log it once; it is never stored.
func (s *Server) EnsureSetupToken(ctx context.Context) (string, error) {
	n, err := s.db.R.CountUsers(ctx)
	if err != nil || n > 0 {
		return "", err
	}
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	if s.setupToken == "" {
		s.setupToken = auth.RandomToken(18)
	}
	return s.setupToken, nil
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		httpx.Error(w, http.StatusForbidden, "cross-origin request refused")
		return
	}
	from := httpx.ClientNetwork(r)
	if ok, _ := s.loginIPLimiter.Allowed(from); !ok || !s.sensitiveLimiter.Allow("setup:"+from) {
		httpx.Error(w, http.StatusTooManyRequests, "too many attempts; try again later")
		return
	}
	var in struct {
		Token    string `json:"token"`
		Username string `json:"username"`
		Password string `json:"password"`
		Email    string `json:"email"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	if s.setupToken == "" {
		httpx.Error(w, http.StatusConflict, "setup is already complete")
		return
	}
	if !auth.EqualTokens(strings.TrimSpace(in.Token), s.setupToken) {
		s.loginIPLimiter.Fail(from)
		s.audit(r, nil, in.Username, "setup_token_invalid", "")
		httpx.FieldErrors(w, map[string]string{"token": "setup token is wrong; copy it from the container log"}) // #nosec G101 -- user-facing message, not a credential
		return
	}
	fields := map[string]string{}
	if !validUsername(in.Username) {
		fields["username"] = "3-64 characters: letters, digits, . _ @ -"
	}
	if err := auth.ValidatePassword(in.Password, in.Username); err != nil {
		fields["password"] = err.Error()
	}
	email := strings.TrimSpace(in.Email)
	if email != "" && !mail.ValidAddress(email) {
		fields["email"] = "enter a valid email address"
	}
	if len(fields) > 0 {
		httpx.FieldErrors(w, fields)
		return
	}
	u, err := s.CreateUser(r.Context(), in.Username, in.Password, email, RoleAdmin)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.setupToken = ""
	s.audit(r, &u.ID, u.Username, "admin_created", "first-run setup")
	if err := s.startSession(w, r, u, "password", false); err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"user": toUserDTO(u)})
}

// CreateUser creates a local account and seeds its default service types.
// Used by setup, the admin UI and the CLI.
func (s *Server) CreateUser(ctx context.Context, username, password, email, role string) (store.User, error) {
	hash := auth.NoPassword
	if password != "" {
		var err error
		if hash, err = auth.HashPassword(ctx, password); err != nil {
			return store.User{}, err
		}
	}
	var u store.User
	err := s.db.Tx(ctx, func(q *store.Queries) error {
		var err error
		u, err = q.CreateUser(ctx, store.CreateUserParams{
			Username: username, Email: strPtrOrNil(email), PasswordHash: hash, Role: role, Now: s.unix(),
		})
		if err != nil {
			return err
		}
		if err := seedServiceTypes(ctx, q, u.ID); err != nil {
			return err
		}
		return seedExpenseCategories(ctx, q, u.ID)
	})
	return u, err
}

// --- login ---

type loginResponse struct {
	User        *userDTO `json:"user,omitempty"`
	MFARequired string   `json:"mfa_required,omitempty"` // "totp" or "email"
	ChallengeID string   `json:"challenge,omitempty"`
	EmailHint   string   `json:"email_hint,omitempty"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.cfg.DisablePasswordLogin {
		httpx.Error(w, http.StatusForbidden, "password sign-in is disabled; use single sign-on")
		return
	}
	if !s.sameOrigin(r) {
		httpx.Error(w, http.StatusForbidden, "cross-origin request refused")
		return
	}
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Remember bool   `json:"remember"` // "Keep me signed in on this device"
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	from := httpx.ClientNetwork(r)
	userKey := strings.ToLower(strings.TrimSpace(in.Username))
	if len(in.Username) > 254 || len(in.Password) > auth.MaxPasswordLen {
		httpx.Error(w, http.StatusUnauthorized, "incorrect username or password")
		return
	}
	// Every attempt is counted now, before the slow password check.
	ok, lockedIP, wait := s.loginIPLimiter.Take(from)
	if !ok {
		tooMany(w, wait)
		return
	}
	// Failures against one account block only the network they came from, so
	// a stranger who knows a username can't keep its owner out.
	pairKey := userKey + "|" + from
	ok, lockedPair, wait := s.loginPairLimiter.Take(pairKey)
	if !ok {
		s.loginIPLimiter.Release(from)
		tooMany(w, wait)
		return
	}
	// Guesses spread over many networks do block the account, except for
	// networks its owner has signed in from.
	counted, lockedUser, wait := s.loginUserLimiter.Take(userKey)
	if !counted && !s.knownNetwork(r.Context(), in.Username, from) {
		s.loginIPLimiter.Release(from)
		s.loginPairLimiter.Release(pairKey)
		tooMany(w, wait)
		return
	}
	giveBack := func() {
		s.loginIPLimiter.Release(from)
		s.loginPairLimiter.Release(pairKey)
		if counted {
			s.loginUserLimiter.Release(userKey)
		}
	}
	failed := func(userID *int64, why string) {
		s.loginFailed(w, r, userID, in.Username, why, lockedIP, lockedPair || lockedUser)
	}

	u, err := s.db.R.GetUserByUsername(r.Context(), strings.TrimSpace(in.Username))
	if errors.Is(err, sql.ErrNoRows) {
		auth.BurnPasswordCheck(r.Context()) // equalise timing
		failed(nil, "unknown user")
		return
	}
	if err != nil {
		giveBack()
		s.dbErr(w, r, err)
		return
	}
	ok, err = auth.VerifyPassword(r.Context(), u.PasswordHash, in.Password)
	if err != nil || !ok {
		failed(&u.ID, "bad password")
		if lockedPair || lockedUser {
			s.passwordLockNotice(r, u, lockedUser)
		}
		return
	}
	if u.DisabledAt != nil {
		failed(&u.ID, "account disabled")
		return
	}
	// Only this attempt is given back: signing in to one account must not
	// clear the failures made against others from the same place, nor those
	// others made against this account.
	giveBack()
	s.loginPairLimiter.Reset(pairKey)

	if auth.NeedsRehash(u.PasswordHash) {
		if h, err := auth.HashPassword(r.Context(), in.Password); err == nil {
			_ = s.db.W.UpdateUserPassword(r.Context(), store.UpdateUserPasswordParams{PasswordHash: h, Now: s.unix(), ID: u.ID})
		}
	}
	s.completeFirstFactor(w, r, u, "password", in.Remember)
}

// knownNetworkWindow is how long a sign-in makes a network known.
const knownNetworkWindow = 90 * 24 * time.Hour

// knownNetwork reports whether username has completed a sign-in from the
// network in the last 90 days, going by the audit log.
func (s *Server) knownNetwork(ctx context.Context, username, network string) bool {
	u, err := s.db.R.GetUserByUsername(ctx, strings.TrimSpace(username))
	if err != nil {
		return false
	}
	ips, err := s.db.R.ListSignInIPs(ctx, store.ListSignInIPsParams{UserID: &u.ID, Since: s.now().Add(-knownNetworkWindow).Unix()})
	if err != nil {
		s.log.Error("list sign-in addresses", "err", err)
		return false
	}
	for _, ip := range ips {
		if ip != nil && httpx.Network(*ip) == network {
			return true
		}
	}
	return false
}

func tooMany(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", fmt.Sprint(int(wait.Seconds())+1))
	httpx.Error(w, http.StatusTooManyRequests, "too many failed attempts; try again later")
}

// loginFailed reports a wrong sign-in. The attempt was already counted;
// lockedIP and lockedUser say whether it used up the last one.
func (s *Server) loginFailed(w http.ResponseWriter, r *http.Request, userID *int64, username, why string, lockedIP, lockedUser bool) {
	s.audit(r, userID, username, "login_fail", why)
	if lockedIP || lockedUser {
		s.audit(r, userID, username, "locked", fmt.Sprintf("ip=%v user=%v", lockedIP, lockedUser))
	}
	// Same message for every failure: no username enumeration.
	httpx.Error(w, http.StatusUnauthorized, "incorrect username or password")
}

// completeFirstFactor either signs the user in or starts the MFA step.
// remember (trust this device) is carried through the MFA step and only
// acted on once sign-in is complete.
func (s *Server) completeFirstFactor(w http.ResponseWriter, r *http.Request, u store.User, method string, remember bool) {
	switch u.MfaMethod {
	case "totp":
		id := s.challenges.put(&challenge{kind: "login", userID: u.ID, method: method, mfa: "totp", remember: remember})
		httpx.JSON(w, http.StatusOK, loginResponse{MFARequired: "totp", ChallengeID: id})
		return
	case "email":
		if u.Email != nil && u.EmailVerifiedAt != nil && s.emailConfigured(r.Context()) {
			code := auth.NumericCode(emailCodeDigits)
			id := s.challenges.put(&challenge{kind: "login", userID: u.ID, method: method, mfa: "email", codeHash: hashCode(code), remember: remember})
			if err := s.sendMail(r.Context(), *u.Email, "Your "+brand.Name+" sign-in code",
				fmt.Sprintf("Your sign-in code is %s\n\nIt expires in %s. If you did not try to sign in, change your password.\n", code, codeTTLText())); err != nil {
				s.log.Error("send MFA email", "user_id", u.ID, "err", err)
				s.challenges.del(id)
				httpx.Error(w, http.StatusServiceUnavailable, "could not send the sign-in code by email; contact your administrator")
				return
			}
			httpx.JSON(w, http.StatusOK, loginResponse{MFARequired: "email", ChallengeID: id, EmailHint: maskEmail(*u.Email)})
			return
		}
		// Email MFA can't work (SMTP removed or address unverified). Fail
		// closed: the user must use a recovery code.
		id := s.challenges.put(&challenge{kind: "login", userID: u.ID, method: method, mfa: "email", remember: remember})
		httpx.JSON(w, http.StatusOK, loginResponse{MFARequired: "recovery", ChallengeID: id})
		return
	}
	if err := s.startSession(w, r, u, method, remember); err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.audit(r, &u.ID, u.Username, "login_ok", method)
	dto := toUserDTO(u)
	httpx.JSON(w, http.StatusOK, loginResponse{User: &dto})
}

func hashCode(code string) string {
	h := sha256.Sum256([]byte(code))
	return hex.EncodeToString(h[:])
}

func maskEmail(e string) string {
	local, domain, ok := strings.Cut(e, "@")
	if !ok || len(local) == 0 {
		return "***"
	}
	return local[:1] + "***@" + domain
}

func (s *Server) handleLoginMFA(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		httpx.Error(w, http.StatusForbidden, "cross-origin request refused")
		return
	}
	var in struct {
		Challenge    string `json:"challenge"`
		Code         string `json:"code"`
		RecoveryCode string `json:"recovery_code"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	c := s.challenges.get(in.Challenge, "login")
	if c == nil {
		httpx.Error(w, http.StatusUnauthorized, "sign-in expired; start again")
		return
	}
	key := fmt.Sprint(c.userID)
	allowed, locked, wait := s.mfaLimiter.Take(key)
	if !allowed {
		tooMany(w, wait)
		return
	}
	u, err := s.db.R.GetUserByID(r.Context(), c.userID)
	if err != nil || u.DisabledAt != nil {
		s.challenges.del(in.Challenge)
		httpx.Error(w, http.StatusUnauthorized, "sign-in expired; start again")
		return
	}

	last, live := s.challenges.attempt(in.Challenge)
	if !live {
		s.mfaLimiter.Release(key)
		httpx.Error(w, http.StatusUnauthorized, "sign-in expired; start again")
		return
	}
	ok := false
	detail := c.mfa
	switch {
	case in.RecoveryCode != "":
		detail = "recovery_code"
		n, err := s.db.W.UseRecoveryCode(r.Context(), store.UseRecoveryCodeParams{
			Now: ptrI(s.unix()), UserID: u.ID, CodeHash: auth.HashToken(auth.NormalizeRecoveryCode(in.RecoveryCode))})
		ok = err == nil && n == 1
	case c.mfa == "totp" && u.TotpSecretEnc != nil:
		secret, err := s.box.Open("totp", *u.TotpSecretEnc)
		ok = err == nil && auth.VerifyTOTP(u.ID, secret, in.Code, s.now())
	case c.mfa == "email" && c.codeHash != "":
		ok = auth.EqualTokens(hashCode(strings.TrimSpace(in.Code)), c.codeHash)
	}
	if !ok {
		s.audit(r, &u.ID, u.Username, "mfa_fail", detail)
		if locked {
			s.audit(r, &u.ID, u.Username, "locked", "second-factor failures")
			s.secondFactorLockNotice(r, u)
		}
		if last {
			s.challenges.del(in.Challenge)
			httpx.Error(w, http.StatusUnauthorized, "too many wrong codes; sign in again")
			return
		}
		httpx.FieldErrors(w, map[string]string{"code": "incorrect code"})
		return
	}
	s.challenges.del(in.Challenge)
	s.mfaLimiter.Reset(key)
	if detail == "recovery_code" {
		s.audit(r, &u.ID, u.Username, "recovery_code_used", "")
	}
	if err := s.startSession(w, r, u, c.method+"+"+detail, c.remember); err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.audit(r, &u.ID, u.Username, "login_ok", c.method+"+"+detail)
	dto := toUserDTO(u)
	httpx.JSON(w, http.StatusOK, loginResponse{User: &dto})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if tok := s.sessionCookie(r); tok != "" {
		hash := auth.HashToken(tok)
		// Signing out stops this browser's notifications.
		if err := s.db.W.DeleteSessionPush(r.Context(), hash); err != nil {
			s.log.Error("remove push subscription", "err", err)
		}
		_ = s.db.W.DeleteSession(r.Context(), hash)
	}
	// Signing out on a trusted device also forgets the device (its other
	// sessions end with it).
	if p.Session != nil && p.Session.DeviceID != nil {
		_, _ = s.db.W.DeleteUserDevice(r.Context(), store.DeleteUserDeviceParams{ID: *p.Session.DeviceID, UserID: p.User.ID})
	}
	s.clearSessionCookie(w)
	s.clearDeviceCookie(w)
	// Clear-Site-Data wipes cached API responses and storage for this origin.
	w.Header().Set("Clear-Site-Data", `"cache", "cookies", "storage"`)
	s.audit(r, &p.User.ID, p.User.Username, "logout", "")
	w.WriteHeader(http.StatusNoContent)
}

// --- account self-service ---

// reauth verifies the current password for sensitive changes. SSO-only
// accounts (no password) pass only when the session is fresh (< 10
// minutes), so a stolen older session can't change sign-in settings.
//
// It writes the error response itself. Failures are rate limited per user
// (reauthLimiter): without that, a stolen session could guess the account
// password online at Argon2 speed and learn it for use elsewhere.
func (s *Server) reauth(w http.ResponseWriter, r *http.Request, password, field string) bool {
	p := principal(r)
	if p.User.PasswordHash == auth.NoPassword {
		if s.freshSignIn(p.Session, 10*time.Minute) {
			return true
		}
		httpx.Error(w, http.StatusForbidden, "for your security, sign in again (within the last 10 minutes) before making this change")
		return false
	}
	key := fmt.Sprint(p.User.ID)
	allowed, locked, wait := s.reauthLimiter.Take(key)
	if !allowed {
		tooMany(w, wait)
		return false
	}
	ok, err := auth.VerifyPassword(r.Context(), p.User.PasswordHash, password)
	if err != nil || !ok {
		if locked {
			s.audit(r, &p.User.ID, p.User.Username, "locked", "re-authentication failures")
			s.confirmLockNotice(r, p.User)
		}
		s.audit(r, &p.User.ID, p.User.Username, "reauth_fail", "")
		httpx.FieldErrors(w, map[string]string{field: "incorrect password"})
		return false
	}
	s.reauthLimiter.Reset(key)
	return true
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
		// Absent means yes: whoever may have had the old password could
		// have added a passkey of their own.
		RemovePasskeys *bool `json:"remove_passkeys"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	p := principal(r)
	// SSO-only accounts setting their first password go through reauth too
	// (fresh session required): otherwise a stolen session could add a
	// password and keep access after the identity provider disables the user.
	if !s.reauth(w, r, in.Current, "current_password") {
		return
	}
	if err := auth.ValidatePassword(in.New, p.User.Username); err != nil {
		httpx.FieldErrors(w, map[string]string{"new_password": err.Error()})
		return
	}
	hash, err := auth.HashPassword(r.Context(), in.New)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if err := s.db.W.UpdateUserPassword(r.Context(), store.UpdateUserPasswordParams{PasswordHash: hash, Now: s.unix(), ID: p.User.ID}); err != nil {
		s.dbErr(w, r, err)
		return
	}
	// Sign out every other session and forget other trusted devices; keep
	// this one.
	_, _, signOutErr := s.signOutOthers(r.Context(), p)
	s.audit(r, &p.User.ID, p.User.Username, "password_change", "")
	s.passwordChangedNotice(r, p.User, "")
	if in.RemovePasskeys == nil || *in.RemovePasskeys {
		if _, err := s.removeOwnPasskeys(r, p); err != nil {
			s.dbErr(w, r, err)
			return
		}
	}
	if signOutErr != nil {
		httpx.Error(w, http.StatusInternalServerError, "your password was changed, but other sessions may still be signed in; use Sign out other devices")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleChangeUsername(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string `json:"username"`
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
	if !validUsername(in.Username) {
		httpx.FieldErrors(w, map[string]string{"username": "3-64 characters: letters, digits, . _ @ -"})
		return
	}
	if err := s.db.W.UpdateUsername(r.Context(), store.UpdateUsernameParams{Username: in.Username, Now: s.unix(), ID: p.User.ID}); err != nil {
		if isConstraint(err, "UNIQUE") {
			httpx.FieldErrors(w, map[string]string{"username": "that username is taken"})
			return
		}
		s.dbErr(w, r, err)
		return
	}
	s.audit(r, &p.User.ID, in.Username, "username_change", "from "+p.User.Username)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleChangeEmail(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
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
	email := strings.TrimSpace(in.Email)
	if email != "" && !mail.ValidAddress(email) {
		httpx.FieldErrors(w, map[string]string{"email": "enter a valid email address"})
		return
	}
	if p.User.Email != nil && strings.EqualFold(email, *p.User.Email) {
		// Unchanged (addresses compare case-insensitively). Writing it would
		// clear the verification and, through UpdateUserEmail, switch off
		// email sign-in codes without telling anyone.
		out := verificationDTO{Unchanged: true}
		if p.User.EmailVerifiedAt == nil {
			out = s.verificationState(p.User.ID, *p.User.Email)
			out.Unchanged = true
		}
		httpx.JSON(w, http.StatusOK, out)
		return
	}
	if p.User.MfaMethod == "email" {
		// The new address would start unverified and email sign-in codes would
		// stop working; make the user switch factor first.
		httpx.FieldErrors(w, map[string]string{"email": "turn off email sign-in codes (or switch to an authenticator app) before changing your address"})
		return
	}
	err := s.db.W.UpdateUserEmail(r.Context(), store.UpdateUserEmailParams{
		Email: strPtrOrNil(email), EmailVerifiedAt: nil, Now: s.unix(), ID: p.User.ID})
	if err != nil {
		if isConstraint(err, "UNIQUE") {
			httpx.FieldErrors(w, map[string]string{"email": "that address is used by another account"})
			return
		}
		s.dbErr(w, r, err)
		return
	}
	s.audit(r, &p.User.ID, p.User.Username, "email_change", "")
	s.addressChangedNotice(r, p.User)
	// A code sent to the old address must not verify the new one.
	s.challenges.delUserKind(p.User.ID, "verify_email")
	out := verificationDTO{}
	if email != "" && s.emailConfigured(r.Context()) {
		err := s.sendVerification(r, p.User.ID, email)
		out = s.verificationState(p.User.ID, email)
		out.VerificationSent = err == nil
		if err != nil {
			out.SendError = sendErrorText(err)
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// verificationDTO describes the address-verification code: whether one was
// just sent, how long the pending one stays valid and when another can be
// requested. It carries durations rather than timestamps, so the browser's
// clock doesn't matter.
type verificationDTO struct {
	VerificationSent   bool   `json:"verification_sent"`
	Unchanged          bool   `json:"unchanged,omitempty"`  // the address was already this one
	Pending            bool   `json:"pending"`              // a code is waiting to be entered
	ExpiresInSeconds   int    `json:"expires_in_seconds"`   // 0 when none is pending
	ResendAfterSeconds int    `json:"resend_after_seconds"` // 0 = may request one now
	SendError          string `json:"send_error,omitempty"` // why a code wasn't sent
}

func (s *Server) verificationState(userID int64, email string) verificationDTO {
	d := verificationDTO{ResendAfterSeconds: ceilSeconds(s.verifySends.wait(userID))}
	if _, c := s.challenges.findUserKind(userID, "verify_email"); c != nil && strings.EqualFold(c.email, email) {
		d.Pending = true
		d.ExpiresInSeconds = ceilSeconds(time.Until(c.expiresAt))
	}
	return d
}

// throttledError means a code was requested too soon after the last one.
type throttledError struct{ wait time.Duration }

func (e throttledError) Error() string {
	return fmt.Sprintf("please wait %d seconds before requesting another code", ceilSeconds(e.wait))
}

func sendErrorText(err error) string {
	var te throttledError
	if errors.As(err, &te) {
		return te.Error()
	}
	return "the verification email could not be sent; try again shortly, or ask your administrator to check the email settings"
}

// sendVerification emails a new address-verification code. Only once the
// mail is accepted does the new code replace any earlier one, so a failed
// send doesn't strand the user without a working code. Each send counts
// against the per-user cooldown, successful or not, so a failing mail
// server can't be hammered either.
func (s *Server) sendVerification(r *http.Request, userID int64, email string) error {
	if wait := s.verifySends.reserve(userID); wait > 0 {
		return throttledError{wait}
	}
	code := auth.NumericCode(emailCodeDigits)
	body := fmt.Sprintf("Your "+brand.Name+" verification code is %s\n\n"+
		"It expires in %s. Requesting a new code cancels this one.\n\n"+
		"If you didn't add this address to a "+brand.Name+" account, you can ignore this email.\n", code, codeTTLText())
	if err := s.sendMail(r.Context(), email, "Verify your email for "+brand.Name, body); err != nil {
		s.log.Error("send verification email", "user_id", userID, "err", err)
		return err
	}
	s.challenges.delUserKind(userID, "verify_email")
	s.challenges.put(&challenge{kind: "verify_email", userID: userID, email: email, codeHash: hashCode(code)})
	return nil
}

func (s *Server) handleVerificationStatus(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if p.User.Email == nil || p.User.EmailVerifiedAt != nil {
		httpx.JSON(w, http.StatusOK, verificationDTO{})
		return
	}
	httpx.JSON(w, http.StatusOK, s.verificationState(p.User.ID, *p.User.Email))
}

func (s *Server) handleResendVerification(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if p.User.Email == nil {
		badRequest(w, "no email address set")
		return
	}
	if p.User.EmailVerifiedAt != nil {
		httpx.Error(w, http.StatusConflict, "this address is already verified")
		return
	}
	if !s.emailConfigured(r.Context()) {
		httpx.Error(w, http.StatusServiceUnavailable, "email is not configured by the administrator")
		return
	}
	err := s.sendVerification(r, p.User.ID, *p.User.Email)
	if err != nil {
		var te throttledError
		status := http.StatusServiceUnavailable
		if errors.As(err, &te) {
			status = http.StatusTooManyRequests
		}
		st := s.verificationState(p.User.ID, *p.User.Email)
		w.Header().Set("Retry-After", strconv.Itoa(max(st.ResendAfterSeconds, 1)))
		httpx.JSON(w, status, map[string]any{
			"error":                sendErrorText(err),
			"code":                 "send_failed",
			"retry_after_seconds":  st.ResendAfterSeconds,
			"pending":              st.Pending,
			"expires_in_seconds":   st.ExpiresInSeconds,
			"resend_after_seconds": st.ResendAfterSeconds,
		})
		return
	}
	out := s.verificationState(p.User.ID, *p.User.Email)
	out.VerificationSent = true
	httpx.JSON(w, http.StatusOK, out)
}

func (s *Server) handleVerifyEmail(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	p := principal(r)
	id, c := s.challenges.findUserKind(p.User.ID, "verify_email")
	if c == nil || p.User.Email == nil || !strings.EqualFold(c.email, *p.User.Email) {
		httpx.FieldErrors(w, map[string]string{"code": "this code has expired or was replaced; request a new one"})
		return
	}
	last, live := s.challenges.attempt(id)
	if !live {
		httpx.FieldErrors(w, map[string]string{"code": "too many incorrect tries; request a new code"})
		return
	}
	if !auth.EqualTokens(hashCode(strings.TrimSpace(in.Code)), c.codeHash) {
		if last {
			s.challenges.del(id)
			httpx.FieldErrors(w, map[string]string{"code": "too many incorrect tries; request a new code"})
			return
		}
		httpx.FieldErrors(w, map[string]string{"code": "incorrect code; only the code in the most recent email works"})
		return
	}
	s.challenges.del(id)
	if err := s.db.W.MarkEmailVerified(r.Context(), store.MarkEmailVerifiedParams{Now: ptrI(s.unix()), ID: p.User.ID, Email: p.User.Email}); err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.audit(r, &p.User.ID, p.User.Username, "email_verified", "")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRevokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password       string `json:"password"`
		RemovePasskeys *bool  `json:"remove_passkeys"` // absent means yes
	}
	if r.ContentLength != 0 {
		if err := httpx.Decode(w, r, &in); err != nil {
			badRequest(w, err.Error())
			return
		}
	}
	// Without this, whoever finds an open session could sign the owner out
	// everywhere else.
	if !s.reauth(w, r, in.Password, "password") {
		return
	}
	p := principal(r)
	n, devices, err := s.signOutOthers(r.Context(), p)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.audit(r, &p.User.ID, p.User.Username, "session_revoked", fmt.Sprintf("%d other sessions, %d other devices", n, devices))
	var passkeys int64
	if in.RemovePasskeys == nil || *in.RemovePasskeys {
		var err error
		if passkeys, err = s.removeOwnPasskeys(r, p); err != nil {
			s.dbErr(w, r, err)
			return
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]int64{"revoked": n, "devices_revoked": devices, "passkeys_removed": passkeys})
}

// reauthBody is reauth for requests whose body holds only the password. A
// missing body counts as an empty password.
func (s *Server) reauthBody(w http.ResponseWriter, r *http.Request) bool {
	var in struct {
		Password string `json:"password"`
	}
	if r.ContentLength != 0 {
		if err := httpx.Decode(w, r, &in); err != nil {
			badRequest(w, err.Error())
			return false
		}
	}
	return s.reauth(w, r, in.Password, "password")
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	rows, err := s.db.R.ListUserSessions(r.Context(), p.User.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	type sess struct {
		Current    bool    `json:"current"`
		Method     string  `json:"auth_method"`
		CreatedAt  int64   `json:"created_at"`
		LastSeenAt int64   `json:"last_seen_at"`
		IP         *string `json:"ip"`
		UserAgent  *string `json:"user_agent"`
	}
	out := make([]sess, len(rows))
	for i, x := range rows {
		out[i] = sess{string(x.TokenHash) == string(p.Session.TokenHash), x.AuthMethod, x.CreatedAt, x.LastSeenAt, x.Ip, x.UserAgent}
	}
	httpx.JSON(w, http.StatusOK, out)
}
