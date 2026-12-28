package app

// The signed-in side of app sign-in: the permission page's data and decision,
// and the list of connected apps.

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/Drivestead/drivestead/internal/auth"
	"github.com/Drivestead/drivestead/internal/brand"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
)

const (
	consentConfirmLife = 2 * time.Minute
	gonePendingMessage = "this request expired; start again from the app"
)

// consentKey ties a passkey confirmation to one session and one request.
func consentKey(sessionHash []byte, request string) []byte {
	return append(append(slices.Clone(sessionHash), 0), request...)
}

// pendingFor loads a waiting request and its app, writing the error if it is
// gone.
func (s *Server) pendingFor(w http.ResponseWriter, r *http.Request, id string) (pendingAuth, store.OauthClient, *url.URL, bool) {
	var none store.OauthClient
	on, err := s.appSigninEnabled(r.Context())
	if err != nil {
		s.dbErr(w, r, err)
		return pendingAuth{}, none, nil, false
	}
	p, ok := s.oauth.get(id, s.now(), false)
	if !on || !ok {
		httpx.Error(w, http.StatusNotFound, gonePendingMessage)
		return pendingAuth{}, none, nil, false
	}
	client, uris, err := s.oauthClient(r.Context(), p.clientID)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.Error(w, http.StatusNotFound, gonePendingMessage)
		return pendingAuth{}, none, nil, false
	}
	if err != nil {
		s.dbErr(w, r, err)
		return pendingAuth{}, none, nil, false
	}
	u, ok := redirectAllowed(uris, p.redirectURI)
	if !ok {
		httpx.Error(w, http.StatusNotFound, gonePendingMessage)
		return pendingAuth{}, none, nil, false
	}
	return p, client, u, true
}

// handleGetConsent describes a waiting request to the permission page.
func (s *Server) handleGetConsent(w http.ResponseWriter, r *http.Request) {
	_, client, u, ok := s.pendingFor(w, r, r.URL.Query().Get("request"))
	if !ok {
		return
	}
	p := principal(r)
	out := map[string]any{
		"app_name":      client.Name,
		"redirect_host": u.Host,
		"local":         isLoopbackHost(u.Hostname()),
		"username":      p.User.Username,
		"need_password": p.User.PasswordHash != auth.NoPassword,
		"passkey":       false,
	}
	if s.passkeyAllowed(p.User) {
		rows, err := s.db.R.ListUserPasskeys(r.Context(), p.User.ID)
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		out["passkey"] = len(rows) > 0
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, out)
}

// answer is the address that tells the app the outcome.
func (s *Server) answer(u *url.URL, state string, params map[string]string) string {
	q := u.Query()
	for k, v := range params {
		q.Set(k, v)
	}
	if state != "" {
		q.Set("state", state)
	}
	q.Set("iss", s.issuer()) // RFC 9207
	out := url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawPath: u.RawPath, RawQuery: q.Encode()}
	return out.String()
}

