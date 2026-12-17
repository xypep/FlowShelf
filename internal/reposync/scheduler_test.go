package reposync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/repohost"
)

// quiet is a logger whose output tests can read.
type quiet struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (q *quiet) Write(p []byte) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.buf.Write(p)
}

func (q *quiet) String() string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.buf.String()
}

func (q *quiet) logger() *slog.Logger { return slog.New(slog.NewTextHandler(q, nil)) }

// synced adds an entry of ulli that follows a repository on the source
// and returns its ID.
func (f *fixture) synced(title string, sourceID int64, repo string) int64 {
	f.t.Helper()
	id := f.draft(f.ulli, title)
	c := releases()
	c.SourceID, c.Repo = sourceID, repo
	if _, err := f.svc.Configure(ctx, f.ulli, id, c); err != nil {
		f.t.Fatalf("configure %s: %v", title, err)
	}
	return id
}

// checked lists the repositories that were asked for their release since
// the last call, in order.
func (h *fakeHost) checked() []string {
	var repos []string
	for _, call := range h.calls {
		if rest, ok := strings.CutPrefix(call, "release "); ok {
			repos = append(repos, strings.Fields(rest)[0])
		}
	}
	h.calls = nil
	return repos
}

func (f *fixture) runDue() int {
	f.t.Helper()
	ran, err := f.svc.RunDue(ctx, slog.New(slog.DiscardHandler))
	if err != nil {
		f.t.Fatalf("run due: %v", err)
	}
	return ran
}

func (f *fixture) stateOf(entry int64) State {
	f.t.Helper()
	state, ok, err := f.svc.Of(ctx, entry)
	if err != nil || !ok {
		f.t.Fatalf("state of %d: %v (configured: %v)", entry, err, ok)
	}
	return state
}

func TestDueChecksRunLongestWaitingFirst(t *testing.T) {
	f := newFixture(t)
	f.host.releaseErr = repohost.ErrNoRelease
	a := f.synced("A", 1, "lumen/a")
	b := f.synced("B", 1, "lumen/b")
	c := f.synced("C", 1, "lumen/c")
	f.exec(`UPDATE entry_sync SET next_at = ? WHERE entry_id = ?`, f.clock.Unix()-10, b)
	f.exec(`UPDATE entry_sync SET next_at = ? WHERE entry_id = ?`, f.clock.Unix()-500, c)
	f.exec(`UPDATE entry_sync SET next_at = ? WHERE entry_id = ?`, f.clock.Unix()+60, a)
	f.host.calls = nil

	if ran := f.runDue(); ran != 2 {
		t.Errorf("%d checks ran, want 2", ran)
	}
	if got := strings.Join(f.host.checked(), " "); got != "lumen/c lumen/b" {
		t.Errorf("checked %q, want the longest waiting first and nothing that is not due", got)
	}
	// Done for now: the next look finds nothing.
	if ran := f.runDue(); ran != 0 {
		t.Errorf("%d checks ran right after, want 0", ran)
	}
	// A minute later the third one is due.
	f.clock = f.clock.Add(time.Minute)
	if ran := f.runDue(); ran != 1 || strings.Join(f.host.checked(), " ") != "lumen/a" {
		t.Errorf("a minute later: %d checks", ran)
	}
}

