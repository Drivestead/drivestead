package app

// Scheduled local backups: settings, the scheduler, rotation, failure
// alerts and the admin endpoints for listing, downloading, restoring,
// verifying and deleting backups in the backup folder (DRIVESTEAD_BACKUP_DIR).
//
// Settings and status live in system_settings (no schema change). The list
// of backups is read from the folder itself; each verified archive has a
// JSON sidecar with its SHA-256.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/backup"
	"github.com/Drivestead/drivestead/internal/brand"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/push"
)

const (
	settingBackupSchedule   = "backup_schedule"   // also touched on restore (internal/backup)
	settingBackupPassphrase = "backup_passphrase" // AES-GCM sealed
	settingBackupStatus     = "backup_status"

	backupRetryAfter = time.Hour      // retry a failed scheduled run
	backupAlertEvery = 24 * time.Hour // at most one alert email a day
)

type backupSettings struct {
	Enabled        bool   `json:"enabled"`
	Frequency      string `json:"frequency"` // daily | weekly
	Weekday        int    `json:"weekday"`   // 0 = Sunday (weekly only)
	Time           string `json:"time"`      // HH:MM, 24-hour
	Timezone       string `json:"timezone"`  // IANA name
	KeepLast       int    `json:"keep_last"`
	KeepWeekly     int    `json:"keep_weekly"`
	KeepMonthly    int    `json:"keep_monthly"`
	KeepPreUpgrade int    `json:"keep_pre_upgrade"` // 0 = keep all
	Encrypt        bool   `json:"encrypt"`
	AlertEmail     bool   `json:"alert_email"`
	SavedAt        int64  `json:"saved_at"`
}

type backupStatus struct {
	LastScheduledAt int64  `json:"last_scheduled_at"` // last scheduled attempt
	LastScheduledOK bool   `json:"last_scheduled_ok"`
	LastSuccessAt   int64  `json:"last_success_at"`
	LastSuccessName string `json:"last_success_name"`
	LastErrorAt     int64  `json:"last_error_at"`
	LastError       string `json:"last_error"`
	LastAlertAt     int64  `json:"last_alert_at"`
}

func defaultTimezone() string {
	if tz := os.Getenv("TZ"); tz != "" {
		if _, err := time.LoadLocation(tz); err == nil {
			return tz
		}
	}
	return "UTC"
}

func defaultBackupSettings() backupSettings {
	return backupSettings{Frequency: "daily", Time: "03:00", Timezone: defaultTimezone(),
		KeepLast: 7, KeepWeekly: 4, KeepMonthly: 6, KeepPreUpgrade: 10, AlertEmail: true}
}

var hhmmRe = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

func (b *backupSettings) validate() map[string]string {
	errs := map[string]string{}
	if b.Frequency != "daily" && b.Frequency != "weekly" {
		errs["frequency"] = "choose daily or weekly"
	}
	if b.Weekday < 0 || b.Weekday > 6 {
		errs["weekday"] = "choose a day of the week"
	}
	if !hhmmRe.MatchString(b.Time) {
		errs["time"] = "use a 24-hour time like 03:00"
	}
	if _, err := time.LoadLocation(b.Timezone); err != nil || b.Timezone == "" || b.Timezone == "Local" {
		errs["timezone"] = "unknown time zone"
	}
	rng := func(field string, v, lo, hi int) {
		if v < lo || v > hi {
			errs[field] = fmt.Sprintf("must be between %d and %d", lo, hi)
		}
	}
	rng("keep_last", b.KeepLast, 1, 1000)
	rng("keep_weekly", b.KeepWeekly, 0, 520)
	rng("keep_monthly", b.KeepMonthly, 0, 600)
	rng("keep_pre_upgrade", b.KeepPreUpgrade, 0, 1000)
	return errs
}

func (b backupSettings) location() *time.Location {
	if loc, err := time.LoadLocation(b.Timezone); err == nil {
		return loc
	}
	return time.UTC
}

func (b backupSettings) policy() backup.Policy {
	return backup.Policy{KeepLast: b.KeepLast, KeepWeekly: b.KeepWeekly, KeepMonthly: b.KeepMonthly,
		KeepPreUpgrade: b.KeepPreUpgrade, Location: b.location()}
}

func (b backupSettings) interval() time.Duration {
	if b.Frequency == "weekly" {
		return 7 * 24 * time.Hour
	}
	return 24 * time.Hour
}

