package app

// Off-box copies of backups to S3-compatible storage (AWS S3, Wasabi,
// Backblaze B2). After a scheduled or manual backup passes its local check,
// an encrypted copy is uploaded; a failed upload is retried hourly and
// reported by email. Cloud copies have their own retention and can be
// restored from the bucket.
//
// Settings live in system_settings (no schema change); the access keys are
// sealed like other secrets and never sent back to the browser.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/backup"
	"github.com/Drivestead/drivestead/internal/brand"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/offsite"
)

const (
	settingRemote       = "backup_remote"
	settingRemoteKeys   = "backup_remote_keys" // AES-GCM sealed
	settingRemoteStatus = "backup_remote_status"

	uploadTimeout = 2 * time.Hour
)

type remoteSettings struct {
	Enabled bool `json:"enabled"`
	offsite.Target
	KeepLast    int `json:"keep_last"`
	KeepWeekly  int `json:"keep_weekly"`
	KeepMonthly int `json:"keep_monthly"`
	// ConfirmedPassphrase identifies the passphrase the admin said they had
	// saved somewhere else. Uploads stop if the passphrase changes.
	ConfirmedPassphrase string `json:"confirmed_passphrase,omitempty"`
}

type remoteStatus struct {
	LastUploadAt   int64  `json:"last_upload_at"`
	LastUploadName string `json:"last_upload_name"`
	LastErrorAt    int64  `json:"last_error_at"`
	LastError      string `json:"last_error"`
	Pending        string `json:"pending"` // backup still to be copied
	LastAttemptAt  int64  `json:"last_attempt_at"`
	NotDeleted     int    `json:"not_deleted"` // old copies storage refused to delete
	NotDeletedWhy  string `json:"not_deleted_why"`
	LastAlertAt    int64  `json:"last_alert_at"`
}

func defaultRemoteSettings() remoteSettings {
	return remoteSettings{KeepLast: 14, KeepWeekly: 8, KeepMonthly: 12}
}

func (s *Server) remoteSettings(ctx context.Context) (remoteSettings, error) {
	r := defaultRemoteSettings()
	err := s.loadJSONSetting(ctx, settingRemote, &r)
	return r, err
}

func (s *Server) remoteStatus(ctx context.Context) remoteStatus {
	var st remoteStatus
	_ = s.loadJSONSetting(ctx, settingRemoteStatus, &st)
	return st
}

func (s *Server) updateRemoteStatus(ctx context.Context, fn func(*remoteStatus)) {
	s.backupStatusMu.Lock()
	defer s.backupStatusMu.Unlock()
	ctx = context.WithoutCancel(ctx)
	st := s.remoteStatus(ctx)
	fn(&st)
	raw, _ := json.Marshal(st)
	if err := s.db.W.SetSystemSetting(ctx, store.SetSystemSettingParams{
		Key: settingRemoteStatus, Value: string(raw), UpdatedAt: s.unix()}); err != nil {
		s.log.Error("save cloud backup status", "err", err)
	}
}

func (s *Server) remoteCredentials(ctx context.Context) (offsite.Credentials, bool) {
	var c offsite.Credentials
	sealed, err := s.db.R.GetSystemSetting(ctx, settingRemoteKeys)
	if err != nil {
		return c, false
	}
	plain, err := s.box.Open(settingRemoteKeys, sealed)
	if err != nil || json.Unmarshal([]byte(plain), &c) != nil {
		return c, false
	}
	return c, c.AccessKey != "" && c.SecretKey != ""
}

// passphraseFingerprint identifies the saved passphrase without revealing
// it: it changes whenever the passphrase is set again.
func (s *Server) passphraseFingerprint(ctx context.Context) string {
	sealed, err := s.db.R.GetSystemSetting(ctx, settingBackupPassphrase)
	if err != nil {
		return ""
	}
	h := sha256.Sum256([]byte(sealed))
	return hex.EncodeToString(h[:8])
}

func (s *Server) openStore(t offsite.Target, c offsite.Credentials) (offsite.Store, error) {
	if s.newStore != nil {
		return s.newStore(t, c)
	}
	return offsite.NewS3(t, c, offsite.Network{PrivateHosts: s.cfg.BackupS3PrivateHosts})
}

// remoteStore opens the configured bucket.
func (s *Server) remoteStore(ctx context.Context) (offsite.Store, remoteSettings, error) {
	r, err := s.remoteSettings(ctx)
	if err != nil {
		return nil, r, err
	}
	cred, ok := s.remoteCredentials(ctx)
	if !ok || r.Endpoint == "" {
		return nil, r, errors.New("cloud storage isn't set up yet")
	}
	st, err := s.openStore(r.Target, cred)
	return st, r, err
}

