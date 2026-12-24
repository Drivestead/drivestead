package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/auth"
	"github.com/Drivestead/drivestead/internal/brand"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
)

// Remembered ("trusted") devices.
//
// At sign-in the user can tick "Keep me signed in on this device". The
// server then issues a random 256-bit device token in its own cookie,
// scoped to /api/auth/device so the browser sends it nowhere else. When the
// normal session lapses, the app calls POST /api/auth/device/resume, which
// starts a fresh session and rotates the device token.
//
// Security properties:
//   - Only SHA-256(token) is stored. The token is not a fingerprint: it
//     carries nothing about the device.
//   - The token rotates on every resume. The previous one is honoured for
//     deviceRotateGrace (overlapping requests); presented later, it means two
//     parties hold copies, so the device is revoked and the user alerted.
//   - The cookie also names its device, with a MAC, so a token older than the
//     previous one is recognised too. Without the MAC, anyone could revoke
//     devices by guessing IDs.
//   - Resumed sessions (auth_method "device") never count as a recent
//     sign-in: admin step-up and the SSO re-auth window still need a fresh
//     password or IdP sign-in, and every account change asks for the
//     password as before.
//   - Changing the password or MFA, "sign out other sessions", and admin
//     disable / password reset / MFA reset revoke devices. Revoking a device
//     ends its sessions (sessions.device_id cascades).

const (
	deviceTokenBytes   = 32
	deviceRotateGrace  = 2 * time.Minute
	maxDevicesPerUser  = 10
	authMethodDevice   = "device"
	deviceNameMaxRunes = 80
)

func (s *Server) setDeviceCookie(w http.ResponseWriter, token string, maxAge time.Duration) {
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- HttpOnly and SameSite set; Secure follows DRIVESTEAD_COOKIE_SECURE (default true)
		Name:     s.cfg.DeviceCookieName(),
		Value:    token,
		Path:     s.cfg.DeviceCookiePath(),
		MaxAge:   max(1, int(maxAge.Seconds())),
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) clearDeviceCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- HttpOnly and SameSite set; Secure follows DRIVESTEAD_COOKIE_SECURE (default true)
		Name: s.cfg.DeviceCookieName(), Value: "", Path: s.cfg.DeviceCookiePath(), MaxAge: -1,
		HttpOnly: true, Secure: s.cfg.CookieSecure, SameSite: http.SameSiteStrictMode,
	})
}

// deviceCookie returns the token and, for cookies that carry one, the
// device reference ("<id>.<mac>") that follows it.
func (s *Server) deviceCookie(r *http.Request) (token, ref string) {
	c, err := r.Cookie(s.cfg.DeviceCookieName())
	if err != nil || len(c.Value) > 160 {
		return "", ""
	}
	token, ref, _ = strings.Cut(c.Value, ".")
	if len(token) < 32 {
		return "", ""
	}
	return token, ref
}

// deviceRef names a device inside its cookie. The MAC covers the owner and
// creation time, so a reused row ID doesn't match an old cookie.
func (s *Server) deviceRef(d store.TrustedDevice) string {
	id := fmtInt(d.ID)
	return id + "." + s.box.MAC("trusted-device", id+"|"+fmtInt(d.UserID)+"|"+fmtInt(d.CreatedAt))
}

// deviceByRef returns the device a genuine cookie names, or sql.ErrNoRows.
func (s *Server) deviceByRef(ctx context.Context, ref string) (store.GetDeviceByIDRow, error) {
	idPart, _, _ := strings.Cut(ref, ".")
	id, err := strconv.ParseInt(idPart, 10, 64)
	if err != nil {
		return store.GetDeviceByIDRow{}, sql.ErrNoRows
	}
	row, err := s.db.R.GetDeviceByID(ctx, id)
	if err == nil && !auth.EqualTokens(ref, s.deviceRef(row.TrustedDevice)) {
		return store.GetDeviceByIDRow{}, sql.ErrNoRows
	}
	return row, err
}

