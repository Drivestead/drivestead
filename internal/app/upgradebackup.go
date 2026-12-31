package app

// The backup made before a new version changes the database.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/backup"
)

// upgradeBackupReuse limits how old a backup may be to still count as the
// one from before this upgrade.
const upgradeBackupReuse = 24 * time.Hour

// BackupBeforeUpgrade makes a pre-upgrade backup of the database as the
// earlier version left it, and returns its name. When there is one already
// and nothing was logged after it, that one is enough: an upgrade script made
// it, or the last start did and then failed. Call it before migrating.
func (s *Server) BackupBeforeUpgrade(ctx context.Context) (name string, made bool, err error) {
	if name := s.freshUpgradeBackup(ctx); name != "" {
		return name, false, nil
	}
	e, err := s.RunBackup(ctx, backup.KindPreUpgrade, nil, "upgrade")
	if errors.Is(err, backup.ErrLowDisk) {
		return "", false, fmt.Errorf("%w; free some space and start again", err)
	}
	return e.Name, err == nil, err
}

// freshUpgradeBackup finds a verified pre-upgrade backup with nothing logged
// after it. The audit log records every sign-in and every change to a record,
// so a quiet log means that the backup still matches the database.
func (s *Server) freshUpgradeBackup(ctx context.Context) string {
	var event string
	var detail sql.NullString
	var at int64
	err := s.db.Read.QueryRowContext(ctx, `SELECT event, detail, created_at FROM auth_events
		WHERE event NOT IN ('backup_uploaded', 'backup_upload_failed', 'backup_rotated', 'backup_failed') ORDER BY id DESC LIMIT 1`).Scan(&event, &detail, &at)
	age := s.now().Sub(time.Unix(at, 0))
	if err != nil || event != "backup_created" || age < 0 || age > upgradeBackupReuse {
		return ""
	}
	name, _, _ := strings.Cut(detail.String, " ")
	e, err := s.backups.Get(name)
	if err != nil || !e.Verified || e.Kind != backup.KindPreUpgrade {
		return ""
	}
	return name
}