// The server does not run around the clock: whatever came due while it
// was off is checked after the start.
func TestMissedChecksAreCaughtUp(t *testing.T) {
	f := newFixture(t)
	f.host.releaseErr = repohost.ErrNoRelease
	var ids []int64
	for i := 0; i < batch+20; i++ {
		ids = append(ids, f.synced(fmt.Sprintf("Entry %d", i), 1, fmt.Sprintf("lumen/r%d", i)))
	}
	f.runDue()
	// Three days pass with the server off; every daily check was missed.
	f.clock = f.clock.Add(72 * time.Hour)
	f.host.calls = nil
	f.host.releaseErr = nil
	f.publish("101", "v1", "", "bus.zip", "blueprint")

	if ran := f.runDue(); ran != len(ids) {
		t.Errorf("%d checks ran after the start, want all %d", ran, len(ids))
	}
	// Each one is checked once, not once per missed day, and is on its
	// usual rhythm again.
	if got := len(f.host.checked()); got != len(ids) {
		t.Errorf("the host was asked %d times, want %d", got, len(ids))
	}
	for _, id := range []int64{ids[0], ids[len(ids)-1]} {
		state := f.stateOf(id)
		if state.Status != OK || !state.NextAt.Equal(f.clock.Add(DefaultInterval)) || !state.ChangedAt.Equal(f.clock) {
			t.Errorf("entry %d: %+v", id, state)
		}
	}
}

func TestAHostThatAsksForAPauseIsLeftAlone(t *testing.T) {
	f := newFixture(t)
	f.exec(`INSERT INTO sync_hosts (id, kind, name, base_url, created_at) VALUES (2, 'gitea', 'Codeberg', 'https://codeberg.org', 1)`)
	berg := &fakeHost{releaseErr: repohost.ErrNoRelease}
	f.hosts = map[string]*fakeHost{"Codeberg": berg}
	until := f.clock.Add(40 * time.Minute)
	f.host.releaseErr = &repohost.RateLimitError{Until: until}
	first := f.synced("A", 1, "lumen/a")
	second := f.synced("B", 1, "lumen/b")
	third := f.synced("C", 1, "lumen/c")
	other := f.synced("D", 2, "lumen/d")
	f.host.calls = nil

	out := &quiet{}
	if _, err := f.svc.RunDue(ctx, out.logger()); err != nil {
		t.Fatal(err)
	}
	// GitHub said stop at the first question; nobody asked it again.
	if got := f.host.checked(); len(got) != 1 || got[0] != "lumen/a" {
		t.Errorf("GitHub was asked about %q, want only the first", got)
	}
	if got := berg.checked(); len(got) != 1 {
		t.Errorf("Codeberg was asked %d times, want 1: another host's limit is not its business", len(got))
	}
	if state := f.stateOf(first); state.Status != Failed || !state.NextAt.Equal(until) {
		t.Errorf("the check that hit the limit: %+v", state)
	}
	// The others did not fail: they simply wait.
	for _, id := range []int64{second, third} {
		if state := f.stateOf(id); state.Status != Pending || state.Failures != 0 {
			t.Errorf("entry %d: %+v, want untouched", id, state)
		}
	}
	if state := f.stateOf(other); state.Status != OK {
		t.Errorf("the entry on the other host: %+v", state)
	}
	if !strings.Contains(out.String(), "asked for a pause") {
		t.Errorf("the pause is not in the log: %s", out)
	}

	// Still resting shortly before the time is up.
	f.host.releaseErr = repohost.ErrNoRelease
	f.clock = until.Add(-time.Second)
	if ran := f.runDue(); ran != 0 || len(f.host.checked()) != 0 {
		t.Errorf("%d checks ran while the host rests", ran)
	}
	// Then all three are checked.
	f.clock = until
	if ran := f.runDue(); ran != 3 {
		t.Errorf("%d checks ran after the pause, want 3", ran)
	}
	if got := strings.Join(f.host.checked(), " "); got != "lumen/b lumen/c lumen/a" && got != "lumen/a lumen/b lumen/c" {
		t.Errorf("checked %q after the pause", got)
	}
}

