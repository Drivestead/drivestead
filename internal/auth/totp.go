package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" // #nosec G505 -- RFC 6238 TOTP uses HMAC-SHA1; authenticator apps require it
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
)

// TOTP parameters: the defaults every authenticator app supports.
const (
	totpDigits = 6
	totpPeriod = 30
	totpSkew   = 1 // accept one step either side for clock drift
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret returns a random 160-bit base32 secret.
func NewTOTPSecret() (string, error) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return b32.EncodeToString(b), nil
}

// TOTPURI builds the otpauth:// URI used by authenticator apps / QR codes.
func TOTPURI(issuer, account, secret string) string {
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", fmt.Sprint(totpDigits))
	q.Set("period", fmt.Sprint(totpPeriod))
	return "otpauth://totp/" + label + "?" + q.Encode()
}

func hotp(key []byte, counter uint64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	m := hmac.New(sha1.New, key)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	code := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, code%1_000_000)
}

// TOTPCode returns the code for time t (exported for tests).
func TOTPCode(secret string, t time.Time) (string, error) {
	key, err := b32.DecodeString(strings.ToUpper(secret))
	if err != nil {
		return "", err
	}
	return hotp(key, uint64(t.Unix())/totpPeriod), nil // #nosec G115 -- value is a positive Unix time / small length; cannot overflow
}

// replayGuard remembers the last accepted time step per user so a code
// can't be used twice (RFC 6238 section 5.2).
var replayGuard = struct {
	sync.Mutex
	last map[int64]uint64
}{last: map[int64]uint64{}}

// VerifyTOTP checks a code for userID, allowing +/- one step of clock skew
// and rejecting reuse of an already-accepted step.
func VerifyTOTP(userID int64, secret, code string, now time.Time) bool {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != totpDigits {
		return false
	}
	key, err := b32.DecodeString(strings.ToUpper(secret))
	if err != nil {
		return false
	}
	step := uint64(now.Unix()) / totpPeriod // #nosec G115 -- value is a positive Unix time / small length; cannot overflow
	replayGuard.Lock()
	defer replayGuard.Unlock()
	for d := -totpSkew; d <= totpSkew; d++ {
		s := step + uint64(int64(d))
		if subtle.ConstantTimeCompare([]byte(hotp(key, s)), []byte(code)) == 1 {
			if last, ok := replayGuard.last[userID]; ok && s <= last {
				return false
			}
			replayGuard.last[userID] = s
			return true
		}
	}
	return false
}
