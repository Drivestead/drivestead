// Package config loads application configuration from environment variables.
//
// Every variable can also be supplied as VAR_FILE, pointing at a file whose
// contents (trailing whitespace trimmed) become the value. This is how Docker
// secrets are consumed. Setting both VAR and VAR_FILE is an error.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config is the validated runtime configuration.
type Config struct {
	// LegacyNames lists settings read from their old VET_ names.
	LegacyNames []string

	ListenAddr string
	DataDir    string
	// BackupDir holds scheduled/local backups. Default /backups, which should
	// be its own volume; if it isn't mounted the app falls back to
	// <data>/backups (see BackupDirExplicit).
	BackupDir         string
	BackupDirExplicit bool // DRIVESTEAD_BACKUP_DIR was set
	// UpgradeBackup makes a backup before a new version changes the database.
	UpgradeBackup bool
	// BackupS3PrivateHosts are storage host names allowed to resolve to a
	// private address (an egress relay or a LAN NAS).
	BackupS3PrivateHosts []string
	// PushRelay, when set, is the host:port every web push connection goes
	// through (an egress relay on a server without internet access).
	PushRelay      string
	SourceURL      string   // where signed-out and signed-in users get the source (AGPL)
	BaseURL        *url.URL // scheme://host[:port][/sub/path], no trailing slash in Path
	TrustedProxies []netip.Prefix
	// ClientIPHeader is the forwarding header the trusted proxies use for
	// the client address: "X-Forwarded-For" (default), "Cf-Connecting-Ip"
	// or "X-Real-Ip" (canonical MIME forms).
	ClientIPHeader string
	LogLevel       slog.Level
	LogFormat      string // "json" or "text"

	// CookieSecure controls the Secure flag and the __Host- prefix. It should
	// only be false for testing over plain HTTP on a LAN.
	CookieSecure bool

	SessionIdleTimeout time.Duration
	SessionMaxLifetime time.Duration

	// RememberDevice offers "Keep me signed in on this device" at sign-in.
	// A trusted device can start a new session when the current one lapses,
	// until it goes unused for DeviceIdleTimeout or reaches DeviceMaxLifetime.
	RememberDevice    bool
	DeviceIdleTimeout time.Duration
	DeviceMaxLifetime time.Duration

	MaxUploadBytes int64
	// UserStorageBytes caps the stored files per vehicle owner, and
	// MinFreeBytes is the free space uploads must leave on the data volume.
	// Zero turns either off.
	UserStorageBytes int64
	MinFreeBytes     int64

	// DisablePasswordLogin rejects local password login (SSO only). The
	// CLI reset-password command still works for recovery.
	DisablePasswordLogin bool

	// RequireAdmin2FA keeps the administration pages closed to an admin whose
	// session rests on a password alone.
	RequireAdmin2FA bool

	// First-run bootstrap admin (optional). Only used when no users exist.
	AdminUsername string
	AdminPassword string

	// SecretKey encrypts stored secrets. Empty = use <data>/secret.key.
	SecretKey string

	// OIDC (optional). Enabled when Issuer is set.
	OIDC OIDCConfig

	// SAML (optional). Enabled when an IdP metadata URL or file is set.
	SAML SAMLConfig
}

// SSOCommon holds account-mapping options shared by OIDC and SAML.
type SSOCommon struct {
	DisplayName   string
	AutoProvision bool // create a local user on first SSO login
	// LinkByUsername links an SSO identity to an existing local account with
	// the same username on first login. Only enable if the IdP guarantees that
	// usernames cannot be chosen freely by users.
	LinkByUsername bool
}

// SAMLConfig holds optional SAML 2.0 service-provider settings.
type SAMLConfig struct {
	SSOCommon
	IDPMetadataURL  string
	IDPMetadataFile string
	SPCertFile      string // PEM; generated in <data>/saml/ when empty
	SPKeyFile       string // PEM RSA key; generated in <data>/saml/ when empty
	EntityID        string // default: <base>/api/auth/saml/metadata
	// UsernameAttribute names the assertion attribute used as the local
	// username. Empty = use the NameID.
	UsernameAttribute string
	EmailAttribute    string
}

// Enabled reports whether SAML is configured.
func (s SAMLConfig) Enabled() bool { return s.IDPMetadataURL != "" || s.IDPMetadataFile != "" }

