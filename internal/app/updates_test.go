package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type fakeGitHub struct {
	calls  int
	status int
	body   string
	header http.Header
	seen   *http.Request
}

func (f *fakeGitHub) RoundTrip(r *http.Request) (*http.Response, error) {
	f.calls++
	f.seen = r
	h := f.header
	if h == nil {
		h = http.Header{}
	}
	return &http.Response{StatusCode: f.status, Header: h, Body: io.NopCloser(strings.NewReader(f.body)), Request: r}, nil
}

func TestNewerVersion(t *testing.T) {
	for _, c := range []struct {
		latest, current string
		want            bool
	}{
		{"0.4.0", "0.3.0", true}, {"0.10.0", "0.9.9", true}, {"1.0.0", "v0.9.0", true},
		{"0.3.0", "0.3.0", false}, {"0.3.0", "0.4.0", false},
		{"0.4.0", "dev", false}, {"0.4.0", "ci-1a2b3c4", false}, {"0.4.0", "0.3.0-rc1", false}, {"<b>", "0.3.0", false},
	} {
		if got := newerVersion(c.latest, c.current); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v", c.latest, c.current, got)
		}
	}
}

func TestUpdateCheck(t *testing.T) {
	old := Version
	Version = "0.3.0"
	t.Cleanup(func() { Version = old })

	h := newHarness(t)
	gh := &fakeGitHub{status: 200, body: `{"tag_name":"v0.4.0","html_url":"https://evil.example/"}`}
	h.srv.updateTransport = gh
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	h.srv.now = func() time.Time { return now }
	admin := h.user("root", RoleAdmin)
	ctx := context.Background()

	get := func(method, path string, body any) updatesDTO {
		t.Helper()
		st, b := admin.do(method, path, body)
		if st != 200 {
			t.Fatalf("%s %s: %d %s", method, path, st, b)
		}
		var u updatesDTO
		if err := json.Unmarshal(b, &u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	status := func() updatesDTO { return get("GET", "/api/admin/updates", nil) }

	// Off by default, and nothing is sent.
	h.srv.runUpdateCheck(ctx, false)
	if u := status(); u.Check || u.Banner || gh.calls != 0 {
		t.Fatalf("default: %+v, %d calls", u, gh.calls)
	}
	u := get("PUT", "/api/admin/updates", map[string]any{"check": true})
	if !u.Check || !u.Banner || !u.Available || u.Latest != "0.4.0" || gh.calls != 1 ||
		u.URL != "https://github.com/Drivestead/drivestead/releases/tag/v0.4.0" {
		t.Fatalf("turned on: %+v, %d calls", u, gh.calls)
	}
	// The request says nothing about this install.
	if gh.seen.URL.String() != latestReleaseURL || len(gh.seen.Header) != 2 || gh.seen.Header.Get("User-Agent") != "update-check" {
		t.Fatalf("request: %s %v", gh.seen.URL, gh.seen.Header)
	}
	// About once a day.
	now = now.Add(2 * time.Hour)
	h.srv.runUpdateCheck(ctx, false)
	now = now.Add(22 * time.Hour)
	h.srv.runUpdateCheck(ctx, false)
	if gh.calls != 2 {
		t.Fatalf("calls = %d", gh.calls)
	}
	// Dismissed for this version only; the banner switch is separate.
	if u := get("POST", "/api/admin/updates/dismiss", map[string]any{"version": "0.4.0"}); !u.Dismissed {
		t.Fatalf("dismiss: %+v", u)
	}
	gh.body = `{"tag_name":"v0.5.0"}`
	now = now.Add(24 * time.Hour)
	h.srv.runUpdateCheck(ctx, false)
	if u := status(); u.Dismissed || u.Latest != "0.5.0" {
		t.Fatalf("next version: %+v", u)
	}
	if u := get("PUT", "/api/admin/updates", map[string]any{"banner": false}); u.Banner || !u.Check {
		t.Fatalf("banner off: %+v", u)
	}

	// Bad answers are noted and keep the last good one.
	for _, bad := range []fakeGitHub{
		{status: 200, body: `{"tag_name":"v9.9.9\"><script>"}`},
		{status: 200, body: `not json`},
		{status: 403, body: `{}`},
		{status: 302, header: http.Header{"Location": {"https://evil.example/latest"}}},
	} {
		h.srv.updateTransport = &bad
		now = now.Add(24 * time.Hour)
		h.srv.runUpdateCheck(ctx, false)
		if u := status(); u.Error == "" || u.Latest != "0.5.0" || bad.calls != 1 {
			t.Fatalf("%d %q: %+v, %d calls", bad.status, bad.body, u, bad.calls)
		}
	}

	// Off again, and on again: the banner stays as the admin left it.
	get("PUT", "/api/admin/updates", map[string]any{"check": false})
	if u := status(); u.Latest != "" || u.Available {
		t.Fatalf("off: %+v", u)
	}
	h.srv.updateTransport = gh
	if u := get("PUT", "/api/admin/updates", map[string]any{"check": true}); u.Banner {
		t.Fatalf("banner came back: %+v", u)
	}

	// A build that isn't a release is never told it is out of date.
	Version = "dev"
	if u := status(); u.Release || u.Available {
		t.Fatalf("dev build: %+v", u)
	}

	amy := h.user("amy", RoleUser)
	if st, _ := amy.do("GET", "/api/admin/updates", nil); st != 403 {
		t.Errorf("non-admin: %d", st)
	}
}