// --- uploading ---

// uploadBackup copies the named local backup to the bucket if cloud copies
// are on. Failures are recorded, emailed and retried by backupTick.
func (s *Server) uploadBackup(ctx context.Context, name string, actorID *int64, actor string) {
	r, err := s.remoteSettings(ctx)
	if err != nil || !r.Enabled {
		return
	}
	if !s.remoteRunning.CompareAndSwap(false, true) {
		// Another upload is under way; the next tick picks this one up.
		s.updateRemoteStatus(ctx, func(st *remoteStatus) { st.Pending, st.LastAttemptAt = name, 0 })
		return
	}
	defer s.remoteRunning.Store(false)
	s.updateRemoteStatus(ctx, func(st *remoteStatus) { st.Pending, st.LastAttemptAt = name, s.unix() })

	remote, size, dest, err := s.copyToBucket(ctx, r, name)
	if err != nil {
		if ctx.Err() != nil {
			return // shutting down; still pending
		}
		s.uploadFailed(ctx, name, actorID, actor, err)
		return
	}
	s.log.Info("backup uploaded", "name", remote, "bytes", size)
	s.auditSystem(ctx, actorID, actor, "backup_uploaded", fmt.Sprintf("%s (%s) to %s", remote, backup.HumanBytes(uint64(size)), r.Bucket)) // #nosec G115
	s.updateRemoteStatus(ctx, func(st *remoteStatus) {
		st.LastUploadAt, st.LastUploadName = s.unix(), remote
		st.LastError, st.LastErrorAt = "", 0
		if st.Pending == name {
			st.Pending = ""
		}
	})
	s.rotateRemote(ctx, r, dest)
}