// prevSlot is the most recent scheduled time at or before now.
func (b backupSettings) prevSlot(now time.Time) time.Time {
	loc := b.location()
	var h, m int
	_, _ = fmt.Sscanf(b.Time, "%d:%d", &h, &m)
	t := now.In(loc)
	slot := time.Date(t.Year(), t.Month(), t.Day(), h, m, 0, 0, loc)
	if b.Frequency == "weekly" {
		diff := (int(t.Weekday()) - b.Weekday + 7) % 7
		slot = slot.AddDate(0, 0, -diff)
		if slot.After(t) {
			slot = slot.AddDate(0, 0, -7)
		}
		return slot
	}
	if slot.After(t) {
		slot = slot.AddDate(0, 0, -1)
	}
	return slot
}

// nextSlot is the first scheduled time after now.
func (b backupSettings) nextSlot(now time.Time) time.Time {
	p := b.prevSlot(now)
	var h, m int
	_, _ = fmt.Sscanf(b.Time, "%d:%d", &h, &m)
	days := 1
	if b.Frequency == "weekly" {
		days = 7
	}
	n := p.AddDate(0, 0, days)
	// Re-anchor the wall-clock time (AddDate keeps it, but a DST gap can
	// have shifted the previous slot).
	return time.Date(n.Year(), n.Month(), n.Day(), h, m, 0, 0, n.Location())
}

// backupDue decides whether a scheduled backup should start now. A slot
// counts only if it's after the settings were saved (so turning the
// schedule on doesn't fire at once) and after the last attempt; a slot
// missed while the app was down runs once at the next check. A failed
// run is retried hourly until the next slot.
func backupDue(b backupSettings, st backupStatus, now time.Time) bool {
	if !b.Enabled {
		return false
	}
	slot := b.prevSlot(now).Unix()
	if slot > st.LastScheduledAt && slot > b.SavedAt {
		return true
	}
	return !st.LastScheduledOK && st.LastScheduledAt >= slot && st.LastScheduledAt > 0 &&
		now.Unix()-st.LastScheduledAt >= int64(backupRetryAfter/time.Second)
}

// --- storage ---

func (s *Server) loadJSONSetting(ctx context.Context, key string, v any) error {
	raw, err := s.db.R.GetSystemSetting(ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), v)
}

func (s *Server) backupSettings(ctx context.Context) (backupSettings, error) {
	b := defaultBackupSettings()
	err := s.loadJSONSetting(ctx, settingBackupSchedule, &b)
	return b, err
}

func (s *Server) backupStatus(ctx context.Context) backupStatus {
	var st backupStatus
	_ = s.loadJSONSetting(ctx, settingBackupStatus, &st)
	return st
}

// updateBackupStatus applies fn to the stored status. Status writes are
// serialized in-process; the CLI writes only after the server's lock-free
// read, which is harmless for these informational fields.
func (s *Server) updateBackupStatus(ctx context.Context, fn func(*backupStatus)) {
	s.backupStatusMu.Lock()
	defer s.backupStatusMu.Unlock()
	st := s.backupStatus(ctx)
	fn(&st)
	raw, _ := json.Marshal(st)
	if err := s.db.W.SetSystemSetting(ctx, store.SetSystemSettingParams{
		Key: settingBackupStatus, Value: string(raw), UpdatedAt: s.unix()}); err != nil {
		s.log.Error("save backup status", "err", err)
	}
}

func (s *Server) backupPassphrase(ctx context.Context) (string, error) {
	sealed, err := s.db.R.GetSystemSetting(ctx, settingBackupPassphrase)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return s.box.Open(settingBackupPassphrase, sealed)
}

// auditSystem records an event that has no HTTP request (scheduler, CLI).
func (s *Server) auditSystem(ctx context.Context, userID *int64, username, event, detail string) {
	err := s.db.W.InsertAuthEvent(context.WithoutCancel(ctx), store.InsertAuthEventParams{
		UserID:            userID,
		UsernameAttempted: strPtrOrNil(truncate(username, 64)),
		Event:             event,
		Detail:            strPtrOrNil(truncate(detail, 300)),
		CreatedAt:         s.unix(),
	})
	if err != nil {
		s.log.Error("audit write failed", "event", event, "err", err)
	}
}

// --- running backups ---

// BackupDir returns the backup folder and any warning about it.
func (s *Server) BackupDir() (string, string) { return s.backups.Dir, s.backupWarning }

