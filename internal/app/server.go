// Package app wires configuration, storage and HTTP handlers together.
//
// Handlers are grouped by feature, one file each (vehicles.go, fuel.go, ...).
// Adding a feature means adding a migration, a queries/*.sql file, a handler
// file and its routes in routes.go.
package app

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Drivestead/drivestead/internal/auth"
	"github.com/Drivestead/drivestead/internal/backup"
	"github.com/Drivestead/drivestead/internal/config"
	"github.com/Drivestead/drivestead/internal/db"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/offsite"
	"github.com/Drivestead/drivestead/internal/push"
	"github.com/Drivestead/drivestead/internal/secretbox"
)

// Version is set at build time with -ldflags.
var Version = "dev"

// Server holds application state shared by handlers.
type Server struct {
	cfg  *config.Config
	db   *db.DB
	log  *slog.Logger
	box  *secretbox.Box
	web  fs.FS // built frontend (dist)
	now  func() time.Time
	mail mailer

	// Brute-force protection (in memory).
	loginIPLimiter   *auth.Limiter // failed logins per client network
	loginPairLimiter *auth.Limiter // failed logins per username from one network
	loginUserLimiter *auth.Limiter // failed logins per username from everywhere; see handleLogin
	mfaLimiter       *auth.Limiter // failed MFA codes per user
	reauthLimiter    *auth.Limiter // failed password re-entry (sensitive changes) per user
	apiLimiter       *auth.RateLimiter
	sensitiveLimiter *auth.RateLimiter // email sends, setup attempts
	ssoLimiter       *auth.RateLimiter // SSO sign-ins started per client IP
	storageMu        sync.Mutex        // one upload at a time checks the limits and inserts

	updateMu        sync.Mutex        // version check settings and result
	updateTransport http.RoundTripper // nil means the default; tests replace it

	challenges   *challengeStore // pending MFA logins, email verifications
	verifySends  *sendThrottle   // address-verification emails per user
	lockNotices  *auth.Limiter   // lockout emails per user and kind
	securityMail sync.WaitGroup  // security emails being sent
	stepUp       *stepUpStore    // recent password re-entry for admin actions
	linkGrant    *stepUpStore    // password confirmed, about to link single sign-on
	sso          *ssoState
	push         pushState
	passkeys     passkeyState

	mcp   mcpState    // AI assistant access (mcp.go)
	oauth *oauthState // sign-in for AI apps (oauth.go)

	// System page (systemstats.go).
	startedAt        time.Time
	jobsRanAt        atomic.Int64 // last pass of the background loop
	integrityRunning atomic.Bool  // one database check at a time

	importMu sync.Mutex // one import (preview or commit) at a time, server-wide, to bound memory

	setupMu    sync.Mutex
	setupToken string // first-run token; empty once an account exists

	// Local backups (backups.go).
	backups        *backup.Local
	backupWarning  string      // shown in Admin when the folder is risky
	backupRunning  atomic.Bool // one backup at a time in this process (flock covers the CLI)
	backupStatusMu sync.Mutex
	remoteRunning  atomic.Bool                                                      // one upload to cloud storage at a time
	newStore       func(offsite.Target, offsite.Credentials) (offsite.Store, error) // nil = S3; tests replace it

	// restartFn is called after a restore is staged (exits the process so the
	// container restart policy brings it back up).
	restartFn func()
}

// Options configures New.
type Options struct {
	Config  *config.Config
	DB      *db.DB
	Logger  *slog.Logger
	Box     *secretbox.Box
	WebFS   fs.FS
	Mailer  mailer // nil = real SMTP
	Restart func()
}

