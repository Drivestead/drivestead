package app

import (
	"context"
	"fmt"

	"github.com/Drivestead/drivestead/internal/backup"
	"github.com/Drivestead/drivestead/internal/media"
)

// storageRefusal says why a processed upload may not be stored, or "" if it
// may. Two limits keep uploads from filling the disk, which would also stop
// backups: a total per vehicle owner (DRIVESTEAD_USER_STORAGE_MB) and a floor of
// free space on the data volume (DRIVESTEAD_MIN_FREE_MB). Either can be 0 (off).
//
// The caller holds s.storageMu until the file's row is inserted, so uploads
// running side by side can't pass the same check. Thumbnails aren't counted
// against the owner.
func (s *Server) storageRefusal(ctx context.Context, ownerID int64, res *media.Result) (string, error) {
	if floor := s.cfg.MinFreeBytes; floor > 0 {
		// A platform that can't report free space is not refused.
		if free, err := backup.FreeSpace(s.cfg.DataDir); err == nil && free < uint64(floor)+uint64(len(res.Data)+len(res.Thumb)) {
			s.log.Warn("upload refused: low disk space", "free_bytes", free, "floor_bytes", floor)
			return "the server is low on disk space; ask your administrator", nil
		}
	}
	if quota := s.cfg.UserStorageBytes; quota > 0 {
		used, err := s.db.R.UserStorageBytes(ctx, ownerID)
		if err != nil {
			return "", err
		}
		if used+int64(len(res.Data)) > quota {
			return fmt.Sprintf("this would pass the %d MB storage limit for the vehicle's owner; delete some files or ask your administrator", quota>>20), nil
		}
	}
	return "", nil
}
