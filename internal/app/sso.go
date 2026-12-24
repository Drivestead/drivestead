package app

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/crewjam/saml"
	"github.com/crewjam/saml/samlsp"
	"golang.org/x/oauth2"

	"github.com/Drivestead/drivestead/internal/auth"
	"github.com/Drivestead/drivestead/internal/config"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/mail"
)

// ssoFlow is the server-side state of one SSO login attempt.
type ssoFlow struct {
	provider    string // "oidc" | "saml"
	bindingHash string // SHA-256 of the browser-binding cookie value
	nonce       string // OIDC
	verifier    string // OIDC PKCE
	requestID   string // SAML AuthnRequest ID
	linkUserID  int64  // non-zero: link the identity to this signed-in user
	remember    bool   // trust this device once sign-in completes
	expires     time.Time
}

type ssoState struct {
	mu    sync.Mutex
	flows map[string]*ssoFlow // keyed by OIDC state / SAML RelayState

	oidcMu       sync.Mutex
	oidcProvider *oidc.Provider
	oauth        *oauth2.Config
	verifier     *oidc.IDTokenVerifier

	samlMu      sync.Mutex
	sp          *saml.ServiceProvider
	spFetchedAt time.Time

	replay *replayCache
}

const (
	ssoFlowTTL = 10 * time.Minute
	// ssoMaxFlows caps the memory that unfinished sign-ins can hold.
	ssoMaxFlows = 1000
)

func (st *ssoState) put(id string, f *ssoFlow) {
	st.mu.Lock()
	defer st.mu.Unlock()
	f.expires = time.Now().Add(ssoFlowTTL)
	if len(st.flows) >= ssoMaxFlows {
		// Drop the oldest (expired ones first by definition), so a flood
		// can't lock new sign-ins out for the whole lifetime.
		oldest := ""
		for k, v := range st.flows {
			if oldest == "" || v.expires.Before(st.flows[oldest].expires) {
				oldest = k
			}
		}
		delete(st.flows, oldest)
	}
	st.flows[id] = f
}

// take removes and returns a live flow (single use).
func (st *ssoState) take(id string) *ssoFlow {
	st.mu.Lock()
	defer st.mu.Unlock()
	f, ok := st.flows[id]
	delete(st.flows, id)
	if !ok || time.Now().After(f.expires) {
		return nil
	}
	return f
}

func (st *ssoState) sweep() {
	if st == nil {
		return
	}
	st.mu.Lock()
	for k, v := range st.flows {
		if time.Now().After(v.expires) {
			delete(st.flows, k)
		}
	}
	st.mu.Unlock()
	st.replay.sweep()
}

// replayCache rejects reuse of a SAML assertion ID until it expires.
type replayCache struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

func (c *replayCache) Consume(id string, expiresAt time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if exp, ok := c.seen[id]; ok && time.Now().Before(exp) {
		return saml.ErrAssertionReplayed
	}
	c.seen[id] = expiresAt
	return nil
}

func (c *replayCache) sweep() {
	c.mu.Lock()
	for k, v := range c.seen {
		if time.Now().After(v) {
			delete(c.seen, k)
		}
	}
	c.mu.Unlock()
}

func (s *Server) initSSO(ctx context.Context) error {
	s.sso = &ssoState{flows: map[string]*ssoFlow{}, replay: &replayCache{seen: map[string]time.Time{}}}
	if s.cfg.SAML.Enabled() {
		// Load or generate the SP key pair now so misconfiguration fails at startup.
		if _, _, err := s.samlKeyPair(); err != nil {
			return fmt.Errorf("SAML: %w", err)
		}
	}
	return nil
}

// ssoRedirectError sends the browser back to the login page with a message
// in the URL fragment (fragments aren't sent to servers or logged).
func (s *Server) ssoRedirectError(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, s.cfg.BasePath()+"/login#sso_error="+url.QueryEscape(msg), http.StatusSeeOther)
}

