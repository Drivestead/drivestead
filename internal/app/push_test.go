package app

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/Drivestead/drivestead/internal/push"
)

// fakePush records what would have gone to the push services.
type fakePush struct {
	mu     sync.Mutex
	posts  []string // endpoints
	status int
}

func (f *fakePush) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.posts = append(f.posts, r.URL.String())
	return &http.Response{StatusCode: f.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
}

func (f *fakePush) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.posts
	f.posts = nil
	return p
}

func (h *harness) fakePush() *fakePush {
	f := &fakePush{status: http.StatusCreated}
	h.srv.push.sender = push.WithClient(&http.Client{Transport: f})
	return f
}

func pushBody(endpoint string) map[string]any {
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	return map[string]any{"endpoint": endpoint, "keys": map[string]string{"p256dh": enc(k.PublicKey().Bytes()), "auth": enc(bytes.Repeat([]byte{7}, 16))}}
}

func (c *client) pushCount() int {
	c.h.t.Helper()
	var out struct {
		Subscriptions []pushDTO `json:"subscriptions"`
	}
	_, b := c.do("GET", "/api/account/push", nil)
	if err := json.Unmarshal(b, &out); err != nil {
		c.h.t.Fatal(err)
	}
	return len(out.Subscriptions)
}

func (c *client) subscribe(endpoint string) int64 {
	c.h.t.Helper()
	return c.mustID("POST", "/api/account/push/subscriptions", pushBody(endpoint))
}

// The app posts PushSubscription.toJSON() as it is, so the server must take
// the browser's own shape, expirationTime included.
func TestPushSubscribeBrowserShape(t *testing.T) {
	h := newHarness(t)
	amy := h.user("amy", RoleUser)
	for name, expiration := range map[string]any{"none": nil, "set": 1893456000000.0} {
		body := pushBody("https://web.push.apple.com/" + name)
		body["expirationTime"] = expiration
		if st, b := amy.do("POST", "/api/account/push/subscriptions", body); st != 201 {
			t.Errorf("expirationTime %s: %d %s", name, st, b)
		}
	}
	// Anything else is still refused.
	body := pushBody("https://web.push.apple.com/extra")
	body["extra"] = true
	if st, _ := amy.do("POST", "/api/account/push/subscriptions", body); st != 400 {
		t.Errorf("unknown field: %d, want 400", st)
	}
}

func TestPushSubscriptions(t *testing.T) {
	h := newHarness(t)
	fp := h.fakePush()
	amy, bob := h.user("amy", RoleUser), h.user("bob", RoleUser)

	for _, bad := range []string{"https://localhost/x", "http://fcm.googleapis.com/x", "https://10.0.0.5/x", h.url + "/x"} {
		if st, _ := amy.do("POST", "/api/account/push/subscriptions", pushBody(bad)); st != 422 {
			t.Errorf("%s: status %d, want 422", bad, st)
		}
	}
	id := amy.subscribe("https://fcm.googleapis.com/fcm/send/amy")
	// Only the owner can test or remove it.
	for _, try := range []struct{ method, path string }{
		{"DELETE", fmt.Sprintf("/api/account/push/subscriptions/%d", id)},
		{"POST", fmt.Sprintf("/api/account/push/subscriptions/%d/test", id)},
	} {
		if st, _ := bob.do(try.method, try.path, map[string]any{}); st != 404 {
			t.Errorf("bob %s: %d, want 404", try.path, st)
		}
	}
	if st, b := amy.do("POST", fmt.Sprintf("/api/account/push/subscriptions/%d/test", id), map[string]any{}); st != 204 {
		t.Fatalf("test send: %d %s", st, b)
	}
	if got := fp.take(); len(got) != 1 {
		t.Fatalf("posts = %v", got)
	}
	// The same browser used by bob moves to bob.
	bob.subscribe("https://fcm.googleapis.com/fcm/send/amy")
	if amy.pushCount() != 0 || bob.pushCount() != 1 {
		t.Fatal("subscription did not move")
	}
	// Signing out ends this browser's notifications.
	bob2 := h.login("bob")
	bob2.subscribe("https://web.push.apple.com/bob2")
	if st, _ := bob2.do("POST", "/api/auth/logout", map[string]any{}); st != 204 {
		t.Fatal("logout")
	}
	if bob.pushCount() != 1 {
		t.Fatal("logout should remove only that browser")
	}
	// "Sign out other devices" keeps the caller's and drops the rest.
	bob3 := h.login("bob")
	bob3.subscribe("https://web.push.apple.com/bob3")
	if st, _ := bob3.do("POST", "/api/account/sessions/revoke-others", map[string]string{"password": testPassword}); st != 200 {
		t.Fatal("revoke others")
	}
	if n := bob3.pushCount(); n != 1 {
		t.Fatalf("after sign-out-others: %d subscriptions, want 1", n)
	}
	// Confirm never creates one.
	st, b := bob3.do("POST", "/api/account/push/confirm", map[string]string{"endpoint": "https://web.push.apple.com/nope"})
	if st != 200 || !strings.Contains(string(b), "false") || bob3.pushCount() != 1 {
		t.Fatalf("confirm: %d %s", st, b)
	}
}

func TestPushReminders(t *testing.T) {
	h := newHarness(t)
	fp := h.fakePush()
	amy := h.user("amy", RoleUser)
	bob := h.user("bob", RoleUser)
	car := amy.mustID("POST", "/api/vehicles", map[string]any{"make": "Honda", "model": "Civic", "odometer_unit": "mi"})
	amy.mustID("POST", fmt.Sprintf("/api/vehicles/%d/reminders", car), map[string]any{"title": "Oil change", "due_mode": "date", "due_date": "2020-01-01"})
	amy.subscribe("https://web.push.apple.com/amy")
	bob.subscribe("https://web.push.apple.com/bob")

	// A failed send is retried; email is not set up, so nothing else counts.
	fp.status = 500
	h.srv.runReminderNotifications(context.Background())
	fp.status = 201
	if got := fp.take(); len(got) != 1 || got[0] != "https://web.push.apple.com/amy" {
		t.Fatalf("only the owner is notified, got %v", got)
	}
	h.srv.runReminderNotifications(context.Background())
	if got := fp.take(); len(got) != 1 {
		t.Fatalf("retry: %v", got)
	}
	h.srv.runReminderNotifications(context.Background())
	if got := fp.take(); len(got) != 0 {
		t.Fatalf("sent twice: %v", got)
	}

	// A subscription the push service has dropped is removed.
	fp.status = 410
	amy.mustID("POST", fmt.Sprintf("/api/vehicles/%d/reminders", car), map[string]any{"title": "Tires", "due_mode": "date", "due_date": "2020-01-01"})
	h.srv.runReminderNotifications(context.Background())
	if amy.pushCount() != 0 {
		t.Fatal("gone subscription kept")
	}
}
