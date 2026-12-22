// Package auth implements password hashing, TOTP, tokens and rate limiting.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Argon2id parameters. 64 MiB / 3 passes / 2 lanes exceeds the OWASP
// minimum (19 MiB, 2 passes, 1 lane) and takes roughly 100-300 ms on a
// homelab CPU. Stored hashes carry their parameters, so these can be raised
// later; NeedsRehash flags old hashes for upgrade at next login.
const (
	argonTime    = 3
	argonMemory  = 64 * 1024
	argonThreads = 2
	argonKeyLen  = 32
	argonSaltLen = 16
)

// Password length policy (NIST SP 800-63B: length over composition rules).
const (
	MinPasswordLen = 15 // NIST SP 800-63B-4: 15 when a password may be the only factor
	MaxPasswordLen = 256
)

// NoPassword marks an SSO-only account.
const NoPassword = "!"

// hashSem bounds concurrent Argon2 computations so a burst of logins can't
// exhaust memory (each hash needs argonMemory KiB).
var hashSem = make(chan struct{}, 4)

// ValidatePassword checks the password policy.
func ValidatePassword(pw, username string) error {
	n := utf8.RuneCountInString(pw)
	if n < MinPasswordLen {
		return fmt.Errorf("password must be at least %d characters", MinPasswordLen)
	}
	if len(pw) > MaxPasswordLen {
		return fmt.Errorf("password must be at most %d bytes", MaxPasswordLen)
	}
	if username != "" && strings.EqualFold(pw, username) {
		return errors.New("password must not equal the username")
	}
	if isCommonPassword(pw) {
		return errors.New("password is too common")
	}
	return nil
}

// HashPassword returns a PHC-format Argon2id hash.
func HashPassword(ctx context.Context, pw string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	if err := acquire(ctx); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	<-hashSem
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

func acquire(ctx context.Context) error {
	select {
	case hashSem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type phc struct {
	m, t    uint32
	p       uint8
	salt    []byte
	key     []byte
	version int
}

func parsePHC(encoded string) (*phc, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return nil, errors.New("unsupported hash format")
	}
	var h phc
	if _, err := fmt.Sscanf(parts[2], "v=%d", &h.version); err != nil {
		return nil, err
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &h.m, &h.t, &h.p); err != nil {
		return nil, err
	}
	if h.m > 1<<20 || h.t > 20 || h.p == 0 || h.p > 16 {
		return nil, errors.New("hash parameters out of range")
	}
	var err error
	b64 := base64.RawStdEncoding
	if h.salt, err = b64.DecodeString(parts[4]); err != nil {
		return nil, err
	}
	if h.key, err = b64.DecodeString(parts[5]); err != nil {
		return nil, err
	}
	if len(h.key) < 16 || len(h.key) > 64 {
		return nil, errors.New("bad key length")
	}
	return &h, nil
}

// dummyHash is verified against when the user doesn't exist, so response
// time doesn't reveal whether a username is valid.
var dummyHash = func() string {
	h, _ := HashPassword(context.Background(), "dummy-password-for-timing")
	return h
}()

// VerifyPassword checks pw against an encoded hash in constant time.
// An empty or "!" hash always fails (after doing equivalent work).
func VerifyPassword(ctx context.Context, encoded, pw string) (bool, error) {
	if encoded == "" || encoded == NoPassword {
		encoded = dummyHash
		pw += "\x00never-matches"
	}
	h, err := parsePHC(encoded)
	if err != nil {
		return false, err
	}
	if err := acquire(ctx); err != nil {
		return false, err
	}
	key := argon2.IDKey([]byte(pw), h.salt, h.t, h.m, h.p, uint32(len(h.key))) // #nosec G115 -- value is a positive Unix time / small length; cannot overflow
	<-hashSem
	return subtle.ConstantTimeCompare(key, h.key) == 1, nil
}

// BurnPasswordCheck performs a dummy verification to equalise timing when
// the username doesn't exist.
func BurnPasswordCheck(ctx context.Context) {
	_, _ = VerifyPassword(ctx, dummyHash, "x")
}

// NeedsRehash reports whether a hash uses weaker parameters than current.
func NeedsRehash(encoded string) bool {
	h, err := parsePHC(encoded)
	if err != nil {
		return encoded != NoPassword
	}
	return h.m < argonMemory || h.t < argonTime || h.p < argonThreads || len(h.key) < argonKeyLen
}

// A short deny-list of the most common passwords that pass the length check.
// The full breached-password check (HIBP k-anonymity) is intentionally not
// used: it would make the server call out to the internet.
var commonPasswords = map[string]struct{}{
	"123456789012": {}, "password1234": {}, "qwertyuiopas": {}, "passwordpassword": {},
	"111111111111": {}, "000000000000": {}, "iloveyou1234": {}, "administrator": {},
	"letmein12345": {}, "welcome12345": {}, "changeme1234": {}, "password123!": {},
	"qwerty123456": {}, "1q2w3e4r5t6y": {}, "abcdefghijkl": {}, "abc123456789": {},
}

func isCommonPassword(pw string) bool {
	_, ok := commonPasswords[strings.ToLower(pw)]
	return ok
}