// deviceCookieAge is how long the browser should keep the device cookie:
// the idle timeout, but never past the device's absolute expiry.
func (s *Server) deviceCookieAge(expiresAt int64) time.Duration {
	age := s.cfg.DeviceIdleTimeout
	if left := time.Unix(expiresAt, 0).Sub(s.now()); left < age {
		age = left
	}
	return age
}

// trustDevice registers a new trusted device for u and sets its cookie.
func (s *Server) trustDevice(w http.ResponseWriter, r *http.Request, u store.User) (int64, error) {
	tok := auth.RandomToken(deviceTokenBytes)
	now := s.now()
	ip := httpx.ClientIP(r)
	ua := truncate(r.UserAgent(), 300)
	expires := now.Add(s.cfg.DeviceMaxLifetime).Unix()
	id, err := s.db.W.CreateDevice(r.Context(), store.CreateDeviceParams{
		UserID:    u.ID,
		Name:      deviceNameFromUA(ua),
		TokenHash: auth.HashToken(tok),
		Now:       now.Unix(),
		ExpiresAt: expires,
		LastIp:    &ip,
		UserAgent: &ua,
	})
	if err != nil {
		return 0, err
	}
	if _, err := s.db.W.PruneUserDevices(r.Context(), store.PruneUserDevicesParams{UserID: u.ID, Keep: maxDevicesPerUser}); err != nil {
		s.log.Error("prune trusted devices", "user_id", u.ID, "err", err)
	}
	ref := s.deviceRef(store.TrustedDevice{ID: id, UserID: u.ID, CreatedAt: now.Unix()})
	s.setDeviceCookie(w, tok+"."+ref, s.deviceCookieAge(expires))
	s.audit(r, &u.ID, u.Username, "device_trusted", deviceNameFromUA(ua))
	s.securityEmail(r, u, "New device remembered on your "+brand.Name+" account",
		fmt.Sprintf("A device was set to stay signed in to your account.\n\nDevice: %s\nIP address: %s\nTime: %s\n\nIf this was not you, sign in, change your password and revoke the device under Settings > Security > Trusted devices.\n",
			deviceNameFromUA(ua), ip, now.UTC().Format(time.RFC1123)))
	return id, nil
}

// securityEmail sends an account-security notice when email is set up and
// the address is verified. Failures are logged, never shown to the caller.
func (s *Server) securityEmail(r *http.Request, u store.User, subject, body string) {
	if u.Email == nil || u.EmailVerifiedAt == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 20*time.Second)
	defer cancel()
	if !s.emailConfigured(ctx) {
		return
	}
	if err := s.sendMail(ctx, *u.Email, subject, body); err != nil {
		s.log.Warn("security email", "user_id", u.ID, "err", err)
	}
}