// bindBrowser sets a cookie tying the SSO flow to this browser, defeating
// login CSRF (an attacker can't complete their own flow in a victim's browser).
func (s *Server) bindBrowser(w http.ResponseWriter, name string, sameSite http.SameSite) string {
	v := auth.RandomToken(24)
	http.SetCookie(w, &http.Cookie{Name: name, Value: v, Path: "/", MaxAge: int(ssoFlowTTL.Seconds()), // #nosec G124 -- HttpOnly and SameSite set; Secure follows DRIVESTEAD_COOKIE_SECURE (default true)
		HttpOnly: true, Secure: s.cfg.CookieSecure, SameSite: sameSite})
	return auth.HashTokenHex(v)
}

func (s *Server) checkBinding(w http.ResponseWriter, r *http.Request, name, want string) bool {
	c, err := r.Cookie(name)
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.cfg.CookieSecure, SameSite: http.SameSiteLaxMode}) // #nosec G124 -- HttpOnly and SameSite set; Secure follows DRIVESTEAD_COOKIE_SECURE (default true)
	return err == nil && auth.EqualTokens(auth.HashTokenHex(c.Value), want)
}

func (s *Server) cookieName(base string) string {
	if s.cfg.CookieSecure {
		return "__Host-" + base
	}
	return base
}

// ---------- OIDC ----------

