package app

import (
	"context"
	"net/http"
	"slices"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
)

// Per-user choice of email and push for each kind of alert. Security mail
// (sign-in codes, address verification, new devices) is not listed here and
// can't be turned off. Scheduled reports are set up one by one on their own.
const (
	alertService  = "service"
	alertDocument = "document"
	alertWarranty = "warranty"
	alertBackup   = "backup" // admins only
	// alertEconomy is stored on the user, not in notification_prefs.
	alertEconomy = "economy"
)

type alertChannels struct {
	Email bool `json:"email"`
	Push  bool `json:"push"`
}

// notificationPrefs returns the channels for every kind of alert. Without a
// saved row, reminder emails follow the account's email switch and push is on;
// backup failures are emailed but not pushed.
func (s *Server) notificationPrefs(ctx context.Context, u store.User) (map[string]alertChannels, error) {
	email := u.NotifyEmail == 1
	out := map[string]alertChannels{
		alertService:  {Email: email, Push: true},
		alertDocument: {Email: email, Push: true},
		alertWarranty: {Email: email, Push: true},
		alertBackup:   {Email: true},
		alertEconomy:  {Email: email, Push: u.EconomyAlertPush == 1},
	}
	if u.EconomyAlertEmail != nil {
		out[alertEconomy] = alertChannels{Email: *u.EconomyAlertEmail == 1, Push: u.EconomyAlertPush == 1}
	}
	rows, err := s.db.R.ListNotificationPrefs(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.Kind] = alertChannels{Email: r.Email == 1, Push: r.Push == 1}
	}
	return out, nil
}

// alertKinds lists the kinds a user can set.
func alertKinds(u store.User) []string {
	k := []string{alertService, alertDocument, alertWarranty, alertEconomy}
	if u.Role == "admin" {
		k = append(k, alertBackup)
	}
	return k
}

type notificationsDTO struct {
	Alerts     map[string]alertChannels `json:"alerts"`
	EmailReady bool                     `json:"email_ready"` // the server can email this account
	PushCount  int                      `json:"push_devices"`
	// BackupEmailOn is the system-wide backup alert switch (admins only).
	BackupEmailOn bool         `json:"backup_email_on"`
	Economy       dropSettings `json:"economy"`
}

func (s *Server) notificationsFor(ctx context.Context, u store.User) (notificationsDTO, error) {
	all, err := s.notificationPrefs(ctx, u)
	if err != nil {
		return notificationsDTO{}, err
	}
	subs, err := s.db.R.ListUserPush(ctx, u.ID)
	if err != nil {
		return notificationsDTO{}, err
	}
	out := notificationsDTO{Alerts: map[string]alertChannels{}, PushCount: len(subs),
		Economy:    dropSettings{Enabled: u.EconomyAlert == 1, Percent: u.EconomyAlertPct},
		EmailReady: s.emailConfigured(ctx) && u.Email != nil && u.EmailVerifiedAt != nil}
	for _, k := range alertKinds(u) {
		out.Alerts[k] = all[k]
	}
	if u.Role == "admin" {
		b, _ := s.backupSettings(ctx)
		out.BackupEmailOn = b.AlertEmail
	}
	return out, nil
}

func (s *Server) handleGetNotifications(w http.ResponseWriter, r *http.Request) {
	out, err := s.notificationsFor(r.Context(), principal(r).User)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

// dropSettings is the switch and threshold of the fuel economy drop alert.
type dropSettings struct {
	Enabled bool  `json:"enabled"`
	Percent int64 `json:"percent"`
}

// handlePutNotifications saves what it is given and leaves the rest.
func (s *Server) handlePutNotifications(w http.ResponseWriter, r *http.Request) {
	u := principal(r).User
	var in struct {
		Alerts  map[string]alertChannels `json:"alerts"`
		Economy *dropSettings            `json:"economy"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	allowed := alertKinds(u)
	for k := range in.Alerts {
		if !slices.Contains(allowed, k) {
			badRequest(w, "unknown kind of alert")
			return
		}
	}
	if e := in.Economy; e != nil && (e.Percent < 5 || e.Percent > 50) {
		httpx.FieldErrors(w, map[string]string{"percent": "must be between 5 and 50"})
		return
	}
	err := s.db.Tx(r.Context(), func(q *store.Queries) error {
		if e := in.Economy; e != nil {
			if err := q.SetEconomyAlertSettings(r.Context(), store.SetEconomyAlertSettingsParams{
				EconomyAlert: b2i(e.Enabled), EconomyAlertPct: e.Percent, Now: s.unix(), ID: u.ID}); err != nil {
				return err
			}
		}
		for k, c := range in.Alerts {
			if k == alertEconomy {
				email := b2i(c.Email)
				if err := q.SetEconomyAlertChannels(r.Context(), store.SetEconomyAlertChannelsParams{
					EconomyAlertEmail: &email, EconomyAlertPush: b2i(c.Push), Now: s.unix(), ID: u.ID}); err != nil {
					return err
				}
				continue
			}
			if err := q.UpsertNotificationPref(r.Context(), store.UpsertNotificationPrefParams{
				UserID: u.ID, Kind: k, Email: b2i(c.Email), Push: b2i(c.Push)}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	// Read the account again: the alert's settings live on it.
	fresh, err := s.db.R.GetUserByID(r.Context(), u.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	out, err := s.notificationsFor(r.Context(), fresh)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}
