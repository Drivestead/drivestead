package app

import (
	"sync"
	"time"
)

// Limits on emailing address-verification codes, per user. A code only
// goes to the user's own address, but changing the address also sends one,
// so without a limit a signed-in account could be used to mail-bomb any
// address. The cooldown also stops double-clicks from sending twice.
const (
	emailCodeCooldown  = 60 * time.Second
	emailCodeMaxPerHr  = 6
	emailCodeMaxWindow = time.Hour
)

// sendThrottle enforces a minimum gap between sends and a cap per window,
// keyed by user ID. It is in memory, like the other limiters: a restart
// resets it, which is acceptable for a single-container app.
type sendThrottle struct {
	mu     sync.Mutex
	gap    time.Duration
	max    int
	window time.Duration
	m      map[int64]*sendRecord
	now    func() time.Time
}

type sendRecord struct {
	last        time.Time
	windowStart time.Time
	count       int
}

func newSendThrottle(gap time.Duration, max int, window time.Duration) *sendThrottle {
	return &sendThrottle{gap: gap, max: max, window: window, m: map[int64]*sendRecord{}, now: time.Now}
}

// waitLocked is how long key must wait before its next send.
func (t *sendThrottle) waitLocked(key int64, now time.Time) time.Duration {
	rec, ok := t.m[key]
	if !ok {
		return 0
	}
	var wait time.Duration
	if d := rec.last.Add(t.gap).Sub(now); d > wait {
		wait = d
	}
	if rec.count >= t.max {
		if d := rec.windowStart.Add(t.window).Sub(now); d > wait {
			wait = d
		}
	}
	return wait
}

// wait reports how long key must wait before its next send (0 = now).
func (t *sendThrottle) wait(key int64) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.waitLocked(key, t.now())
}

// reserve records a send for key if one is allowed now. It returns 0 on
// success, or how long to wait. The check and the record happen under one
// lock, so two concurrent clicks can't both send.
func (t *sendThrottle) reserve(key int64) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	if w := t.waitLocked(key, now); w > 0 {
		return w
	}
	rec, ok := t.m[key]
	if !ok || now.Sub(rec.windowStart) >= t.window {
		rec = &sendRecord{windowStart: now}
		t.m[key] = rec
	}
	rec.last = now
	rec.count++
	return 0
}

// sweep drops records that no longer limit anything.
func (t *sendThrottle) sweep() {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	for k, rec := range t.m {
		if now.Sub(rec.windowStart) >= t.window && now.Sub(rec.last) >= t.gap {
			delete(t.m, k)
		}
	}
}

// ceilSeconds rounds a wait up to whole seconds for display.
func ceilSeconds(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	return int((d + time.Second - 1) / time.Second)
}
