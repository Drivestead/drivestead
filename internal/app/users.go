package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/auth"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/mail"
	"github.com/Drivestead/drivestead/internal/units"
)

// --- per-user preferences ---

type prefsIn struct {
	DistanceUnit            string  `json:"distance_unit"`
	VolumeUnit              string  `json:"volume_unit"`
	EconomyUnit             string  `json:"economy_unit"`
	Currency                string  `json:"currency"`
	Timezone                string  `json:"timezone"`
	FuelTracking            string  `json:"fuel_tracking"`
	ReminderLeadDistance    int64   `json:"reminder_lead_distance"`
	ReminderLeadDays        int64   `json:"reminder_lead_days"`
	ReminderOverdueDistance int64   `json:"reminder_overdue_distance"`
	ReminderOverdueDays     int64   `json:"reminder_overdue_days"`
	NotifyEmail             bool    `json:"notify_email"`
	HideArchived            *bool   `json:"hide_archived"` // left out: unchanged
	HomeVehicles            *string `json:"home_vehicles"` // left out: unchanged
	Accent                  *string `json:"accent"`        // left out: unchanged
}

func (s *Server) handlePutPrefs(w http.ResponseWriter, r *http.Request) {
	var in prefsIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	f := map[string]string{}
	if !units.ValidDistance(in.DistanceUnit) {
		f["distance_unit"] = "must be mi or km"
	}
	if !units.ValidVolume(in.VolumeUnit) {
		f["volume_unit"] = "must be gal_us or l"
	}
	if !units.ValidEconomy(in.EconomyUnit) {
		f["economy_unit"] = "must be mpg_us, l_100km or km_l"
	}
	in.Currency = strings.ToUpper(strings.TrimSpace(in.Currency))
	if len(in.Currency) != 3 || strings.Trim(in.Currency, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
		f["currency"] = "use a 3-letter ISO code such as USD"
	}
	if _, err := time.LoadLocation(in.Timezone); err != nil || in.Timezone == "" || len(in.Timezone) > 64 {
		f["timezone"] = "unknown time zone"
	}
	if in.FuelTracking != "odometer" && in.FuelTracking != "trip" {
		f["fuel_tracking"] = "must be odometer or trip"
	}
	homeVehicles := principal(r).User.HomeVehicles
	if in.HomeVehicles != nil {
		homeVehicles = *in.HomeVehicles
		if !slices.Contains([]string{"road", "bars", "photos", "table"}, homeVehicles) {
			f["home_vehicles"] = "must be road, bars, photos or table"
		}
	}
	accent := principal(r).User.Accent
	if in.Accent != nil {
		accent = *in.Accent
		if !slices.Contains([]string{"ink", "blue", "teal", "indigo", "purple", "magenta"}, accent) {
			f["accent"] = "must be ink, blue, teal, indigo, purple or magenta"
		}
	}
	for k, v := range map[string]int64{
		"reminder_lead_distance": in.ReminderLeadDistance, "reminder_lead_days": in.ReminderLeadDays,
		"reminder_overdue_distance": in.ReminderOverdueDistance, "reminder_overdue_days": in.ReminderOverdueDays,
	} {
		if v < 0 || v > 1_000_000 {
			f[k] = "must be between 0 and 1,000,000"
		}
	}
	if len(f) > 0 {
		httpx.FieldErrors(w, f)
		return
	}
	notify := int64(0)
	if in.NotifyEmail {
		notify = 1
	}
	hideArchived := principal(r).User.HideArchived
	if in.HideArchived != nil {
		hideArchived = b2i(*in.HideArchived)
	}
	u, err := s.db.W.UpdateUserSettings(r.Context(), store.UpdateUserSettingsParams{
		DistanceUnit: in.DistanceUnit, VolumeUnit: in.VolumeUnit, EconomyUnit: in.EconomyUnit,
		Currency: in.Currency, Timezone: in.Timezone, FuelTracking: in.FuelTracking,
		ReminderLeadDistance: in.ReminderLeadDistance, ReminderLeadDays: in.ReminderLeadDays,
		ReminderOverdueDistance: in.ReminderOverdueDistance, ReminderOverdueDays: in.ReminderOverdueDays,
		NotifyEmail: notify, HideArchived: hideArchived, HomeVehicles: homeVehicles, Accent: accent, Now: s.unix(), ID: uid(r),
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	// The older single email switch still works for the reminder kinds.
	if u.NotifyEmail != principal(r).User.NotifyEmail {
		if err := s.db.W.SetAllNotificationEmail(r.Context(), store.SetAllNotificationEmailParams{Email: u.NotifyEmail, UserID: u.ID}); err != nil {
			s.dbErr(w, r, err)
			return
		}
	}
	if u.Timezone != principal(r).User.Timezone {
		s.rescheduleUserReports(r.Context(), u) // send times follow the new time zone
	}
	httpx.JSON(w, http.StatusOK, toUserDTO(u))
}

// --- admin: user management ---

func (s *Server) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.R.ListUsers(r.Context())
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	summaries, err := s.vehicleAccessSummaries(r)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	out := make([]userDTO, len(rows))
	for i, u := range rows {
		out[i] = toUserDTO(u)
		sum, ok := summaries[u.ID]
		if !ok {
			sum = vehicleAccessSummary{Mode: accessModeOwn}
		}
		out[i].VehicleAccess = &sum
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (s *Server) handleAdminCreateUser(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Email    string `json:"email"`
		Role     string `json:"role"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if !s.requireStepUp(w, r) {
		return
	}
	f := map[string]string{}
	if !validUsername(in.Username) {
		f["username"] = "3-64 characters: letters, digits, . _ @ -"
	}
	if in.Role != RoleAdmin && in.Role != RoleUser {
		f["role"] = "must be admin or user"
	}
	if err := auth.ValidatePassword(in.Password, in.Username); err != nil {
		f["password"] = err.Error()
	}
	email := strings.TrimSpace(in.Email)
	if email != "" && !mail.ValidAddress(email) {
		f["email"] = "enter a valid email address"
	}
	if len(f) > 0 {
		httpx.FieldErrors(w, f)
		return
	}
	u, err := s.CreateUser(r.Context(), in.Username, in.Password, email, in.Role)
	if err != nil {
		if isConstraint(err, "UNIQUE") {
			httpx.FieldErrors(w, map[string]string{"username": "username or email already in use"})
			return
		}
		s.dbErr(w, r, err)
		return
	}
	actor := principal(r).User
	s.audit(r, &u.ID, u.Username, "user_created", "by "+actor.Username+" role="+u.Role)
	httpx.JSON(w, http.StatusCreated, toUserDTO(u))
}

func (s *Server) handleAdminUpdateUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	var in struct {
		Role     *string `json:"role"`
		Disabled *bool   `json:"disabled"`
		Password *string `json:"password"`  // admin reset
		ResetMFA bool    `json:"reset_mfa"` // remove a lost second factor
		Email    *string `json:"email"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	// Disabling an account reduces access and stays instant (incident
	// response). Everything else, including re-enabling, needs a step-up.
	onlyDisabling := in.Disabled != nil && *in.Disabled && in.Role == nil && in.Password == nil && !in.ResetMFA && in.Email == nil
	if !onlyDisabling && !s.requireStepUp(w, r) {
		return
	}
	actor := principal(r).User
	target, err := s.db.R.GetUserByID(r.Context(), id)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	ctx := r.Context()
	now := s.unix()
	// Validate everything before writing anything, so a bad field can't
	// leave the account half-updated (e.g. role changed, password not).
	fields := map[string]string{}
	if in.Role != nil && *in.Role != RoleAdmin && *in.Role != RoleUser {
		fields["role"] = "must be admin or user"
	}
	if in.Password != nil {
		if err := auth.ValidatePassword(*in.Password, target.Username); err != nil {
			fields["password"] = err.Error()
		}
	}
	if in.Email != nil {
		if e := strings.TrimSpace(*in.Email); e != "" && !mail.ValidAddress(e) {
			fields["email"] = "enter a valid email address"
		}
	}
	if len(fields) > 0 {
		httpx.FieldErrors(w, fields)
		return
	}
	// Guard against locking everyone out.
	demoting := (in.Role != nil && *in.Role != RoleAdmin) || (in.Disabled != nil && *in.Disabled)
	if demoting && target.Role == RoleAdmin && target.DisabledAt == nil {
		n, err := s.db.R.CountActiveAdmins(ctx)
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		if n <= 1 {
			lastAdminError(w)
			return
		}
	}
	// The writes below repeat the last-admin check inside the statement, so
	// a concurrent request can't slip past the count above.
	if in.Role != nil {
		n, err := s.db.W.SetUserRole(ctx, store.SetUserRoleParams{Role: *in.Role, Now: now, ID: id})
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		if n == 0 {
			lastAdminError(w)
			return
		}
		s.audit(r, &id, target.Username, "role_change", *in.Role+" by "+actor.Username)
	}
	if in.Disabled != nil {
		var at *int64
		if *in.Disabled {
			at = &now
		}
		n, err := s.db.W.SetUserDisabled(ctx, store.SetUserDisabledParams{DisabledAt: at, Now: now, ID: id})
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		if n == 0 {
			lastAdminError(w)
			return
		}
		if *in.Disabled {
			err := s.signOutEverywhere(ctx, id)
			s.audit(r, &id, target.Username, "user_disabled", "by "+actor.Username)
			if err != nil {
				s.dbErr(w, r, err)
				return
			}
		} else {
			s.audit(r, &id, target.Username, "user_enabled", "by "+actor.Username)
		}
	}
	if in.Password != nil {
		h, err := auth.HashPassword(ctx, *in.Password)
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		if err := s.db.W.UpdateUserPassword(ctx, store.UpdateUserPasswordParams{PasswordHash: h, Now: now, ID: id}); err != nil {
			s.dbErr(w, r, err)
			return
		}
		if err := s.removePasskeys(ctx, id); err != nil {
			s.dbErr(w, r, err)
			return
		}
		err = s.signOutEverywhere(ctx, id)
		s.audit(r, &id, target.Username, "password_reset", "by "+actor.Username)
		s.passwordChangedNotice(r, target, actor.Username)
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
	}
	if in.ResetMFA {
		if _, err := s.setMFA(ctx, id, "none", nil); err != nil {
			s.dbErr(w, r, err)
			return
		}
		if err := s.removePasskeys(ctx, id); err != nil {
			s.dbErr(w, r, err)
			return
		}
		err := s.signOutEverywhere(ctx, id)
		s.audit(r, &id, target.Username, "mfa_reset", "by "+actor.Username)
		s.twoFactorNotice(r, target, "The administrator "+actor.Username+" turned off two-factor sign-in and removed your passkeys.")
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
	}
	if in.Email != nil && !(target.Email != nil && strings.EqualFold(strings.TrimSpace(*in.Email), *target.Email)) {
		// Only a real change is written: UpdateUserEmail clears the
		// verification and turns off email sign-in codes.
		e := strings.TrimSpace(*in.Email)
		if err := s.db.W.UpdateUserEmail(ctx, store.UpdateUserEmailParams{Email: strPtrOrNil(e), Now: now, ID: id}); err != nil {
			s.dbErr(w, r, err)
			return
		}
		detail := "by " + actor.Username
		if target.MfaMethod == "email" && !in.ResetMFA {
			detail += "; email sign-in codes turned off until the new address is verified"
		}
		s.audit(r, &id, target.Username, "email_change", detail)
		s.addressChangedNotice(r, target)
	}
	u, err := s.db.R.GetUserByID(ctx, id)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, toUserDTO(u))
}

// errDeleteRefused rolls back a user deletion that removed no account.
var errDeleteRefused = errors.New("user not deleted")

func (s *Server) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	actor := principal(r).User
	if id == actor.ID {
		httpx.Error(w, http.StatusConflict, "you cannot delete your own account")
		return
	}
	if !s.requireStepUp(w, r) {
		return
	}
	target, err := s.db.R.GetUserByID(r.Context(), id)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if target.Role == RoleAdmin && target.DisabledAt == nil {
		if n, _ := s.db.R.CountActiveAdmins(r.Context()); n <= 1 {
			lastAdminError(w)
			return
		}
	}
	// Collect the user's files first: the database cascade removes the
	// attachment rows, but the photos and receipts on disk would otherwise
	// stay in /data (and in every later backup) after the account is gone.
	keys, err := s.userStorageKeys(r.Context(), id)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	// One transaction, so a refused or failed delete keeps every record.
	err = s.db.Tx(r.Context(), func(q *store.Queries) error {
		if err := q.NameAuthEvents(r.Context(), store.NameAuthEventsParams{Name: &target.Username, UserID: &id}); err != nil {
			return err
		}
		if err := q.DeleteUserReminders(r.Context(), id); err != nil {
			return err
		}
		if err := q.DeleteUserServiceRecords(r.Context(), id); err != nil {
			return err
		}
		n, err := q.DeleteUser(r.Context(), id)
		if err == nil && n == 0 {
			err = errDeleteRefused
		}
		return err
	})
	if errors.Is(err, errDeleteRefused) {
		// Either the account vanished meanwhile or it became the last admin.
		lastAdminError(w)
		return
	}
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	for _, k := range keys {
		s.removeFiles(k)
	}
	s.audit(r, nil, target.Username, "user_deleted", fmt.Sprintf("by %s; %d files removed", actor.Username, len(keys)))
	w.WriteHeader(http.StatusNoContent)
}

// userStorageKeys lists the storage keys of every file a user uploaded:
// vehicle attachments (found by walking vehicles) and document files.
func (s *Server) userStorageKeys(ctx context.Context, userID int64) ([]string, error) {
	vs, err := s.db.R.ListVehicles(ctx, userID)
	if err != nil {
		return nil, err
	}
	var keys []string
	for _, v := range vs {
		atts, err := s.db.R.ListVehicleAttachments(ctx, store.ListVehicleAttachmentsParams{VehicleID: v.ID, UserID: userID})
		if err != nil {
			return nil, err
		}
		for _, a := range atts {
			keys = append(keys, a.StorageKey)
		}
	}
	docKeys, err := s.db.R.ListUserDocumentFileKeys(ctx, userID)
	if err != nil {
		return nil, err
	}
	return append(keys, docKeys...), nil
}

// --- admin: API keys ---

type apiKeyDTO struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	Prefix     string  `json:"prefix"`
	Scope      string  `json:"scope"`
	UserID     int64   `json:"user_id"`
	Username   string  `json:"username"`
	ExpiresAt  int64   `json:"expires_at"`
	CreatedAt  int64   `json:"created_at"`
	LastUsedAt *int64  `json:"last_used_at"`
	LastUsedIP *string `json:"last_used_ip"`
	RevokedAt  *int64  `json:"revoked_at"`
	Assistant  bool    `json:"assistant"`     // works on /mcp only
	Key        string  `json:"key,omitempty"` // only in the create response
}