// handleDeviceResume starts a new session from a trusted-device cookie.
func (s *Server) handleDeviceResume(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		httpx.Error(w, http.StatusForbidden, "cross-origin request refused")
		return
	}
	fail := func() {
		s.clearDeviceCookie(w)
		httpx.Error(w, http.StatusUnauthorized, "not signed in")
	}
	tok, ref := s.deviceCookie(r)
	if tok == "" || !s.cfg.RememberDevice {
		// No device cookie is the normal signed-out case; it doesn't count
		// towards lockout.
		fail()
		return
	}
	ip := httpx.ClientIP(r)
	if ok, wait := s.loginIPLimiter.Allowed(httpx.Network(ip)); !ok {
		tooMany(w, wait)
		return
	}
	ctx := r.Context()
	hash := auth.HashToken(tok)
	now := s.now()

	row, err := s.db.R.GetDeviceByToken(ctx, hash)
	rotate := true
	if errors.Is(err, sql.ErrNoRows) {
		// Not the current token: maybe the one it just replaced.
		prev, perr := s.db.R.GetDeviceByPrevToken(ctx, hash)
		if perr != nil {
			if !errors.Is(perr, sql.ErrNoRows) {
				// Not a verdict on the token: keep the cookie.
				s.dbErr(w, r, perr)
				return
			}
			// Neither token, but a genuine cookie for a live device: it was
			// replaced more than once, so someone else is using a copy.
			old, rerr := s.deviceByRef(ctx, ref)
			if rerr == nil {
				s.deviceTokenReused(r, old.TrustedDevice, old.User)
				fail()
				return
			}
			if !errors.Is(rerr, sql.ErrNoRows) {
				s.dbErr(w, r, rerr)
				return
			}
			s.loginIPLimiter.Fail(httpx.Network(ip))
			fail()
			return
		}
		if now.Sub(time.Unix(prev.TrustedDevice.RotatedAt, 0)) > deviceRotateGrace {
			s.deviceTokenReused(r, prev.TrustedDevice, prev.User)
			fail()
			return
		}
		// A request that overlapped the rotation: let it in, but don't
		// rotate again; the browser already holds the newer token.
		row, rotate = store.GetDeviceByTokenRow(prev), false
		err = nil
	}
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	d, u := row.TrustedDevice, row.User
	idleCutoff := now.Add(-s.cfg.DeviceIdleTimeout).Unix()
	if d.ExpiresAt <= now.Unix() || d.LastUsedAt < idleCutoff || u.DisabledAt != nil {
		_ = s.db.W.DeleteDevice(ctx, d.ID)
		s.audit(r, &u.ID, u.Username, "device_expired", d.Name)
		fail()
		return
	}

	// Another tab may have resumed already, leaving a good session in the
	// shared cookie jar. Hand that one back rather than replace it.
	if live := s.liveDeviceSession(r, u.ID, d.ID); live != nil {
		httpx.JSON(w, http.StatusOK, map[string]any{"user": toUserDTO(u), "csrf_token": live.CsrfToken})
		return
	}

	if rotate {
		newTok := auth.RandomToken(deviceTokenBytes)
		ua := truncate(r.UserAgent(), 300)
		n, err := s.db.W.RotateDevice(ctx, store.RotateDeviceParams{
			NewHash: auth.HashToken(newTok), Now: now.Unix(), LastIp: &ip, UserAgent: &ua, ID: d.ID, OldHash: hash,
		})
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		if n == 1 {
			s.setDeviceCookie(w, newTok+"."+s.deviceRef(d), s.deviceCookieAge(d.ExpiresAt))
		}
		// n == 0: a concurrent resume rotated first; this request is
		// inside the overlap window by definition, so carry on.
	}

	// Drop whatever stale session the browser still presents.
	if old := s.sessionCookie(r); old != "" {
		_ = s.db.W.DeleteSession(ctx, auth.HashToken(old))
	}
	csrf, err := s.createSession(w, r, u, authMethodDevice, &d.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.audit(r, &u.ID, u.Username, "login_ok", authMethodDevice+": "+d.Name)
	dto := toUserDTO(u)
	httpx.JSON(w, http.StatusOK, map[string]any{"user": dto, "csrf_token": csrf})
}

// liveDeviceSession returns the request's session if it is still valid and
// belongs to this user's device, else nil.
func (s *Server) liveDeviceSession(r *http.Request, userID, deviceID int64) *store.Session {
	tok := s.sessionCookie(r)
	if tok == "" {
		return nil
	}
	row, err := s.db.R.GetSessionWithUser(r.Context(), auth.HashToken(tok))
	if err != nil {
		return nil
	}
	sess, now := row.Session, s.now()
	if sess.UserID != userID || sess.DeviceID == nil || *sess.DeviceID != deviceID ||
		sess.ExpiresAt < now.Unix() || sess.LastSeenAt < now.Add(-s.cfg.SessionIdleTimeout).Unix() {
		return nil
	}
	return &sess
}

