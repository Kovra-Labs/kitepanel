package auth

import (
	"net/netip"
	"sync"
	"time"
)

// Limiter is an in-memory failed-attempt counter with lockout, keyed by IP or user.
type Limiter struct {
	mu      sync.Mutex
	max     int
	window  time.Duration
	lockout time.Duration
	entries map[string]*limitEntry
}

type limitEntry struct {
	fails       int
	first       time.Time
	lockedUntil time.Time
}

func NewLimiter(max int, window, lockout time.Duration) *Limiter {
	l := &Limiter{max: max, window: window, lockout: lockout, entries: map[string]*limitEntry{}}
	go l.gc()
	return l
}

// limitKey groups IPv6 addresses by their /64: one visitor owns at least that many, so
// counting single addresses would limit nobody.
func limitKey(key string) string {
	a, err := netip.ParseAddr(key)
	if err != nil {
		return key // a user name
	}
	if a = a.Unmap().WithZone(""); a.Is4() {
		return a.String()
	}
	return netip.PrefixFrom(a, 64).Masked().String()
}

// Allowed reports whether key may try again, and if not, for how long it is locked.
func (l *Limiter) Allowed(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[limitKey(key)]
	if e == nil {
		return true, 0
	}
	if d := time.Until(e.lockedUntil); d > 0 {
		return false, d
	}
	return true, 0
}

func (l *Limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fail(limitKey(key))
}

// Take counts an attempt before its outcome is known and reports whether it may go on.
// Call Reset when it succeeds.
func (l *Limiter) Take(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	key = limitKey(key)
	if e := l.entries[key]; e != nil && time.Now().Before(e.lockedUntil) {
		return false
	}
	l.fail(key)
	return true
}

func (l *Limiter) fail(key string) {
	now := time.Now()
	e := l.entries[key]
	if e == nil || now.Sub(e.first) > l.window {
		e = &limitEntry{first: now}
		l.entries[key] = e
	}
	e.fails++
	if e.fails >= l.max {
		e.lockedUntil = now.Add(l.lockout)
		e.fails = 0
		e.first = now
	}
}

func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	delete(l.entries, limitKey(key))
	l.mu.Unlock()
}

func (l *Limiter) gc() {
	for range time.Tick(time.Minute) {
		l.mu.Lock()
		now := time.Now()
		for k, e := range l.entries {
			if now.Sub(e.first) > l.window && now.After(e.lockedUntil) {
				delete(l.entries, k)
			}
		}
		l.mu.Unlock()
	}
}