// RunBackup makes a backup of the given kind in the backup folder, records
// the outcome and applies rotation. actor is "" for the scheduler.
func (s *Server) RunBackup(ctx context.Context, kind backup.Kind, actorID *int64, actor string) (backup.Entry, error) {
	if !s.backupRunning.CompareAndSwap(false, true) {
		return backup.Entry{}, backup.ErrBusy
	}
	defer s.backupRunning.Store(false)
	return s.runBackupLocked(ctx, kind, actorID, actor)
}

func (s *Server) runBackupLocked(ctx context.Context, kind backup.Kind, actorID *int64, actor string) (backup.Entry, error) {
	b, err := s.backupSettings(ctx)
	if err != nil {
		return backup.Entry{}, err
	}
	pass := ""
	if b.Encrypt {
		if pass, err = s.backupPassphrase(ctx); err != nil || pass == "" {
			err = errors.New("encryption is on but the stored passphrase can't be read; set it again in Admin → Backup")
			s.backupFailed(ctx, kind, actorID, actor, err)
			return backup.Entry{}, err
		}
	}
	start := s.now()
	e, err := s.backups.Create(ctx, s.db.Write, Version, kind, pass)
	if err != nil {
		// A busy lock or shutdown isn't a backup failure worth an alert.
		if !errors.Is(err, backup.ErrBusy) && ctx.Err() == nil {
			s.backupFailed(ctx, kind, actorID, actor, err)
		}
		return backup.Entry{}, err
	}
	s.log.Info("backup created", "name", e.Name, "kind", kind, "bytes", e.Size, "dur", s.now().Sub(start))
	s.auditSystem(ctx, actorID, actor, "backup_created", fmt.Sprintf("%s (%s, %s)", e.Name, kind, backup.HumanBytes(uint64(e.Size)))) // #nosec G115
	s.updateBackupStatus(ctx, func(st *backupStatus) {
		st.LastSuccessAt, st.LastSuccessName = s.unix(), e.Name
		if kind == backup.KindScheduled {
			st.LastScheduledAt, st.LastScheduledOK = start.Unix(), true
		}
	})
	s.rotateBackups(ctx, b)
	return e, nil
}

// backupAndCopy makes a backup (the caller holds backupRunning) and then,
// if cloud copies are on, uploads it.
func (s *Server) backupAndCopy(ctx context.Context, kind backup.Kind, actorID *int64, actor string) {
	e, err := s.runBackupLocked(ctx, kind, actorID, actor)
	s.backupRunning.Store(false) // the upload has its own guard
	if err == nil {
		s.uploadBackup(ctx, e.Name, actorID, actor)
	}
}

func (s *Server) rotateBackups(ctx context.Context, b backupSettings) {
	deleted, err := s.backups.Rotate(b.policy())
	if err != nil && !errors.Is(err, backup.ErrBusy) {
		s.log.Error("backup rotation", "err", err)
	}
	if len(deleted) > 0 {
		names := make([]string, len(deleted))
		for i, d := range deleted {
			names[i] = d.Name
		}
		s.log.Info("backup rotation removed old backups", "count", len(deleted))
		s.auditSystem(ctx, nil, "", "backup_rotated", fmt.Sprintf("removed %d: %s", len(deleted), strings.Join(names, ", ")))
	}
}

func (s *Server) backupFailed(ctx context.Context, kind backup.Kind, actorID *int64, actor string, err error) {
	s.log.Error("backup failed", "kind", kind, "err", err)
	s.auditSystem(ctx, actorID, actor, "backup_failed", fmt.Sprintf("%s: %v", kind, err))
	now := s.unix()
	s.updateBackupStatus(ctx, func(st *backupStatus) {
		st.LastErrorAt, st.LastError = now, truncate(err.Error(), 500)
		if kind == backup.KindScheduled {
			st.LastScheduledAt, st.LastScheduledOK = now, false
		}
	})
	if kind == backup.KindScheduled {
		s.backupAlert(ctx, brand.Name+" scheduled backup failed",
			fmt.Sprintf("The scheduled backup at %s failed:\n\n  %v\n\nIt will be retried in an hour. Check Admin → Backup for details.",
				s.now().UTC().Format(time.RFC1123), err))
	}
}

// backupAlert tells the admins that something is wrong with backups, at most
// once a day.
func (s *Server) backupAlert(ctx context.Context, subject, body string) {
	if s.unix()-s.backupStatus(ctx).LastAlertAt < int64(backupAlertEvery/time.Second) {
		return
	}
	s.alertAdmins(ctx, subject, body, func() {
		s.updateBackupStatus(ctx, func(st *backupStatus) { st.LastAlertAt = s.unix() })
	})
}

