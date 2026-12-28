package app

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/auth"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
)

// Principal is the authenticated caller.
type Principal struct {
	User    store.User
	Session *store.Session // set for browser sessions
	APIKey  *store.ApiKey  // set for API-key requests
}

// IsAdmin reports whether the caller has the admin role. API keys never
// carry admin rights, even when they act as an admin user.
func (p *Principal) IsAdmin() bool { return p.APIKey == nil && p.User.Role == RoleAdmin }

// Roles.
const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

type principalKey struct{}

func principal(r *http.Request) *Principal {
	p, _ := r.Context().Value(principalKey{}).(*Principal)
	return p
}

// uid returns the caller's user ID; every data query is scoped by it.
func uid(r *http.Request) int64 { return principal(r).User.ID }

// access levels for routes.
type access int

const (
	accessUser        access = iota // session or API key (scope checked)
	accessSessionOnly               // browser session only (account management)
	accessAdmin                     // browser session of an admin
)

func isSafeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// authed wraps a handler with authentication and authorisation.
func (s *Server) authed(level access, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var p *Principal
		if authz := r.Header.Get("Authorization"); authz != "" {
			if level != accessUser {
				httpx.Error(w, http.StatusForbidden, "API keys cannot use this endpoint")
				return
			}
			p = s.authenticateAPIKey(w, r, authz)
			if p == nil {
				return
			}
		} else {
			p = s.authenticateSession(w, r)
			if p == nil {
				httpx.Error(w, http.StatusUnauthorized, "not signed in")
				return
			}
			if !isSafeMethod(r.Method) && !s.checkCSRF(r, p.Session) {
				httpx.Error(w, http.StatusForbidden, "CSRF check failed; reload the page and try again")
				return
			}
		}
		if level == accessAdmin && !p.IsAdmin() {
			httpx.Error(w, http.StatusForbidden, "admin only")
			return
		}
		if level == accessAdmin && s.adminNeeds2FA(p) {
			httpx.ErrorCode(w, http.StatusForbidden, codeAdmin2FARequired, "administration needs two-factor sign-in; turn it on in Settings > Security, or sign in with a passkey")
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	}
}

// codeAdmin2FARequired is the error code for an admin held back by
// adminNeeds2FA.
const codeAdmin2FARequired = "admin_2fa_required"

// adminNeeds2FA reports whether p is an admin whose session rests on a
// password alone, which DRIVESTEAD_REQUIRE_ADMIN_2FA keeps out of the
// administration pages. Two-factor on the account settles it: turning it on
// ends every other session. A passkey sign-in counts by itself, and after
// single sign-on the second factor is the identity provider's job. A session
// resumed on a remembered device proves neither.
func (s *Server) adminNeeds2FA(p *Principal) bool {
	if !s.cfg.RequireAdmin2FA || !p.IsAdmin() || p.User.MfaMethod != "none" {
		return false
	}
	switch p.Session.AuthMethod {
	case authMethodPasskey, "oidc", "saml":
		return false
	}
	return true
}

// sessionCookie reads the session token from the cookie.
func (s *Server) sessionCookie(r *http.Request) string {
	c, err := r.Cookie(s.cfg.CookieName())
	if err != nil || len(c.Value) < 32 || len(c.Value) > 128 {
		return ""
	}
	return c.Value
}

// authenticateSession validates the session cookie, enforcing idle and
// absolute timeouts and disabled accounts. Nil means not signed in.
func (s *Server) authenticateSession(w http.ResponseWriter, r *http.Request) *Principal {
	tok := s.sessionCookie(r)
	if tok == "" {
		return nil
	}
	hash := auth.HashToken(tok)
	row, err := s.db.R.GetSessionWithUser(r.Context(), hash)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			s.log.Error("session lookup", "err", err)
		}
		s.clearSessionCookie(w)
		return nil
	}
	now := s.now()
	idleCutoff := now.Add(-s.cfg.SessionIdleTimeout).Unix()
	if row.Session.ExpiresAt < now.Unix() || row.Session.LastSeenAt < idleCutoff || row.User.DisabledAt != nil {
		_ = s.db.W.DeleteSession(r.Context(), hash)
		s.clearSessionCookie(w)
		return nil
	}
	// Refresh last_seen at most once a minute to limit writes.
	if now.Unix()-row.Session.LastSeenAt > 60 {
		_ = s.db.W.TouchSession(r.Context(), store.TouchSessionParams{LastSeenAt: now.Unix(), TokenHash: hash})
		if row.Session.DeviceID != nil {
			// Keeps the trusted device's idle clock and "last used" current.
			ip := httpx.ClientIP(r)
			_ = s.db.W.TouchDevice(r.Context(), store.TouchDeviceParams{Now: now.Unix(), LastIp: &ip, ID: *row.Session.DeviceID})
		}
	}
	sess := row.Session
	return &Principal{User: row.User, Session: &sess}
}

