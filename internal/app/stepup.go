package app

import (
	"net/http"
	"sync"
	"time"

	"github.com/Drivestead/drivestead/internal/auth"
	"github.com/Drivestead/drivestead/internal/httpx"
)

// Step-up re-authentication for high-impact admin actions.
//
// A signed-in admin session alone is not enough to download or restore a
// backup, create or change users, issue API keys, or change SMTP or API
// settings. The session must also be "stepped up": the admin re-entered
// their password within the last stepUpWindow, or signed in that recently.
// This limits what a stolen or unattended admin session can do: the backup
// alone holds every user's data and the key that decrypts stored secrets.
//
// Step-ups live in memory, keyed by the session's token hash, so a restart
// simply asks for the password again. Actions that reduce access (disabling
// a user, revoking an API key) are not gated, so they stay fast in an
// incident.

const stepUpWindow = 5 * time.Minute

// codeStepUpRequired is the error code the frontend reacts to by asking for
// the password and retrying the request.
const codeStepUpRequired = "step_up_required"

type stepUpStore struct {
	mu sync.Mutex
	m  map[string]time.Time // session token hash -> step-up expiry
}

func newStepUpStore() *stepUpStore { return &stepUpStore{m: map[string]time.Time{}} }

func (st *stepUpStore) grant(sessionHash []byte, until time.Time) {
	st.mu.Lock()
	st.m[string(sessionHash)] = until
	st.mu.Unlock()
}

func (st *stepUpStore) until(sessionHash []byte) time.Time {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.m[string(sessionHash)]
}

// take removes a session's grant and reports whether it was still live.
func (st *stepUpStore) take(sessionHash []byte, now time.Time) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	until := st.m[string(sessionHash)]
	delete(st.m, string(sessionHash))
	return until.After(now)
}

func (st *stepUpStore) sweep(now time.Time) {
	st.mu.Lock()
	for k, v := range st.m {
		if now.After(v) {
			delete(st.m, k)
		}
	}
	st.mu.Unlock()
}

// stepUpExpiry returns when the caller's step-up ends (zero if none). A
// session younger than stepUpWindow counts as stepped up: the admin has
// just proved their password (and second factor) by signing in. Sessions
// resumed from a trusted device don't (see freshSignIn).
func (s *Server) stepUpExpiry(p *Principal) time.Time {
	if p == nil || p.Session == nil {
		return time.Time{}
	}
	var exp time.Time
	if s.freshSignIn(p.Session, stepUpWindow) {
		exp = time.Unix(p.Session.CreatedAt, 0).Add(stepUpWindow)
	}
	if t := s.stepUp.until(p.Session.TokenHash); t.After(exp) {
		exp = t
	}
	if !exp.After(s.now()) {
		return time.Time{}
	}
	return exp
}

// requireStepUp writes a 403 with code step_up_required and returns false
// unless the caller's session is stepped up.
func (s *Server) requireStepUp(w http.ResponseWriter, r *http.Request) bool {
	if !s.stepUpExpiry(principal(r)).IsZero() {
		return true
	}
	httpx.ErrorCode(w, http.StatusForbidden, codeStepUpRequired, "confirm your password to continue")
	return false
}

type stepUpStatus struct {
	Active       bool   `json:"active"`
	ExpiresAt    *int64 `json:"expires_at"`
	NeedPassword bool   `json:"need_password"` // false for SSO-only accounts
	Passkey      bool   `json:"passkey"`       // the caller can confirm with a passkey
}

func (s *Server) stepUpStatusFor(p *Principal) stepUpStatus {
	st := stepUpStatus{NeedPassword: p.User.PasswordHash != auth.NoPassword}
	if exp := s.stepUpExpiry(p); !exp.IsZero() {
		u := exp.Unix()
		st.Active, st.ExpiresAt = true, &u
	}
	return st
}

// handleStepUpStatus tells the UI whether a gated action will need the
// password first (used before the backup download, which is a plain link).
func (s *Server) handleStepUpStatus(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	st := s.stepUpStatusFor(p)
	if s.passkeyAllowed(p.User) {
		rows, err := s.db.R.ListUserPasskeys(r.Context(), p.User.ID)
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		st.Passkey = len(rows) > 0
	}
	httpx.JSON(w, http.StatusOK, st)
}

// handleStepUp re-verifies the admin's password and opens the step-up
// window for this session. It shares reauth's per-user rate limit. SSO-only
// admins pass only with a session under 10 minutes old (see reauth).
func (s *Server) handleStepUp(w http.ResponseWriter, r *http.Request) {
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
	s.stepUp.grant(p.Session.TokenHash, s.now().Add(stepUpWindow))
	s.audit(r, &p.User.ID, p.User.Username, "step_up", "")
	httpx.JSON(w, http.StatusOK, s.stepUpStatusFor(p))
}
