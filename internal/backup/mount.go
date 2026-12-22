package backup

import (
	"bufio"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// mountOf returns the mount point that contains path, from
// /proc/self/mountinfo (Linux). ok=false means it couldn't be determined.
// A path that doesn't exist yet is resolved through its nearest existing
// parent.
func mountOf(path string) (mount string, ok bool) {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return "", false
	}
	defer f.Close()
	p := filepath.Clean(path)
	for {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
			break
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", false
		}
		parent := filepath.Dir(p)
		if parent == p {
			break
		}
		p = parent
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	best := ""
	for sc.Scan() {
		// Field 5 (index 4) is the mount point, with \040-style escapes.
		fields := strings.Fields(sc.Text())
		if len(fields) < 5 {
			continue
		}
		mp := unescapeMount(fields[4])
		if (p == mp || mp == "/" || strings.HasPrefix(p, mp+"/")) && len(mp) > len(best) {
			best = mp
		}
	}
	if sc.Err() != nil || best == "" {
		return "", false
	}
	return best, true
}

func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

// ResolveDir picks the backup folder and explains any risk with it.
//
// The default (/backups) is used only if it's a writable folder on its own
// mounted volume; otherwise backups fall back to <data>/backups with a
// warning, because a backup inside the data volume dies with it. An
// explicitly configured folder is always used, with a warning if it's
// inside the data folder or on the container's own (ephemeral) filesystem.
func ResolveDir(configured string, explicit bool, dataDir string) (dir, warning string) {
	fallback := filepath.Join(dataDir, "backups")
	onRootFS := func(p string) bool {
		m, ok := mountOf(p)
		return ok && m == "/"
	}
	if !explicit {
		l := &Local{Dir: configured}
		if onRootFS(configured) || l.Writable() != nil {
			return fallback, "No separate backup volume is mounted at " + configured +
				", so backups are stored inside the data volume (" + fallback + "). If that volume is lost or corrupted, the backups go with it. Mount a volume at " + configured + "."
		}
		return configured, ""
	}
	switch {
	case within(configured, dataDir):
		return configured, "The backup folder is inside the data folder, so losing the data volume also loses the backups. Use a separate volume."
	case onRootFS(configured):
		return configured, "The backup folder isn't on a mounted volume, so backups are lost when the container is recreated. Mount a volume there."
	}
	return configured, ""
}
