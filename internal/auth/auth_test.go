package auth

import (
	"context"
	"encoding/base32"
	"strings"
	"testing"
	"time"
)

// RFC 6238 appendix B vectors (SHA-1), truncated to 6 digits.
func TestTOTPVectors(t *testing.T) {
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	for unix, want := range map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 2000000000: "279037"} {
		got, err := TOTPCode(secret, time.Unix(unix, 0))
		if err != nil || got != want {
			t.Errorf("t=%d: got %s %v, want %s", unix, got, err, want)
		}
	}
}

func TestVerifyTOTPSkewAndReplay(t *testing.T) {
	secret, _ := NewTOTPSecret()
	now := time.Unix(1_800_000_000, 0)
	prev, _ := TOTPCode(secret, now.Add(-30*time.Second))
	if !VerifyTOTP(901, secret, prev, now) {
		t.Fatal("code from the previous step should be accepted (clock skew)")
	}
	if VerifyTOTP(901, secret, prev, now) {
		t.Fatal("the same code must not be accepted twice")
	}
	cur, _ := TOTPCode(secret, now)
	if !VerifyTOTP(901, secret, cur, now) {
		t.Fatal("current code should be accepted")
	}
	old, _ := TOTPCode(secret, now.Add(-90*time.Second))
	if VerifyTOTP(902, secret, old, now) {
		t.Fatal("code three steps old must be rejected")
	}
	if VerifyTOTP(903, secret, "12345", now) || VerifyTOTP(903, secret, "abcdef", now) {
		t.Fatal("malformed codes must be rejected")
	}
}

func TestTOTPURI(t *testing.T) {
	u := TOTPURI("Drivestead", "alice", "ABC")
	if !strings.HasPrefix(u, "otpauth://totp/Drivestead:alice?") || !strings.Contains(u, "secret=ABC") {
		t.Fatalf("unexpected uri %s", u)
	}
}

func TestPasswordHashing(t *testing.T) {
	ctx := context.Background()
	h, err := HashPassword(ctx, "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$") {
		t.Fatalf("not an argon2id PHC string: %s", h)
	}
	if ok, _ := VerifyPassword(ctx, h, "correct horse battery staple"); !ok {
		t.Fatal("correct password rejected")
	}
	if ok, _ := VerifyPassword(ctx, h, "correct horse battery stapl"); ok {
		t.Fatal("wrong password accepted")
	}
	h2, _ := HashPassword(ctx, "correct horse battery staple")
	if h == h2 {
		t.Fatal("hashes must be salted")
	}
	if NeedsRehash(h) {
		t.Fatal("fresh hash should not need rehash")
	}
	if ok, _ := VerifyPassword(ctx, "!", "anything"); ok {
		t.Fatal("SSO-only marker must never verify")
	}
}

func TestValidatePassword(t *testing.T) {
	for _, tc := range []struct{ pw, user string }{
		{"short", "bob"},
		{"AliceInWonderland1", "aliceinwonderland1"},
		{strings.Repeat("a", 2000), "bob"},
	} {
		if ValidatePassword(tc.pw, tc.user) == nil {
			t.Errorf("%q should be rejected", tc.pw)
		}
	}
	if err := ValidatePassword("a perfectly fine passphrase", "bob"); err != nil {
		t.Fatalf("good password rejected: %v", err)
	}
}

func TestLimiterLockout(t *testing.T) {
	l := NewLimiter(3, time.Minute, time.Minute)
	for i := 0; i < 3; i++ {
		if ok, _ := l.Allowed("k"); !ok {
			t.Fatalf("attempt %d blocked early", i)
		}
		l.Fail("k")
	}
	if ok, wait := l.Allowed("k"); ok || wait <= 0 {
		t.Fatal("should be locked after 3 failures")
	}
	if ok, _ := l.Allowed("other"); !ok {
		t.Fatal("lockout must be per key")
	}
	l.Reset("k")
	if ok, _ := l.Allowed("k"); !ok {
		t.Fatal("reset should clear lockout")
	}
}

func TestTokens(t *testing.T) {
	a, b := RandomToken(32), RandomToken(32)
	if a == b || len(a) < 40 {
		t.Fatalf("weak tokens %q %q", a, b)
	}
	if !EqualTokens("abc", "abc") || EqualTokens("abc", "abd") {
		t.Fatal("EqualTokens")
	}
	c := NumericCode(6)
	if len(c) != 6 || strings.Trim(c, "0123456789") != "" {
		t.Fatalf("numeric code %q", c)
	}
	rc := NewRecoveryCode()
	if NormalizeRecoveryCode(strings.ToLower(rc)) != NormalizeRecoveryCode(rc) {
		t.Fatal("recovery codes should be case-insensitive")
	}
}

func TestLimiterTakeAndRelease(t *testing.T) {
	now := time.Unix(0, 0)
	l := NewLimiter(3, time.Minute, time.Hour)
	l.now = func() time.Time { return now }
	take := func() (bool, bool) {
		ok, locked, _ := l.Take("k")
		return ok, locked
	}
	for i := range 3 {
		if ok, locked := take(); !ok || locked != (i == 2) {
			t.Fatalf("attempt %d: ok %v locked %v", i, ok, locked)
		}
	}
	if ok, _ := take(); ok {
		t.Fatal("a fourth attempt was allowed")
	}
	// A success gives back one attempt and no more.
	l.Release("k")
	if ok, locked := take(); !ok || !locked {
		t.Fatalf("after release: ok %v locked %v", ok, locked)
	}
	if ok, _ := take(); ok {
		t.Fatal("release gave back more than one attempt")
	}
	now = now.Add(2 * time.Hour)
	if ok, locked := take(); !ok || locked {
		t.Fatalf("after the lockout: ok %v locked %v", ok, locked)
	}
}
