package app

import (
	"context"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/backup"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
)

// The admin System page: totals and health only. Nothing here returns a
// user's records, names of other people's things, secrets or file paths.

const (
	apiKeyExpiryWarning = 30 * 24 * time.Hour
	integrityTimeout    = 10 * time.Minute
	integrityLimit      = 20
	// jobsStaleAfter is how long the background loop, which ticks every
	// minute, may be quiet before the page flags it.
	jobsStaleAfter = 15 * time.Minute
)

type systemStats struct {
	Records struct {
		Users          int64 `json:"users"`
		UsersDisabled  int64 `json:"users_disabled"`
		Vehicles       int64 `json:"vehicles"`
		FuelLogs       int64 `json:"fuel_logs"`
		ServiceRecords int64 `json:"service_records"`
		Upgrades       int64 `json:"upgrades"`
		Expenses       int64 `json:"expenses"`
		Documents      int64 `json:"documents"`
		Reminders      int64 `json:"reminders"`
		Reports        int64 `json:"reports"`
		AuditEvents    int64 `json:"audit_events"`
	} `json:"records"`
	Storage struct {
		DatabaseBytes int64   `json:"database_bytes"`
		Photos        int64   `json:"photos"`
		Receipts      int64   `json:"receipts"`
		DocumentFiles int64   `json:"document_files"`
		FileBytes     int64   `json:"file_bytes"`
		DataFreeBytes *uint64 `json:"data_free_bytes"`
	} `json:"storage"`
	Backups struct {
		ScheduleOn     bool    `json:"schedule_on"`
		Count          *int    `json:"count"` // null = folder unreadable
		TotalBytes     int64   `json:"total_bytes"`
		LastSuccessAt  int64   `json:"last_success_at"`
		LastErrorAt    int64   `json:"last_error_at"`
		FreeBytes      *uint64 `json:"free_bytes"`
		SeparateVolume bool    `json:"separate_volume"`
		CloudOn        bool    `json:"cloud_on"`
		CloudLastAt    int64   `json:"cloud_last_upload_at"`
		CloudFailing   bool    `json:"cloud_failing"`
	} `json:"backups"`
	Database struct {
		SQLiteVersion string `json:"sqlite_version"`
		SchemaVersion int64  `json:"schema_version"`
		SchemaCurrent bool   `json:"schema_current"`
	} `json:"database"`
	Activity struct {
		ActiveSessions    int64 `json:"active_sessions"`
		RememberedDevices int64 `json:"remembered_devices"`
		APIKeysActive     int64 `json:"api_keys_active"`
		APIKeysExpiring   int64 `json:"api_keys_expiring"`
		FailedSignInsDay  int64 `json:"failed_sign_ins_day"`
		FailedSignInsWeek int64 `json:"failed_sign_ins_week"`
		LockoutsWeek      int64 `json:"lockouts_week"`
	} `json:"activity"`
	App struct {
		Version         string `json:"version"`
		StartedAt       int64  `json:"started_at"`
		MemoryBytes     uint64 `json:"memory_bytes"`
		EmailConfigured bool   `json:"email_configured"`
		JobsRanAt       int64  `json:"jobs_ran_at"`
		JobsOK          bool   `json:"jobs_ok"`
	} `json:"app"`
}

func (s *Server) handleSystemStats(w http.ResponseWriter, r *http.Request) {
	st, err := s.systemStats(r.Context())
	if err != nil {
		s.log.Error("system stats", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "couldn't read system statistics")
		return
	}
	httpx.JSON(w, http.StatusOK, st)
}