func TestAHostWithFewRequestsLeftIsSpared(t *testing.T) {
	f := newFixture(t)
	f.host.releaseErr = repohost.ErrNoRelease
	reset := f.clock.Add(25 * time.Minute)
	f.host.budget = repohost.Budget{Known: true, Remaining: lowBudget, Reset: reset}
	first := f.synced("A", 1, "lumen/a")
	second := f.synced("B", 1, "lumen/b")
	f.host.calls = nil

	if ran := f.runDue(); ran != 1 {
		t.Errorf("%d checks ran, want 1", ran)
	}
	// The check that used the last spare request worked; the next waits.
	if state := f.stateOf(first); state.Status != OK {
		t.Errorf("first entry: %+v", state)
	}
	if state := f.stateOf(second); state.Status != Pending {
		t.Errorf("second entry: %+v, want still waiting", state)
	}
	f.host.budget = repohost.Budget{Known: true, Remaining: 4000, Reset: reset.Add(time.Hour)}
	f.clock = reset
	if ran := f.runDue(); ran != 1 || f.stateOf(second).Status != OK {
		t.Errorf("after the reset: %d checks, second entry %+v", ran, f.stateOf(second))
	}
	// Plenty left: nobody rests.
	third := f.synced("C", 1, "lumen/c")
	fourth := f.synced("D", 1, "lumen/d")
	if ran := f.runDue(); ran != 2 || f.stateOf(third).Status != OK || f.stateOf(fourth).Status != OK {
		t.Errorf("with requests to spare: %d checks", ran)
	}
}

func TestOneFailingCheckDoesNotHoldUpTheOthers(t *testing.T) {
	f := newFixture(t)
	f.exec(`INSERT INTO sync_hosts (id, kind, name, base_url, created_at) VALUES (2, 'gitea', 'Codeberg', 'https://codeberg.org', 1)`)
	f.hosts = map[string]*fakeHost{"Codeberg": {releaseErr: errors.New("dial tcp: no route to host")}}
	f.host.releaseErr = repohost.ErrNoRelease
	down := f.synced("Down", 2, "lumen/down")
	fine := f.synced("Fine", 1, "lumen/fine")
	gone := f.synced("Gone", 1, "lumen/gone")
	// Remembered state that cannot be read must not stop the pass either.
	f.exec(`UPDATE entry_sync SET seen_files = 'not json', mode = 'files' WHERE entry_id = ?`, gone)
	f.host.filesErr = repohost.ErrNotFound

	out := &quiet{}
	ran, err := f.svc.RunDue(ctx, out.logger())
	if err != nil || ran != 3 {
		t.Fatalf("%d checks ran (%v), want 3", ran, err)
	}
	if state := f.stateOf(down); state.Status != Failed || !state.NextAt.Equal(f.clock.Add(firstRetry)) {
		t.Errorf("the entry on the unreachable host: %+v", state)
	}
	if state := f.stateOf(fine); state.Status != OK {
		t.Errorf("the healthy entry: %+v", state)
	}
	if state := f.stateOf(gone); state.Status != Failed {
		t.Errorf("the entry whose repository is gone: %+v", state)
	}
	if strings.Contains(out.String(), "dial tcp") {
		t.Errorf("a host problem is logged as a server error: %s", out)
	}
}

func TestNothingRunsWhileSyncIsOff(t *testing.T) {
	f := newFixture(t)
	f.host.releaseErr = repohost.ErrNoRelease
	entry := f.synced("A", 1, "lumen/a")
	if err := f.svc.SetEnabled(ctx, f.root, false); err != nil {
		t.Fatal(err)
	}
	f.host.calls = nil
	f.clock = f.clock.Add(48 * time.Hour)
	if ran := f.runDue(); ran != 0 || len(f.host.calls) != 0 {
		t.Errorf("%d checks ran while sync is off", ran)
	}
	if err := f.svc.SetEnabled(ctx, f.root, true); err != nil {
		t.Fatal(err)
	}
	if ran := f.runDue(); ran != 1 || f.stateOf(entry).Status != OK {
		t.Errorf("after switching on: %d checks, %+v", ran, f.stateOf(entry))
	}
}

