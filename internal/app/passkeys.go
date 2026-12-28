package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/Drivestead/drivestead/internal/auth"
	"github.com/Drivestead/drivestead/internal/brand"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
)

// Passkeys (WebAuthn). Optional per user, alongside password plus second
// factor, never instead of it.
//
//   - User verification (PIN or biometric) is required, so a passkey is two
//     factors by itself and skips the TOTP or email code.
//   - Adding one needs the password again, and the user is emailed.
//   - Only accounts with a local password, and only while password sign-in is
//     enabled: a passkey must not be a way around single sign-on.
//   - Admin password or two-factor resets remove them. A restore keeps only
//     those the replaced database still has.

const (
	maxPasskeys        = 10
	authMethodPasskey  = "passkey"
	challengeRegister  = "passkey_register"
	challengeLogin     = "passkey_login"
	challengeStepUp    = "passkey_stepup"
	challengeConsent   = "passkey_consent"
	maxLoginChallenges = 500
)

type passkeyState struct {
	wa *webauthn.WebAuthn // nil when this address can't use passkeys
	// Sign-in challenges are created by anyone, so they get their own bounded
	// store and rate limit.
	logins  *challengeStore
	limiter *auth.RateLimiter
	mu      sync.Mutex // one registration save at a time
}

func (s *Server) initPasskeys() {
	s.passkeys.logins = newChallengeStore()
	s.passkeys.limiter = auth.NewRateLimiter(20, 10)
	host := s.cfg.BaseURL.Hostname()
	// Browsers need a domain name (not an IP) and HTTPS, or localhost.
	if net.ParseIP(host) != nil || (s.cfg.BaseURL.Scheme != "https" && host != "localhost") {
		return
	}
	wa, err := webauthn.New(&webauthn.Config{
		RPID: host, RPDisplayName: brand.Name, RPOrigins: []string{s.cfg.Origin()},
		AttestationPreference: protocol.PreferNoAttestation,
		Timeouts: webauthn.TimeoutsConfig{
			Login:        webauthn.TimeoutConfig{Enforce: true, Timeout: 5 * time.Minute, TimeoutUVD: 5 * time.Minute},
			Registration: webauthn.TimeoutConfig{Enforce: true, Timeout: 5 * time.Minute, TimeoutUVD: 5 * time.Minute},
		},
	})
	if err != nil {
		s.log.Warn("passkeys unavailable for this address", "err", err)
		return
	}
	s.passkeys.wa = wa
}

// passkeysEnabled reports whether this server offers passkeys at all.
func (s *Server) passkeysEnabled() bool {
	return s.passkeys.wa != nil && !s.cfg.DisablePasswordLogin
}

func (s *Server) passkeyAllowed(u store.User) bool {
	return s.passkeysEnabled() && u.PasswordHash != auth.NoPassword
}

type passkeyUser struct {
	handle []byte
	user   store.User
	creds  []webauthn.Credential
}

func (p *passkeyUser) WebAuthnID() []byte                         { return p.handle }
func (p *passkeyUser) WebAuthnName() string                       { return p.user.Username }
func (p *passkeyUser) WebAuthnDisplayName() string                { return p.user.Username }
func (p *passkeyUser) WebAuthnCredentials() []webauthn.Credential { return p.creds }

// loadPasskeyUser returns the user with their passkeys, making up a handle
// for someone who has none yet.
func (s *Server) loadPasskeyUser(ctx context.Context, u store.User) (*passkeyUser, error) {
	rows, err := s.db.R.ListUserPasskeys(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	pu := &passkeyUser{user: u}
	for _, row := range rows {
		var c webauthn.Credential
		if err := json.Unmarshal([]byte(row.Data), &c); err != nil {
			return nil, fmt.Errorf("passkey %d: %w", row.ID, err)
		}
		pu.creds = append(pu.creds, c)
		pu.handle = row.UserHandle
	}
	if pu.handle == nil {
		pu.handle = make([]byte, 64)
		if _, err := rand.Read(pu.handle); err != nil {
			return nil, err
		}
	}
	return pu, nil
}

type passkeyDTO struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	CreatedAt  int64  `json:"created_at"`
	LastUsedAt *int64 `json:"last_used_at"`
}

func (s *Server) handleListPasskeys(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	rows, err := s.db.R.ListUserPasskeys(r.Context(), p.User.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	out := make([]passkeyDTO, len(rows))
	for i, x := range rows {
		out[i] = passkeyDTO{ID: x.ID, Name: x.Name, CreatedAt: x.CreatedAt, LastUsedAt: x.LastUsedAt}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"available": s.passkeyAllowed(p.User), "passkeys": out})
}

