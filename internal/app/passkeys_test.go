package app

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
)

const testOrigin = "http://localhost:8080"

var b64 = base64.RawURLEncoding.EncodeToString

// softKey is a software authenticator: one ES256 passkey.
type softKey struct {
	t        *testing.T
	key      *ecdsa.PrivateKey
	id       []byte
	handle   []byte
	count    uint32
	origin   string
	verified bool // user verification (PIN or biometric) performed
	synced   bool // a passkey kept in a cloud keychain, as on an iPhone
}

func newSoftKey(t *testing.T) *softKey {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 32)
	_, _ = rand.Read(id)
	return &softKey{t: t, key: k, id: id, origin: testOrigin, verified: true}
}

// Just enough CBOR.
func cborHead(major byte, n int) []byte {
	switch {
	case n < 24:
		return []byte{major<<5 | byte(n)}
	case n < 256:
		return []byte{major<<5 | 24, byte(n)}
	}
	return []byte{major<<5 | 25, byte(n >> 8), byte(n)}
}
func cborText(s string) []byte  { return append(cborHead(3, len(s)), s...) }
func cborBytes(b []byte) []byte { return append(cborHead(2, len(b)), b...) }

func (k *softKey) authData(flags byte, attested bool) []byte {
	rp := sha256.Sum256([]byte("localhost"))
	if k.verified {
		flags |= 0x04
	}
	if k.synced {
		flags |= 0x08 | 0x10 // backup eligible, backed up
	}
	out := append(rp[:], flags|0x01)
	out = binary.BigEndian.AppendUint32(out, k.count)
	if attested {
		pub, err := k.key.PublicKey.Bytes() // 0x04 || X || Y
		if err != nil {
			k.t.Fatal(err)
		}
		out = append(out, make([]byte, 16)...) // AAGUID
		out = binary.BigEndian.AppendUint16(out, uint16(len(k.id)))
		out = append(out, k.id...)
		out = append(out, 0xa5, 0x01, 0x02, 0x03, 0x26, 0x20, 0x01, 0x21) // kty EC2, alg ES256, crv P-256, x
		out = append(out, cborBytes(pub[1:33])...)
		out = append(out, 0x22)
		out = append(out, cborBytes(pub[33:])...)
	}
	return out
}

func (k *softKey) clientData(kind string, challenge string) []byte {
	b, _ := json.Marshal(map[string]any{"type": kind, "challenge": challenge, "origin": k.origin})
	return b
}

