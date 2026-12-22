package auth

import (
	"sync"
	"time"
)

// Limiter is a fixed-window failure counter with lockout, keyed by string
// (client IP, username, ...). It is in memory: limits reset when the
// process restarts, which is acceptable for a single-container app; the
// persistent audit trail lives in auth_events.
type Limiter struct {
	mu      sync.Mutex
	max     int
	window  time.Duration
	lockout time.Duration
	entries map[string]*limiterEntry
	now     func() time.Time
}

type limiterEntry struct {
	count       int
	windowStart time.Time
	lockedUntil time.Time
}

// NewLimiter allows max failures per window, then blocks for lockout.
func NewLimiter(max int, window, lockout time.Duration) *Limiter {
	return &Limiter{max: max, window: window, lockout: lockout, entries: map[string]*limiterEntry{}, now: time.Now}
}

// Allowed reports whether key may attempt now, and if not, for how long it is blocked.
func (l *Limiter) Allowed(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[key]
	if !ok {
		return true, 0
	}
	now := l.now()
	if now.Before(e.lockedUntil) {
		return false, e.lockedUntil.Sub(now)
	}
	return true, 0
}

// Take claims one attempt before it is checked, so requests running side by
// side can't all pass while none has failed yet. ok is false while the key is
// locked. locked reports that this attempt was the last one allowed: the key
// stays locked unless the attempt succeeds and calls Release or Reset.
//
// Use Take wherever a secret can be guessed. A failed attempt needs no further
// call.
func (l *Limiter) Take(key string) (ok, locked bool, wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if e, found := l.entries[key]; found && now.Before(e.lockedUntil) {
		return false, false, e.lockedUntil.Sub(now)
	}
	return true, l.countLocked(key, now), 0
}

// Release gives back one attempt claimed with Take that turned out not to be
// a failure. Other failures under the same key still count.
func (l *Limiter) Release(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[key]
	if !ok || e.count == 0 {
		return
	}
	e.count--
	if e.count < l.max {
		e.lockedUntil = time.Time{}
	}
}

// Fail records a failure. It returns true if the key just became locked.
func (l *Limiter) Fail(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if e, ok := l.entries[key]; ok && now.Before(e.lockedUntil) {
		return false
	}
	return l.countLocked(key, now)
}

// countLocked counts one attempt against an unlocked key, starting afresh
// once the window or an earlier lockout has passed. l.mu must be held.
func (l *Limiter) countLocked(key string, now time.Time) (locked bool) {
	e, ok := l.entries[key]
	if !ok || !e.lockedUntil.IsZero() || now.Sub(e.windowStart) > l.window {
		e = &limiterEntry{windowStart: now}
		l.entries[key] = e
	}
	e.count++
	if e.count < l.max {
		return false
	}
	e.lockedUntil = now.Add(l.lockout)
	return true
}

// Reset clears a key after a success.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	delete(l.entries, key)
	l.mu.Unlock()
}

// Sweep drops stale entries; call periodically.
func (l *Limiter) Sweep() {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for k, e := range l.entries {
		if now.After(e.lockedUntil) && now.Sub(e.windowStart) > l.window {
			delete(l.entries, k)
		}
	}
}

// RateLimiter is a simple token bucket per key, for general request throttling.
type RateLimiter struct {
	mu      sync.Mutex
	rate    float64 // tokens per second
	burst   float64
	buckets map[string]*bucket
}

type bucket struct {
	tokens float64
	last   time.Time
}

// NewRateLimiter allows `burst` requests at once, refilling at perMinute/min.
func NewRateLimiter(perMinute, burst int) *RateLimiter {
	return &RateLimiter{rate: float64(perMinute) / 60, burst: float64(burst), buckets: map[string]*bucket{}}
}

// Allow consumes one token for key.
func (r *RateLimiter) Allow(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	b, ok := r.buckets[key]
	if !ok {
		b = &bucket{tokens: r.burst, last: now}
		r.buckets[key] = b
	}
	b.tokens = min(r.burst, b.tokens+now.Sub(b.last).Seconds()*r.rate)
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// Sweep drops full buckets.
func (r *RateLimiter) Sweep() {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	for k, b := range r.buckets {
		if b.tokens+now.Sub(b.last).Seconds()*r.rate >= r.burst {
			delete(r.buckets, k)
		}
	}
}