// handlePostConsent records the user's answer. Allowing takes a password (or
// a passkey confirmed just before), every time.
func (s *Server) handlePostConsent(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Request  string `json:"request"`
		Allow    bool   `json:"allow"`
		Password string `json:"password"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	pending, client, u, ok := s.pendingFor(w, r, in.Request)
	if !ok {
		return
	}
	p := principal(r)
	if !in.Allow {
		if _, ok := s.oauth.get(in.Request, s.now(), true); !ok {
			httpx.Error(w, http.StatusNotFound, gonePendingMessage)
			return
		}
		writeJSON(w, map[string]string{"redirect": s.answer(u, pending.state, map[string]string{"error": "access_denied"})})
		return
	}
	if !s.oauth.consent.take(consentKey(p.Session.TokenHash, in.Request), s.now()) && !s.reauth(w, r, in.Password, "password") {
		return
	}
	n, err := s.db.R.CountUserOAuthGrants(r.Context(), p.User.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n >= oauthMaxUserApps {
		httpx.Error(w, http.StatusConflict, "you have too many connected apps; disconnect one first")
		return
	}
	// One decision per request, even if two arrive at once.
	if _, ok := s.oauth.get(in.Request, s.now(), true); !ok {
		httpx.Error(w, http.StatusNotFound, gonePendingMessage)
		return
	}
	code := auth.RandomToken(32)
	now := s.now()
	ctx := r.Context()
	ended := false
	err = s.db.Tx(ctx, func(q *store.Queries) error {
		// The password check takes a moment. A password change or sign-out
		// that finished meanwhile must win.
		live, err := q.GetSessionWithUser(ctx, p.Session.TokenHash)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && live.User.DisabledAt != nil) {
			ended = true
			return nil
		}
		if err != nil {
			return err
		}
		grant, err := q.CreateOAuthGrant(ctx, store.CreateOAuthGrantParams{UserID: p.User.ID, ClientID: client.ID,
			RedirectHost: u.Hostname(), CreatedAt: now.Unix(), ExpiresAt: now.Add(oauthGrantLife).Unix()})
		if err != nil {
			return err
		}
		at := now.Unix()
		if err := q.ApproveOAuthClient(ctx, store.ApproveOAuthClientParams{Now: &at, ID: client.ID}); err != nil {
			return err
		}
		return q.CreateOAuthCode(ctx, store.CreateOAuthCodeParams{Hash: oauthHash(code), GrantID: grant,
			RedirectUri: pending.redirectURI, Challenge: pending.challenge, ExpiresAt: now.Add(oauthCodeLife).Unix()})
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if ended {
		httpx.Error(w, http.StatusUnauthorized, "you were signed out; sign in and start again from the app")
		return
	}
	s.audit(r, &p.User.ID, p.User.Username, "app_connected", fmt.Sprintf("%q at %s", client.Name, u.Hostname()))
	s.securityEmail(ctx, p.User, "An app was connected to your "+brand.Name+" account",
		fmt.Sprintf("An app calling itself %q, answering at %s, can now read your records.\n\n%s\nIf this wasn't you, disconnect it in Settings > Security and change your password.\n",
			client.Name, u.Hostname(), s.requestOrigin(r)))
	writeJSON(w, map[string]string{"redirect": s.answer(u, pending.state, map[string]string{"code": code})})
}

type connectedApp struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Host       string `json:"host"`
	Local      bool   `json:"local"`
	Username   string `json:"username"`
	CreatedAt  int64  `json:"created_at"`
	LastUsedAt *int64 `json:"last_used_at"`
}

func (s *Server) listApps(w http.ResponseWriter, r *http.Request, all bool) {
	allUsers := 0
	if all {
		allUsers = 1
	}
	rows, err := s.db.R.ListOAuthGrants(r.Context(), store.ListOAuthGrantsParams{AllUsers: allUsers, UserID: uid(r)})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	out := make([]connectedApp, 0, len(rows))
	for _, x := range rows {
		if x.ExpiresAt > s.unix() {
			out = append(out, connectedApp{x.ID, x.Name, x.RedirectHost, isLoopbackHost(x.RedirectHost), x.Username, x.CreatedAt, x.LastUsedAt})
		}
	}
	writeJSON(w, out)
}

func (s *Server) handleListApps(w http.ResponseWriter, r *http.Request)      { s.listApps(w, r, false) }
func (s *Server) handleAdminListApps(w http.ResponseWriter, r *http.Request) { s.listApps(w, r, true) }

// handleDisconnectApp ends one of the caller's own approvals.
func (s *Server) handleDisconnectApp(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	n, err := s.db.W.DeleteUserOAuthGrant(r.Context(), store.DeleteUserOAuthGrantParams{ID: id, UserID: uid(r)})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n == 0 {
		notFound(w)
		return
	}
	actor := principal(r).User
	s.audit(r, &actor.ID, actor.Username, "app_disconnected", fmt.Sprintf("app %d", id))
	w.WriteHeader(http.StatusNoContent)
}

// handleAdminDisconnectApp ends anyone's approval. It only reduces access, so
// it needs no step-up.
func (s *Server) handleAdminDisconnectApp(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	if err := s.db.W.DeleteOAuthGrant(r.Context(), id); err != nil {
		s.dbErr(w, r, err)
		return
	}
	actor := principal(r).User
	s.audit(r, &actor.ID, actor.Username, "app_disconnected", fmt.Sprintf("app %d, by an admin", id))
	w.WriteHeader(http.StatusNoContent)
}
