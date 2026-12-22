package config

import (
	"strings"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/httpx"
)

func load(env map[string]string) (*Config, error) {
	return LoadFrom(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
}

func TestConfigDefaultsAndValidation(t *testing.T) {
	c, err := load(map[string]string{"DRIVESTEAD_BASE_URL": "https://vet.example.com/garage/"})
	if err != nil {
		t.Fatal(err)
	}
	if c.BasePath() != "/garage" || c.Origin() != "https://vet.example.com" {
		t.Errorf("base path %q origin %q", c.BasePath(), c.Origin())
	}
	if !c.RememberDevice || c.DeviceIdleTimeout != 90*24*time.Hour || c.DeviceMaxLifetime != 365*24*time.Hour ||
		c.DeviceCookieName() != "__Secure-vet_device" || c.DeviceCookiePath() != "/garage/api/auth/device" {
		t.Errorf("remembered-device defaults: %v %v %v %s %s", c.RememberDevice, c.DeviceIdleTimeout, c.DeviceMaxLifetime, c.DeviceCookieName(), c.DeviceCookiePath())
	}
	if !c.CookieSecure || c.CookieName() != "__Host-vet_session" {
		t.Errorf("secure cookie defaults: %v %s", c.CookieSecure, c.CookieName())
	}
	for name, env := range map[string]map[string]string{
		"missing base url":         {},
		"http with secure cookies": {"DRIVESTEAD_BASE_URL": "http://vet.example.com"},
		"bad proxy cidr":           {"DRIVESTEAD_BASE_URL": "https://vet.example.com", "DRIVESTEAD_TRUSTED_PROXIES": "not-a-cidr"},
		"saml without secure":      {"DRIVESTEAD_BASE_URL": "http://localhost", "DRIVESTEAD_COOKIE_SECURE": "false", "DRIVESTEAD_SAML_IDP_METADATA_URL": "https://idp/x"},
		"device idle too short":    {"DRIVESTEAD_BASE_URL": "https://vet.example.com", "DRIVESTEAD_DEVICE_IDLE_TIMEOUT": "5m"},
		"device max below idle":    {"DRIVESTEAD_BASE_URL": "https://vet.example.com", "DRIVESTEAD_DEVICE_IDLE_TIMEOUT": "2160h", "DRIVESTEAD_DEVICE_MAX_LIFETIME": "24h"},
	} {
		if _, err := load(env); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	if _, err := load(map[string]string{"DRIVESTEAD_BASE_URL": "http://localhost:8080"}); err != nil {
		t.Errorf("localhost over http should be allowed for testing: %v", err)
	}
}

func TestSecretsNotLogged(t *testing.T) {
	c, err := load(map[string]string{
		"DRIVESTEAD_BASE_URL": "https://vet.example.com", "DRIVESTEAD_SECRET_KEY": "s3cr3t-key-value-that-is-long-enough-000000",
		"DRIVESTEAD_OIDC_CLIENT_SECRET": "oidc-client-secret-value", "DRIVESTEAD_ADMIN_PASSWORD": "bootstrap-admin-password", "DRIVESTEAD_ADMIN_USERNAME": "admin",
	})
	if err != nil {
		t.Fatal(err)
	}
	s := c.LogValue().String()
	for _, secret := range []string{"s3cr3t-key-value", "oidc-client-secret-value", "bootstrap-admin-password"} {
		if strings.Contains(s, secret) {
			t.Errorf("secret %q appears in log output: %s", secret, s)
		}
	}
}

func TestClientIPHeader(t *testing.T) {
	base := "https://vet.example.com"
	c, err := load(map[string]string{"DRIVESTEAD_BASE_URL": base})
	if err != nil || c.ClientIPHeader != httpx.HeaderXForwardedFor {
		t.Fatalf("default: %v %q", err, c.ClientIPHeader)
	}
	for in, want := range map[string]string{
		"x-forwarded-for":  httpx.HeaderXForwardedFor,
		"CF-Connecting-IP": httpx.HeaderCFConnectingIP,
		"cf-connecting-ip": httpx.HeaderCFConnectingIP,
		" X-Real-IP ":      httpx.HeaderXRealIP,
	} {
		c, err := load(map[string]string{"DRIVESTEAD_BASE_URL": base, "DRIVESTEAD_TRUSTED_PROXIES": "172.18.0.0/16", "DRIVESTEAD_CLIENT_IP_HEADER": in})
		if err != nil || c.ClientIPHeader != want {
			t.Errorf("%q: got %v %q, want %q", in, err, c.ClientIPHeader, want)
		}
	}
	for _, bad := range []string{"True-Client-IP", "Forwarded", "X-Forwarded-Host"} {
		if _, err := load(map[string]string{"DRIVESTEAD_BASE_URL": base, "DRIVESTEAD_TRUSTED_PROXIES": "172.18.0.0/16", "DRIVESTEAD_CLIENT_IP_HEADER": bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	// A single-value header without trusted proxies would never be read:
	// refuse it so the operator doesn't think it's in effect.
	if _, err := load(map[string]string{"DRIVESTEAD_BASE_URL": base, "DRIVESTEAD_CLIENT_IP_HEADER": "CF-Connecting-IP"}); err == nil {
		t.Error("CF-Connecting-IP without DRIVESTEAD_TRUSTED_PROXIES accepted")
	}
}

func TestSourceURL(t *testing.T) {
	load := func(v string) (*Config, error) {
		env := map[string]string{"DRIVESTEAD_BASE_URL": "https://vet.example.com", "DRIVESTEAD_SOURCE_URL": v}
		return LoadFrom(func(k string) (string, bool) { s, ok := env[k]; return s, ok })
	}
	c, err := load("")
	if err != nil || c.SourceURL != DefaultSourceURL {
		t.Fatalf("default: %v %v", c, err)
	}
	if c, err = load("https://git.example.com/me/fork/"); err != nil || c.SourceURL != "https://git.example.com/me/fork" {
		t.Fatalf("custom: %v %v", c, err)
	}
	for _, bad := range []string{"javascript:alert(1)", "ftp://example.com/x", "https://user@example.com/x", "not a url"} {
		if _, err := load(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