// deviceTokenReused handles a stale device token presented after the
// overlap window: someone else holds a copy. Revoke the device (which ends
// its sessions) and tell the user.
func (s *Server) deviceTokenReused(r *http.Request, d store.TrustedDevice, u store.User) {
	_ = s.db.W.DeleteDevice(r.Context(), d.ID)
	s.log.Warn("trusted device token reused; device revoked", "user_id", u.ID, "device_id", d.ID)
	s.audit(r, &u.ID, u.Username, "device_token_reuse", d.Name)
	s.securityEmail(r, u, "A remembered device on your "+brand.Name+" account was revoked",
		fmt.Sprintf("An old sign-in token for the device \"%s\" was used after it had been replaced. This can mean the token was copied. The device has been signed out.\n\nIP address of the attempt: %s\nTime: %s\n\nIf you did not expect this, change your password and review Settings > Security.\n",
			d.Name, httpx.ClientIP(r), s.now().UTC().Format(time.RFC1123)))
}

// --- account self-service ---

type deviceDTO struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	Current    bool    `json:"current"`
	CreatedAt  int64   `json:"created_at"`
	LastUsedAt int64   `json:"last_used_at"`
	ExpiresAt  int64   `json:"expires_at"` // the earlier of the idle and absolute limits
	LastIP     *string `json:"last_ip"`
	UserAgent  *string `json:"user_agent"`
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	rows, err := s.db.R.ListUserDevices(r.Context(), p.User.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	idle := int64(s.cfg.DeviceIdleTimeout.Seconds())
	out := make([]deviceDTO, len(rows))
	for i, d := range rows {
		out[i] = deviceDTO{
			ID: d.ID, Name: d.Name, CreatedAt: d.CreatedAt, LastUsedAt: d.LastUsedAt,
			ExpiresAt: min(d.ExpiresAt, d.LastUsedAt+idle), LastIP: d.LastIp, UserAgent: d.UserAgent,
			Current: p.Session.DeviceID != nil && *p.Session.DeviceID == d.ID,
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"enabled":   s.cfg.RememberDevice,
		"idle_days": int(s.cfg.DeviceIdleTimeout.Hours() / 24),
		"max_days":  int(s.cfg.DeviceMaxLifetime.Hours() / 24),
		"devices":   out,
	})
}

