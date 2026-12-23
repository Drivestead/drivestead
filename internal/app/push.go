package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/Drivestead/drivestead/internal/brand"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/push"
)

// Web push notifications. Each browser turns them on for itself; the server
// only ever posts to the known push services (see internal/push).
//
// Lifetime: signing out ends that browser's notifications; "sign out other
// devices", password and MFA changes end everyone else's; forgetting a
// trusted device ends its own; admin disable and resets end all of them; a
// restore keeps only those still present in the replaced database.

const (
	settingPushKeys    = "push_vapid" // sealed VAPID key pair
	maxPushPerUser     = 10
	pushSecretsPurpose = "push"
)

type pushState struct {
	mu     sync.Mutex // key generation
	sender *push.Sender
}

// vapidKeys returns the server's key pair, creating it on first use.
func (s *Server) vapidKeys(ctx context.Context) (push.Keys, error) {
	s.push.mu.Lock()
	defer s.push.mu.Unlock()
	var keys push.Keys
	raw, err := s.db.R.GetSystemSetting(ctx, settingPushKeys)
	switch {
	case err == nil:
		plain, err := s.box.Open(pushSecretsPurpose, raw)
		if err != nil {
			return keys, err
		}
		return keys, json.Unmarshal([]byte(plain), &keys)
	case !errors.Is(err, sql.ErrNoRows):
		return keys, err
	}
	if keys, err = push.NewKeys(); err != nil {
		return keys, err
	}
	b, err := json.Marshal(keys)
	if err != nil {
		return keys, err
	}
	sealed, err := s.box.Seal(pushSecretsPurpose, string(b))
	if err != nil {
		return keys, err
	}
	return keys, s.db.W.SetSystemSetting(ctx, store.SetSystemSettingParams{Key: settingPushKeys, Value: sealed, UpdatedAt: s.unix()})
}

// sendPush delivers msg to each subscription and returns how many the push
// services accepted. Dead subscriptions are removed.
func (s *Server) sendPush(ctx context.Context, subs []store.PushSubscription, msg push.Message) int {
	if len(subs) == 0 {
		return 0
	}
	keys, err := s.vapidKeys(ctx)
	if err != nil {
		s.log.Error("push keys", "err", err)
		return 0
	}
	sent := 0
	for _, p := range subs {
		if ctx.Err() != nil {
			break
		}
		err := s.push.sender.Send(ctx, keys, s.cfg.BaseURL.String(),
			push.Subscription{Endpoint: p.Endpoint, P256dh: p.P256dh, Auth: p.Auth}, msg)
		switch {
		case err == nil:
			sent++
			now := s.unix()
			_ = s.db.W.PushSucceeded(ctx, store.PushSucceededParams{Now: &now, ID: p.ID})
		case errors.Is(err, push.ErrGone):
			_ = s.db.W.DeletePush(ctx, p.ID)
			s.log.Info("push subscription expired; removed", "user_id", p.UserID)
		default:
			s.log.Warn("push send", "user_id", p.UserID, "err", err)
		}
	}
	return sent
}

type pushDTO struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Current       bool   `json:"current"` // confirmed by this session
	CreatedAt     int64  `json:"created_at"`
	LastSuccessAt *int64 `json:"last_success_at"`
}

func (s *Server) handlePushStatus(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	keys, err := s.vapidKeys(r.Context())
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	rows, err := s.db.R.ListUserPush(r.Context(), p.User.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	out := make([]pushDTO, len(rows))
	for i, x := range rows {
		out[i] = pushDTO{ID: x.ID, Name: x.Name, CreatedAt: x.CreatedAt, LastSuccessAt: x.LastSuccessAt,
			Current: string(x.SessionHash) == string(p.Session.TokenHash)}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"public_key": keys.Public, "subscriptions": out})
}

// pushIn is what PushSubscription.toJSON() gives in a browser.
type pushIn struct {
	Endpoint string `json:"endpoint"`
	// Sent by browsers, usually as null. Accepted and ignored: a dead
	// subscription is removed when the push service says it is gone.
	ExpirationTime *float64 `json:"expirationTime"`
	Keys           struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

func (s *Server) handlePushSubscribe(w http.ResponseWriter, r *http.Request) {
	var in pushIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := push.ValidEndpoint(in.Endpoint); err != nil {
		httpx.Error(w, http.StatusUnprocessableEntity, "this browser's push service isn't supported")
		return
	}
	if err := push.ValidKeys(in.Keys.P256dh, in.Keys.Auth); err != nil {
		badRequest(w, err.Error())
		return
	}
	p := principal(r)
	name := deviceNameFromUA(truncate(r.UserAgent(), 300))
	var id int64
	err := s.db.Tx(r.Context(), func(q *store.Queries) error {
		// One row per browser: whoever turned it on last owns it.
		if err := q.DeletePushByEndpoint(r.Context(), in.Endpoint); err != nil {
			return err
		}
		var err error
		id, err = q.CreatePushSubscription(r.Context(), store.CreatePushSubscriptionParams{
			UserID: p.User.ID, Endpoint: in.Endpoint, P256dh: in.Keys.P256dh, Auth: in.Keys.Auth, Name: name,
			SessionHash: p.Session.TokenHash, DeviceID: p.Session.DeviceID, Now: s.unix(),
		})
		if err != nil {
			return err
		}
		return q.PruneUserPush(r.Context(), store.PruneUserPushParams{UserID: p.User.ID, Keep: maxPushPerUser})
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.audit(r, &p.User.ID, p.User.Username, "push_enabled", name)
	httpx.JSON(w, http.StatusCreated, map[string]int64{"id": id})
}

// handlePushConfirm ties an existing subscription to the caller's current
// session. The app calls it when it loads.
func (s *Server) handlePushConfirm(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Endpoint string `json:"endpoint"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	p := principal(r)
	n, err := s.db.W.ConfirmPush(r.Context(), store.ConfirmPushParams{
		SessionHash: p.Session.TokenHash, DeviceID: p.Session.DeviceID, Endpoint: in.Endpoint, UserID: p.User.ID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]bool{"registered": n > 0})
}

func (s *Server) handlePushDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	p := principal(r)
	n, err := s.db.W.DeleteUserPushByID(r.Context(), store.DeleteUserPushByIDParams{ID: id, UserID: p.User.ID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n == 0 {
		notFound(w)
		return
	}
	s.audit(r, &p.User.ID, p.User.Username, "push_removed", "")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePushTest(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	p := principal(r)
	if !s.sensitiveLimiter.Allow("push:" + fmtInt(p.User.ID)) {
		httpx.Error(w, http.StatusTooManyRequests, "too many test notifications; wait a minute")
		return
	}
	sub, err := s.db.R.GetUserPush(r.Context(), store.GetUserPushParams{ID: id, UserID: p.User.ID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if s.sendPush(ctx, []store.PushSubscription{sub}, push.Message{
		Title: brand.Name, Body: "Notifications are working on this device.", Path: "settings", Tag: "test",
	}) == 0 {
		// Deliberately vague: the server's network answers aren't the caller's business.
		httpx.Error(w, http.StatusBadGateway, "the push service didn't accept it. If this device was reset, turn notifications off and on again; otherwise ask your administrator to check the server's push connection")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
