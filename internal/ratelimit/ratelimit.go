// Package ratelimit provides a small in-memory token-bucket limiter.
//
// Each key (an IP address, a user ID, ...) owns a bucket of `burst` tokens
// that refills evenly over the given period. State lives in the process:
// FlowShelf is a single instance and a restart merely forgets who was
// throttled. Memory is bounded by a maximum number of keys.
package ratelimit

import (
	"sync"
	"time"
)

// DefaultMaxKeys bounds the memory of one limiter (roughly 1 MB).
const DefaultMaxKeys = 10000

// Limiter allows `burst` events per key at once and `burst` events per
// `period` in the long run. It is safe for concurrent use.
//
// Internally each key stores a single point in time: the moment its bucket
// will be full again. An event pushes that moment one interval into the
// future; it is refused when the bucket would overflow. Working with times
// instead of fractional token counts keeps the arithmetic exact.
type Limiter struct {
	// Now is the clock; tests replace it.
	Now func() time.Time

	interval time.Duration // time to regain one token
	window   time.Duration // time to regain all tokens (burst × interval)
	maxKeys  int

	mu     sync.Mutex
	fullAt map[string]time.Time
}

// New returns a limiter that permits burst events per period for each key.
// It panics on non-positive arguments, which is a programming error.
func New(burst int, period time.Duration) *Limiter {
	if burst <= 0 || period < time.Duration(burst) {
		panic("ratelimit: burst and period must be positive")
	}
	interval := period / time.Duration(burst)
	return &Limiter{
		Now:      time.Now,
		interval: interval,
		window:   interval * time.Duration(burst),
		maxKeys:  DefaultMaxKeys,
		fullAt:   make(map[string]time.Time),
	}
}

// SetMaxKeys changes how many keys are remembered at most (minimum 1).
func (l *Limiter) SetMaxKeys(n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.maxKeys = max(n, 1)
}

// Allow records one event for key. It reports whether the event is within
// the limit and, if not, how long to wait until the next one would be.
// Refused events are not counted, so hammering does not extend the wait.
func (l *Limiter) Allow(key string) (ok bool, retryAfter time.Duration) {
	now := l.Now()
	l.mu.Lock()
	defer l.mu.Unlock()

	fullAt, known := l.fullAt[key]
	if !known {
		l.makeRoom(now)
	}
	if fullAt.Before(now) {
		fullAt = now
	}
	next := fullAt.Add(l.interval)
	if wait := next.Sub(now) - l.window; wait > 0 {
		return false, wait
	}
	l.fullAt[key] = next
	return true, 0
}

// Reset forgets the key, e.g. after a successful sign-in.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fullAt, key)
}

// Sweep drops every key whose bucket has fully refilled and returns how many
// were removed. Forgetting them changes nothing: a new bucket starts full.
func (l *Limiter) Sweep() int {
	now := l.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sweep(now)
}

// Len returns the number of keys currently remembered.
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.fullAt)
}

func (l *Limiter) sweep(now time.Time) int {
	removed := 0
	for key, fullAt := range l.fullAt {
		if !fullAt.After(now) {
			delete(l.fullAt, key)
			removed++
		}
	}
	return removed
}

// makeRoom keeps the map below maxKeys before a new key is added. If nothing
// has refilled, the key closest to being full again is dropped.
func (l *Limiter) makeRoom(now time.Time) {
	if len(l.fullAt) < l.maxKeys {
		return
	}
	if l.sweep(now) > 0 && len(l.fullAt) < l.maxKeys {
		return
	}
	var soonestKey string
	var soonest time.Time
	first := true
	for key, fullAt := range l.fullAt {
		if first || fullAt.Before(soonest) {
			soonestKey, soonest, first = key, fullAt, false
		}
	}
	delete(l.fullAt, soonestKey)
}
