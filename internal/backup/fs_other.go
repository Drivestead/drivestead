//go:build !(linux || darwin)

package backup

import (
	"errors"
	"sync"
)

func freeBytes(string) (uint64, error) { return 0, errors.New("free space unknown on this platform") }

var lockMu sync.Mutex

// lockFile falls back to an in-process lock where flock is unavailable.
func lockFile(string) (func(), error) {
	if !lockMu.TryLock() {
		return nil, ErrBusy
	}
	return lockMu.Unlock, nil
}