type ceremony struct {
	Challenge string `json:"challenge"` // our handle for the pending ceremony
	Options   any    `json:"options"`   // passed to the browser
}

func (s *Server) handlePasskeyRegisterBegin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	p := principal(r)
	if !s.passkeyAllowed(p.User) {
		httpx.Error(w, http.StatusForbidden, "passkeys aren't available for this account")
		return
	}
	// A stolen session must not be able to add a lasting way in.
	if !s.reauth(w, r, in.Password, "password") {
		return
	}
	pu, err := s.loadPasskeyUser(r.Context(), p.User)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if len(pu.creds) >= maxPasskeys {
		httpx.Error(w, http.StatusConflict, "you have the most passkeys allowed; remove one first")
		return
	}
	options, session, err := s.passkeys.wa.BeginRegistration(pu,
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementRequired,
			UserVerification: protocol.VerificationRequired,
		}),
		webauthn.WithExclusions(webauthn.Credentials(pu.creds).CredentialDescriptors()),
	)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	id := s.challenges.put(&challenge{kind: challengeRegister, userID: p.User.ID, webauthn: session, sessionHash: string(p.Session.TokenHash)})
	httpx.JSON(w, http.StatusOK, ceremony{Challenge: id, Options: options})
}

func (s *Server) handlePasskeyRegisterFinish(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Challenge  string          `json:"challenge"`
		Name       string          `json:"name"`
		Credential json.RawMessage `json:"credential"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	p := principal(r)
	c := s.challenges.take(in.Challenge, challengeRegister)
	if c == nil || c.userID != p.User.ID || c.sessionHash != string(p.Session.TokenHash) || !s.passkeyAllowed(p.User) {
		httpx.Error(w, http.StatusBadRequest, "that took too long; start again")
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = deviceNameFromUA(truncate(r.UserAgent(), 300))
	}
	if len([]rune(name)) > deviceNameMaxRunes || strings.ContainsFunc(name, isControl) {
		httpx.FieldErrors(w, map[string]string{"name": "1-80 characters"})
		return
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(in.Credential)
	if err != nil {
		badRequest(w, "the passkey couldn't be read")
		return
	}
	s.passkeys.mu.Lock()
	defer s.passkeys.mu.Unlock()
	pu, err := s.loadPasskeyUser(r.Context(), p.User)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	// The handle was made up at the start for a first passkey.
	pu.handle = c.webauthn.UserID
	cred, err := s.passkeys.wa.CreateCredential(pu, *c.webauthn, parsed)
	if err != nil {
		s.log.Warn("passkey registration refused", "user_id", p.User.ID, "err", err)
		badRequest(w, "the passkey couldn't be verified")
		return
	}
	if len(pu.creds) >= maxPasskeys {
		httpx.Error(w, http.StatusConflict, "you have the most passkeys allowed; remove one first")
		return
	}
	data, err := json.Marshal(cred)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	id, err := s.db.W.CreatePasskey(r.Context(), store.CreatePasskeyParams{
		UserID: p.User.ID, UserHandle: pu.handle, CredentialID: cred.ID, Data: string(data), Name: name, Now: s.unix(),
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.audit(r, &p.User.ID, p.User.Username, "passkey_added", name)
	s.securityEmail(r.Context(), p.User, "A passkey was added to your "+brand.Name+" account",
		fmt.Sprintf("A passkey can now sign in to your account.\n\nName: %s\nIP address: %s\nTime: %s\n\nIf this was not you, change your password and remove it under Settings > Security > Passkeys.\n",
			name, httpx.ClientIP(r), s.now().UTC().Format(time.RFC1123)))
	httpx.JSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *Server) handleRenamePasskey(w http.ResponseWriter, r *http.Request) {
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
	n, err := s.db.W.RenamePasskey(r.Context(), store.RenamePasskeyParams{Name: name, ID: id, UserID: principal(r).User.ID})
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

// handleDeletePasskey asks for the password: a passkey may be the owner's way
// back in.
func (s *Server) handleDeletePasskey(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	if !s.reauthBody(w, r) {
		return
	}
	p := principal(r)
	n, err := s.db.W.DeleteUserPasskey(r.Context(), store.DeleteUserPasskeyParams{ID: id, UserID: p.User.ID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n == 0 {
		notFound(w)
		return
	}
	s.audit(r, &p.User.ID, p.User.Username, "passkey_removed", "")
	w.WriteHeader(http.StatusNoContent)
}

// --- sign-in ---

func (s *Server) handlePasskeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		httpx.Error(w, http.StatusForbidden, "cross-origin request refused")
		return
	}
	if !s.passkeysEnabled() {
		notFound(w)
		return
	}
	from := httpx.ClientNetwork(r)
	if ok, wait := s.loginIPLimiter.Allowed(from); !ok {
		tooMany(w, wait)
		return
	}
	if !s.passkeys.limiter.Allow(from) {
		httpx.Error(w, http.StatusTooManyRequests, "too many attempts; try again shortly")
		return
	}
	options, session, err := s.passkeys.wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	id, ok := s.passkeys.logins.putCapped(&challenge{kind: challengeLogin, webauthn: session}, maxLoginChallenges)
	if !ok {
		httpx.Error(w, http.StatusTooManyRequests, "the server is busy; try again shortly")
		return
	}
	httpx.JSON(w, http.StatusOK, ceremony{Challenge: id, Options: options})
}

type assertionIn struct {
	Challenge  string          `json:"challenge"`
	Credential json.RawMessage `json:"credential"`
	Remember   bool            `json:"remember"`
}

func (s *Server) handlePasskeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		httpx.Error(w, http.StatusForbidden, "cross-origin request refused")
		return
	}
	var in assertionIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if !s.passkeysEnabled() {
		notFound(w)
		return
	}
	from := httpx.ClientNetwork(r)
	if ok, _, wait := s.loginIPLimiter.Take(from); !ok {
		tooMany(w, wait)
		return
	}
	var userID *int64
	var username string
	fail := func(why string) {
		s.audit(r, userID, username, "login_fail", "passkey: "+why)
		httpx.Error(w, http.StatusUnauthorized, "that passkey didn't work; sign in with your password")
	}
	c := s.passkeys.logins.take(in.Challenge, challengeLogin)
	if c == nil {
		s.loginIPLimiter.Release(from)
		httpx.Error(w, http.StatusUnauthorized, "that took too long; try again")
		return
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(in.Credential)
	if err != nil {
		fail("unreadable")
		return
	}
	ctx := r.Context()
	var pu *passkeyUser
	_, cred, err := s.passkeys.wa.ValidatePasskeyLogin(func(_, handle []byte) (webauthn.User, error) {
		owner, err := s.db.R.PasskeyOwner(ctx, handle)
		if err != nil {
			return nil, err
		}
		u, err := s.db.R.GetUserByID(ctx, owner)
		if err != nil {
			return nil, err
		}
		userID, username = &u.ID, u.Username
		pu, err = s.loadPasskeyUser(ctx, u)
		if err != nil || !bytes.Equal(pu.handle, handle) {
			return nil, errors.New("unknown passkey")
		}
		return pu, nil
	}, *c.webauthn, parsed)
	switch {
	case err != nil:
		fail("verification failed")
		return
	case pu.user.DisabledAt != nil:
		fail("account disabled")
		return
	case !s.passkeyAllowed(pu.user):
		fail("not allowed for this account")
		return
	case cred.Authenticator.CloneWarning:
		fail("signature counter went backwards (possible copy)")
		return
	}
	// As with a password: only this attempt comes off the address's count.
	s.loginIPLimiter.Release(from)
	if err := s.savePasskeyUse(ctx, pu.user.ID, cred); err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.loginPairLimiter.Reset(strings.ToLower(pu.user.Username) + "|" + from)
	if err := s.startSession(w, r, pu.user, authMethodPasskey, in.Remember); err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.audit(r, &pu.user.ID, pu.user.Username, "login_ok", authMethodPasskey)
	dto := toUserDTO(pu.user)
	httpx.JSON(w, http.StatusOK, loginResponse{User: &dto})
}

func (s *Server) savePasskeyUse(ctx context.Context, userID int64, cred *webauthn.Credential) error {
	data, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	now := s.unix()
	return s.db.W.UsePasskey(ctx, store.UsePasskeyParams{Data: string(data), Now: &now, CredentialID: cred.ID, UserID: userID})
}

// --- admin step-up ---

func (s *Server) handlePasskeyStepUpBegin(w http.ResponseWriter, r *http.Request) {
	s.beginPasskeyConfirm(w, r, challengeStepUp)
}

// handleConsentPasskeyBegin and Finish confirm one "Allow" on the app
// permission page (apps.go).
func (s *Server) handleConsentPasskeyBegin(w http.ResponseWriter, r *http.Request) {
	s.beginPasskeyConfirm(w, r, challengeConsent)
}

func (s *Server) handleConsentPasskeyFinish(w http.ResponseWriter, r *http.Request) {
	request := r.URL.Query().Get("request")
	if _, ok := s.oauth.get(request, s.now(), false); !ok {
		httpx.Error(w, http.StatusNotFound, gonePendingMessage)
		return
	}
	p, ok := s.finishPasskeyConfirm(w, r, challengeConsent)
	if !ok {
		return
	}
	s.oauth.consent.grant(consentKey(p.Session.TokenHash, request), s.now().Add(consentConfirmLife))
	w.WriteHeader(http.StatusNoContent)
}

// beginPasskeyConfirm asks a signed-in user to prove it's them.
func (s *Server) beginPasskeyConfirm(w http.ResponseWriter, r *http.Request, kind string) {
	p := principal(r)
	if !s.passkeyAllowed(p.User) {
		httpx.Error(w, http.StatusForbidden, "passkeys aren't available for this account")
		return
	}
	pu, err := s.loadPasskeyUser(r.Context(), p.User)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if len(pu.creds) == 0 {
		httpx.Error(w, http.StatusConflict, "you have no passkey")
		return
	}
	options, session, err := s.passkeys.wa.BeginLogin(pu, webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	id := s.challenges.put(&challenge{kind: kind, userID: p.User.ID, webauthn: session, sessionHash: string(p.Session.TokenHash)})
	httpx.JSON(w, http.StatusOK, ceremony{Challenge: id, Options: options})
}

func (s *Server) handlePasskeyStepUpFinish(w http.ResponseWriter, r *http.Request) {
	p, ok := s.finishPasskeyConfirm(w, r, challengeStepUp)
	if !ok {
		return
	}
	s.stepUp.grant(p.Session.TokenHash, s.now().Add(stepUpWindow))
	s.audit(r, &p.User.ID, p.User.Username, "step_up", authMethodPasskey)
	httpx.JSON(w, http.StatusOK, s.stepUpStatusFor(p))
}

// finishPasskeyConfirm checks the passkey's answer, writing any error.
func (s *Server) finishPasskeyConfirm(w http.ResponseWriter, r *http.Request, kind string) (*Principal, bool) {
	var in assertionIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return nil, false
	}
	p := principal(r)
	key := fmt.Sprint(p.User.ID)
	ok, _, wait := s.reauthLimiter.Take(key)
	if !ok {
		tooMany(w, wait)
		return nil, false
	}
	c := s.challenges.take(in.Challenge, kind)
	if c == nil || c.userID != p.User.ID || c.sessionHash != string(p.Session.TokenHash) || !s.passkeyAllowed(p.User) {
		s.reauthLimiter.Release(key)
		httpx.Error(w, http.StatusBadRequest, "that took too long; try again")
		return nil, false
	}
	fail := func() {
		s.audit(r, &p.User.ID, p.User.Username, "reauth_fail", "passkey")
		httpx.Error(w, http.StatusForbidden, "that passkey didn't work; use your password")
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(in.Credential)
	if err != nil {
		fail()
		return nil, false
	}
	pu, err := s.loadPasskeyUser(r.Context(), p.User)
	if err != nil {
		s.reauthLimiter.Release(key)
		s.dbErr(w, r, err)
		return nil, false
	}
	cred, err := s.passkeys.wa.ValidateLogin(pu, *c.webauthn, parsed)
	if err != nil || cred.Authenticator.CloneWarning {
		fail()
		return nil, false
	}
	if err := s.savePasskeyUse(r.Context(), p.User.ID, cred); err != nil {
		s.dbErr(w, r, err)
		return nil, false
	}
	s.reauthLimiter.Reset(key)
	return p, true
}

// removeOwnPasskeys is for a user securing their own account. Call it after
// the other sessions are gone, so none of them can add one back.
func (s *Server) removeOwnPasskeys(r *http.Request, p *Principal) (int64, error) {
	n, err := s.db.W.DeleteUserPasskeys(r.Context(), p.User.ID)
	if err == nil && n > 0 {
		s.audit(r, &p.User.ID, p.User.Username, "passkey_removed", fmt.Sprintf("%d removed while securing the account", n))
	}
	return n, err
}

// removePasskeys is for admin password and two-factor resets: whoever had the
// account may have added one.
func (s *Server) removePasskeys(ctx context.Context, userID int64) error {
	_, err := s.db.W.DeleteUserPasskeys(ctx, userID)
	return err
}