// MaxAPIKeyDays caps key lifetime; every key must expire.
const MaxAPIKeyDays = 365

func (s *Server) handleListAPIKeys(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.R.ListAPIKeys(r.Context())
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	out := make([]apiKeyDTO, len(rows))
	for i, k := range rows {
		out[i] = apiKeyDTO{ID: k.ID, Name: k.Name, Prefix: k.Prefix, Scope: k.Scope, UserID: k.UserID,
			Username: k.Username, ExpiresAt: k.ExpiresAt, CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt,
			LastUsedIP: k.LastUsedIp, RevokedAt: k.RevokedAt, Assistant: k.Assistant == 1}
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name          string `json:"name"`
		Scope         string `json:"scope"`
		UserID        int64  `json:"user_id"`
		ExpiresInDays int    `json:"expires_in_days"`
		Assistant     bool   `json:"assistant"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if !s.requireStepUp(w, r) {
		return
	}
	f := map[string]string{}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		f["name"] = "1-80 characters"
	}
	if in.Scope != "read" && in.Scope != "write" {
		f["scope"] = "must be read or write"
	}
	if in.Assistant && in.Scope == "write" {
		f["scope"] = "AI assistant keys are read only"
	}
	if in.ExpiresInDays < 1 || in.ExpiresInDays > MaxAPIKeyDays {
		f["expires_in_days"] = "must be 1-365 days"
	}
	target, err := s.db.R.GetUserByID(r.Context(), in.UserID)
	if errors.Is(err, sql.ErrNoRows) {
		f["user_id"] = "unknown user"
	} else if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if len(f) > 0 {
		httpx.FieldErrors(w, f)
		return
	}
	prefix := strings.ToLower(auth.RandomToken(6))[:8]
	prefix = strings.NewReplacer("-", "a", "_", "b").Replace(prefix)
	secret := auth.RandomToken(32)
	actor := principal(r).User
	now := s.now()
	hash, kind := auth.HashToken(secret), in.Scope
	if in.Assistant {
		hash, kind = assistantKeyHash(secret), "AI assistant"
	}
	var k store.ApiKey
	err = s.db.Tx(r.Context(), func(q *store.Queries) error {
		var err error
		k, err = q.CreateAPIKey(r.Context(), store.CreateAPIKeyParams{
			UserID: target.ID, Name: in.Name, Prefix: prefix, KeyHash: hash, Scope: in.Scope,
			ExpiresAt: now.AddDate(0, 0, in.ExpiresInDays).Unix(), CreatedBy: &actor.ID, CreatedAt: now.Unix(),
		})
		if err != nil || !in.Assistant {
			return err
		}
		return q.MarkAssistantKey(r.Context(), k.ID)
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.audit(r, &target.ID, target.Username, "api_key_created", in.Name+" ("+kind+") by "+actor.Username)
	httpx.JSON(w, http.StatusCreated, apiKeyDTO{ID: k.ID, Name: k.Name, Prefix: k.Prefix, Scope: k.Scope,
		UserID: k.UserID, Username: target.Username, ExpiresAt: k.ExpiresAt, CreatedAt: k.CreatedAt,
		Assistant: in.Assistant, Key: apiKeyPrefix + prefix + "_" + secret})
}

func (s *Server) handleRevokeAPIKey(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	n, err := s.db.W.RevokeAPIKey(r.Context(), store.RevokeAPIKeyParams{RevokedAt: ptrI(s.unix()), ID: id})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n == 0 {
		notFound(w)
		return
	}
	actor := principal(r).User
	s.audit(r, &actor.ID, actor.Username, "api_key_revoked", "")
	w.WriteHeader(http.StatusNoContent)
}

func ptrI(v int64) *int64 { return &v }

// lastAdminError refuses a change that would leave no active admin, which
// would lock everyone out of user management, email and backup settings.
func lastAdminError(w http.ResponseWriter) {
	httpx.ErrorCode(w, http.StatusConflict, "last_admin",
		"this is the only active admin; make another account an admin first")
}