// New builds a Server.
func New(ctx context.Context, o Options) (*Server, error) {
	s := &Server{
		cfg:              o.Config,
		db:               o.DB,
		log:              o.Logger,
		box:              o.Box,
		web:              o.WebFS,
		now:              time.Now,
		mail:             o.Mailer,
		loginIPLimiter:   auth.NewLimiter(20, 15*time.Minute, 15*time.Minute),
		loginPairLimiter: auth.NewLimiter(8, 15*time.Minute, 15*time.Minute),
		loginUserLimiter: auth.NewLimiter(30, 15*time.Minute, 15*time.Minute),
		mfaLimiter:       auth.NewLimiter(6, 15*time.Minute, 15*time.Minute),
		reauthLimiter:    auth.NewLimiter(6, 15*time.Minute, 15*time.Minute),
		apiLimiter:       auth.NewRateLimiter(600, 120),
		sensitiveLimiter: auth.NewRateLimiter(10, 5),
		challenges:       newChallengeStore(),
		verifySends:      newSendThrottle(emailCodeCooldown, emailCodeMaxPerHr, emailCodeMaxWindow),
		lockNotices:      auth.NewLimiter(1, lockNoticeEvery, lockNoticeEvery),
		stepUp:           newStepUpStore(),
		linkGrant:        newStepUpStore(),
		ssoLimiter:       auth.NewRateLimiter(20, 10),
		restartFn:        o.Restart,
		mcp:              newMCPState(),
		oauth:            newOAuthState(),
	}
	if s.mail == nil {
		s.mail = smtpMailer{}
	}
	s.push.sender = push.NewSender(s.cfg.PushRelay)
	s.initPasskeys()
	s.startedAt = s.now()
	dir, warn := backup.ResolveDir(s.cfg.BackupDir, s.cfg.BackupDirExplicit, s.cfg.DataDir)
	s.backups = &backup.Local{Dir: dir, DataDir: s.cfg.DataDir, TmpDir: s.cfg.TmpDir(), Reserve: backup.DefaultReserve}
	s.backupWarning = warn
	if err := s.initSSO(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.routes(mux)

	var h http.Handler = mux
	// Apps look for this at the root of the host, with the path after it
	// (RFC 8414), so it is answered outside the base path too.
	if bp := s.cfg.BasePath(); bp != "" {
		inner := http.StripPrefix(bp, mux)
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/healthz" || r.URL.Path == "/readyz":
				mux.ServeHTTP(w, r) // health checks stay at the root for Docker
			case r.URL.Path == "/.well-known/oauth-authorization-server"+bp:
				r2 := r.Clone(r.Context())
				r2.URL.Path, r2.URL.RawPath = "/.well-known/oauth-authorization-server", ""
				mux.ServeHTTP(w, r2)
			case r.URL.Path == "/.well-known/oauth-protected-resource"+bp+mcpPath:
				r2 := r.Clone(r.Context())
				r2.URL.Path, r2.URL.RawPath = "/.well-known/oauth-protected-resource"+mcpPath, ""
				mux.ServeHTTP(w, r2)
			case r.URL.Path == bp:
				http.Redirect(w, r, bp+"/", http.StatusMovedPermanently)
			default:
				inner.ServeHTTP(w, r)
			}
		})
	}
	return httpx.Chain(h,
		httpx.RealIP(s.clientIPResolver(), s.log),
		httpx.Logging(s.log),
		httpx.Recover(s.log),
		httpx.SecurityHeaders(s.cfg.BaseURL.Scheme == "https"),
	)
}

// clientIPResolver builds the resolver from config.
func (s *Server) clientIPResolver() httpx.ClientIPResolver {
	return httpx.ClientIPResolver{Trusted: s.cfg.TrustedProxies, Header: s.cfg.ClientIPHeader}
}

// Background runs periodic maintenance until ctx is cancelled.
func (s *Server) Background(ctx context.Context) {
	tick := time.NewTicker(10 * time.Minute)
	defer tick.Stop()
	notify := time.NewTicker(time.Hour)
	defer notify.Stop()
	reports := time.NewTicker(reportSchedulerPeriod)
	defer reports.Stop()
	backups := time.NewTicker(time.Minute)
	defer backups.Stop()
	if s.backupWarning != "" {
		s.log.Warn("backup folder", "dir", s.backups.Dir, "warning", s.backupWarning)
	}
	s.jobsRanAt.Store(s.unix())
	go func() { // once at startup: catches up reports missed while down
		s.runRecurringExpenses(ctx)
		s.runReminderNotifications(ctx)
		s.runScheduledReports(ctx)
		s.runUpdateCheck(ctx, false)
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.loginIPLimiter.Sweep()
			s.loginPairLimiter.Sweep()
			s.loginUserLimiter.Sweep()
			s.mfaLimiter.Sweep()
			s.reauthLimiter.Sweep()
			s.apiLimiter.Sweep()
			s.sensitiveLimiter.Sweep()
			s.ssoLimiter.Sweep()
			s.mcp.sweep(s.now())
			s.oauth.sweep(s.now())
			s.sweepOAuth(ctx)
			s.challenges.sweep()
			s.passkeys.logins.sweep()
			s.passkeys.limiter.Sweep()
			s.verifySends.sweep()
			s.lockNotices.Sweep()
			s.stepUp.sweep(s.now())
			s.linkGrant.sweep(s.now())
			s.sso.sweep()
			now := s.now()
			if n, err := s.db.W.DeleteExpiredSessions(ctx, store.DeleteExpiredSessionsParams{
				Now:        now.Unix(),
				IdleCutoff: now.Add(-s.cfg.SessionIdleTimeout).Unix(),
			}); err != nil {
				s.log.Error("session cleanup", "err", err)
			} else if n > 0 {
				s.log.Debug("expired sessions removed", "count", n)
			}
			if n, err := s.db.W.DeleteExpiredDevices(ctx, store.DeleteExpiredDevicesParams{
				Now:        now.Unix(),
				IdleCutoff: now.Add(-s.cfg.DeviceIdleTimeout).Unix(),
			}); err != nil {
				s.log.Error("trusted device cleanup", "err", err)
			} else if n > 0 {
				s.log.Debug("expired trusted devices removed", "count", n)
			}
			s.pruneAuditLog(ctx)
		case <-notify.C:
			s.runRecurringExpenses(ctx)
			s.runReminderNotifications(ctx)
			s.runUpdateCheck(ctx, false)
		case <-reports.C:
			s.runScheduledReports(ctx)
		case <-backups.C:
			s.jobsRanAt.Store(s.unix())
			s.backupTick(ctx)
		}
	}
}

