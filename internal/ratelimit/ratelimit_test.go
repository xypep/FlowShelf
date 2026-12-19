package ratelimit

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newLimiter(burst int, period time.Duration) (*Limiter, *clock) {
	c := &clock{t: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	l := New(burst, period)
	l.Now = c.now
	return l, c
}

func TestBurstThenBlocked(t *testing.T) {
	l, _ := newLimiter(3, time.Minute)
	for i := 1; i <= 3; i++ {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("event %d was blocked, the first 3 must pass", i)
		}
	}
	ok, retry := l.Allow("a")
	if ok {
		t.Fatal("4th event passed, limit is 3")
	}
	if retry != 20*time.Second {
		t.Errorf("retryAfter = %v, want 20s (one token per 20s)", retry)
	}
}

func TestKeysAreIndependent(t *testing.T) {
	l, _ := newLimiter(1, time.Minute)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("a blocked")
	}
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("a passed twice")
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Error("b was blocked because of a")
	}
}

func TestRefillOverTime(t *testing.T) {
	l, c := newLimiter(2, time.Minute) // one token every 30s
	l.Allow("a")
	l.Allow("a")
	c.advance(29 * time.Second)
	ok, retry := l.Allow("a")
	if ok {
		t.Fatal("passed before a token was regained")
	}
	if retry != time.Second {
		t.Errorf("retryAfter = %v, want 1s", retry)
	}
	c.advance(time.Second)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("blocked although one token was regained")
	}
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("only one token should have been regained")
	}
	// A long pause never gives more than the burst.
	c.advance(24 * time.Hour)
	passed := 0
	for range 10 {
		if ok, _ := l.Allow("a"); ok {
			passed++
		}
	}
	if passed != 2 {
		t.Errorf("after a long pause %d events passed, want 2", passed)
	}
}

func TestBlockedAttemptsDoNotExtendTheWait(t *testing.T) {
	l, c := newLimiter(1, time.Minute)
	l.Allow("a")
	for range 50 {
		c.advance(time.Second)
		l.Allow("a") // hammering while blocked
	}
	c.advance(10 * time.Second) // 60s since the allowed event
	if ok, _ := l.Allow("a"); !ok {
		t.Error("hammering while blocked pushed the next allowed event back")
	}
}

func TestReset(t *testing.T) {
	l, _ := newLimiter(1, time.Hour)
	l.Allow("a")
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("limit not reached")
	}
	l.Reset("a")
	if ok, _ := l.Allow("a"); !ok {
		t.Error("blocked after Reset")
	}
	l.Reset("unknown") // must not panic
}

func TestSweepRemovesOnlyRefilledKeys(t *testing.T) {
	l, c := newLimiter(2, time.Minute)
	l.Allow("old")
	c.advance(45 * time.Second)
	l.Allow("recent")
	c.advance(20 * time.Second) // old: 65s → full again, recent: 20s → not yet
	if removed := l.Sweep(); removed != 1 {
		t.Errorf("Sweep removed %d keys, want 1", removed)
	}
	if l.Len() != 1 {
		t.Errorf("Len = %d, want 1", l.Len())
	}
	// "recent" kept its state: one token left, then blocked.
	l.Allow("recent")
	if ok, _ := l.Allow("recent"); ok {
		t.Error("sweep forgot a key that was still limited")
	}
}

func TestMemoryIsBounded(t *testing.T) {
	l, c := newLimiter(1, time.Hour)
	l.SetMaxKeys(100)
	for i := range 1000 {
		c.advance(time.Millisecond)
		l.Allow(fmt.Sprintf("key-%d", i))
		if l.Len() > 100 {
			t.Fatalf("Len = %d after %d keys, limit is 100", l.Len(), i+1)
		}
	}
	// The most recent keys are still throttled, the oldest were dropped.
	if ok, _ := l.Allow("key-999"); ok {
		t.Error("the newest key lost its state")
	}
	if ok, _ := l.Allow("key-0"); !ok {
		t.Error("the oldest key should have been evicted")
	}
}

func TestFullMapPrefersDroppingRefilledKeys(t *testing.T) {
	l, c := newLimiter(1, time.Minute)
	l.SetMaxKeys(2)
	l.Allow("a")
	c.advance(2 * time.Minute) // a is full again
	l.Allow("b")
	l.Allow("c") // map full → a is swept, b stays
	if ok, _ := l.Allow("b"); ok {
		t.Error("b was dropped although a refilled key was available")
	}
}

func TestConcurrentUse(t *testing.T) {
	l := New(50, time.Hour)
	var passed atomic.Int64
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				if ok, _ := l.Allow("shared"); ok {
					passed.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	if passed.Load() != 50 {
		t.Errorf("%d of 400 concurrent events passed, want exactly 50", passed.Load())
	}
}

func TestNewRejectsNonsense(t *testing.T) {
	for _, tc := range []struct {
		burst  int
		period time.Duration
	}{{0, time.Minute}, {-1, time.Minute}, {5, 0}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("New(%d, %v) did not panic", tc.burst, tc.period)
				}
			}()
			New(tc.burst, tc.period)
		}()
	}
}