func (k *softKey) register(options []byte) map[string]any {
	var o struct {
		PublicKey struct {
			Challenge string `json:"challenge"`
			User      struct {
				ID string `json:"id"`
			} `json:"user"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(options, &o); err != nil {
		k.t.Fatal(err)
	}
	k.handle, _ = base64.RawURLEncoding.DecodeString(o.PublicKey.User.ID)
	att := append([]byte{0xa3}, cborText("fmt")...)
	att = append(att, cborText("none")...)
	att = append(append(att, cborText("attStmt")...), 0xa0)
	att = append(append(att, cborText("authData")...), cborBytes(k.authData(0x40, true))...)
	return map[string]any{"id": b64(k.id), "rawId": b64(k.id), "type": "public-key", "response": map[string]any{
		"clientDataJSON": b64(k.clientData("webauthn.create", o.PublicKey.Challenge)), "attestationObject": b64(att),
		"transports": []string{"hybrid", "internal"},
	}}
}

func (k *softKey) assert(options []byte) map[string]any {
	var o struct {
		PublicKey struct {
			Challenge string `json:"challenge"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(options, &o); err != nil {
		k.t.Fatal(err)
	}
	if !k.synced { // synced passkeys always report a counter of zero
		k.count++
	}
	cd := k.clientData("webauthn.get", o.PublicKey.Challenge)
	ad := k.authData(0, false)
	cdh := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, ad...), cdh[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, k.key, digest[:])
	if err != nil {
		k.t.Fatal(err)
	}
	return map[string]any{"id": b64(k.id), "rawId": b64(k.id), "type": "public-key", "response": map[string]any{
		"clientDataJSON": b64(cd), "authenticatorData": b64(ad), "signature": b64(sig), "userHandle": b64(k.handle),
	}}
}

func passkeyHarness(t *testing.T) *harness {
	return newHarness(t, map[string]string{"DRIVESTEAD_BASE_URL": testOrigin})
}

func (c *client) begin(path string, body any) (string, []byte) {
	c.h.t.Helper()
	st, b := c.do("POST", path, body)
	if st != 200 {
		c.h.t.Fatalf("%s: %d %s", path, st, b)
	}
	var out struct {
		Challenge string          `json:"challenge"`
		Options   json.RawMessage `json:"options"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		c.h.t.Fatal(err)
	}
	return out.Challenge, out.Options
}

func (c *client) addPasskey(k *softKey) int64 {
	c.h.t.Helper()
	ch, opts := c.begin("/api/account/passkeys/register/begin", map[string]string{"password": testPassword})
	return c.mustID("POST", "/api/account/passkeys/register/finish", map[string]any{"challenge": ch, "name": "Test key", "credential": k.register(opts)})
}

// passkeyLogin signs in with k and returns the status and client.
func (h *harness) passkeyLogin(k *softKey) (int, *client) {
	h.t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &client{h: h, http: &http.Client{Jar: jar}}
	ch, opts := c.begin("/api/auth/passkey/begin", map[string]any{})
	st, _ := c.do("POST", "/api/auth/passkey/finish", map[string]any{"challenge": ch, "credential": k.assert(opts)})
	return st, c
}

func TestPasskeys(t *testing.T) {
	h := passkeyHarness(t)
	amy, bob := h.user("amy", RoleUser), h.user("bob", RoleUser)
	k := newSoftKey(t)

	if st, _ := amy.do("POST", "/api/account/passkeys/register/begin", map[string]string{"password": "wrong wrong wrong"}); st == 200 {
		t.Fatal("registered without the password")
	}
	id := amy.addPasskey(k)

	st, c := h.passkeyLogin(k)
	if st != 200 {
		t.Fatalf("passkey login: %d", st)
	}
	if st, b := c.do("GET", "/api/me", nil); st != 200 || !strings.Contains(string(b), `"amy"`) {
		t.Fatalf("signed in as: %d %s", st, b)
	}

	// Without user verification, from another origin, or with the wrong key.
	k.verified = false
	if st, _ := h.passkeyLogin(k); st != 401 {
		t.Errorf("unverified user: %d", st)
	}
	k.verified, k.origin = true, "https://evil.example"
	if st, _ := h.passkeyLogin(k); st != 401 {
		t.Errorf("wrong origin: %d", st)
	}
	k.origin = testOrigin
	other := newSoftKey(t)
	other.id, other.handle = k.id, k.handle
	if st, _ := h.passkeyLogin(other); st != 401 {
		t.Errorf("wrong key: %d", st)
	}
	// A counter that goes backwards means a copy.
	saved := k.count
	k.count = 0
	if st, _ := h.passkeyLogin(k); st != 401 {
		t.Errorf("counter rollback: %d", st)
	}
	k.count = saved + 5

	// A challenge works once.
	jar, _ := cookiejar.New(nil)
	anon := &client{h: h, http: &http.Client{Jar: jar}}
	ch, opts := anon.begin("/api/auth/passkey/begin", map[string]any{})
	body := map[string]any{"challenge": ch, "credential": k.assert(opts)}
	if st, b := anon.do("POST", "/api/auth/passkey/finish", body); st != 200 {
		t.Fatalf("login: %d %s", st, b)
	}
	if st, _ := anon.do("POST", "/api/auth/passkey/finish", body); st != 401 {
		t.Errorf("replay: %d", st)
	}

	// Only the owner can remove it, and then it stops working.
	if st, _ := bob.do("DELETE", fmt.Sprintf("/api/account/passkeys/%d", id), map[string]string{"password": testPassword}); st != 404 {
		t.Errorf("bob removed amy's passkey: %d", st)
	}
	if st, _ := amy.do("DELETE", fmt.Sprintf("/api/account/passkeys/%d", id), map[string]string{"password": testPassword}); st != 204 {
		t.Fatal("delete")
	}
	if st, _ := h.passkeyLogin(k); st != 401 {
		t.Errorf("removed passkey: %d", st)
	}
}

func TestPasskeyStepUpAndAdminReset(t *testing.T) {
	h := passkeyHarness(t)
	admin := h.user("root", RoleAdmin)
	amy := h.user("amy", RoleUser)
	k, ak := newSoftKey(t), newSoftKey(t)
	admin.addPasskey(k)
	amy.addPasskey(ak)

	gated := func() int {
		st, _ := admin.do("PATCH", fmt.Sprintf("/api/admin/users/%d", h.userID("amy")), map[string]any{"reset_mfa": true})
		return st
	}
	// Age the sessions so the password is asked for again.
	if _, err := h.srv.db.Write.ExecContext(context.Background(), "UPDATE sessions SET created_at = created_at - 3600"); err != nil {
		t.Fatal(err)
	}
	if st := gated(); st != 403 {
		t.Fatalf("before step-up: %d", st)
	}
	// Someone else's passkey can't confirm the admin.
	ch, opts := admin.begin("/api/admin/step-up/passkey/begin", map[string]any{})
	if st, _ := admin.do("POST", "/api/admin/step-up/passkey/finish", map[string]any{"challenge": ch, "credential": ak.assert(opts)}); st != 403 {
		t.Fatalf("another user's passkey: %d", st)
	}
	ch, opts = admin.begin("/api/admin/step-up/passkey/begin", map[string]any{})
	if st, b := admin.do("POST", "/api/admin/step-up/passkey/finish", map[string]any{"challenge": ch, "credential": k.assert(opts)}); st != 200 {
		t.Fatalf("step-up: %d %s", st, b)
	}
	if st := gated(); st != 200 {
		t.Fatalf("after step-up: %d", st)
	}
	if st, _ := h.passkeyLogin(ak); st != 401 {
		t.Errorf("passkey survived a two-factor reset: %d", st)
	}
}

// An iPhone passkey is synced between devices and never counts its uses, so
// it must register and then sign in more than once.
func TestSyncedPasskey(t *testing.T) {
	h := passkeyHarness(t)
	amy := h.user("amy", RoleUser)
	k := newSoftKey(t)
	k.synced = true
	amy.addPasskey(k)
	for i := range 2 {
		if st, _ := h.passkeyLogin(k); st != 200 {
			t.Fatalf("sign-in %d: %d", i+1, st)
		}
	}
}

func TestPasskeysUnavailable(t *testing.T) {
	h := newHarness(t) // an IP address
	amy := h.user("amy", RoleUser)
	if st, _ := amy.do("POST", "/api/account/passkeys/register/begin", map[string]string{"password": testPassword}); st != 403 {
		t.Errorf("register: %d", st)
	}
	if st, _ := amy.do("POST", "/api/auth/passkey/begin", map[string]any{}); st != 404 {
		t.Errorf("login: %d", st)
	}
}