func (s *Server) handleRenameDevice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len([]rune(name)) > deviceNameMaxRunes || strings.ContainsFunc(name, isControl) {
		httpx.FieldErrors(w, map[string]string{"name": "1-80 characters"})
		return
	}
	p := principal(r)
	n, err := s.db.W.RenameDevice(r.Context(), store.RenameDeviceParams{Name: name, ID: id, UserID: p.User.ID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n == 0 {
		notFound(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleRevokeDevice forgets one device. Revoking the device you are using
// keeps the current session (until it lapses normally) but it will no
// longer resume.
func (s *Server) handleRevokeDevice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	p := principal(r)
	current := p.Session.DeviceID != nil && *p.Session.DeviceID == id
	// Forgetting another device signs it out, so that needs the password.
	if !current && !s.reauthBody(w, r) {
		return
	}
	if current {
		if err := s.db.W.UnlinkPushDevice(r.Context(), p.Session.TokenHash); err != nil {
			s.dbErr(w, r, err)
			return
		}
		if err := s.db.W.UnlinkSessionDevice(r.Context(), p.Session.TokenHash); err != nil {
			s.dbErr(w, r, err)
			return
		}
	}
	n, err := s.db.W.DeleteUserDevice(r.Context(), store.DeleteUserDeviceParams{ID: id, UserID: p.User.ID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n == 0 {
		notFound(w)
		return
	}
	if current {
		s.clearDeviceCookie(w)
	}
	s.audit(r, &p.User.ID, p.User.Username, "device_revoked", fmt.Sprint(id))
	w.WriteHeader(http.StatusNoContent)
}

// handleRevokeAllDevices forgets every trusted device, this one included,
// while keeping the current session.
func (s *Server) handleRevokeAllDevices(w http.ResponseWriter, r *http.Request) {
	if !s.reauthBody(w, r) {
		return
	}
	p := principal(r)
	if p.Session.DeviceID != nil {
		if err := s.db.W.UnlinkPushDevice(r.Context(), p.Session.TokenHash); err != nil {
			s.dbErr(w, r, err)
			return
		}
		if err := s.db.W.UnlinkSessionDevice(r.Context(), p.Session.TokenHash); err != nil {
			s.dbErr(w, r, err)
			return
		}
		s.clearDeviceCookie(w)
	}
	n, err := s.db.W.DeleteUserDevices(r.Context(), p.User.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.audit(r, &p.User.ID, p.User.Username, "device_revoked", fmt.Sprintf("all (%d)", n))
	httpx.JSON(w, http.StatusOK, map[string]int64{"revoked": n})
}

// --- revocation hooks ---

// signOutOthers ends every other session and forgets every other trusted
// device, keeping the caller's session and the device it runs on. Used
// after password and MFA changes and by "sign out other sessions". Every step
// is tried; an error means some access may remain.
func (s *Server) signOutOthers(ctx context.Context, p *Principal) (sessions, devices int64, err error) {
	if p.Session == nil {
		return 0, 0, nil
	}
	var keep int64 // 0 matches no device: forget them all
	if p.Session.DeviceID != nil {
		keep = *p.Session.DeviceID
	}
	devices, derr := s.db.W.DeleteOtherUserDevices(ctx, store.DeleteOtherUserDevicesParams{UserID: p.User.ID, KeepID: keep})
	perr := s.db.W.DeleteOtherUserPush(ctx, store.DeleteOtherUserPushParams{UserID: p.User.ID, SessionHash: p.Session.TokenHash, KeepDevice: &keep})
	sessions, serr := s.db.W.DeleteOtherUserSessions(ctx, store.DeleteOtherUserSessionsParams{UserID: p.User.ID, TokenHash: p.Session.TokenHash})
	if err = errors.Join(derr, perr, serr); err != nil {
		s.log.Error("sign out other sessions", "user_id", p.User.ID, "err", err)
	}
	return sessions, devices, err
}

// signOutEverywhere ends all of a user's sessions and forgets all their
// trusted devices (admin disable, password reset, MFA reset).
func (s *Server) signOutEverywhere(ctx context.Context, userID int64) error {
	perr := s.db.W.DeleteUserPush(ctx, userID)
	_, derr := s.db.W.DeleteUserDevices(ctx, userID)
	serr := s.db.W.DeleteUserSessions(ctx, userID)
	err := errors.Join(perr, derr, serr)
	if err != nil {
		s.log.Error("sign out everywhere", "user_id", userID, "err", err)
	}
	return err
}

// --- helpers ---

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }

// deviceNameFromUA makes a readable default name such as "iPhone · Safari".
// It is a label only; nothing relies on it.
func deviceNameFromUA(ua string) string {
	has := func(s string) bool { return strings.Contains(ua, s) }
	osName := "Unknown device"
	switch {
	case has("iPhone"):
		osName = "iPhone"
	case has("iPad"):
		osName = "iPad"
	case has("Android"):
		osName = "Android"
	case has("Macintosh"), has("Mac OS X"):
		osName = "Mac"
	case has("Windows"):
		osName = "Windows"
	case has("CrOS"):
		osName = "ChromeOS"
	case has("Linux"):
		osName = "Linux"
	}
	browser := ""
	switch {
	case has("Edg/"), has("EdgiOS"):
		browser = "Edge"
	case has("Firefox/"), has("FxiOS"):
		browser = "Firefox"
	case has("Chrome/"), has("CriOS"):
		browser = "Chrome"
	case has("Safari/"), has("AppleWebKit"):
		browser = "Safari"
	}
	if browser == "" {
		return osName
	}
	return osName + " · " + browser
}