// alertAdmins emails and pushes a backup alert to every active admin, each by
// the channels they chose. Email also needs the system-wide switch under
// Admin -> Backup. mark runs once, before sending, if anyone can be reached.
func (s *Server) alertAdmins(ctx context.Context, subject, body string, mark func()) {
	users, err := s.db.R.ListUsers(ctx)
	if err != nil {
		s.log.Error("backup alert", "err", err)
		return
	}
	b, _ := s.backupSettings(ctx)
	var to []string
	if b.AlertEmail && s.emailConfigured(ctx) {
		to = s.backupAlertRecipients(ctx)
	}
	var subs []store.PushSubscription
	for _, u := range users {
		if u.Role != RoleAdmin || u.DisabledAt != nil {
			continue
		}
		prefs, err := s.notificationPrefs(ctx, u)
		if err != nil || !prefs[alertBackup].Push {
			continue
		}
		mine, err := s.db.R.ListUserPush(ctx, u.ID)
		if err != nil {
			s.log.Error("backup alert", "err", err)
			continue
		}
		subs = append(subs, mine...)
	}
	if len(to) == 0 && len(subs) == 0 {
		return
	}
	mark()
	if len(subs) > 0 {
		// Short, with no detail: it can show on a locked screen.
		s.sendPush(ctx, subs, push.Message{Title: subject, Body: "Check Admin → Backup for details.", Path: "admin", Tag: "backup"})
	}
	body += "\n\n" + s.cfg.BaseURL.String() + "/admin\n"
	for _, addr := range to {
		if err := s.sendMail(ctx, addr, subject, body); err != nil {
			s.log.Error("backup alert email", "err", err)
		}
	}
}

// backupAlertRecipients lists the admins' addresses that backup alerts are
// emailed to.
func (s *Server) backupAlertRecipients(ctx context.Context) []string {
	users, err := s.db.R.ListUsers(ctx)
	if err != nil {
		return nil
	}
	var to []string
	for _, u := range users {
		if u.Role != RoleAdmin || u.DisabledAt != nil || u.Email == nil || *u.Email == "" || u.EmailVerifiedAt == nil {
			continue
		}
		if prefs, err := s.notificationPrefs(ctx, u); err == nil && prefs[alertBackup].Email {
			to = append(to, *u.Email)
		}
	}
	return to
}

// backupTick runs from Background every minute: starts a due scheduled
// backup (in its own goroutine) and raises a "no recent backup" alert.
func (s *Server) backupTick(ctx context.Context) {
	s.retryUpload(ctx)
	b, err := s.backupSettings(ctx)
	if err != nil || !b.Enabled {
		return
	}
	now := s.now()
	st := s.backupStatus(ctx)
	if backupDue(b, st, now) && s.backupRunning.CompareAndSwap(false, true) {
		go s.backupAndCopy(ctx, backup.KindScheduled, nil, "")
		return
	}
	// Stale: no good backup in two intervals (plus an hour), and the
	// schedule has been on at least that long.
	limit := 2*b.interval() + time.Hour
	if now.Sub(time.Unix(b.SavedAt, 0)) > limit && now.Sub(time.Unix(st.LastSuccessAt, 0)) > limit {
		last := "never"
		if st.LastSuccessAt > 0 {
			last = time.Unix(st.LastSuccessAt, 0).UTC().Format(time.RFC1123)
		}
		s.backupAlert(ctx, brand.Name+" has no recent backup",
			fmt.Sprintf("Scheduled backups are on, but the last successful backup was %s.\n\nCheck Admin → Backup.", last))
	}
}

// --- HTTP ---

type backupSettingsDTO struct {
	backupSettings
	PassphraseSet bool    `json:"passphrase_set"`
	Passphrase    *string `json:"passphrase,omitempty"` // write-only; null/absent = keep, "" = clear
}

type backupEntryDTO struct {
	backup.Entry
	CreatedAtUnix int64 `json:"created_at_unix"`
}

