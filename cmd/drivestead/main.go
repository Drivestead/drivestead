// Command drivestead is the Drivestead server and admin CLI.
//
//	drivestead [serve]                       run the web server (default)
//	drivestead healthcheck                   probe /healthz (for Docker HEALTHCHECK)
//	drivestead migrate                       apply database migrations and exit
//	drivestead create-admin -username NAME   create an admin account
//	drivestead reset-password -username NAME set a new password for an account
//	drivestead reset-mfa -username NAME      remove two-factor auth from an account
//	drivestead backup [-kind KIND]           make a verified backup in the backup folder
//	                                  (KIND: manual (default) or pre-upgrade)
//	drivestead backup -out FILE|-            write a raw backup archive to FILE (- = stdout)
//	drivestead restore FILE                  stage a backup; applied at next start
//	drivestead version
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // embed the zone database: distroless has no /usr/share/zoneinfo

	"golang.org/x/term"

	"github.com/Drivestead/drivestead/internal/app"
	"github.com/Drivestead/drivestead/internal/auth"
	"github.com/Drivestead/drivestead/internal/backup"
	"github.com/Drivestead/drivestead/internal/brand"
	"github.com/Drivestead/drivestead/internal/config"
	"github.com/Drivestead/drivestead/internal/db"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/secretbox"
	"github.com/Drivestead/drivestead/web"
)

// exitRestart is the exit code after a staged restore; any Docker restart
// policy (including on-failure) brings the container back up to apply it.
const exitRestart = 3

