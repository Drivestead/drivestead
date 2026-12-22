package push

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestValidEndpoint(t *testing.T) {
	for _, ok := range []string{
		"https://fcm.googleapis.com/fcm/send/abc", "https://jmt17.google.com/fcm/send/abc",
		"https://updates.push.services.mozilla.com/wpush/v2/x", "https://web.push.apple.com/QF",
		"https://wns2-by3p.notify.windows.com/w/?token=x",
	} {
		if err := ValidEndpoint(ok); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"", "http://fcm.googleapis.com/x", "https://fcm.googleapis.com:8443/x", "https://fcm.googleapis.com:443/x",
		"https://user@fcm.googleapis.com/x", "https://localhost/x", "https://127.0.0.1/x", "https://[::1]/x",
		"https://169.254.169.254/latest", "https://fcm.googleapis.com.evil.example/x", "https://evilpush.apple.com/x",
		"https://push.apple.com.evil.example/x", "https://.push.apple.com/x", "https://google.com/x",
		"https://storage.googleapis.com/x", "https://FCM.googleapis.com/x", "file:///etc/passwd",
		"https://fcm.googleapis.com/" + strings.Repeat("a", 1000),
	} {
		if ValidEndpoint(bad) == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

type rt func(*http.Request) (*http.Response, error)

func (f rt) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func testSub(t *testing.T) Subscription {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return Subscription{
		Endpoint: "https://web.push.apple.com/abc",
		P256dh:   base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()),
		Auth:     base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
	}
}

func TestSend(t *testing.T) {
	keys, err := NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	sub := testSub(t)
	if err := ValidKeys(sub.P256dh, sub.Auth); err != nil {
		t.Fatal(err)
	}
	for status, want := range map[int]error{201: nil, 410: ErrGone, 404: ErrGone, 500: errors.New("x"), 302: errors.New("x")} {
		s := WithClient(&http.Client{Transport: rt(func(r *http.Request) (*http.Response, error) {
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(string(body), "Secret title") {
				t.Error("payload sent in the clear")
			}
			if !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") || r.Header.Get("TTL") == "" {
				t.Errorf("headers: %v", r.Header)
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
		}), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }})
		err := s.Send(context.Background(), keys, "https://vet.example.com", sub, Message{Title: "Secret title"})
		if (err == nil) != (want == nil) || (want == ErrGone && !errors.Is(err, ErrGone)) {
			t.Errorf("status %d: %v", status, err)
		}
	}
}

func TestSendErrorsHideTheAddress(t *testing.T) {
	keys, _ := NewKeys()
	s := WithClient(&http.Client{Transport: rt(func(*http.Request) (*http.Response, error) { return nil, errors.New("no route") })})
	err := s.Send(context.Background(), keys, "https://vet.example.com", testSub(t), Message{Title: "t"})
	if err == nil || strings.Contains(err.Error(), "apple.com/abc") {
		t.Fatalf("err = %v", err)
	}
}