func (s *Server) handleListBackups(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, err := s.backupSettings(ctx)
	if err != nil {
		s.log.Error("load backup settings", "err", err)
	}
	_, perr := s.db.R.GetSystemSetting(ctx, settingBackupPassphrase)
	entries, err := s.backups.List()
	if err != nil {
		s.log.Error("list backups", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "couldn't read the backup folder")
		return
	}
	list := make([]backupEntryDTO, len(entries))
	for i, e := range entries {
		list[i] = backupEntryDTO{Entry: e, CreatedAtUnix: e.CreatedAt.Unix()}
	}
	out := map[string]any{
		"settings":         backupSettingsDTO{backupSettings: b, PassphraseSet: perr == nil},
		"status":           s.backupStatus(ctx),
		"dir":              s.backups.Dir,
		"warning":          s.backupWarning,
		"running":          s.backupRunning.Load(),
		"backups":          list,
		"space_needed":     s.backups.SpaceNeeded(),
		"alert_recipients": len(s.backupAlertRecipients(ctx)),
		"email_configured": s.emailConfigured(ctx),
		"next_run":         nil,
		"free_bytes":       nil,
	}
	if free, err := s.backups.FreeBytes(); err == nil {
		out["free_bytes"] = free
	}
	if b.Enabled {
		out["next_run"] = b.nextSlot(s.now()).Unix()
		if backupDue(b, s.backupStatus(ctx), s.now()) {
			out["next_run"] = s.unix()
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (s *Server) handlePutBackupSettings(w http.ResponseWriter, r *http.Request) {
	var in backupSettingsDTO
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	// Step-up: retention can delete backups, and encryption settings decide
	// who can read them.
	if !s.requireStepUp(w, r) {
		return
	}
	ctx := r.Context()
	b := in.backupSettings
	if errs := b.validate(); len(errs) > 0 {
		httpx.FieldErrors(w, errs)
		return
	}
	_, perr := s.db.R.GetSystemSetting(ctx, settingBackupPassphrase)
	havePass := perr == nil
	if in.Passphrase != nil {
		if *in.Passphrase == "" {
			havePass = false
		} else if len([]rune(*in.Passphrase)) < backup.MinPassphraseLen {
			httpx.FieldErrors(w, map[string]string{"passphrase": fmt.Sprintf("use at least %d characters", backup.MinPassphraseLen)})
			return
		} else {
			havePass = true
		}
	}
	if rs, _ := s.remoteSettings(ctx); rs.Enabled && !havePass {
		httpx.FieldErrors(w, map[string]string{"passphrase": "cloud copies need a passphrase; turn them off first"})
		return
	}
	if b.Encrypt && !havePass {
		httpx.FieldErrors(w, map[string]string{"passphrase": "set a passphrase to turn on encryption"})
		return
	}
	actor := uid(r)
	now := s.unix()
	b.SavedAt = now
	raw, _ := json.Marshal(b)
	err := s.db.Tx(ctx, func(q *store.Queries) error {
		if err := q.SetSystemSetting(ctx, store.SetSystemSettingParams{
			Key: settingBackupSchedule, Value: string(raw), UpdatedAt: now, UpdatedBy: &actor}); err != nil {
			return err
		}
		if in.Passphrase == nil {
			return nil
		}
		if *in.Passphrase == "" {
			return q.DeleteSystemSetting(ctx, settingBackupPassphrase)
		}
		sealed, err := s.box.Seal(settingBackupPassphrase, *in.Passphrase)
		if err != nil {
			return err
		}
		return q.SetSystemSetting(ctx, store.SetSystemSettingParams{
			Key: settingBackupPassphrase, Value: sealed, UpdatedAt: now, UpdatedBy: &actor})
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	detail := fmt.Sprintf("enabled=%t %s %s %s keep=%d/%dw/%dm pre-upgrade=%d encrypt=%t",
		b.Enabled, b.Frequency, b.Time, b.Timezone, b.KeepLast, b.KeepWeekly, b.KeepMonthly, b.KeepPreUpgrade, b.Encrypt)
	if in.Passphrase != nil {
		detail += " (passphrase changed)"
	}
	s.audit(r, &actor, "", "backup_settings_changed", detail)
	s.handleListBackups(w, r)
}

// handleCreateBackup starts a manual backup in the background; the UI
// polls the list for the result.
func (s *Server) handleCreateBackup(w http.ResponseWriter, r *http.Request) {
	if !s.backupRunning.CompareAndSwap(false, true) {
		httpx.Error(w, http.StatusConflict, backup.ErrBusy.Error())
		return
	}
	actor := principal(r).User
	ctx := context.WithoutCancel(r.Context())
	go s.backupAndCopy(ctx, backup.KindManual, &actor.ID, actor.Username)
	httpx.JSON(w, http.StatusAccepted, map[string]string{"status": "started"})
}

func (s *Server) backupErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, backup.ErrNotFound):
		notFound(w)
	case errors.Is(err, backup.ErrBusy):
		httpx.Error(w, http.StatusConflict, err.Error())
	case errors.Is(err, backup.ErrNeedPassphrase), errors.Is(err, backup.ErrWrongPassphrase):
		httpx.FieldErrors(w, map[string]string{"passphrase": err.Error()})
	default:
		httpx.Error(w, http.StatusUnprocessableEntity, err.Error())
	}
}

func (s *Server) handleDownloadLocalBackup(w http.ResponseWriter, r *http.Request) {
	if !s.requireStepUp(w, r) {
		return
	}
	name := r.PathValue("name")
	f, e, err := s.backups.Open(name)
	if err != nil {
		s.backupErr(w, err)
		return
	}
	defer f.Close()
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Minute))
	actor := principal(r).User
	s.audit(r, &actor.ID, actor.Username, "backup_downloaded", e.Name)
	ct := "application/gzip"
	if e.Encrypted {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, e.Name)) // name matched an allow-list regex
	http.ServeContent(w, r, "", e.CreatedAt, f)
}