// checkCSRF enforces two independent defences for state-changing requests
// made with a session cookie:
//  1. Origin / Sec-Fetch-Site must show a same-origin request.
//  2. The X-CSRF-Token header must match the session's token (synchroniser
//     token pattern). Browsers won't let another origin set custom headers
//     without a CORS preflight, which this server never approves.
func (s *Server) checkCSRF(r *http.Request, sess *store.Session) bool {
	if !s.sameOrigin(r) {
		return false
	}
	return sess != nil && auth.EqualTokens(r.Header.Get("X-CSRF-Token"), sess.CsrfToken)
}

// sameOrigin checks Sec-Fetch-Site / Origin / Referer against the base URL.
func (s *Server) sameOrigin(r *http.Request) bool {
	if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "" {
		return sfs == "same-origin"
	}
	if o := r.Header.Get("Origin"); o != "" {
		return o == s.cfg.Origin()
	}
	if ref := r.Header.Get("Referer"); ref != "" {
		u, err := url.Parse(ref)
		return err == nil && u.Scheme+"://"+u.Host == s.cfg.Origin()
	}
	// Non-browser clients send none of these headers. They still need the
	// CSRF token, which only the session's own page can read.
	return true
}

// API key format: vet_<prefix>_<secret>. The prefix is a public lookup ID;
// only SHA-256(secret) is stored.
const apiKeyPrefix = "vet_"

func (s *Server) authenticateAPIKey(w http.ResponseWriter, r *http.Request, authz string) *Principal {
	fail := func(status int, msg string) *Principal {
		w.Header().Set("WWW-Authenticate", `Bearer realm="vet"`)
		httpx.Error(w, status, msg)
		return nil
	}
	ip, from := httpx.ClientIP(r), httpx.ClientNetwork(r)
	if ok, _ := s.loginIPLimiter.Allowed("api:" + from); !ok {
		return fail(http.StatusTooManyRequests, "too many failed attempts")
	}
	if !s.apiLimiter.Allow(from) {
		return fail(http.StatusTooManyRequests, "rate limit exceeded")
	}
	enabled, err := s.apiEnabled(r.Context())
	if err != nil || !enabled {
		return fail(http.StatusForbidden, "API access is disabled by the administrator")
	}
	scheme, token, ok := strings.Cut(authz, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return fail(http.StatusUnauthorized, "use Authorization: Bearer <api key>")
	}
	rest, ok := strings.CutPrefix(strings.TrimSpace(token), apiKeyPrefix)
	prefix, secret, ok2 := strings.Cut(rest, "_")
	if !ok || !ok2 || len(prefix) != 8 || len(secret) < 32 {
		s.loginIPLimiter.Fail("api:" + from)
		return fail(http.StatusUnauthorized, "invalid API key")
	}
	row, err := s.db.R.GetAPIKeyByPrefix(r.Context(), prefix)
	// AI assistant keys are refused here: they work on /mcp only.
	if err != nil || row.Assistant == 1 || !auth.EqualTokens(string(row.ApiKey.KeyHash), string(auth.HashToken(secret))) {
		s.loginIPLimiter.Fail("api:" + from)
		return fail(http.StatusUnauthorized, "invalid API key")
	}
	now := s.unix()
	switch {
	case row.ApiKey.RevokedAt != nil:
		return fail(http.StatusUnauthorized, "API key revoked")
	case row.ApiKey.ExpiresAt <= now:
		return fail(http.StatusUnauthorized, "API key expired")
	case row.User.DisabledAt != nil:
		return fail(http.StatusUnauthorized, "account disabled")
	}
	if row.ApiKey.Scope == "read" && !isSafeMethod(r.Method) {
		httpx.Error(w, http.StatusForbidden, "this API key is read-only")
		return nil
	}
	if row.ApiKey.LastUsedAt == nil || now-*row.ApiKey.LastUsedAt > 60 {
		_ = s.db.W.TouchAPIKey(r.Context(), store.TouchAPIKeyParams{LastUsedAt: &now, LastUsedIp: &ip, ID: row.ApiKey.ID})
	}
	k := row.ApiKey
	return &Principal{User: row.User, APIKey: &k}
}