func (s *Server) oidcClient(ctx context.Context) (*oauth2.Config, *oidc.IDTokenVerifier, error) {
	st := s.sso
	st.oidcMu.Lock()
	defer st.oidcMu.Unlock()
	if st.oauth != nil {
		return st.oauth, st.verifier, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	p, err := oidc.NewProvider(ctx, s.cfg.OIDC.Issuer)
	if err != nil {
		return nil, nil, err
	}
	scopes := s.cfg.OIDC.Scopes
	hasOpenID := false
	for _, sc := range scopes {
		hasOpenID = hasOpenID || sc == oidc.ScopeOpenID
	}
	if !hasOpenID {
		scopes = append([]string{oidc.ScopeOpenID}, scopes...)
	}
	st.oidcProvider = p
	st.oauth = &oauth2.Config{
		ClientID:     s.cfg.OIDC.ClientID,
		ClientSecret: s.cfg.OIDC.ClientSecret,
		Endpoint:     p.Endpoint(),
		RedirectURL:  s.cfg.BaseURL.String() + "/api/auth/oidc/callback",
		Scopes:       scopes,
	}
	st.verifier = p.Verifier(&oidc.Config{ClientID: s.cfg.OIDC.ClientID})
	return st.oauth, st.verifier, nil
}

// ssoLinkTarget handles ?link=1 (link an identity to the signed-in
// account). It returns the user ID to link (0 for a normal sign-in) and
// false if it already sent an error redirect.
func (s *Server) ssoLinkTarget(w http.ResponseWriter, r *http.Request) (int64, bool) {
	if r.URL.Query().Get("link") != "1" {
		return 0, true
	}
	// Linking changes the signed-in account, and this is a GET that the
	// SameSite=Lax session cookie accompanies on cross-site navigations.
	// Only accept it from the app's own Settings page.
	if !s.sameOriginNavigation(r) {
		s.ssoRedirectError(w, r, "Start linking from Settings.")
		return 0, false
	}
	p := s.authenticateSession(w, r)
	if p == nil {
		s.ssoRedirectError(w, r, "Sign in first to link an account.")
		return 0, false
	}
	if !s.linkGrant.take(p.Session.TokenHash, s.now()) {
		s.ssoRedirectError(w, r, "Start linking from Settings and confirm your password.")
		return 0, false
	}
	return p.User.ID, true
}

// linkConfirmWindow is how long after confirming the password the browser
// has to start the trip to the identity provider.
const linkConfirmWindow = 2 * time.Minute

// handleLinkIdentityConfirm checks the password before linking: a session
// someone else got hold of must not be enough to add a way back in.
func (s *Server) handleLinkIdentityConfirm(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if !s.reauth(w, r, in.Password, "password") {
		return
	}
	s.linkGrant.grant(principal(r).Session.TokenHash, s.now().Add(linkConfirmWindow))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleOIDCLogin(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.OIDC.Enabled() {
		notFound(w)
		return
	}
	if !s.ssoLimiter.Allow(httpx.ClientNetwork(r)) {
		s.ssoRedirectError(w, r, "Too many sign-in attempts. Wait a minute and try again.")
		return
	}
	linkUserID, ok := s.ssoLinkTarget(w, r)
	if !ok {
		return
	}
	oc, _, err := s.oidcClient(r.Context())
	if err != nil {
		s.log.Error("OIDC discovery failed", "err", err)
		s.ssoRedirectError(w, r, "The identity provider is unreachable. Try again later.")
		return
	}
	f := &ssoFlow{provider: "oidc", nonce: auth.RandomToken(24), verifier: oauth2.GenerateVerifier(), linkUserID: linkUserID,
		remember: linkUserID == 0 && r.URL.Query().Get("remember") == "1"}
	f.bindingHash = s.bindBrowser(w, s.cookieName("vet_oidc"), http.SameSiteLaxMode)
	state := auth.RandomToken(24)
	s.sso.put(state, f)
	http.Redirect(w, r, oc.AuthCodeURL(state, oidc.Nonce(f.nonce), oauth2.S256ChallengeOption(f.verifier)), http.StatusFound)
}

func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.OIDC.Enabled() {
		notFound(w)
		return
	}
	q := r.URL.Query()
	f := s.sso.take(q.Get("state"))
	if f == nil || f.provider != "oidc" || !s.checkBinding(w, r, s.cookieName("vet_oidc"), f.bindingHash) {
		s.audit(r, nil, "", "sso_fail", "oidc: invalid or expired state")
		s.ssoRedirectError(w, r, "Sign-in expired or was started in another browser. Try again.")
		return
	}
	if e := q.Get("error"); e != "" {
		s.audit(r, nil, "", "sso_fail", "oidc: provider error "+truncate(e, 60))
		s.ssoRedirectError(w, r, "The identity provider refused the sign-in.")
		return
	}
	oc, verifier, err := s.oidcClient(r.Context())
	if err != nil {
		s.ssoRedirectError(w, r, "The identity provider is unreachable. Try again later.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	tok, err := oc.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(f.verifier))
	if err != nil {
		s.log.Warn("OIDC code exchange failed", "err", err)
		s.ssoRedirectError(w, r, "Sign-in failed while talking to the identity provider.")
		return
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok {
		s.ssoRedirectError(w, r, "The identity provider returned no ID token.")
		return
	}
	idt, err := verifier.Verify(ctx, raw)
	if err != nil || !auth.EqualTokens(idt.Nonce, f.nonce) {
		s.audit(r, nil, "", "sso_fail", "oidc: ID token verification failed")
		s.ssoRedirectError(w, r, "The identity provider's response could not be verified.")
		return
	}
	var claims map[string]any
	if err := idt.Claims(&claims); err != nil {
		s.ssoRedirectError(w, r, "Could not read the identity provider's response.")
		return
	}
	username, _ := claims[s.cfg.OIDC.UsernameClaim].(string)
	email, _ := claims["email"].(string)
	if v, ok := claims["email_verified"].(bool); ok && !v {
		email = "" // don't trust unverified IdP emails for anything
	}
	s.finishSSO(w, r, "oidc", idt.Issuer, idt.Subject, username, email, f.linkUserID, f.remember, s.cfg.OIDC.SSOCommon)
}

// ---------- SAML ----------

// samlKeyPair loads the SP signing key/cert, generating a self-signed pair
// in <data>/saml/ on first use if none is configured.
func (s *Server) samlKeyPair() (*rsa.PrivateKey, *x509.Certificate, error) {
	keyPath, certPath := s.cfg.SAML.SPKeyFile, s.cfg.SAML.SPCertFile
	if keyPath == "" {
		dir := filepath.Join(s.cfg.DataDir, "saml")
		keyPath, certPath = filepath.Join(dir, "sp.key"), filepath.Join(dir, "sp.crt")
		if _, err := os.Stat(keyPath); errors.Is(err, os.ErrNotExist) {
			if err := generateSPKeyPair(dir, keyPath, certPath, s.cfg.BaseURL.Hostname()); err != nil {
				return nil, nil, err
			}
			s.log.Info("generated SAML service-provider key pair", "dir", dir)
		}
	}
	kb, err := os.ReadFile(keyPath) // #nosec G304 -- path comes from operator config or is validated/constructed server-side
	if err != nil {
		return nil, nil, err
	}
	cb, err := os.ReadFile(certPath) // #nosec G304 -- path comes from operator config or is validated/constructed server-side
	if err != nil {
		return nil, nil, err
	}
	kp, _ := pem.Decode(kb)
	cp, _ := pem.Decode(cb)
	if kp == nil || cp == nil {
		return nil, nil, errors.New("SP key or certificate is not PEM")
	}
	var key *rsa.PrivateKey
	if k, err := x509.ParsePKCS1PrivateKey(kp.Bytes); err == nil {
		key = k
	} else if k8, err := x509.ParsePKCS8PrivateKey(kp.Bytes); err == nil {
		rk, ok := k8.(*rsa.PrivateKey)
		if !ok {
			return nil, nil, errors.New("SP key must be RSA")
		}
		key = rk
	} else {
		return nil, nil, errors.New("cannot parse SP key")
	}
	cert, err := x509.ParseCertificate(cp.Bytes)
	if err != nil {
		return nil, nil, err
	}
	return key, cert, nil
}

func generateSPKeyPair(dir, keyPath, certPath, host string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		return err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0o600); err != nil {
		return err
	}
	return os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
}

func (s *Server) samlSP(ctx context.Context) (*saml.ServiceProvider, error) {
	st := s.sso
	st.samlMu.Lock()
	defer st.samlMu.Unlock()
	if st.sp != nil && time.Since(st.spFetchedAt) < 24*time.Hour {
		return st.sp, nil
	}
	key, cert, err := s.samlKeyPair()
	if err != nil {
		return nil, err
	}
	var md *saml.EntityDescriptor
	if s.cfg.SAML.IDPMetadataFile != "" {
		b, err := os.ReadFile(s.cfg.SAML.IDPMetadataFile)
		if err != nil {
			return nil, err
		}
		md, err = samlsp.ParseMetadata(b)
		if err != nil {
			return nil, fmt.Errorf("parse IdP metadata: %w", err)
		}
	} else {
		u, err := url.Parse(s.cfg.SAML.IDPMetadataURL)
		if err != nil {
			return nil, err
		}
		fctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		md, err = samlsp.FetchMetadata(fctx, &http.Client{Timeout: 15 * time.Second}, *u)
		if err != nil {
			if st.sp != nil {
				return st.sp, nil // keep using cached metadata if refresh fails
			}
			return nil, fmt.Errorf("fetch IdP metadata: %w", err)
		}
	}
	base := *s.cfg.BaseURL
	metaURL, acsURL := base, base
	metaURL.Path += "/api/auth/saml/metadata"
	acsURL.Path += "/api/auth/saml/acs"
	entityID := s.cfg.SAML.EntityID
	if entityID == "" {
		entityID = metaURL.String()
	}
	st.sp = &saml.ServiceProvider{
		EntityID:             entityID,
		Key:                  key,
		Certificate:          cert,
		MetadataURL:          metaURL,
		AcsURL:               acsURL,
		IDPMetadata:          md,
		AllowIDPInitiated:    false, // only flows we started (InResponseTo is checked)
		RejectSHA1Signatures: true,
		ReplayCache:          st.replay,
		SignatureMethod:      "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256",
		AuthnNameIDFormat:    saml.UnspecifiedNameIDFormat,
	}
	st.spFetchedAt = time.Now()
	return st.sp, nil
}

func (s *Server) handleSAMLMetadata(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.SAML.Enabled() {
		notFound(w)
		return
	}
	sp, err := s.samlSP(r.Context())
	if err != nil {
		s.log.Error("SAML metadata", "err", err)
		http.Error(w, "SAML is misconfigured; see server log", http.StatusServiceUnavailable)
		return
	}
	b, err := xml.MarshalIndent(sp.Metadata(), "", "  ")
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/samlmetadata+xml")
	_, _ = w.Write(b)
}

func (s *Server) handleSAMLLogin(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.SAML.Enabled() {
		notFound(w)
		return
	}
	if !s.ssoLimiter.Allow(httpx.ClientNetwork(r)) {
		s.ssoRedirectError(w, r, "Too many sign-in attempts. Wait a minute and try again.")
		return
	}
	linkUserID, ok := s.ssoLinkTarget(w, r)
	if !ok {
		return
	}
	sp, err := s.samlSP(r.Context())
	if err != nil {
		s.log.Error("SAML init", "err", err)
		s.ssoRedirectError(w, r, "Single sign-on is unavailable. Try again later.")
		return
	}
	req, err := sp.MakeAuthenticationRequest(sp.GetSSOBindingLocation(saml.HTTPRedirectBinding), saml.HTTPRedirectBinding, saml.HTTPPostBinding)
	if err != nil {
		s.log.Error("SAML authn request", "err", err)
		s.ssoRedirectError(w, r, "Single sign-on is unavailable.")
		return
	}
	f := &ssoFlow{provider: "saml", requestID: req.ID, linkUserID: linkUserID,
		remember: linkUserID == 0 && r.URL.Query().Get("remember") == "1"}
	// The IdP POSTs back cross-site, so this binding cookie must be
	// SameSite=None (Secure is enforced by config for SAML).
	f.bindingHash = s.bindBrowser(w, s.cookieName("vet_saml"), http.SameSiteNoneMode)
	relay := auth.RandomToken(24)
	s.sso.put(relay, f)
	u, err := req.Redirect(relay, sp)
	if err != nil {
		s.ssoRedirectError(w, r, "Single sign-on is unavailable.")
		return
	}
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (s *Server) handleSAMLACS(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.SAML.Enabled() {
		notFound(w)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil {
		s.ssoRedirectError(w, r, "Malformed sign-in response.")
		return
	}
	f := s.sso.take(r.PostForm.Get("RelayState"))
	if f == nil || f.provider != "saml" || !s.checkBinding(w, r, s.cookieName("vet_saml"), f.bindingHash) {
		s.audit(r, nil, "", "sso_fail", "saml: invalid or expired relay state")
		s.ssoRedirectError(w, r, "Sign-in expired or was started in another browser. Try again.")
		return
	}
	sp, err := s.samlSP(r.Context())
	if err != nil {
		s.ssoRedirectError(w, r, "Single sign-on is unavailable.")
		return
	}
	assertion, err := sp.ParseResponse(r, []string{f.requestID})
	if err != nil {
		detail := err.Error()
		var ie *saml.InvalidResponseError
		if errors.As(err, &ie) {
			detail = ie.PrivateErr.Error()
		}
		s.log.Warn("SAML response rejected", "err", detail)
		s.audit(r, nil, "", "sso_fail", "saml: "+truncate(detail, 200))
		s.ssoRedirectError(w, r, "The identity provider's response could not be verified.")
		return
	}
	if assertion.Subject == nil || assertion.Subject.NameID == nil || assertion.Subject.NameID.Value == "" {
		s.ssoRedirectError(w, r, "The identity provider sent no user identifier.")
		return
	}
	subject := assertion.Subject.NameID.Value
	username := subject
	if a := s.cfg.SAML.UsernameAttribute; a != "" {
		username = samlAttr(assertion, a)
	}
	email := ""
	if a := s.cfg.SAML.EmailAttribute; a != "" {
		email = samlAttr(assertion, a)
	}
	issuer := assertion.Issuer.Value
	s.finishSSO(w, r, "saml", issuer, subject, username, email, f.linkUserID, f.remember, s.cfg.SAML.SSOCommon)
}

func samlAttr(a *saml.Assertion, name string) string {
	for _, st := range a.AttributeStatements {
		for _, at := range st.Attributes {
			if at.Name == name || at.FriendlyName == name {
				for _, v := range at.Values {
					if v.Value != "" {
						return v.Value
					}
				}
			}
		}
	}
	return ""
}

// ---------- shared account mapping ----------

var usernameScrub = regexp.MustCompile(`[^A-Za-z0-9._@-]`)

// finishSSO maps an external identity to a local account and signs in.
//
// Mapping order: existing link -> explicit link from a signed-in session ->
// username match (only if LinkByUsername) -> auto-provision (only if
// AutoProvision). Otherwise the login is refused; by default an admin must
// create the account and the user links SSO from Settings.
func (s *Server) finishSSO(w http.ResponseWriter, r *http.Request, provider, issuer, subject, username, email string, linkUserID int64, remember bool, opt config.SSOCommon) {
	ctx := r.Context()
	now := s.unix()
	var user store.User
	ident, err := s.db.R.GetIdentity(ctx, store.GetIdentityParams{Provider: provider, Issuer: issuer, Subject: subject})
	switch {
	case err == nil:
		if linkUserID != 0 && ident.UserID != linkUserID {
			s.ssoRedirectError(w, r, "That identity is already linked to another account.")
			return
		}
		user, err = s.db.R.GetUserByID(ctx, ident.UserID)
	case linkUserID != 0:
		user, err = s.db.R.GetUserByID(ctx, linkUserID)
		if err == nil {
			err = s.db.W.CreateIdentity(ctx, store.CreateIdentityParams{UserID: user.ID, Provider: provider, Issuer: issuer, Subject: subject, CreatedAt: now})
		}
		if err == nil {
			s.audit(r, &user.ID, user.Username, "sso_linked", provider)
			http.Redirect(w, r, s.cfg.BasePath()+"/settings#sso_linked="+provider, http.StatusSeeOther)
			return
		}
	case opt.LinkByUsername && username != "":
		user, err = s.db.R.GetUserByUsername(ctx, username)
		if err == nil {
			err = s.usernameLinkAllowed(ctx, user, provider)
		}
		if err == nil {
			err = s.db.W.CreateIdentity(ctx, store.CreateIdentityParams{UserID: user.ID, Provider: provider, Issuer: issuer, Subject: subject, CreatedAt: now})
			if err == nil {
				s.audit(r, &user.ID, user.Username, "sso_linked", provider+" by username")
			}
		}
	case opt.AutoProvision:
		user, err = s.provisionSSOUser(ctx, provider, issuer, subject, username, email)
		if err == nil {
			s.audit(r, &user.ID, user.Username, "user_created", provider+" auto-provision")
		}
	default:
		s.audit(r, nil, username, "sso_fail", provider+": no linked account")
		s.ssoRedirectError(w, r, "No account is linked to this identity. Ask your administrator to create one, then link single sign-on from Settings.")
		return
	}
	if err != nil {
		s.log.Warn("SSO account mapping failed", "provider", provider, "err", err)
		s.audit(r, nil, username, "sso_fail", provider+": account mapping failed")
		s.ssoRedirectError(w, r, "No usable account for this identity. Contact your administrator.")
		return
	}
	if user.DisabledAt != nil {
		s.audit(r, &user.ID, user.Username, "login_fail", provider+": account disabled")
		s.ssoRedirectError(w, r, "This account is disabled.")
		return
	}
	// Local MFA still applies if the user enabled it.
	if user.MfaMethod != "none" {
		rec := httptestRecorder{header: http.Header{}}
		s.completeFirstFactor(&rec, r, user, provider, remember)
		for k, v := range rec.header {
			if k == "Set-Cookie" {
				w.Header()[k] = v
			}
		}
		frag := "mfa=" + url.QueryEscape(rec.mfa) + "&challenge=" + url.QueryEscape(rec.challenge)
		if rec.hint != "" {
			frag += "&hint=" + url.QueryEscape(rec.hint)
		}
		if rec.challenge == "" {
			s.ssoRedirectError(w, r, "Could not start the second sign-in step.")
			return
		}
		http.Redirect(w, r, s.cfg.BasePath()+"/login#"+frag, http.StatusSeeOther)
		return
	}
	if err := s.startSession(w, r, user, provider, remember); err != nil {
		s.ssoRedirectError(w, r, "Could not start a session.")
		return
	}
	s.audit(r, &user.ID, user.Username, "login_ok", provider)
	http.Redirect(w, r, s.cfg.BasePath()+"/", http.StatusSeeOther)
}

// usernameLinkAllowed limits automatic linking by username. The username
// comes from the identity provider, and in many IdPs users (or whoever can
// create IdP accounts) can choose it, so a match proves little. Admin
// accounts are never linked this way: an IdP account named like the admin
// would otherwise sign in as the admin. Nor is a second identity from the
// same provider added to an account that is already linked.
func (s *Server) usernameLinkAllowed(ctx context.Context, u store.User, provider string) error {
	if u.Role == RoleAdmin {
		return errors.New("link by username refused: target is an admin account (link it from Settings instead)")
	}
	ids, err := s.db.R.ListUserIdentities(ctx, u.ID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if id.Provider == provider {
			return errors.New("link by username refused: account already linked to another identity from this provider")
		}
	}
	return nil
}

// sameOriginNavigation reports whether a top-level GET navigation came from
// this app's own pages. Browsers send Sec-Fetch-Site on navigations; older
// ones fall back to Referer, which Referrer-Policy: same-origin keeps for
// same-origin links only.
func (s *Server) sameOriginNavigation(r *http.Request) bool {
	if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "" {
		return sfs == "same-origin"
	}
	if ref := r.Header.Get("Referer"); ref != "" {
		u, err := url.Parse(ref)
		return err == nil && u.Scheme+"://"+u.Host == s.cfg.Origin()
	}
	return false
}

func (s *Server) provisionSSOUser(ctx context.Context, provider, issuer, subject, username, email string) (store.User, error) {
	base := usernameScrub.ReplaceAllString(username, "")
	if len(base) < 3 {
		h := sha256.Sum256([]byte(issuer + "|" + subject))
		base = provider + "-" + base64.RawURLEncoding.EncodeToString(h[:6])
	}
	if len(base) > 56 {
		base = base[:56]
	}
	if email != "" && !mail.ValidAddress(email) {
		email = ""
	}
	if email != "" {
		if _, err := s.db.R.GetUserByEmail(ctx, &email); err == nil {
			email = "" // already used by another account
		}
	}
	name := base
	for i := 2; i < 50; i++ {
		if _, err := s.db.R.GetUserByUsername(ctx, name); err != nil {
			break
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
	u, err := s.CreateUser(ctx, name, "", email, RoleUser)
	if err != nil {
		return u, err
	}
	err = s.db.W.CreateIdentity(ctx, store.CreateIdentityParams{UserID: u.ID, Provider: provider, Issuer: issuer, Subject: subject, CreatedAt: s.unix()})
	return u, err
}

// httptestRecorder captures completeFirstFactor's JSON so the SSO redirect
// can carry the MFA challenge to the login page.
type httptestRecorder struct {
	header               http.Header
	status               int
	mfa, challenge, hint string
}

func (h *httptestRecorder) Header() http.Header { return h.header }
func (h *httptestRecorder) WriteHeader(c int)   { h.status = c }
func (h *httptestRecorder) Write(b []byte) (int, error) {
	var lr loginResponse
	if err := jsonUnmarshal(b, &lr); err == nil {
		h.mfa, h.challenge, h.hint = lr.MFARequired, lr.ChallengeID, lr.EmailHint
	}
	return len(b), nil
}

// handleListIdentities / handleUnlinkIdentity let users manage SSO links.
func (s *Server) handleListIdentities(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.R.ListUserIdentities(r.Context(), uid(r))
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	type ident struct {
		ID        int64  `json:"id"`
		Provider  string `json:"provider"`
		Subject   string `json:"subject"`
		CreatedAt int64  `json:"created_at"`
	}
	out := make([]ident, len(rows))
	for i, x := range rows {
		out[i] = ident{x.ID, x.Provider, x.Subject, x.CreatedAt}
	}
	writeJSON(w, out)
}

func (s *Server) handleUnlinkIdentity(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	if r.ContentLength != 0 {
		if err := httpx.Decode(w, r, &in); err != nil {
			badRequest(w, err.Error())
			return
		}
	}
	if !s.reauth(w, r, in.Password, "password") {
		return
	}
	p := principal(r)
	if p.User.PasswordHash == auth.NoPassword {
		rows, _ := s.db.R.ListUserIdentities(r.Context(), p.User.ID)
		if len(rows) <= 1 {
			badRequest(w, "set a password before removing your only sign-in method")
			return
		}
	}
	n, err := s.db.W.DeleteUserIdentity(r.Context(), store.DeleteUserIdentityParams{ID: id, UserID: p.User.ID})
	if err != nil || n == 0 {
		notFound(w)
		return
	}
	s.audit(r, &p.User.ID, p.User.Username, "sso_unlinked", "")
	w.WriteHeader(http.StatusNoContent)
}

var _ = strings.TrimSpace
