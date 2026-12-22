package app

import (
	"fmt"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/Drivestead/drivestead/internal/auth"
)

// challenge is a short-lived, server-side record for a multi-step flow:
// a password-verified login waiting for its second factor, an email
// verification, or a pending TOTP enrolment.
type challenge struct {
	kind     string // "login", "verify_email", "totp_enroll"
	userID   int64
	method   string // login: auth method to record ("password", "oidc", "saml")
	mfa      string // login: "totp" or "email"
	remember bool   // login: trust this device once sign-in completes
	codeHash string // email code (hex SHA-256)
	secret   string // totp_enroll: plaintext secret, kept only in memory
	email    string // verify_email: the address being verified
	// Passkey ceremonies: the library's state, and the session it belongs to.
	webauthn    *webauthn.SessionData
	sessionHash string
	attempts    int
	expiresAt   time.Time
}

const (
	challengeTTL     = 10 * time.Minute
	challengeMaxTry  = 5
	emailCodeDigits  = 6
	challengeMaxSize = 10000
)

type challengeStore struct {
	mu sync.Mutex
	m  map[string]*challenge
}

func newChallengeStore() *challengeStore { return &challengeStore{m: map[string]*challenge{}} }

// put stores c and returns its random handle.
func (cs *challengeStore) put(c *challenge) string {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if len(cs.m) >= challengeMaxSize {
		cs.sweepLocked(time.Now())
	}
	id := auth.RandomToken(32)
	c.expiresAt = time.Now().Add(challengeTTL)
	cs.m[id] = c
	return id
}

// get returns a live challenge of the given kind.
func (cs *challengeStore) get(id, kind string) *challenge {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	c, ok := cs.m[id]
	if !ok || c.kind != kind || time.Now().After(c.expiresAt) {
		return nil
	}
	return c
}

// take returns a live challenge of the given kind and removes it, so it can
// be used once only.
func (cs *challengeStore) take(id, kind string) *challenge {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	c, ok := cs.m[id]
	if !ok || c.kind != kind {
		return nil
	}
	delete(cs.m, id)
	if time.Now().After(c.expiresAt) {
		return nil
	}
	return c
}

// putCapped is put for challenges anyone can create: it refuses once max are
// pending.
func (cs *challengeStore) putCapped(c *challenge, max int) (string, bool) {
	cs.mu.Lock()
	if len(cs.m) >= max {
		cs.sweepLocked(time.Now())
	}
	full := len(cs.m) >= max
	cs.mu.Unlock()
	if full {
		return "", false
	}
	return cs.put(c), true
}

// attempt claims one try at a challenge's code before it is checked, so
// requests running side by side can't get more than the maximum between them.
// ok is false once the challenge is gone or used up. last reports that this is
// the final try: the caller deletes the challenge if the code is wrong.
func (cs *challengeStore) attempt(id string) (last, ok bool) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	c, found := cs.m[id]
	if !found || c.attempts >= challengeMaxTry {
		return false, false
	}
	c.attempts++
	return c.attempts == challengeMaxTry, true
}

func (cs *challengeStore) del(id string) {
	cs.mu.Lock()
	delete(cs.m, id)
	cs.mu.Unlock()
}

// delUserKind removes all challenges of a kind for a user.
func (cs *challengeStore) delUserKind(userID int64, kind string) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	for k, c := range cs.m {
		if c.userID == userID && c.kind == kind {
			delete(cs.m, k)
		}
	}
}

// findUserKind returns the handle of a user's live challenge of a kind.
func (cs *challengeStore) findUserKind(userID int64, kind string) (string, *challenge) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	now := time.Now()
	for k, c := range cs.m {
		if c.userID == userID && c.kind == kind && now.Before(c.expiresAt) {
			return k, c
		}
	}
	return "", nil
}

func (cs *challengeStore) sweep() {
	cs.mu.Lock()
	cs.sweepLocked(time.Now())
	cs.mu.Unlock()
}

func (cs *challengeStore) sweepLocked(now time.Time) {
	for k, c := range cs.m {
		if now.After(c.expiresAt) {
			delete(cs.m, k)
		}
	}
}

// codeTTLText describes how long an emailed code stays valid, for the
// email body ("10 minutes").
func codeTTLText() string {
	m := int(challengeTTL / time.Minute)
	if m == 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", m)
}
