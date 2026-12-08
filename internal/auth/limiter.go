package auth

import (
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

// Allowed reports whether key may try again, and if not, for how long it is locked.
func (l *Limiter) Allowed(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[key]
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
	delete(l.entries, key)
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