func (s *Server) handleVerifyLocalBackup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Passphrase string `json:"passphrase"`
	}
	if r.ContentLength != 0 {
		if err := httpx.Decode(w, r, &in); err != nil {
			badRequest(w, err.Error())
			return
		}
	}
	// Trying passphrases the server doesn't already hold is gated like
	// restore, so a stolen session can't use this as a guessing oracle.
	if in.Passphrase != "" && !s.requireStepUp(w, r) {
		return
	}
	stored, _ := s.backupPassphrase(r.Context())
	man, err := s.backups.VerifyExisting(r.Context(), r.PathValue("name"), stored, in.Passphrase)
	if err != nil {
		s.backupErr(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"ok": true, "manifest": man})
}

func (s *Server) handleRestoreLocalBackup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Passphrase string `json:"passphrase"`
	}
	if r.ContentLength != 0 {
		if err := httpx.Decode(w, r, &in); err != nil {
			badRequest(w, err.Error())
			return
		}
	}
	if !s.requireStepUp(w, r) {
		return
	}
	s.restoreSaved(w, r, r.PathValue("name"), in.Passphrase)
}

// restoreSaved stages a backup from the folder and restarts to apply it.
// The caller has checked step-up.
func (s *Server) restoreSaved(w http.ResponseWriter, r *http.Request, name, passphrase string) {
	ctx := r.Context()
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Minute))
	f, e, err := s.backups.Open(name)
	if err != nil {
		s.backupErr(w, err)
		return
	}
	defer f.Close()
	// Check the recorded checksum before anything is staged.
	if e.SHA256 != "" {
		sum, err := backup.NewHashingReader(f).Finish()
		if err != nil || sum != e.SHA256 {
			httpx.Error(w, http.StatusUnprocessableEntity, "restore rejected: "+backup.ErrChecksum.Error())
			return
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			httpx.Error(w, http.StatusInternalServerError, "couldn't read the backup")
			return
		}
	}
	stored, _ := s.backupPassphrase(ctx)
	plain, _, err := backup.MaybeDecrypt(f, stored, passphrase)
	if err != nil {
		s.backupErr(w, err)
		return
	}
	man, err := backup.Stage(ctx, plain, s.cfg.DataDir)
	if err != nil {
		httpx.Error(w, http.StatusUnprocessableEntity, "restore rejected: "+err.Error())
		return
	}
	actor := principal(r).User
	s.audit(r, &actor.ID, actor.Username, "restore_staged", e.Name+" (backup from "+man.CreatedAt+")")
	s.restartAfterRestore(w, man)
}

func (s *Server) handleDeleteLocalBackup(w http.ResponseWriter, r *http.Request) {
	if !s.requireStepUp(w, r) {
		return
	}
	name := r.PathValue("name")
	e, err := s.backups.Get(name)
	if err != nil {
		s.backupErr(w, err)
		return
	}
	// Never remove the only verified backup by hand either.
	if e.Verified {
		entries, err := s.backups.List()
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, "couldn't read the backup folder")
			return
		}
		verified := 0
		for _, x := range entries {
			if x.Verified {
				verified++
			}
		}
		if verified <= 1 {
			httpx.Error(w, http.StatusConflict, "this is the only verified backup; make another one before deleting it")
			return
		}
	}
	if err := s.backups.Delete(name); err != nil {
		s.backupErr(w, err)
		return
	}
	actor := principal(r).User
	s.audit(r, &actor.ID, actor.Username, "backup_deleted", name)
	w.WriteHeader(http.StatusNoContent)
}