// OIDCConfig holds optional OpenID Connect settings.
type OIDCConfig struct {
	SSOCommon
	Issuer       string
	ClientID     string
	ClientSecret string
	Scopes       []string
	// UsernameClaim is the ID token claim used as the local username when
	// provisioning or linking (default "preferred_username").
	UsernameClaim string
}

// Enabled reports whether OIDC is configured.
func (o OIDCConfig) Enabled() bool { return o.Issuer != "" }

// BasePath returns the URL path prefix ("" for root, or "/sub").
func (c *Config) BasePath() string { return c.BaseURL.Path }

// Origin returns scheme://host of the base URL.
func (c *Config) Origin() string { return c.BaseURL.Scheme + "://" + c.BaseURL.Host }

// DBPath is the SQLite database location.
func (c *Config) DBPath() string { return filepath.Join(c.DataDir, "vet.db") }

// UploadsDir is where uploaded files live.
func (c *Config) UploadsDir() string { return filepath.Join(c.DataDir, "uploads") }

// TmpDir is scratch space inside the data volume (the root FS is read-only).
func (c *Config) TmpDir() string { return filepath.Join(c.DataDir, "tmp") }

// DeviceCookieName returns the trusted-device cookie name. It uses the
// __Secure- prefix rather than __Host- because it is scoped to a path.
func (c *Config) DeviceCookieName() string {
	if c.CookieSecure {
		return "__Secure-vet_device"
	}
	return "vet_device"
}

// DeviceCookiePath limits the trusted-device cookie to the resume endpoint,
// so the browser never sends it with any other request.
func (c *Config) DeviceCookiePath() string { return c.BasePath() + "/api/auth/device" }

// CookieName returns the session cookie name.
func (c *Config) CookieName() string {
	if c.CookieSecure {
		return "__Host-vet_session"
	}
	return "vet_session"
}

// LogValue keeps secrets out of logs when the config is logged.
func (c *Config) LogValue() slog.Value {
	proxies := make([]string, len(c.TrustedProxies))
	for i, p := range c.TrustedProxies {
		proxies[i] = p.String()
	}
	return slog.GroupValue(
		slog.String("listen_addr", c.ListenAddr),
		slog.String("data_dir", c.DataDir),
		slog.String("backup_dir", c.BackupDir),
		slog.Bool("upgrade_backup", c.UpgradeBackup),
		slog.Any("backup_s3_private_hosts", c.BackupS3PrivateHosts),
		slog.String("base_url", c.BaseURL.String()),
		slog.String("push_relay", c.PushRelay),
		slog.Any("trusted_proxies", proxies),
		slog.String("client_ip_header", c.ClientIPHeader),
		slog.String("log_level", c.LogLevel.String()),
		slog.Bool("cookie_secure", c.CookieSecure),
		slog.Duration("session_idle_timeout", c.SessionIdleTimeout),
		slog.Duration("session_max_lifetime", c.SessionMaxLifetime),
		slog.Bool("remember_device", c.RememberDevice),
		slog.Bool("require_admin_2fa", c.RequireAdmin2FA),
		slog.Duration("device_idle_timeout", c.DeviceIdleTimeout),
		slog.Duration("device_max_lifetime", c.DeviceMaxLifetime),
		slog.Int64("max_upload_bytes", c.MaxUploadBytes),
		slog.Int64("user_storage_bytes", c.UserStorageBytes),
		slog.Int64("min_free_bytes", c.MinFreeBytes),
		slog.Bool("bootstrap_admin_configured", c.AdminUsername != ""),
		slog.Bool("oidc_enabled", c.OIDC.Enabled()),
		slog.String("oidc_issuer", c.OIDC.Issuer),
		slog.Bool("saml_enabled", c.SAML.Enabled()),
		slog.Bool("password_login_disabled", c.DisablePasswordLogin),
		slog.Bool("secret_key_from_env", c.SecretKey != ""),
	)
}

// Getenv abstracts os.LookupEnv for tests.
type Getenv func(string) (string, bool)

// Settings are named DRIVESTEAD_*. The VET_* names used before the rename
// keep working so existing installs don't need editing.
const (
	prefix       = "DRIVESTEAD_"
	legacyPrefix = "VET_"
)