func (s *Server) systemStats(ctx context.Context) (*systemStats, error) {
	now := s.now()
	out := &systemStats{}

	rec, err := s.db.R.SystemRecordCounts(ctx)
	if err != nil {
		return nil, err
	}
	out.Records.Users, out.Records.UsersDisabled = rec.Users, rec.UsersDisabled
	out.Records.Vehicles, out.Records.FuelLogs = rec.Vehicles, rec.FuelLogs
	out.Records.ServiceRecords, out.Records.Upgrades = rec.ServiceRecords, rec.Upgrades
	out.Records.Expenses, out.Records.Documents = rec.Expenses, rec.Documents
	out.Records.Reminders, out.Records.Reports = rec.Reminders, rec.Reports
	out.Records.AuditEvents = rec.AuditEvents

	files, err := s.db.R.SystemFileTotals(ctx)
	if err != nil {
		return nil, err
	}
	out.Storage.Photos, out.Storage.Receipts = files.Photos, files.Receipts
	out.Storage.DocumentFiles, out.Storage.FileBytes = files.DocumentFiles, files.TotalBytes
	for _, suffix := range []string{"", "-wal"} {
		if fi, err := os.Stat(s.cfg.DBPath() + suffix); err == nil {
			out.Storage.DatabaseBytes += fi.Size()
		}
	}
	if free, err := backup.FreeSpace(s.cfg.DataDir); err == nil {
		out.Storage.DataFreeBytes = &free
	}

	sched, err := s.backupSettings(ctx)
	if err != nil {
		return nil, err
	}
	status := s.backupStatus(ctx)
	out.Backups.ScheduleOn = sched.Enabled
	out.Backups.LastSuccessAt, out.Backups.LastErrorAt = status.LastSuccessAt, status.LastErrorAt
	out.Backups.SeparateVolume = s.backupWarning == ""
	if entries, err := s.backups.List(); err != nil {
		s.log.Error("list backups", "err", err)
	} else {
		n := len(entries)
		out.Backups.Count = &n
		for _, e := range entries {
			out.Backups.TotalBytes += e.Size
		}
	}
	if free, err := s.backups.FreeBytes(); err == nil {
		out.Backups.FreeBytes = &free
	}
	remote, err := s.remoteSettings(ctx)
	if err != nil {
		return nil, err
	}
	rs := s.remoteStatus(ctx)
	out.Backups.CloudOn = remote.Enabled
	out.Backups.CloudLastAt = rs.LastUploadAt
	out.Backups.CloudFailing = remote.Enabled && rs.LastErrorAt > rs.LastUploadAt

	info, err := s.db.Info(ctx)
	if err != nil {
		return nil, err
	}
	out.Database.SQLiteVersion, out.Database.SchemaVersion = info.SQLiteVersion, info.SchemaVersion
	if out.Database.SchemaCurrent, err = s.db.MigrationsCurrent(ctx); err != nil {
		return nil, err
	}

	act, err := s.db.R.SystemActivityCounts(ctx, store.SystemActivityCountsParams{
		Now:               now.Unix(),
		SessionIdleCutoff: now.Add(-s.cfg.SessionIdleTimeout).Unix(),
		DeviceIdleCutoff:  now.Add(-s.cfg.DeviceIdleTimeout).Unix(),
		ExpiringBefore:    now.Add(apiKeyExpiryWarning).Unix(),
		SinceDay:          now.Add(-24 * time.Hour).Unix(),
		SinceWeek:         now.Add(-7 * 24 * time.Hour).Unix(),
	})
	if err != nil {
		return nil, err
	}
	out.Activity.ActiveSessions, out.Activity.RememberedDevices = act.ActiveSessions, act.RememberedDevices
	out.Activity.APIKeysActive, out.Activity.APIKeysExpiring = act.ApiKeysActive, act.ApiKeysExpiring
	out.Activity.FailedSignInsDay, out.Activity.FailedSignInsWeek = act.FailedSignInsDay, act.FailedSignInsWeek
	out.Activity.LockoutsWeek = act.LockoutsWeek

	out.App.Version = Version
	out.App.StartedAt = s.startedAt.Unix()
	out.App.MemoryBytes = residentMemory()
	out.App.EmailConfigured = s.emailConfigured(ctx)
	out.App.JobsRanAt = s.jobsRanAt.Load()
	out.App.JobsOK = out.App.JobsRanAt > 0 && now.Sub(time.Unix(out.App.JobsRanAt, 0)) < jobsStaleAfter
	return out, nil
}

// residentMemory is the process's resident set size. Go's own statistics
// miss the memory SQLite allocates, so /proc is preferred.
func residentMemory() uint64 {
	if b, err := os.ReadFile("/proc/self/status"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if rest, ok := strings.CutPrefix(line, "VmRSS:"); ok {
				if f := strings.Fields(rest); len(f) > 0 {
					if kb, err := strconv.ParseUint(f[0], 10, 64); err == nil {
						return kb << 10
					}
				}
			}
		}
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.Sys
}

// handleIntegrityCheck reads the whole database, so it runs only when an
// admin asks, one at a time.
func (s *Server) handleIntegrityCheck(w http.ResponseWriter, r *http.Request) {
	if !s.integrityRunning.CompareAndSwap(false, true) {
		httpx.Error(w, http.StatusConflict, "a database check is already running")
		return
	}
	defer s.integrityRunning.Store(false)
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(integrityTimeout + time.Minute))
	ctx, cancel := context.WithTimeout(r.Context(), integrityTimeout)
	defer cancel()

	start := s.now()
	problems, err := s.db.CheckIntegrity(ctx, integrityLimit)
	if err != nil {
		s.log.Error("integrity check", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "the database check didn't finish; see the server log")
		return
	}
	actor := principal(r).User
	result := "passed"
	if len(problems) > 0 {
		result = "found problems"
		s.log.Error("integrity check found problems", "problems", problems)
	}
	s.audit(r, &actor.ID, actor.Username, "integrity_check", result)
	httpx.JSON(w, http.StatusOK, map[string]any{
		"ok":          len(problems) == 0,
		"problems":    append([]string{}, problems...),
		"duration_ms": s.now().Sub(start).Milliseconds(),
		"checked_at":  s.unix(),
	})
}
