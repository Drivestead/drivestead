package backup

import (
	"fmt"
	"sort"
	"time"
)

// Policy decides which local backups rotation removes.
//
// Only verified backups take part. Scheduled backups are kept if they are
// among the newest KeepLast, or the newest backup of one of the newest
// KeepWeekly ISO weeks, or of one of the newest KeepMonthly calendar months
// (weeks and months are counted in Location, and only those that have a
// backup count). Pre-upgrade backups beyond the newest KeepPreUpgrade are
// removed when KeepPreUpgrade > 0. Manual backups, unverified files and
// anything else are never removed automatically.
type Policy struct {
	KeepLast       int
	KeepWeekly     int
	KeepMonthly    int
	KeepPreUpgrade int // 0 = keep all
	Location       *time.Location
}

// SelectForDeletion returns the entries rotation would delete. It never
// returns the newest verified backup, whatever the policy says.
func SelectForDeletion(entries []Entry, p Policy) []Entry {
	loc := p.Location
	if loc == nil {
		loc = time.UTC
	}
	var sched, pre []Entry
	var newest *Entry
	for i := range entries {
		e := entries[i]
		if !e.Verified {
			continue
		}
		if newest == nil || e.CreatedAt.After(newest.CreatedAt) {
			newest = &entries[i]
		}
		switch e.Kind {
		case KindScheduled:
			sched = append(sched, e)
		case KindPreUpgrade:
			pre = append(pre, e)
		}
	}
	byNewest := func(s []Entry) {
		sort.Slice(s, func(i, j int) bool { return s[i].CreatedAt.After(s[j].CreatedAt) })
	}
	byNewest(sched)
	byNewest(pre)

	keep := map[string]bool{}
	if newest != nil {
		keep[newest.Name] = true
	}
	for i := 0; i < len(sched) && i < max(p.KeepLast, 1); i++ {
		keep[sched[i].Name] = true
	}
	bucket := func(n int, key func(time.Time) string) {
		seen := map[string]bool{}
		for _, e := range sched {
			if len(seen) >= n {
				return
			}
			k := key(e.CreatedAt.In(loc))
			if !seen[k] {
				seen[k] = true // sched is newest first, so this is the bucket's newest
				keep[e.Name] = true
			}
		}
	}
	bucket(p.KeepWeekly, func(t time.Time) string {
		y, w := t.ISOWeek()
		return fmt.Sprintf("%d-W%02d", y, w)
	})
	bucket(p.KeepMonthly, func(t time.Time) string { return t.Format("2006-01") })

	var out []Entry
	for _, e := range sched {
		if !keep[e.Name] {
			out = append(out, e)
		}
	}
	if p.KeepPreUpgrade > 0 {
		for i, e := range pre {
			if i >= p.KeepPreUpgrade && !keep[e.Name] {
				out = append(out, e)
			}
		}
	}
	return out
}