func (s *Server) copyToBucket(ctx context.Context, r remoteSettings, name string) (string, int64, offsite.Store, error) {
	pass, err := s.backupPassphrase(ctx)
	if err != nil || pass == "" {
		return "", 0, nil, errors.New("no backup passphrase is saved; cloud copies are always encrypted")
	}
	if r.ConfirmedPassphrase != s.passphraseFingerprint(ctx) {
		return "", 0, nil, errors.New("the backup passphrase changed; confirm you saved the new one in Admin → Backup → Cloud copies")
	}
	dest, _, err := s.remoteStore(ctx)
	if err != nil {
		return "", 0, nil, err
	}
	c, err := s.backups.EncryptedCopy(ctx, name, pass)
	if err != nil {
		return "", 0, nil, err
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(ctx, uploadTimeout)
	defer cancel()
	if err := dest.Put(ctx, c.Name, c.File, c.Size, c.SHA256); err != nil {
		return "", 0, nil, fmt.Errorf("upload: %w", err)
	}
	// Count it as copied only once the bucket shows it at the full size.
	objs, err := dest.List(ctx)
	if err != nil {
		return "", 0, nil, fmt.Errorf("check upload: %w", err)
	}
	for _, o := range objs {
		if o.Name == c.Name && o.Size == c.Size {
			return c.Name, c.Size, dest, nil
		}
	}
	return "", 0, nil, errors.New("the copy didn't appear in the bucket at its full size")
}

func (s *Server) uploadFailed(ctx context.Context, name string, actorID *int64, actor string, err error) {
	s.log.Error("backup upload failed", "name", name, "err", err)
	s.auditSystem(ctx, actorID, actor, "backup_upload_failed", fmt.Sprintf("%s: %v", name, err))
	// These can't succeed on a retry.
	permanent := errors.Is(err, backup.ErrNotFound) || errors.Is(err, backup.ErrOtherPassphrase)
	s.updateRemoteStatus(ctx, func(st *remoteStatus) {
		st.LastErrorAt, st.LastError = s.unix(), truncate(err.Error(), 500)
		if permanent && st.Pending == name {
			st.Pending = ""
		}
	})

	b, _ := s.backupSettings(ctx)
	if !b.AlertEmail || !s.emailConfigured(ctx) || s.unix()-s.remoteStatus(ctx).LastAlertAt < int64(backupAlertEvery/time.Second) {
		return
	}
	to := s.backupAlertRecipients(ctx)
	if len(to) == 0 {
		return
	}
	s.updateRemoteStatus(ctx, func(st *remoteStatus) { st.LastAlertAt = s.unix() })
	body := fmt.Sprintf("Copying a backup to cloud storage failed:\n\n  %s\n  %v\n\nThe local backup is fine. The upload is retried every hour.\n\n%s/admin\n",
		name, err, s.cfg.BaseURL.String())
	for _, addr := range to {
		if err := s.sendMail(ctx, addr, brand.Name+" cloud backup upload failed", body); err != nil {
			s.log.Error("backup alert email", "err", err)
		}
	}
}

// remoteCopies lists the backups in the bucket, newest first.
func remoteCopies(ctx context.Context, dest offsite.Store) ([]backup.Entry, error) {
	objs, err := dest.List(ctx)
	if err != nil {
		return nil, err
	}
	var out []backup.Entry
	for _, o := range objs {
		kind, at, ok := backup.NameInfo(o.Name)
		if !ok || !strings.HasSuffix(o.Name, ".age") {
			continue // not ours: never listed, restored or deleted
		}
		out = append(out, backup.Entry{Name: o.Name, Kind: kind, CreatedAt: at, Size: o.Size, Verified: true, Encrypted: true})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

// rotateRemote applies the cloud retention. A refused delete (Object Lock,
// or a key without delete permission) is noted, not treated as a failure.
func (s *Server) rotateRemote(ctx context.Context, r remoteSettings, dest offsite.Store) {
	entries, err := remoteCopies(ctx, dest)
	if err != nil {
		s.log.Warn("cloud retention: list", "err", err)
		s.updateRemoteStatus(ctx, func(st *remoteStatus) { st.NotDeletedWhy = "couldn't list the bucket: " + truncate(err.Error(), 300) })
		return
	}
	b, _ := s.backupSettings(ctx)
	del := backup.SelectForDeletion(entries, backup.Policy{
		KeepLast: r.KeepLast, KeepWeekly: r.KeepWeekly, KeepMonthly: r.KeepMonthly, Location: b.location()})
	removed, refused, why := 0, 0, ""
	for _, e := range del {
		if err := dest.Delete(ctx, e.Name); err != nil {
			refused++
			why = truncate(err.Error(), 300)
			continue
		}
		removed++
	}
	if removed > 0 {
		s.auditSystem(ctx, nil, "", "backup_remote_rotated", fmt.Sprintf("removed %d old cloud copies", removed))
	}
	if refused > 0 {
		s.log.Warn("cloud retention: storage refused to delete old copies", "count", refused, "err", why)
	}
	s.updateRemoteStatus(ctx, func(st *remoteStatus) { st.NotDeleted, st.NotDeletedWhy = refused, why })
}

// retryUpload runs from backupTick.
func (s *Server) retryUpload(ctx context.Context) {
	st := s.remoteStatus(ctx)
	if st.Pending == "" || s.remoteRunning.Load() || s.unix()-st.LastAttemptAt < int64(backupRetryAfter/time.Second) {
		return
	}
	r, err := s.remoteSettings(ctx)
	if err != nil || !r.Enabled {
		return
	}
	if _, err := s.backups.Get(st.Pending); errors.Is(err, backup.ErrNotFound) {
		s.updateRemoteStatus(ctx, func(st *remoteStatus) { st.Pending = "" }) // rotated or deleted
		return
	}
	go s.uploadBackup(ctx, st.Pending, nil, "")
}

// --- HTTP ---

type remoteSettingsDTO struct {
	remoteSettings
	KeysSet             bool `json:"keys_set"`
	PassphraseSet       bool `json:"passphrase_set"`
	PassphraseConfirmed bool `json:"passphrase_confirmed"`
}

type remoteInput struct {
	Enabled     bool   `json:"enabled"`
	Endpoint    string `json:"endpoint"`
	Region      string `json:"region"`
	Bucket      string `json:"bucket"`
	Prefix      string `json:"prefix"`
	KeepLast    int    `json:"keep_last"`
	KeepWeekly  int    `json:"keep_weekly"`
	KeepMonthly int    `json:"keep_monthly"`
	// Write-only. Empty keeps what is saved.
	AccessKey  string `json:"access_key"`
	SecretKey  string `json:"secret_key"`
	Passphrase string `json:"passphrase"`
	// The admin confirms the passphrase is saved outside this server.
	PassphraseSaved bool `json:"passphrase_saved"`
}

func (s *Server) handleGetRemote(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rs, err := s.remoteSettings(ctx)
	if err != nil {
		s.log.Error("load cloud backup settings", "err", err)
	}
	fp := s.passphraseFingerprint(ctx)
	_, keys := s.remoteCredentials(ctx)
	dto := remoteSettingsDTO{remoteSettings: rs, KeysSet: keys, PassphraseSet: fp != "",
		PassphraseConfirmed: fp != "" && rs.ConfirmedPassphrase == fp}
	dto.ConfirmedPassphrase = ""
	st := s.remoteStatus(ctx)
	st.LastAlertAt = 0
	httpx.JSON(w, http.StatusOK, map[string]any{"settings": dto, "status": st, "uploading": s.remoteRunning.Load()})
}

// parseRemote validates the connection fields of a request and returns the
// keys to use: the typed ones, or the saved ones if the destination is
// unchanged (saved keys are never sent anywhere new).
func (s *Server) parseRemote(ctx context.Context, in remoteInput) (offsite.Target, offsite.Credentials, map[string]string) {
	t := offsite.Target{Endpoint: in.Endpoint, Region: in.Region, Bucket: in.Bucket, Prefix: in.Prefix}
	errs := t.Normalize()
	cred := offsite.Credentials{AccessKey: strings.TrimSpace(in.AccessKey), SecretKey: strings.TrimSpace(in.SecretKey)}
	if len(cred.AccessKey) > 256 || len(cred.SecretKey) > 256 {
		errs["secret_key"] = "that key is too long"
	}
	saved, _ := s.remoteSettings(ctx)
	old, have := s.remoteCredentials(ctx)
	switch {
	case cred.AccessKey != "" && cred.SecretKey != "":
	case cred.AccessKey != "" || cred.SecretKey != "":
		errs["secret_key"] = "enter both the access key and the secret key"
	case !have:
		errs["access_key"] = "enter the access key and secret key"
	case t.Endpoint != saved.Endpoint || t.Bucket != saved.Bucket:
		errs["access_key"] = "enter the keys again when changing the endpoint or bucket"
	default:
		cred = old
	}
	return t, cred, errs
}

func (s *Server) handlePutRemote(w http.ResponseWriter, r *http.Request) {
	var in remoteInput
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	// Step-up: this decides where every user's data is sent.
	if !s.requireStepUp(w, r) {
		return
	}
	ctx := r.Context()
	t, cred, errs := s.parseRemote(ctx, in)
	rng := func(field string, v, lo, hi int) {
		if v < lo || v > hi {
			errs[field] = fmt.Sprintf("must be between %d and %d", lo, hi)
		}
	}
	rng("keep_last", in.KeepLast, 1, 1000)
	rng("keep_weekly", in.KeepWeekly, 0, 520)
	rng("keep_monthly", in.KeepMonthly, 0, 600)
	saved, _ := s.remoteSettings(ctx)
	fp := s.passphraseFingerprint(ctx)
	if in.Passphrase != "" && len([]rune(in.Passphrase)) < backup.MinPassphraseLen {
		errs["passphrase"] = fmt.Sprintf("use at least %d characters", backup.MinPassphraseLen)
	}
	confirmed := in.Passphrase == "" && fp != "" && saved.ConfirmedPassphrase == fp
	if in.Enabled {
		switch {
		case fp == "" && in.Passphrase == "":
			errs["passphrase"] = "set a passphrase: cloud copies are always encrypted"
		case !confirmed && !in.PassphraseSaved:
			errs["passphrase_saved"] = "confirm that you saved the passphrase somewhere other than this server"
		}
	}
	if len(errs) > 0 {
		httpx.FieldErrors(w, errs)
		return
	}

	actor := uid(r)
	now := s.unix()
	var sealedPass string
	if in.Passphrase != "" {
		sealed, err := s.box.Seal(settingBackupPassphrase, in.Passphrase)
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		sealedPass = sealed
		h := sha256.Sum256([]byte(sealed))
		fp = hex.EncodeToString(h[:8])
	}
	rs := remoteSettings{Enabled: in.Enabled, Target: t, KeepLast: in.KeepLast, KeepWeekly: in.KeepWeekly, KeepMonthly: in.KeepMonthly}
	if confirmed || in.PassphraseSaved {
		rs.ConfirmedPassphrase = fp
	}
	raw, _ := json.Marshal(rs)
	rawKeys, _ := json.Marshal(cred) // #nosec G117 -- sealed before it is stored
	sealedKeys, err := s.box.Seal(settingRemoteKeys, string(rawKeys))
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	err = s.db.Tx(ctx, func(q *store.Queries) error {
		set := func(k, v string) error {
			return q.SetSystemSetting(ctx, store.SetSystemSettingParams{Key: k, Value: v, UpdatedAt: now, UpdatedBy: &actor})
		}
		if err := set(settingRemote, string(raw)); err != nil {
			return err
		}
		if sealedPass != "" {
			if err := set(settingBackupPassphrase, sealedPass); err != nil {
				return err
			}
		}
		return set(settingRemoteKeys, sealedKeys)
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	detail := fmt.Sprintf("enabled=%t endpoint=%s bucket=%s prefix=%s keep=%d/%dw/%dm", rs.Enabled, t.Endpoint, t.Bucket, t.Prefix,
		rs.KeepLast, rs.KeepWeekly, rs.KeepMonthly)
	if in.AccessKey != "" {
		detail += " (keys changed)"
	}
	if sealedPass != "" {
		detail += " (passphrase changed)"
	}
	s.audit(r, &actor, "", "backup_remote_settings_changed", detail)
	// A stale error or pending upload from the old settings is meaningless.
	s.updateRemoteStatus(ctx, func(st *remoteStatus) {
		st.LastError, st.LastErrorAt, st.NotDeleted, st.NotDeletedWhy = "", 0, 0, ""
		if !rs.Enabled {
			st.Pending = ""
		}
		st.LastAttemptAt = 0
	})
	s.handleGetRemote(w, r)
}

func (s *Server) handleTestRemote(w http.ResponseWriter, r *http.Request) {
	var in remoteInput
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	// Step-up: it connects, with the saved keys, to what was typed.
	if !s.requireStepUp(w, r) {
		return
	}
	t, cred, errs := s.parseRemote(r.Context(), in)
	if len(errs) > 0 {
		httpx.FieldErrors(w, errs)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	dest, err := s.openStore(t, cred)
	var refused bool
	if err == nil {
		refused, err = offsite.Probe(ctx, dest)
	}
	actor := principal(r).User
	if err != nil {
		s.audit(r, &actor.ID, actor.Username, "backup_remote_test_failed", t.Endpoint+"/"+t.Bucket)
		httpx.Error(w, http.StatusUnprocessableEntity, "connection test failed: "+truncate(err.Error(), 400))
		return
	}
	s.audit(r, &actor.ID, actor.Username, "backup_remote_tested", t.Endpoint+"/"+t.Bucket)
	httpx.JSON(w, http.StatusOK, map[string]any{"ok": true, "delete_refused": refused})
}

func (s *Server) handleListRemoteCopies(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	dest, _, err := s.remoteStore(ctx)
	var entries []backup.Entry
	if err == nil {
		entries, err = remoteCopies(ctx, dest)
	}
	if err != nil {
		httpx.Error(w, http.StatusUnprocessableEntity, "couldn't list the bucket: "+truncate(err.Error(), 400))
		return
	}
	out := make([]backupEntryDTO, len(entries))
	for i, e := range entries {
		out[i] = backupEntryDTO{Entry: e, CreatedAtUnix: e.CreatedAt.Unix()}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// handleUploadBackup copies one saved backup to the bucket now.
func (s *Server) handleUploadBackup(w http.ResponseWriter, r *http.Request) {
	rs, _ := s.remoteSettings(r.Context())
	if !rs.Enabled {
		httpx.Error(w, http.StatusConflict, "cloud copies are off")
		return
	}
	e, err := s.backups.Get(r.PathValue("name"))
	if err != nil {
		s.backupErr(w, err)
		return
	}
	if s.remoteRunning.Load() {
		httpx.Error(w, http.StatusConflict, "another upload is running; try again in a moment")
		return
	}
	actor := principal(r).User
	ctx := context.WithoutCancel(r.Context())
	go s.uploadBackup(ctx, e.Name, &actor.ID, actor.Username)
	httpx.JSON(w, http.StatusAccepted, map[string]string{"status": "started"})
}

// handleRestoreRemote fetches a cloud copy into the backup folder, verifies
// it and restores it like any saved backup.
func (s *Server) handleRestoreRemote(w http.ResponseWriter, r *http.Request) {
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
	name := r.PathValue("name")
	if _, _, ok := backup.NameInfo(name); !ok || !strings.HasSuffix(name, ".age") {
		notFound(w)
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(uploadTimeout))
	ctx := r.Context()
	if _, err := s.backups.Get(name); errors.Is(err, backup.ErrNotFound) {
		dest, _, err := s.remoteStore(ctx)
		if err != nil {
			s.backupErr(w, err)
			return
		}
		body, size, sum, err := dest.Get(ctx, name)
		if err != nil {
			s.backupErr(w, err)
			return
		}
		defer body.Close()
		stored, _ := s.backupPassphrase(ctx)
		if _, err := s.backups.Import(ctx, name, body, size, sum, stored, in.Passphrase); err != nil {
			s.backupErr(w, err)
			return
		}
		actor := principal(r).User
		s.audit(r, &actor.ID, actor.Username, "backup_fetched", name)
	}
	s.restoreSaved(w, r, name, in.Passphrase)
}