// resolve returns the name to read for key: key itself, unless neither it nor
// its _FILE form is set and the old name (or its _FILE form) is. Deciding for
// the pair keeps a new value and an old _FILE value from colliding.
func resolve(lookup Getenv, key string) (name string, legacy bool) {
	set := func(k string) bool {
		for _, n := range []string{k, k + "_FILE"} {
			if v, ok := lookup(n); ok && v != "" {
				return true
			}
		}
		return false
	}
	if rest, ok := strings.CutPrefix(key, prefix); ok && !set(key) && set(legacyPrefix+rest) {
		return legacyPrefix + rest, true
	}
	return key, false
}

// Env returns one setting from the process environment under its current or
// old name, for the few callers that don't load the whole configuration.
func Env(key string) string {
	name, _ := resolve(os.LookupEnv, key)
	return os.Getenv(name)
}

// Load reads configuration from the process environment.
// DefaultSourceURL is the public repository. Anyone who runs a modified copy
// must point DRIVESTEAD_SOURCE_URL at their own source (AGPL-3.0 section 13).
const DefaultSourceURL = "https://github.com/Drivestead/drivestead"

func Load() (*Config, error) { return LoadFrom(os.LookupEnv) }

// LoadFrom reads configuration using the given lookup function.
func LoadFrom(lookup Getenv) (*Config, error) {
	l := loader{lookup: lookup}
	c := &Config{
		ListenAddr:    l.str("DRIVESTEAD_LISTEN_ADDR", ":8080"),
		DataDir:       l.str("DRIVESTEAD_DATA_DIR", "/data"),
		BackupDir:     l.str("DRIVESTEAD_BACKUP_DIR", ""),
		UpgradeBackup: l.boolean("DRIVESTEAD_UPGRADE_BACKUP", true),
		PushRelay:     strings.TrimSpace(l.str("DRIVESTEAD_PUSH_RELAY", "")),
		LogFormat:     strings.ToLower(l.str("DRIVESTEAD_LOG_FORMAT", "json")),
		CookieSecure:  l.boolean("DRIVESTEAD_COOKIE_SECURE", true),

		SessionIdleTimeout: l.duration("DRIVESTEAD_SESSION_IDLE_TIMEOUT", 7*24*time.Hour),
		SessionMaxLifetime: l.duration("DRIVESTEAD_SESSION_MAX_LIFETIME", 30*24*time.Hour),
		MaxUploadBytes:     int64(l.integer("DRIVESTEAD_MAX_UPLOAD_MB", 25)) << 20,
		UserStorageBytes:   int64(l.integer("DRIVESTEAD_USER_STORAGE_MB", 2048)) << 20,
		MinFreeBytes:       int64(l.integer("DRIVESTEAD_MIN_FREE_MB", 512)) << 20,

		RememberDevice:    l.boolean("DRIVESTEAD_REMEMBER_DEVICE", true),
		RequireAdmin2FA:   l.boolean("DRIVESTEAD_REQUIRE_ADMIN_2FA", true),
		DeviceIdleTimeout: l.duration("DRIVESTEAD_DEVICE_IDLE_TIMEOUT", 90*24*time.Hour),
		DeviceMaxLifetime: l.duration("DRIVESTEAD_DEVICE_MAX_LIFETIME", 365*24*time.Hour),

		AdminUsername: l.str("DRIVESTEAD_ADMIN_USERNAME", ""),
		AdminPassword: l.str("DRIVESTEAD_ADMIN_PASSWORD", ""),
		SecretKey:     l.str("DRIVESTEAD_SECRET_KEY", ""),

		DisablePasswordLogin: l.boolean("DRIVESTEAD_DISABLE_PASSWORD_LOGIN", false),
	}

	for _, h := range strings.Split(l.str("DRIVESTEAD_BACKUP_S3_PRIVATE_HOSTS", ""), ",") {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			c.BackupS3PrivateHosts = append(c.BackupS3PrivateHosts, h)
		}
	}
	c.BackupDirExplicit = c.BackupDir != ""
	if c.BackupDir == "" {
		c.BackupDir = "/backups"
	}
	c.BackupDir = filepath.Clean(c.BackupDir)
	if !filepath.IsAbs(c.BackupDir) {
		l.errs = append(l.errs, errors.New("DRIVESTEAD_BACKUP_DIR must be an absolute path"))
	}

	if c.PushRelay != "" {
		if h, p, err := net.SplitHostPort(c.PushRelay); err != nil || h == "" || p == "" {
			l.errs = append(l.errs, errors.New("DRIVESTEAD_PUSH_RELAY must be host:port, e.g. push-relay:443"))
		}
	}

	c.SourceURL = strings.TrimRight(strings.TrimSpace(l.str("DRIVESTEAD_SOURCE_URL", DefaultSourceURL)), "/")
	if u, err := url.Parse(c.SourceURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		l.errs = append(l.errs, errors.New("DRIVESTEAD_SOURCE_URL must be an http(s) address of the source code"))
	}

	rawBase := l.str("DRIVESTEAD_BASE_URL", "")
	if rawBase == "" {
		l.errs = append(l.errs, errors.New("DRIVESTEAD_BASE_URL is required (e.g. https://vet.example.com)"))
	} else if u, err := parseBaseURL(rawBase); err != nil {
		l.errs = append(l.errs, fmt.Errorf("DRIVESTEAD_BASE_URL: %w", err))
	} else {
		c.BaseURL = u
	}

	if err := c.LogLevel.UnmarshalText([]byte(l.str("DRIVESTEAD_LOG_LEVEL", "info"))); err != nil {
		l.errs = append(l.errs, fmt.Errorf("DRIVESTEAD_LOG_LEVEL: %w", err))
	}
	if c.LogFormat != "json" && c.LogFormat != "text" {
		l.errs = append(l.errs, errors.New("DRIVESTEAD_LOG_FORMAT must be json or text"))
	}

	for _, raw := range splitList(l.str("DRIVESTEAD_TRUSTED_PROXIES", "")) {
		p, err := parsePrefix(raw)
		if err != nil {
			l.errs = append(l.errs, fmt.Errorf("DRIVESTEAD_TRUSTED_PROXIES: %q: %w", raw, err))
			continue
		}
		c.TrustedProxies = append(c.TrustedProxies, p)
	}

	rawHeader := l.str("DRIVESTEAD_CLIENT_IP_HEADER", "X-Forwarded-For")
	if h, ok := canonicalClientIPHeader(rawHeader); ok {
		c.ClientIPHeader = h
		if h != "X-Forwarded-For" && len(c.TrustedProxies) == 0 {
			l.errs = append(l.errs, errors.New("DRIVESTEAD_CLIENT_IP_HEADER other than X-Forwarded-For needs DRIVESTEAD_TRUSTED_PROXIES (the header is only read from trusted proxies)"))
		}
	} else {
		l.errs = append(l.errs, fmt.Errorf("DRIVESTEAD_CLIENT_IP_HEADER: %q is not supported; use X-Forwarded-For, CF-Connecting-IP or X-Real-IP", rawHeader))
	}

	if c.SessionIdleTimeout < time.Minute {
		l.errs = append(l.errs, errors.New("DRIVESTEAD_SESSION_IDLE_TIMEOUT must be at least 1m"))
	}
	if c.SessionMaxLifetime < c.SessionIdleTimeout {
		l.errs = append(l.errs, errors.New("DRIVESTEAD_SESSION_MAX_LIFETIME must be >= DRIVESTEAD_SESSION_IDLE_TIMEOUT"))
	}
	if c.DeviceIdleTimeout < time.Hour {
		l.errs = append(l.errs, errors.New("DRIVESTEAD_DEVICE_IDLE_TIMEOUT must be at least 1h"))
	}
	if c.DeviceMaxLifetime < c.DeviceIdleTimeout {
		l.errs = append(l.errs, errors.New("DRIVESTEAD_DEVICE_MAX_LIFETIME must be >= DRIVESTEAD_DEVICE_IDLE_TIMEOUT"))
	}
	if c.MaxUploadBytes < 1<<20 || c.MaxUploadBytes > 200<<20 {
		l.errs = append(l.errs, errors.New("DRIVESTEAD_MAX_UPLOAD_MB must be between 1 and 200"))
	}
	if c.UserStorageBytes < 0 || c.MinFreeBytes < 0 {
		l.errs = append(l.errs, errors.New("DRIVESTEAD_USER_STORAGE_MB and DRIVESTEAD_MIN_FREE_MB must be 0 or more"))
	}
	if (c.AdminUsername == "") != (c.AdminPassword == "") {
		l.errs = append(l.errs, errors.New("set both DRIVESTEAD_ADMIN_USERNAME and DRIVESTEAD_ADMIN_PASSWORD(_FILE), or neither"))
	}
	if c.AdminPassword != "" && len(c.AdminPassword) < 15 {
		l.errs = append(l.errs, errors.New("DRIVESTEAD_ADMIN_PASSWORD must be at least 15 characters"))
	}
	if c.BaseURL != nil && c.CookieSecure && c.BaseURL.Scheme != "https" {
		if h := c.BaseURL.Hostname(); h != "localhost" && h != "127.0.0.1" && h != "::1" {
			l.errs = append(l.errs, errors.New("DRIVESTEAD_BASE_URL must be https when DRIVESTEAD_COOKIE_SECURE=true (browsers drop Secure cookies over plain HTTP)"))
		}
	}

	c.OIDC = OIDCConfig{
		SSOCommon: SSOCommon{
			DisplayName:    l.str("DRIVESTEAD_OIDC_DISPLAY_NAME", "Single sign-on (OIDC)"),
			AutoProvision:  l.boolean("DRIVESTEAD_OIDC_AUTO_PROVISION", false),
			LinkByUsername: l.boolean("DRIVESTEAD_OIDC_LINK_BY_USERNAME", false),
		},
		Issuer:        strings.TrimRight(l.str("DRIVESTEAD_OIDC_ISSUER", ""), "/"),
		ClientID:      l.str("DRIVESTEAD_OIDC_CLIENT_ID", ""),
		ClientSecret:  l.str("DRIVESTEAD_OIDC_CLIENT_SECRET", ""),
		Scopes:        splitList(l.str("DRIVESTEAD_OIDC_SCOPES", "openid,profile,email")),
		UsernameClaim: l.str("DRIVESTEAD_OIDC_USERNAME_CLAIM", "preferred_username"),
	}
	if c.OIDC.Enabled() {
		if c.OIDC.ClientID == "" || c.OIDC.ClientSecret == "" {
			l.errs = append(l.errs, errors.New("DRIVESTEAD_OIDC_CLIENT_ID and DRIVESTEAD_OIDC_CLIENT_SECRET(_FILE) are required when DRIVESTEAD_OIDC_ISSUER is set"))
		}
		if u, err := url.Parse(c.OIDC.Issuer); err != nil || u.Scheme != "https" {
			l.errs = append(l.errs, errors.New("DRIVESTEAD_OIDC_ISSUER must be an https URL"))
		}
	}

	c.SAML = SAMLConfig{
		SSOCommon: SSOCommon{
			DisplayName:    l.str("DRIVESTEAD_SAML_DISPLAY_NAME", "Single sign-on (SAML)"),
			AutoProvision:  l.boolean("DRIVESTEAD_SAML_AUTO_PROVISION", false),
			LinkByUsername: l.boolean("DRIVESTEAD_SAML_LINK_BY_USERNAME", false),
		},
		IDPMetadataURL:    l.str("DRIVESTEAD_SAML_IDP_METADATA_URL", ""),
		IDPMetadataFile:   l.str("DRIVESTEAD_SAML_IDP_METADATA_PATH", ""),
		SPCertFile:        l.str("DRIVESTEAD_SAML_SP_CERT_PATH", ""),
		SPKeyFile:         l.str("DRIVESTEAD_SAML_SP_KEY_PATH", ""),
		EntityID:          l.str("DRIVESTEAD_SAML_ENTITY_ID", ""),
		UsernameAttribute: l.str("DRIVESTEAD_SAML_USERNAME_ATTRIBUTE", ""),
		EmailAttribute:    l.str("DRIVESTEAD_SAML_EMAIL_ATTRIBUTE", ""),
	}
	if c.SAML.Enabled() {
		if c.SAML.IDPMetadataURL != "" && c.SAML.IDPMetadataFile != "" {
			l.errs = append(l.errs, errors.New("set only one of DRIVESTEAD_SAML_IDP_METADATA_URL and DRIVESTEAD_SAML_IDP_METADATA_PATH"))
		}
		if c.SAML.IDPMetadataURL != "" {
			if u, err := url.Parse(c.SAML.IDPMetadataURL); err != nil || u.Scheme != "https" {
				l.errs = append(l.errs, errors.New("DRIVESTEAD_SAML_IDP_METADATA_URL must be an https URL"))
			}
		}
		if (c.SAML.SPCertFile == "") != (c.SAML.SPKeyFile == "") {
			l.errs = append(l.errs, errors.New("set both DRIVESTEAD_SAML_SP_CERT_PATH and DRIVESTEAD_SAML_SP_KEY_PATH, or neither"))
		}
		if !c.CookieSecure {
			l.errs = append(l.errs, errors.New("SAML requires DRIVESTEAD_COOKIE_SECURE=true (the login flow needs a SameSite=None cookie, which browsers only accept when Secure)"))
		}
	}
	if c.DisablePasswordLogin && !c.OIDC.Enabled() && !c.SAML.Enabled() {
		l.errs = append(l.errs, errors.New("DRIVESTEAD_DISABLE_PASSWORD_LOGIN requires OIDC or SAML to be configured"))
	}

	c.LegacyNames = l.legacy
	if len(l.errs) > 0 {
		return nil, errors.Join(l.errs...)
	}
	return c, nil
}

func parseBaseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("scheme must be http or https")
	}
	if u.Host == "" {
		return nil, errors.New("host is required")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("must not contain credentials, query or fragment")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if u.Path != "" && !strings.HasPrefix(u.Path, "/") {
		return nil, errors.New("path must be absolute")
	}
	if strings.ContainsAny(u.Path, `"'<>\ `) {
		return nil, errors.New("path contains invalid characters")
	}
	u.RawPath = ""
	return u, nil
}

// canonicalClientIPHeader maps DRIVESTEAD_CLIENT_IP_HEADER (any case) to the
// canonical MIME form used by the httpx.Header* constants.
func canonicalClientIPHeader(name string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "x-forwarded-for":
		return "X-Forwarded-For", true
	case "cf-connecting-ip":
		return "Cf-Connecting-Ip", true
	case "x-real-ip":
		return "X-Real-Ip", true
	}
	return "", false
}

func parsePrefix(raw string) (netip.Prefix, error) {
	if strings.Contains(raw, "/") {
		p, err := netip.ParsePrefix(raw)
		if err != nil {
			return netip.Prefix{}, err
		}
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Prefix{}, err
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

type loader struct {
	lookup Getenv
	errs   []error
	legacy []string // old VET_ names that supplied a value
}

func (l *loader) str(key, def string) string {
	key, legacy := resolve(l.lookup, key)
	if legacy {
		l.legacy = append(l.legacy, key)
	}
	v, ok := l.lookup(key)
	fileKey := key + "_FILE"
	path, fileOK := l.lookup(fileKey)
	if ok && fileOK && path != "" && v != "" {
		l.errs = append(l.errs, fmt.Errorf("%s and %s are both set; use one", key, fileKey))
		return def
	}
	if fileOK && path != "" {
		b, err := os.ReadFile(path) // #nosec G304 -- path comes from operator config or is validated/constructed server-side
		if err != nil {
			l.errs = append(l.errs, fmt.Errorf("%s: %w", fileKey, err))
			return def
		}
		return strings.TrimRight(string(b), "\r\n\t ")
	}
	if ok && v != "" {
		return v
	}
	return def
}

func (l *loader) boolean(key string, def bool) bool {
	raw := l.str(key, "")
	if raw == "" {
		return def
	}
	b, err := strconv.ParseBool(raw)
	if err != nil {
		l.errs = append(l.errs, fmt.Errorf("%s: %w", key, err))
		return def
	}
	return b
}

func (l *loader) integer(key string, def int) int {
	raw := l.str(key, "")
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		l.errs = append(l.errs, fmt.Errorf("%s: %w", key, err))
		return def
	}
	return n
}

func (l *loader) duration(key string, def time.Duration) time.Duration {
	raw := l.str(key, "")
	if raw == "" {
		return def
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		l.errs = append(l.errs, fmt.Errorf("%s: %w", key, err))
		return def
	}
	return d
}