func TestCheckNow(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	f.host.releaseErr = repohost.ErrNotFound
	f.run()
	if ran := f.runDue(); ran != 0 {
		t.Fatalf("%d checks ran although the next one is a day away", ran)
	}
	if err := f.svc.CheckNow(ctx, f.olga, f.entry); !errors.Is(err, ErrNotFound) {
		t.Errorf("another member's draft: %v, want ErrNotFound", err)
	}
	if err := f.svc.CheckNow(ctx, f.vera, f.entry); !errors.Is(err, ErrNotFound) {
		t.Errorf("a viewer: %v, want ErrNotFound", err)
	}
	if ran := f.runDue(); ran != 0 {
		t.Error("a refused request made the check due")
	}
	other := f.draft(f.ulli, "No sync")
	if err := f.svc.CheckNow(ctx, f.ulli, other); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("entry without sync: %v, want ErrNotConfigured", err)
	}
	f.host.releaseErr = nil
	f.publish("101", "v1", "", "bus.zip", "blueprint")
	for _, subject := range []struct {
		name string
		by   func() error
	}{
		{"the owner", func() error { return f.svc.CheckNow(ctx, f.ulli, f.entry) }},
		{"a moderator", func() error { return f.svc.CheckNow(ctx, f.mona, f.entry) }},
	} {
		f.clock = f.clock.Add(time.Minute)
		if err := subject.by(); err != nil {
			t.Fatalf("check now as %s: %v", subject.name, err)
		}
		if ran := f.runDue(); ran != 1 {
			t.Errorf("check now as %s: %d checks ran, want 1", subject.name, ran)
		}
	}
	if state := f.state(); state.Status != OK || state.Failures != 0 {
		t.Errorf("state: %+v", state)
	}
}

func TestScheduleCatchesUpTicksAndStops(t *testing.T) {
	f := newFixture(t)
	f.host.releaseErr = repohost.ErrNoRelease
	var mu sync.Mutex
	now := f.clock
	f.svc.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	entry := f.synced("A", 1, "lumen/a")
	status := func() (Status, time.Time) {
		var s Status
		var checked *int64
		if err := f.svc.db.QueryRow(`SELECT status, checked_at FROM entry_sync WHERE entry_id = ?`, entry).Scan(&s, &checked); err != nil {
			t.Fatal(err)
		}
		if checked == nil {
			return s, time.Time{}
		}
		return s, time.Unix(*checked, 0)
	}
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	stopping, stop := context.WithCancel(ctx)
	nudge := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.svc.Schedule(stopping, slog.New(slog.DiscardHandler), time.Hour, nudge)
	}()
	// Right after the start, without waiting for a tick.
	waitFor("the check after the start", func() bool { s, _ := status(); return s == OK })

	// A nudge makes it look again at once.
	mu.Lock()
	now = now.Add(48 * time.Hour)
	later := now
	mu.Unlock()
	nudge <- struct{}{}
	waitFor("the check after the nudge", func() bool { _, at := status(); return at.Equal(later) })

	stop()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the scheduler did not stop")
	}
}

func TestScheduleTicks(t *testing.T) {
	f := newFixture(t)
	f.host.releaseErr = repohost.ErrNoRelease
	var mu sync.Mutex
	now := f.clock
	f.svc.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	entry := f.synced("A", 1, "lumen/a")
	stopping, stop := context.WithCancel(ctx)
	defer stop()
	go f.svc.Schedule(stopping, slog.New(slog.DiscardHandler), 10*time.Millisecond, nil)

	checkedAt := func() int64 {
		var at *int64
		if err := f.svc.db.QueryRow(`SELECT checked_at FROM entry_sync WHERE entry_id = ?`, entry).Scan(&at); err != nil {
			t.Fatal(err)
		}
		if at == nil {
			return 0
		}
		return *at
	}
	deadline := time.Now().Add(5 * time.Second)
	for checkedAt() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	now = now.Add(25 * time.Hour)
	want := now.Unix()
	mu.Unlock()
	for checkedAt() != want {
		if time.Now().After(deadline) {
			t.Fatal("no check ran on a tick")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