// runRecurringExpenses creates due recurring expenses, logging failures.
func (s *Server) runRecurringExpenses(ctx context.Context) {
	if err := s.generateRecurringExpenses(ctx, 0); err != nil && ctx.Err() == nil {
		s.log.Error("recurring expenses", "err", err)
	}
}

// --- request helpers ---

func pathID(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id, err == nil && id > 0
}

func notFound(w http.ResponseWriter) { httpx.Error(w, http.StatusNotFound, "not found") }

func badRequest(w http.ResponseWriter, msg string) { httpx.Error(w, http.StatusBadRequest, msg) }

// dbErr maps storage errors to responses. sql.ErrNoRows is a 404, which is
// also what a user gets for another user's IDs (no existence oracle).
func (s *Server) dbErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		notFound(w)
	case isConstraint(err, "UNIQUE"):
		httpx.Error(w, http.StatusConflict, "a record with these values already exists")
	case isConstraint(err, "FOREIGN KEY"):
		httpx.Error(w, http.StatusConflict, "record is referenced by or refers to missing data")
	case isConstraint(err, "CHECK"):
		httpx.Error(w, http.StatusUnprocessableEntity, "value out of range")
	case errors.Is(err, context.Canceled):
		// client went away
	default:
		s.log.Error("database error", "req_id", httpx.RequestID(r), "err", err)
		httpx.Error(w, http.StatusInternalServerError, "internal error")
	}
}

func isConstraint(err error, kind string) bool {
	if err == nil {
		return false
	}
	msg := strings.ToUpper(err.Error())
	return strings.Contains(msg, "CONSTRAINT FAILED") && strings.Contains(msg, kind)
}

func (s *Server) unix() int64 { return s.now().Unix() }

// audit records a security event. Failures are logged, never surfaced.
func (s *Server) audit(r *http.Request, userID *int64, username, event, detail string) {
	s.auditVehicle(r, userID, username, event, detail, nil)
}

// auditVehicle is audit for an entry about one vehicle, which the log can
// then be filtered by. A vehicle with no ID (just deleted) keeps its name.
func (s *Server) auditVehicle(r *http.Request, userID *int64, username, event, detail string, vehicle *store.Vehicle) {
	ua := r.UserAgent()
	if len(ua) > 300 {
		ua = ua[:300]
	}
	ip := httpx.ClientIP(r)
	// Keep the name on the entry, so it survives the account.
	if p := principal(r); username == "" && p != nil && userID != nil && *userID == p.User.ID {
		username = p.User.Username
	}
	var vehicleID *int64
	var label *string
	if vehicle != nil {
		if vehicle.ID != 0 {
			vehicleID = &vehicle.ID
		}
		label = strPtrOrNil(truncate(vehicleName(*vehicle), 200))
	}
	err := s.db.W.InsertAuthEvent(context.WithoutCancel(r.Context()), store.InsertAuthEventParams{
		UserID:            userID,
		UsernameAttempted: strPtrOrNil(truncate(username, 64)),
		Event:             event,
		Detail:            strPtrOrNil(truncate(detail, 300)),
		Ip:                strPtrOrNil(ip),
		UserAgent:         strPtrOrNil(ua),
		CreatedAt:         s.unix(),
		VehicleID:         vehicleID,
		VehicleName:       label,
	})
	if err != nil {
		s.log.Error("audit write failed", "event", event, "err", err)
	}
	s.log.Info("auth event", "event", event, "user_id", userID, "ip", ip)
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func strPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