// --- session lifecycle ---

func (s *Server) setSessionCookie(w http.ResponseWriter, token string, maxAge time.Duration) {
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- HttpOnly and SameSite set; Secure follows DRIVESTEAD_COOKIE_SECURE (default true)
		Name:     s.cfg.CookieName(),
		Value:    token,
		Path:     "/",
		MaxAge:   int(maxAge.Seconds()),
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- HttpOnly and SameSite set; Secure follows DRIVESTEAD_COOKIE_SECURE (default true)
		Name: s.cfg.CookieName(), Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: s.cfg.CookieSecure, SameSite: http.SameSiteLaxMode,
	})
}

// startSession signs u in with a new session (fresh token: no session
// fixation). With remember set (and the feature enabled) it also trusts
// this device, so the session can be resumed after it lapses.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u store.User, method string, remember bool) error {
	var deviceID *int64
	if remember && s.cfg.RememberDevice {
		id, err := s.trustDevice(w, r, u)
		if err != nil {
			return err
		}
		deviceID = &id
	} else {
		// A sign-in without "keep me signed in" must not leave an earlier
		// account's device behind on a shared browser: once this session
		// lapsed, it would resume as that account.
		s.clearDeviceCookie(w)
	}
	if _, err := s.createSession(w, r, u, method, deviceID); err != nil {
		return err
	}
	s.endReplacedSession(r, u.ID)
	return nil
}

// endReplacedSession ends the session the browser held before it signed in
// again. Its cookie has just been overwritten, so nobody could sign it out.
func (s *Server) endReplacedSession(r *http.Request, userID int64) {
	tok := s.sessionCookie(r)
	if tok == "" {
		return
	}
	hash := auth.HashToken(tok)
	// Another account's notifications stop, as when it signs out. The same
	// account keeps them: the app ties them to the new session when it loads.
	if row, err := s.db.R.GetSessionWithUser(r.Context(), hash); err == nil && row.User.ID != userID {
		if err := s.db.W.DeleteSessionPush(r.Context(), hash); err != nil {
			s.log.Error("remove push subscription", "err", err)
		}
	}
	if err := s.db.W.DeleteSession(r.Context(), hash); err != nil {
		s.log.Error("end replaced session", "user_id", userID, "err", err)
	}
}

// createSession stores a new session, sets its cookie and returns its CSRF
// token.
func (s *Server) createSession(w http.ResponseWriter, r *http.Request, u store.User, method string, deviceID *int64) (string, error) {
	tok := auth.RandomToken(32)
	csrf := auth.RandomToken(32)
	now := s.now()
	ua := truncate(r.UserAgent(), 300)
	ip := httpx.ClientIP(r)
	err := s.db.W.CreateSession(r.Context(), store.CreateSessionParams{
		TokenHash:  auth.HashToken(tok),
		UserID:     u.ID,
		CsrfToken:  csrf,
		AuthMethod: method,
		CreatedAt:  now.Unix(),
		LastSeenAt: now.Unix(),
		ExpiresAt:  now.Add(s.cfg.SessionMaxLifetime).Unix(),
		Ip:         &ip,
		UserAgent:  &ua,
		DeviceID:   deviceID,
	})
	if err != nil {
		return "", err
	}
	s.setSessionCookie(w, tok, s.cfg.SessionMaxLifetime)
	return csrf, nil
}

// freshSignIn reports whether the session itself proves a sign-in within
// window. Sessions resumed from a trusted device never do: no password,
// second factor or identity provider was involved in starting them.
func (s *Server) freshSignIn(sess *store.Session, window time.Duration) bool {
	return sess != nil && sess.AuthMethod != authMethodDevice &&
		s.now().Sub(time.Unix(sess.CreatedAt, 0)) < window
}
