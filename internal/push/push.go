// Package push sends Web Push notifications (RFC 8030/8291/8292).
//
// A browser supplies the address the server posts to, so every address is
// treated as hostile input: only HTTPS on the default port to a known push
// service is accepted, redirects are not followed, and no response body is
// ever passed back to a caller.
package push

import (
	"context"
	"crypto/ecdh"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
)

// MaxEndpointLen bounds a stored push address.
const MaxEndpointLen = 1000

const (
	ttlSeconds  = 24 * 60 * 60 // how long the push service holds an undelivered message
	sendTimeout = 15 * time.Second
	maxBodyRune = 500
)

// The push services of the major browsers. A leading dot means any subdomain.
var services = []string{
	"fcm.googleapis.com",         // Chrome, Android, most Chromium browsers
	".push.services.mozilla.com", // Firefox
	".push.apple.com",            // Safari on iPhone, iPad and Mac
	".notify.windows.com",        // Edge on Windows
}

// Chromium builds other than stable Chrome use jmtNN.google.com for FCM.
var chromiumHost = regexp.MustCompile(`^jmt[0-9]{1,3}\.google\.com$`)

var hostChars = regexp.MustCompile(`^[a-z0-9.-]+$`)

// ErrGone means the subscription no longer exists and should be deleted.
var ErrGone = errors.New("push subscription is no longer valid")

// ValidEndpoint reports whether raw is an address the server may post to.
func ValidEndpoint(raw string) error {
	bad := errors.New("not a supported browser push address")
	if len(raw) == 0 || len(raw) > MaxEndpointLen {
		return bad
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return bad
	}
	// No explicit port: "host:443" is fine in a URL but no push service uses it.
	host := u.Host
	if host != u.Hostname() || !hostChars.MatchString(host) {
		return bad
	}
	if chromiumHost.MatchString(host) {
		return nil
	}
	for _, s := range services {
		subdomain := strings.HasPrefix(s, ".")
		if (!subdomain && host == s) || (subdomain && len(host) > len(s) && strings.HasSuffix(host, s)) {
			return nil
		}
	}
	return bad
}

// ValidKeys checks the browser's public key and authentication secret.
func ValidKeys(p256dh, auth string) error {
	bad := errors.New("invalid push subscription keys")
	pk, err := decodeKey(p256dh)
	if err != nil {
		return bad
	}
	if _, err := ecdh.P256().NewPublicKey(pk); err != nil {
		return bad
	}
	secret, err := decodeKey(auth)
	if err != nil || len(secret) != 16 {
		return bad
	}
	return nil
}

func decodeKey(s string) ([]byte, error) {
	if len(s) > 128 {
		return nil, errors.New("too long")
	}
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

// Keys is the server's VAPID key pair, which identifies it to push services.
type Keys struct {
	Public  string `json:"public"`
	Private string `json:"private"`
}

// NewKeys generates a VAPID key pair.
func NewKeys() (Keys, error) {
	private, public, err := webpush.GenerateVAPIDKeys()
	return Keys{Public: public, Private: private}, err
}

// Subscription is one browser's push address and keys.
type Subscription struct {
	Endpoint, P256dh, Auth string
}

// Message is what the service worker shows.
type Message struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	// Path is relative to the app's base URL, such as "service".
	Path string `json:"path"`
	// Tag makes a newer notification replace an older one of the same kind.
	Tag string `json:"tag,omitempty"`
}

// Sender posts messages to push services.
type Sender struct {
	client *http.Client
}

// NewSender returns a sender. relay, when set, is a host:port that every
// connection goes to instead of the push service itself, for servers without
// internet access. TLS still runs end to end with the push service, so the
// relay forwards bytes it cannot read.
func NewSender(relay string) *Sender {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	if relay == "" {
		// Defence in depth: the allowed hosts are public services, so a
		// private answer means DNS is not to be trusted.
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return err
			}
			ip := ap.Addr().Unmap()
			if !ip.IsGlobalUnicast() || ip.IsPrivate() {
				return fmt.Errorf("push service resolved to a non-public address")
			}
			return nil
		}
	}
	tr := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if relay != "" {
				addr = relay
			}
			return dialer.DialContext(ctx, network, addr)
		},
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: 10 * time.Second,
		IdleConnTimeout:     30 * time.Second,
		MaxIdleConns:        4,
	}
	return &Sender{client: &http.Client{
		Transport: tr,
		Timeout:   sendTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

// WithClient returns a sender using c, for tests.
func WithClient(c *http.Client) *Sender { return &Sender{client: c} }

// Send encrypts msg for one subscription and posts it. subscriber is the
// VAPID contact, an https URL.
func (s *Sender) Send(ctx context.Context, keys Keys, subscriber string, sub Subscription, msg Message) error {
	if err := ValidEndpoint(sub.Endpoint); err != nil {
		return err
	}
	if r := []rune(msg.Body); len(r) > maxBodyRune {
		msg.Body = string(r[:maxBodyRune-1]) + "…"
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	resp, err := webpush.SendNotificationWithContext(ctx, payload, &webpush.Subscription{
		Endpoint: sub.Endpoint,
		Keys:     webpush.Keys{P256dh: sub.P256dh, Auth: sub.Auth},
	}, &webpush.Options{
		HTTPClient: s.client, Subscriber: subscriber, TTL: ttlSeconds,
		VAPIDPublicKey: keys.Public, VAPIDPrivateKey: keys.Private,
	})
	if err != nil {
		// A url.Error repeats the address, which is a secret: drop it.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("push: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return ErrGone
	}
	return fmt.Errorf("push: service answered %d", resp.StatusCode)
}