func main() {
	cmd := "serve"
	args := os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve()
	case "healthcheck":
		err = healthcheck()
	case "migrate":
		err = withApp(func(ctx context.Context, _ *config.Config, _ *db.DB, _ *app.Server) error { return nil })
	case "create-admin":
		err = createUser(args)
	case "reset-password":
		err = resetPassword(args)
	case "reset-mfa":
		err = resetMFA(args)
	case "backup":
		err = runBackup(args)
	case "restore":
		err = runRestore(args)
	case "version":
		fmt.Println(app.Version)
	default:
		err = fmt.Errorf("unknown command %q", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func newLogger(c *config.Config) *slog.Logger {
	opts := &slog.HandlerOptions{Level: c.LogLevel}
	if c.LogFormat == "text" {
		return slog.New(slog.NewTextHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewJSONHandler(os.Stderr, opts))
}

// prepareDataDir creates the data folders. clean (server start only)
// clears leftovers from interrupted backups and uploads; CLI commands run
// with docker exec next to a live server must not, or they would delete
// the server's in-progress temp files.
func prepareDataDir(c *config.Config, clean bool) error {
	for _, d := range []string{c.DataDir, c.UploadsDir(), c.TmpDir()} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("create %s: %w (is the /data volume writable by uid 65532?)", d, err)
		}
	}
	if !clean {
		return nil
	}
	entries, _ := os.ReadDir(c.TmpDir())
	for _, e := range entries {
		_ = os.RemoveAll(filepath.Join(c.TmpDir(), e.Name()))
	}
	return nil
}

// withApp loads config, opens and migrates the DB and builds the server.
// CLI commands are often run with docker exec beside the live server, so
// this neither clears temp files nor applies a staged restore (serve does
// both at start, before opening the database).
func withApp(fn func(ctx context.Context, c *config.Config, d *db.DB, s *app.Server) error) error {
	return withAppOpts(true, fn)
}

// withAppOpts is withApp with migrations optional: a pre-upgrade backup
// must capture the database exactly as the old version left it.
func withAppOpts(migrate bool, fn func(ctx context.Context, c *config.Config, d *db.DB, s *app.Server) error) error {
	c, err := config.Load()
	if err != nil {
		return err
	}
	log := newLogger(c)
	ctx := context.Background()
	if err := prepareDataDir(c, false); err != nil {
		return err
	}
	d, err := db.Open(ctx, c.DBPath())
	if err != nil {
		return err
	}
	defer d.Close()
	if migrate {
		if err := upgradeDB(ctx, c, d, log, false); err != nil {
			return err
		}
	}
	box, err := secretbox.Load(c.SecretKey, c.DataDir)
	if err != nil {
		return err
	}
	s, err := app.New(ctx, app.Options{Config: c, DB: d, Logger: log, Box: box, WebFS: web.Dist()})
	if err != nil {
		return err
	}
	return fn(ctx, c, d, s)
}

// upgradeDB applies pending migrations. A database from an earlier version is
// backed up first, and left alone if that fails. One that was restored a
// moment ago is a backup already.
func upgradeDB(ctx context.Context, c *config.Config, d *db.DB, log *slog.Logger, restored bool) error {
	pending, err := d.UpgradePending(ctx)
	if err != nil {
		return fmt.Errorf("read the database version: %w", err)
	}
	switch {
	case len(pending) == 0:
	case restored:
		log.Info("database upgrade needed; the backup it was restored from is the way back", "migrations", pending)
	case !c.UpgradeBackup:
		log.Warn("database upgrade needed; no backup is made because DRIVESTEAD_UPGRADE_BACKUP is off", "migrations", pending)
	default:
		log.Info("database upgrade needed; making a backup first", "migrations", pending)
		dir, name, made, err := backupBeforeUpgrade(ctx, c, d, log)
		if err != nil {
			return fmt.Errorf("the database was NOT upgraded, because the backup before it failed: %w. "+
				"Your data is unchanged and the earlier version still works with it. Fix the cause and start again, "+
				"or make a backup yourself and set DRIVESTEAD_UPGRADE_BACKUP=false for one start", err)
		}
		if made {
			log.Info("backup before the upgrade is ready", "file", filepath.Join(dir, name))
		} else {
			log.Info("using the pre-upgrade backup made just before", "file", filepath.Join(dir, name))
		}
	}
	return d.Migrate(ctx, log)
}

func backupBeforeUpgrade(ctx context.Context, c *config.Config, d *db.DB, log *slog.Logger) (dir, name string, made bool, err error) {
	box, err := secretbox.Load(c.SecretKey, c.DataDir)
	if err != nil {
		return "", "", false, err
	}
	s, err := app.New(ctx, app.Options{Config: c, DB: d, Logger: log, Box: box, WebFS: web.Dist()})
	if err != nil {
		return "", "", false, err
	}
	name, made, err = s.BackupBeforeUpgrade(ctx)
	dir, _ = s.BackupDir()
	return dir, name, made, err
}

// answerWhileUpgrading keeps the port open during an upgrade, since a large
// backup can take minutes: the health check passes, so nothing restarts the
// container halfway, and everything else says to wait. The returned function
// frees the port.
func answerWhileUpgrading(ctx context.Context, c *config.Config, d *db.DB, log *slog.Logger) (stop func()) {
	if pending, err := d.UpgradePending(ctx); err != nil || len(pending) == 0 {
		return func() {}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"upgrading"}`))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Retry-After", "15")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(brand.Name + " is backing up and upgrading its database. Try again in a minute.\n"))
	})
	srv := &http.Server{Addr: c.ListenAddr, Handler: mux, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 10 * time.Second, MaxHeaderBytes: 16 << 10, ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelWarn)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			log.Warn("can't answer health checks during the upgrade", "err", err)
		}
	}()
	return func() { _ = srv.Close(); <-done }
}

func serve() error {
	c, err := config.Load()
	if err != nil {
		return err
	}
	log := newLogger(c)
	slog.SetDefault(log)
	log.Info("starting "+brand.Name, "version", app.Version, "config", c)
	if len(c.LegacyNames) > 0 {
		log.Warn("old VET_ setting names are in use; rename them to DRIVESTEAD_ (the old names still work)", "settings", c.LegacyNames)
	}

	if err := prepareDataDir(c, true); err != nil {
		return err
	}
	restored, err := backup.Apply(c.DataDir)
	if err != nil {
		log.Error("restore failed; starting with existing data", "err", err)
	} else if restored {
		log.Warn("restored data from backup; previous data kept in a pre-restore-* folder under the data dir")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	d, err := db.Open(ctx, c.DBPath())
	if err != nil {
		return err
	}
	defer d.Close()
	stopWaiting := answerWhileUpgrading(ctx, c, d, log)
	err = upgradeDB(ctx, c, d, log, restored)
	stopWaiting()
	if err != nil {
		return err
	}
	if _, err := d.R.GetMeta(ctx, "instance_id"); err != nil {
		_ = d.W.SetMeta(ctx, store.SetMetaParams{Key: "instance_id", Value: auth.RandomToken(16)})
		_ = d.W.SetMeta(ctx, store.SetMetaParams{Key: "created_at", Value: time.Now().UTC().Format(time.RFC3339)})
	}
	box, err := secretbox.Load(c.SecretKey, c.DataDir)
	if err != nil {
		return err
	}

	restart := make(chan struct{}, 1)
	srv, err := app.New(ctx, app.Options{
		Config: c, DB: d, Logger: log, Box: box, WebFS: web.Dist(),
		Restart: func() { restart <- struct{}{} },
	})
	if err != nil {
		return err
	}

	// Optional bootstrap admin from the environment.
	if c.AdminUsername != "" {
		if n, err := d.R.CountUsers(ctx); err == nil && n == 0 {
			if _, err := srv.CreateUser(ctx, c.AdminUsername, c.AdminPassword, "", app.RoleAdmin); err != nil {
				return fmt.Errorf("create bootstrap admin: %w", err)
			}
			log.Warn("created bootstrap admin from DRIVESTEAD_ADMIN_USERNAME; remove DRIVESTEAD_ADMIN_PASSWORD from the environment now", "username", c.AdminUsername)
		}
	}
	if tok, err := srv.EnsureSetupToken(ctx); err != nil {
		return err
	} else if tok != "" {
		// One-time token, invalid as soon as the first account exists. It is
		// logged deliberately: it's how the owner proves they control the
		// host before claiming the admin account.
		log.Warn("FIRST-RUN SETUP: no accounts exist. Open the app and enter this setup token to create the admin account.",
			"setup_token", tok)
	}

	httpSrv := &http.Server{
		Addr:              c.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       2 * time.Minute,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	go srv.Background(ctx)

	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", c.ListenAddr, "base_url", c.BaseURL.String())
		errc <- httpSrv.ListenAndServe()
	}()

	code := 0
	select {
	case <-ctx.Done():
		log.Info("shutting down")
	case <-restart:
		log.Warn("restarting to apply restored backup")
		code = exitRestart
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	shutCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutCtx)
	srv.WaitSecurityMail(shutCtx)
	stop()
	d.Close()
	if code != 0 {
		os.Exit(code)
	}
	return nil
}

func healthcheck() error {
	addr := config.Env("DRIVESTEAD_LISTEN_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/healthz") // #nosec G704 -- fixed loopback URL for the container health check
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

func readPassword(file string) (string, error) {
	if file != "" {
		b, err := os.ReadFile(file) // #nosec G304 -- path comes from operator config or is validated/constructed server-side
		return strings.TrimRight(string(b), "\r\n"), err
	}
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stderr, "New password: ")
		p1, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		fmt.Fprint(os.Stderr, "Repeat password: ")
		p2, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		if string(p1) != string(p2) {
			return "", errors.New("passwords do not match")
		}
		return string(p1), nil
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", errors.New("provide the password on stdin or with -password-file")
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func createUser(args []string) error {
	fs := flag.NewFlagSet("create-admin", flag.ExitOnError)
	username := fs.String("username", "", "username (required)")
	email := fs.String("email", "", "email address (optional)")
	pwFile := fs.String("password-file", "", "read the password from this file instead of stdin")
	_ = fs.Parse(args)
	if *username == "" {
		return errors.New("-username is required")
	}
	pw, err := readPassword(*pwFile)
	if err != nil {
		return err
	}
	if err := auth.ValidatePassword(pw, *username); err != nil {
		return err
	}
	return withApp(func(ctx context.Context, _ *config.Config, _ *db.DB, s *app.Server) error {
		u, err := s.CreateUser(ctx, *username, pw, *email, app.RoleAdmin)
		if err != nil {
			return err
		}
		fmt.Printf("created admin %q (id %d)\n", u.Username, u.ID)
		return nil
	})
}

func resetPassword(args []string) error {
	fs := flag.NewFlagSet("reset-password", flag.ExitOnError)
	username := fs.String("username", "", "username (required)")
	pwFile := fs.String("password-file", "", "read the password from this file instead of stdin")
	_ = fs.Parse(args)
	if *username == "" {
		return errors.New("-username is required")
	}
	pw, err := readPassword(*pwFile)
	if err != nil {
		return err
	}
	if err := auth.ValidatePassword(pw, *username); err != nil {
		return err
	}
	return withApp(func(ctx context.Context, _ *config.Config, d *db.DB, s *app.Server) error {
		u, err := d.R.GetUserByUsername(ctx, *username)
		if err != nil {
			return fmt.Errorf("user %q not found", *username)
		}
		h, err := auth.HashPassword(ctx, pw)
		if err != nil {
			return err
		}
		if err := d.W.UpdateUserPassword(ctx, store.UpdateUserPasswordParams{PasswordHash: h, Now: time.Now().Unix(), ID: u.ID}); err != nil {
			return err
		}
		_, _ = d.W.SetUserDisabled(ctx, store.SetUserDisabledParams{DisabledAt: nil, Now: time.Now().Unix(), ID: u.ID})
		_, _ = d.W.DeleteUserDevices(ctx, u.ID)
		_ = d.W.DeleteUserPush(ctx, u.ID)
		if _, err := d.W.DeleteUserPasskeys(ctx, u.ID); err != nil {
			return err
		}
		if err := d.W.DeleteUserOAuthGrants(ctx, u.ID); err != nil {
			return err
		}
		_ = d.W.DeleteUserSessions(ctx, u.ID)
		fmt.Printf("password reset for %q; all sessions and trusted devices signed out, passkeys removed\n", u.Username)
		s.CommandLineNotice(ctx, u, "Your "+brand.Name+" password was changed",
			"A new password was set for your "+brand.Name+" account on the server. Every device was signed out and your passkeys were removed.")
		return nil
	})
}

func resetMFA(args []string) error {
	fs := flag.NewFlagSet("reset-mfa", flag.ExitOnError)
	username := fs.String("username", "", "username (required)")
	_ = fs.Parse(args)
	if *username == "" {
		return errors.New("-username is required")
	}
	return withApp(func(ctx context.Context, _ *config.Config, d *db.DB, s *app.Server) error {
		u, err := d.R.GetUserByUsername(ctx, *username)
		if err != nil {
			return fmt.Errorf("user %q not found", *username)
		}
		if err := d.W.SetMFA(ctx, store.SetMFAParams{MfaMethod: "none", TotpSecretEnc: nil, Now: time.Now().Unix(), ID: u.ID}); err != nil {
			return err
		}
		_ = d.W.DeleteRecoveryCodes(ctx, u.ID)
		_, _ = d.W.DeleteUserDevices(ctx, u.ID)
		_ = d.W.DeleteUserPush(ctx, u.ID)
		if _, err := d.W.DeleteUserPasskeys(ctx, u.ID); err != nil {
			return err
		}
		if err := d.W.DeleteUserOAuthGrants(ctx, u.ID); err != nil {
			return err
		}
		_ = d.W.DeleteUserSessions(ctx, u.ID)
		fmt.Printf("two-factor authentication and passkeys removed for %q\n", u.Username)
		s.CommandLineNotice(ctx, u, "Two-factor sign-in changed on your "+brand.Name+" account",
			"Two-factor sign-in was turned off for your "+brand.Name+" account on the server. Every device was signed out and your passkeys were removed.")
		return nil
	})
}

func runBackup(args []string) error {
	fs := flag.NewFlagSet("backup", flag.ExitOnError)
	out := fs.String("out", "", `write a raw, unencrypted archive to this file, or "-" for stdout, instead of the backup folder`)
	kind := fs.String("kind", string(backup.KindManual), "backup type for the backup folder: manual or pre-upgrade")
	_ = fs.Parse(args)
	k := backup.Kind(*kind)
	if k != backup.KindManual && k != backup.KindPreUpgrade {
		return errors.New("-kind must be manual or pre-upgrade")
	}
	return withAppOpts(false, func(ctx context.Context, c *config.Config, d *db.DB, s *app.Server) error {
		switch *out {
		case "":
			// Into the backup folder: verified, checksummed, encrypted if
			// enabled, listed in Admin → Backup, rotated by its kind's rules.
			e, err := s.RunBackup(ctx, k, nil, "cli")
			if err != nil {
				return err
			}
			dir, warn := s.BackupDir()
			if warn != "" {
				fmt.Fprintln(os.Stderr, "warning:", warn)
			}
			fmt.Println(filepath.Join(dir, e.Name))
			return nil
		case "-":
			// Stream to stdout (logs go to stderr), e.g.
			// docker exec drivestead /drivestead backup -out - > drivestead-backup.tar.gz
			return backup.Write(ctx, d.Write, c.DataDir, app.Version, os.Stdout)
		}
		f, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- path given by the operator on the command line
		if err != nil {
			return err
		}
		if err := backup.Write(ctx, d.Write, c.DataDir, app.Version, f); err != nil {
			f.Close()
			os.Remove(*out)
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		fmt.Println(*out)
		return nil
	})
}

func runRestore(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: drivestead restore FILE")
	}
	c, err := config.Load()
	if err != nil {
		return err
	}
	f, err := os.Open(args[0]) // #nosec G703 -- path given by the operator on the command line
	if err != nil {
		return err
	}
	defer f.Close()
	man, err := backup.Stage(context.Background(), f, c.DataDir)
	if err != nil {
		return err
	}
	fmt.Printf("backup from %s verified and staged; restart the container to apply it\n", man.CreatedAt)
	return nil
}
