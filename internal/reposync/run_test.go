package reposync

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/repohost"
)

func TestFirstReleaseBecomesAVersion(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	if state := f.state(); state.Status != Pending || !state.NextAt.Equal(f.clock) {
		t.Fatalf("new sync: status %s, next check %v; want pending and due now", state.Status, state.NextAt)
	}
	f.publish("101", "v1.4.2", "Fixes the belt balancer.\r\n\r\n- faster", "bus.zip", "blueprint", "README.md", "read me")

	result := f.run()
	if result.Status != OK || !result.Changed {
		t.Errorf("result: %+v, want ok and changed", result)
	}
	if got, want := f.describe(), "v1.4.2[bus.zip=blueprint,README.md=read me]"; got != want {
		t.Errorf("versions: %s, want %s", got, want)
	}
	if got, want := f.versions()[0].Changelog, "Fixes the belt balancer.\n\n- faster"; got != want {
		t.Errorf("changelog: %q, want %q", got, want)
	}
	state := f.state()
	if state.Status != OK || state.Message != "" || state.Failures != 0 {
		t.Errorf("state: %+v", state)
	}
	if !state.CheckedAt.Equal(f.clock) || !state.ChangedAt.Equal(f.clock) || !state.NextAt.Equal(f.clock.Add(DefaultInterval)) {
		t.Errorf("times: checked %v, changed %v, next %v", state.CheckedAt, state.ChangedAt, state.NextAt)
	}
	f.tidy()
}

func TestAnUnchangedReleaseAddsNothing(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	f.publish("101", "v1", "notes", "bus.zip", "blueprint")
	f.run()
	changed := f.state().ChangedAt
	f.host.calls = nil

	// The host recognises the ETag of the last answer.
	f.clock = f.clock.Add(24 * time.Hour)
	if result := f.run(); result.Status != OK || result.Changed {
		t.Errorf("second check: %+v, want ok and unchanged", result)
	}
	if got, want := f.host.calls, []string{`release lumen/factorio-bus etag="release-1012"`}; !reflect.DeepEqual(got, want) {
		t.Errorf("asked %q, want %q", got, want)
	}

	// A host that sends the release again is recognised by the release.
	f.host.releaseETag = `"other"`
	f.clock = f.clock.Add(24 * time.Hour)
	if result := f.run(); result.Changed {
		t.Errorf("third check: %+v, want unchanged", result)
	}
	if got := f.host.opened(); len(got) != 0 {
		t.Errorf("downloaded %q for an unchanged release", got)
	}
	if got, want := f.describe(), "v1[bus.zip=blueprint]"; got != want {
		t.Errorf("versions: %s, want %s", got, want)
	}
	state := f.state()
	if !state.ChangedAt.Equal(changed) || !state.CheckedAt.Equal(f.clock) || !state.NextAt.Equal(f.clock.Add(DefaultInterval)) {
		t.Errorf("times: changed %v (want %v), checked %v, next %v", state.ChangedAt, changed, state.CheckedAt, state.NextAt)
	}
}

func TestANewReleaseAddsAVersion(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	f.publish("101", "v1", "first", "bus.zip", "blueprint", "notes.txt", "old")
	f.run()
	f.clock = f.clock.Add(24 * time.Hour)
	f.publish("102", "v2", "second", "bus.zip", "better blueprint")

	if result := f.run(); !result.Changed {
		t.Errorf("result: %+v, want changed", result)
	}
	// The new version holds what the release holds, nothing carried over.
	if got, want := f.describe(), "v2[bus.zip=better blueprint] v1[bus.zip=blueprint,notes.txt=old]"; got != want {
		t.Errorf("versions: %s, want %s", got, want)
	}
	if got := f.versions()[0].Changelog; got != "second" {
		t.Errorf("changelog: %q", got)
	}
	f.tidy()
}

func TestAReleaseThatGetsItsFilesLaterIsFetchedAgain(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	f.publish("101", "v1", "first", "source.zip", "source")
	f.run()
	f.clock = f.clock.Add(24 * time.Hour)
	f.publish("101", "v1", "first", "source.zip", "source", "bus.zip", "blueprint")

	if result := f.run(); !result.Changed {
		t.Errorf("result: %+v, want changed", result)
	}
	if got, want := f.describe(), "v1 (2)[source.zip=source,bus.zip=blueprint] v1[source.zip=source]"; got != want {
		t.Errorf("versions: %s, want %s", got, want)
	}
}

func TestAFreshReleaseRestsBeforeItIsFetched(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	f.publish("101", "v1", "first", "bus.zip", "blueprint")
	published := f.clock.Add(-2 * time.Minute)
	f.host.release.PublishedAt = published

	if result := f.run(); result.Status != OK || result.Changed {
		t.Errorf("result: %+v, want ok and unchanged", result)
	}
	state := f.state()
	if !state.NextAt.Equal(published.Add(settle)) || !strings.Contains(state.Message, "v1 was just published") {
		t.Errorf("next check %v, message %q", state.NextAt, state.Message)
	}
	if got := f.describe(); got != "" {
		t.Errorf("versions: %s, want none", got)
	}

	f.clock = state.NextAt
	if result := f.run(); !result.Changed {
		t.Errorf("after the rest: %+v, want changed", result)
	}
	if state := f.state(); state.Message != "" {
		t.Errorf("message stays: %q", state.Message)
	}
}

// The hosts answer the question for the latest release of a repository
// that is gone, renamed or closed like the one for a repository without
// releases. The check then asks for the repository itself and says what is
// the matter instead of waiting for a release for ever.
func TestAVanishedRepositoryIsNotWaitingForARelease(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	f.publish("101", "v1", "", "bus.zip", "blueprint")
	if result := f.run(); !result.Changed {
		t.Fatalf("first check: %+v", result)
	}
	f.host.releaseErr = repohost.ErrNoRelease
	f.host.infoErr = repohost.ErrNotFound
	f.clock = f.clock.Add(24 * time.Hour)
	if result := f.run(); result.Status != Failed || result.Changed {
		t.Errorf("result: %+v", result)
	}
	state := f.state()
	want := "The repository was not found on GitHub. It may be private, renamed or removed. A private repository needs an access token."
	if state.Status != Failed || state.Message != want || state.Failures != 1 {
		t.Errorf("state: %+v", state)
	}
	// A token the host no longer takes is named as such.
	f.host.infoErr = repohost.ErrUnauthorized
	f.clock = f.clock.Add(24 * time.Hour)
	f.run()
	if state := f.state(); state.Status != Failed || state.Message != "GitHub did not accept the access token." {
		t.Errorf("state after a refused token: %+v", state)
	}
	// The versions it has stay.
	if n := len(f.versions()); n != 1 {
		t.Errorf("%d versions, want 1", n)
	}
}

func TestARepositoryWithoutReleases(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	f.host.releaseErr = repohost.ErrNoRelease

	if result := f.run(); result.Status != OK || result.Changed {
		t.Errorf("result: %+v", result)
	}
	state := f.state()
	if state.Status != OK || state.Message != "The repository has not published a release yet." || !state.NextAt.Equal(f.clock.Add(DefaultInterval)) {
		t.Errorf("state: %+v", state)
	}

	f.host.releaseErr = nil
	f.publish("101", "v1", "", "bus.zip", "blueprint")
	f.clock = f.clock.Add(24 * time.Hour)
	if result := f.run(); !result.Changed {
		t.Errorf("first release: %+v, want changed", result)
	}
}

func TestReleaseNamesAndNotesFitTheRules(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	long := strings.Repeat("release-candidate-", 4) // 72 characters
	f.publish("101", long, strings.Repeat("ä", entries.ChangelogMaxLen+50), "bus.zip", "one")
	f.run()
	version := f.versions()[0]
	if n := utf8.RuneCountInString(version.Label); n != entries.VersionLabelMaxLen || !strings.HasSuffix(version.Label, "…") {
		t.Errorf("label %q has %d characters", version.Label, n)
	}
	if n := utf8.RuneCountInString(version.Changelog); n != entries.ChangelogMaxLen || !strings.HasSuffix(version.Changelog, "…") {
		t.Errorf("changelog has %d characters", n)
	}

	// Another long tag that is cut to the same name still gets its own.
	f.clock = f.clock.Add(24 * time.Hour)
	f.publish("102", long+"2", "", "bus.zip", "two")
	f.run()
	second := f.versions()[0].Label
	if n := utf8.RuneCountInString(second); n > entries.VersionLabelMaxLen || !strings.HasSuffix(second, " (2)") || second == version.Label {
		t.Errorf("second label %q (%d characters)", second, n)
	}

	// A release without a tag goes by its title; one without notes has
	// its title as the changelog.
	f.clock = f.clock.Add(24 * time.Hour)
	f.publish("103", "", "", "bus.zip", "three")
	f.host.release.Title = "Spring cleaning"
	f.run()
	if latest := f.versions()[0]; latest.Label != "Spring cleaning" || latest.Changelog != "" {
		t.Errorf("untagged release: label %q, changelog %q", latest.Label, latest.Changelog)
	}
	f.clock = f.clock.Add(24 * time.Hour)
	f.publish("104", "v9", "", "bus.zip", "four")
	f.host.release.Title = "The big one"
	f.run()
	if latest := f.versions()[0]; latest.Label != "v9" || latest.Changelog != "The big one" {
		t.Errorf("release without notes: label %q, changelog %q", latest.Label, latest.Changelog)
	}
}

func TestAFolderIsFetchedAndLaterOnlyWhatChanged(t *testing.T) {
	f := newFixture(t)
	f.follow(folder())
	f.commit("1111111aaaaaaa", "Add the bus\n\nlong text", "a.txt", "a1", "b.txt", "b1")

	if result := f.run(); !result.Changed {
		t.Fatalf("first check: %+v, want changed", result)
	}
	if got, want := f.host.calls[0], "files lumen/factorio-bus ref=main path=dist etag="; got != want {
		t.Errorf("asked %q, want %q", got, want)
	}
	if got, want := f.host.opened(), []string{"a.txt", "b.txt"}; !reflect.DeepEqual(got, want) {
		t.Errorf("downloaded %q, want %q", got, want)
	}
	if got, want := f.describe(), "1111111[a.txt=a1,b.txt=b1]"; got != want {
		t.Errorf("versions: %s, want %s", got, want)
	}
	if got := f.versions()[0].Changelog; got != "Add the bus\n\nlong text" {
		t.Errorf("changelog: %q", got)
	}

	// One file changed, one is new, one stays: only two are downloaded.
	f.clock = f.clock.Add(24 * time.Hour)
	f.commit("2222222bbbbbbb", "Tune a, add c", "a.txt", "a2", "b.txt", "b1", "c.txt", "c1")
	if result := f.run(); !result.Changed {
		t.Fatalf("second check: %+v, want changed", result)
	}
	if got, want := f.host.opened(), []string{"a.txt", "c.txt"}; !reflect.DeepEqual(got, want) {
		t.Errorf("downloaded %q, want %q", got, want)
	}
	if got, want := f.describe(), "2222222[a.txt=a2,b.txt=b1,c.txt=c1] 1111111[a.txt=a1,b.txt=b1]"; got != want {
		t.Errorf("versions: %s, want %s", got, want)
	}

	// A file is gone from the folder: the new version drops it, and
	// nothing needs downloading.
	f.clock = f.clock.Add(24 * time.Hour)
	f.commit("3333333ccccccc", "Drop b", "a.txt", "a2", "c.txt", "c1")
	if result := f.run(); !result.Changed {
		t.Fatalf("third check: %+v, want changed", result)
	}
	if got := f.host.opened(); len(got) != 0 {
		t.Errorf("downloaded %q, want nothing", got)
	}
	if got := strings.Fields(f.describe())[0]; got != "3333333[a.txt=a2,c.txt=c1]" {
		t.Errorf("newest version: %s", got)
	}

	// A commit that touches the folder but none of its files (one in a
	// subfolder) is no new version.
	f.clock = f.clock.Add(24 * time.Hour)
	f.commit("4444444ddddddd", "Edit dist/sub/x", "a.txt", "a2", "c.txt", "c1")
	if result := f.run(); result.Changed || result.Status != OK {
		t.Errorf("fourth check: %+v, want ok and unchanged", result)
	}
	if n := len(f.versions()); n != 3 {
		t.Errorf("%d versions, want 3", n)
	}

	// Nothing new at all: the host says so by the ETag.
	f.host.calls = nil
	f.clock = f.clock.Add(24 * time.Hour)
	if result := f.run(); result.Changed {
		t.Errorf("fifth check: %+v, want unchanged", result)
	}
	if got, want := f.host.calls, []string{`files lumen/factorio-bus ref=main path=dist etag="commit-4444444ddddddd"`}; !reflect.DeepEqual(got, want) {
		t.Errorf("asked %q, want %q", got, want)
	}
	f.tidy()
}

func TestFilesTheOwnerRemovedAreFetchedAgain(t *testing.T) {
	f := newFixture(t)
	f.follow(folder())
	f.commit("1111111", "first", "a.txt", "a1", "b.txt", "b1")
	f.run()
	// The owner takes b.txt out of the current version by hand.
	var id int64
	for _, file := range f.versions()[0].Files {
		if file.Name == "b.txt" {
			id = file.ID
		}
	}
	err := f.entries.Update(ctx, f.ulli, f.entry, entries.Input{CategoryID: f.games, Title: "Factorio bus", Visibility: "public", RemoveFiles: []int64{id}})
	if err != nil {
		t.Fatal(err)
	}
	f.host.calls = nil

	f.clock = f.clock.Add(24 * time.Hour)
	f.commit("2222222", "second", "a.txt", "a2", "b.txt", "b1")
	f.run()
	if got, want := f.host.opened(), []string{"a.txt", "b.txt"}; !reflect.DeepEqual(got, want) {
		t.Errorf("downloaded %q, want %q", got, want)
	}
	if got := strings.Fields(f.describe())[0]; got != "2222222[a.txt=a2,b.txt=b1]" {
		t.Errorf("newest version: %s", got)
	}
}

func TestFilesThatWouldShareANameAreAllKept(t *testing.T) {
	f := newFixture(t)
	f.follow(folder())
	f.commit("1111111", "first", "Notes.txt", "upper", "notes.txt", "lower")
	f.run()
	if got, want := f.describe(), "1111111[Notes.txt=upper,notes (2).txt=lower]"; got != want {
		t.Errorf("versions: %s, want %s", got, want)
	}
	// With such names nothing is carried over: every file is fetched, so
	// that none takes the place of another.
	f.host.calls = nil
	f.clock = f.clock.Add(24 * time.Hour)
	f.commit("2222222", "second", "Notes.txt", "upper", "notes.txt", "lower again")
	f.run()
	if got, want := f.host.opened(), []string{"Notes.txt", "notes.txt"}; !reflect.DeepEqual(got, want) {
		t.Errorf("downloaded %q, want %q", got, want)
	}
	if got := strings.Fields(f.describe())[0] + " " + strings.Fields(f.describe())[1]; got != "2222222[Notes.txt=upper,notes (2).txt=lower" {
		t.Errorf("newest version starts with %s", got)
	}
}

func TestFilesOfUnknownSize(t *testing.T) {
	for name, sizeless := range map[string]bool{"the answer says the size": false, "nobody says the size": true} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.follow(releases())
			f.publish("101", "v1", "", "source.zip", "the source", "empty.txt", "")
			f.host.release.Files[0].Size = -1
			f.host.sizeless = sizeless
			if result := f.run(); !result.Changed {
				t.Fatalf("result: %+v (%s)", result, f.state().Message)
			}
			if got, want := f.describe(), "v1[source.zip=the source,empty.txt=]"; got != want {
				t.Errorf("versions: %s, want %s", got, want)
			}
			f.tidy()
		})
	}
}

// wantFailure checks that the last check failed with a message that
// holds every part, and that it changed and left nothing.
func (f *fixture) wantFailure(result Result, versions int, parts ...string) State {
	f.t.Helper()
	state := f.state()
	if result.Status != Failed || result.Changed || state.Status != Failed {
		f.t.Errorf("result %+v, status %s; want failed", result, state.Status)
	}
	for _, part := range parts {
		if !strings.Contains(state.Message, part) {
			f.t.Errorf("message %q does not mention %q", state.Message, part)
		}
	}
	if n := len(f.versions()); n != versions {
		f.t.Errorf("%d versions, want %d", n, versions)
	}
	f.tidy()
	return state
}

func TestFilesThatBreakTheRulesFailTheCheck(t *testing.T) {
	cases := map[string]struct {
		arrange func(f *fixture)
		parts   []string
	}{
		"type not allowed here": {
			arrange: func(f *fixture) {
				f.rules("", "zip, txt")
				f.publish("101", "v1", "", "bus.zip", "fine", "setup.exe", "no")
			},
			parts: []string{"setup.exe:", "not allowed here"},
		},
		"larger than the category allows": {
			arrange: func(f *fixture) {
				f.rules("1KB", "")
				f.publish("101", "v1", "", "bus.zip", "fine", "big.zip", strings.Repeat("x", 2000))
			},
			parts: []string{"big.zip:", "Larger than the limit"},
		},
		"larger than the instance allows, size unknown": {
			arrange: func(f *fixture) {
				f.publish("101", "v1", "", "bus.zip", "fine", "huge.zip", strings.Repeat("x", maxFile+1))
				f.host.release.Files[1].Size = -1
				f.host.sizeless = true
			},
			parts: []string{"huge.zip:", "Larger than the limit"},
		},
		"no room in the owner's storage": {
			arrange: func(f *fixture) {
				f.exec(`UPDATE roles SET quota_bytes = 10 WHERE key = 'uploader'`)
				f.publish("101", "v1", "", "bus.zip", "fine", "more.zip", "more than ten bytes")
			},
			parts: []string{"more.zip:", "Not enough storage left"},
		},
		"more files than a version holds": {
			arrange: func(f *fixture) {
				var pairs []string
				for i := 0; i <= entries.MaxFiles; i++ {
					pairs = append(pairs, fmt.Sprintf("part-%03d.zip", i), "x")
				}
				f.publish("101", "v1", "", pairs...)
			},
			parts: []string{"101 files", "at most 100"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.follow(releases())
			tc.arrange(f)
			state := f.wantFailure(f.run(), 0, tc.parts...)
			// Nothing a retry would change: the next check waits the full interval.
			if state.Failures != 1 || !state.NextAt.Equal(f.clock.Add(DefaultInterval)) {
				t.Errorf("failures %d, next check %v", state.Failures, state.NextAt)
			}
		})
	}
}

func TestAFolderThatCannotBecomeAVersion(t *testing.T) {
	f := newFixture(t)
	f.follow(folder())
	f.commit("1111111", "empty")
	f.wantFailure(f.run(), 0, "no files at this path")

	var pairs []string
	for i := 0; i <= entries.MaxFiles; i++ {
		pairs = append(pairs, fmt.Sprintf("part-%03d.txt", i), "x")
	}
	f.commit("2222222", "too many", pairs...)
	f.wantFailure(f.run(), 0, "101 files", "at most 100")

	f.host.filesErr = repohost.ErrTooManyFiles
	f.wantFailure(f.run(), 0, "more files than a version can take")
}

func TestHostFailures(t *testing.T) {
	later := time.Unix(1_800_000_000, 0).Add(2 * time.Hour)
	cases := map[string]struct {
		err   error
		parts []string
		// next is when the following check is due, counted from now.
		next time.Duration
	}{
		"not found":      {repohost.ErrNotFound, []string{"was not found on GitHub", "private, renamed or removed"}, DefaultInterval},
		"token rejected": {repohost.ErrUnauthorized, []string{"GitHub did not accept the access token"}, DefaultInterval},
		"forbidden":      {repohost.ErrForbidden, []string{"GitHub refused access"}, DefaultInterval},
		"bad address":    {repohost.ErrRefused, []string{"an address this server does not fetch from"}, DefaultInterval},
		"client error":   {&repohost.StatusError{Status: 422}, []string{"answered with an error (422)"}, DefaultInterval},
		"server error":   {&repohost.StatusError{Status: 502}, []string{"answered with an error (502)"}, firstRetry},
		"network":        {errors.New("dial tcp: i/o timeout"), []string{"GitHub could not be reached"}, firstRetry},
		"rate limit":     {&repohost.RateLimitError{Until: later}, []string{"answers no more requests for now"}, 2 * time.Hour},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.follow(releases())
			f.host.releaseErr = tc.err
			result := f.run()
			state := f.wantFailure(result, 0, tc.parts...)
			if !state.NextAt.Equal(f.clock.Add(tc.next)) {
				t.Errorf("next check in %v, want in %v", state.NextAt.Sub(f.clock), tc.next)
			}
			if strings.Contains(state.Message, "dial tcp") {
				t.Errorf("the message shows the raw error: %q", state.Message)
			}
			if name == "rate limit" != !result.Wait.IsZero() {
				t.Errorf("wait: %v", result.Wait)
			}
		})
	}
}

func TestFailuresThatMayPassAreRetriedWithGrowingPauses(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	f.host.releaseErr = &repohost.StatusError{Status: 503}
	var pauses []time.Duration
	for i := 0; i < 9; i++ {
		f.run()
		state := f.state()
		pauses = append(pauses, state.NextAt.Sub(f.clock))
		f.clock = state.NextAt
	}
	m, h := time.Minute, time.Hour
	want := []time.Duration{15 * m, 30 * m, h, 2 * h, 4 * h, 8 * h, 16 * h, 24 * h, 24 * h}
	if !reflect.DeepEqual(pauses, want) {
		t.Errorf("pauses %v, want %v", pauses, want)
	}
	if got := f.state().Failures; got != 9 {
		t.Errorf("failures: %d", got)
	}

	// With a short interval the pause never gets longer than the interval.
	hourly := releases()
	hourly.Interval = time.Hour
	f.host.releaseErr = nil
	f.follow(hourly)
	f.host.releaseErr = &repohost.StatusError{Status: 503}
	f.run()
	if got := f.state().NextAt.Sub(f.clock); got != time.Hour {
		t.Errorf("pause after ten failures with an hourly check: %v", got)
	}

	// The host is back: the count starts over.
	f.host.releaseErr = nil
	f.publish("101", "v1", "", "bus.zip", "blueprint")
	f.clock = f.state().NextAt
	if result := f.run(); !result.Changed {
		t.Errorf("result: %+v", result)
	}
	if state := f.state(); state.Failures != 0 || state.Message != "" || !state.NextAt.Equal(f.clock.Add(time.Hour)) {
		t.Errorf("state after recovery: %+v", state)
	}
}

func TestADownloadThatBreaksOffLeavesNothing(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	f.publish("101", "v1", "", "bus.zip", "blueprint", "map.zip", "a long map file")
	f.host.broken = map[string]bool{"map.zip": true}

	state := f.wantFailure(f.run(), 0, "map.zip: the download broke off")
	if !state.NextAt.Equal(f.clock.Add(firstRetry)) {
		t.Errorf("next check in %v, want %v", state.NextAt.Sub(f.clock), firstRetry)
	}

	// The host refuses a file: the same, with its reason.
	f.host.broken = nil
	f.host.openErr = &repohost.StatusError{Status: 500}
	f.clock = state.NextAt
	f.wantFailure(f.run(), 0, "bus.zip: GitHub answered with an error (500)")

	// The next try gets the whole release; the ETag of the failed tries
	// was not kept.
	f.host.openErr = nil
	f.clock = f.state().NextAt
	f.host.calls = nil
	if result := f.run(); !result.Changed {
		t.Fatalf("result: %+v (%s)", result, f.state().Message)
	}
	if got := f.host.calls[0]; got != "release lumen/factorio-bus etag=" {
		t.Errorf("asked %q, want a request without ETag", got)
	}
	if got, want := f.describe(), "v1[bus.zip=blueprint,map.zip=a long map file]"; got != want {
		t.Errorf("versions: %s, want %s", got, want)
	}
}

func TestAHostThatSendsOtherDataThanAnnounced(t *testing.T) {
	for name, announced := range map[string]int64{"less": 100, "more": 3} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.follow(releases())
			f.publish("101", "v1", "", "bus.zip", "blueprint")
			f.host.release.Files[0].Size = announced
			f.wantFailure(f.run(), 0, "bus.zip: the download broke off")
		})
	}
}

func TestWhileFilesAreFetchedTheSyncSaysSo(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	f.publish("101", "v1.4.2", "", "bus.zip", "blueprint")
	var during State
	f.host.whileOpen = func() { during = f.state() }
	f.run()
	if during.Status != Found || during.Message != "Fetching v1.4.2." {
		t.Errorf("while fetching: status %s, message %q", during.Status, during.Message)
	}
	if state := f.state(); state.Status != OK || state.Message != "" {
		t.Errorf("afterwards: %+v", state)
	}
}

func TestRulesThatChangeWhileFetchingStillCount(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	f.publish("101", "v1", "", "bus.zip", "blueprint")
	// The download has started when an admin restricts the category.
	f.host.whileOpen = func() { f.rules("", "pdf") }
	f.wantFailure(f.run(), 0, "bus.zip", "not allowed in this category")
}

func TestAProblemOfThisServerIsReported(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	f.svc.UseHosts(func(Source, string) (repohost.Host, error) { return nil, errors.New("no client") })
	result, err := f.svc.Run(ctx, f.entry)
	if err == nil || !strings.Contains(err.Error(), "no client") {
		t.Errorf("error: %v, want the cause for the log", err)
	}
	state := f.state()
	if result.Status != Failed || !strings.Contains(state.Message, "went wrong on this server") || strings.Contains(state.Message, "no client") {
		t.Errorf("result %+v, message %q", result, state.Message)
	}
	if !state.NextAt.Equal(f.clock.Add(firstRetry)) {
		t.Errorf("next check in %v, want %v", state.NextAt.Sub(f.clock), firstRetry)
	}
}

func TestChecksActAsTheOwnerOfTheEntry(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	f.publish("101", "v1", "", "bus.zip", "blueprint")

	f.exec(`UPDATE users SET status = 'disabled' WHERE id = ?`, f.ulli.UserID)
	f.wantFailureAs(f.run(), "owner is not active")
	if got := f.host.calls; len(got) != 0 {
		t.Errorf("the host was asked for a disabled owner: %q", got)
	}

	f.exec(`UPDATE users SET status = 'active', role = 'viewer' WHERE id = ?`, f.ulli.UserID)
	f.wantFailureAs(f.run(), "may no longer sync from repositories")

	f.exec(`UPDATE users SET role = 'uploader' WHERE id = ?`, f.ulli.UserID)
	if result := f.run(); !result.Changed {
		t.Fatalf("result: %+v (%s)", result, f.state().Message)
	}
	// The files count for the owner, like files they uploaded themselves.
	storage, err := f.uploads.Storage(ctx, f.ulli)
	if err != nil {
		t.Fatal(err)
	}
	if storage.Used != int64(len("blueprint")) {
		t.Errorf("the owner uses %d bytes, want %d", storage.Used, len("blueprint"))
	}
}

// wantFailureAs is wantFailure for checks that never reach the entry.
func (f *fixture) wantFailureAs(result Result, part string) {
	f.t.Helper()
	state := f.state()
	if result.Status != Failed || !strings.Contains(state.Message, part) {
		f.t.Errorf("result %+v, message %q; want a failure about %q", result, state.Message, part)
	}
	if n := f.count(`SELECT COUNT(*) FROM entry_versions WHERE entry_id = ?`, f.entry); n != 0 {
		f.t.Errorf("%d versions, want none", n)
	}
}

func TestAStoppedCheckCountsForNothing(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	f.publish("101", "v1", "", "bus.zip", "blueprint")
	stopping, stop := context.WithCancel(ctx)
	f.host.during = stop

	_, err := f.svc.Run(stopping, f.entry)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	state := f.state()
	if state.Status != Pending || state.Failures != 0 || !state.CheckedAt.IsZero() || !state.NextAt.Equal(f.clock) {
		t.Errorf("state after a stopped check: %+v", state)
	}
	if n := len(f.versions()); n != 0 {
		t.Errorf("%d versions, want none", n)
	}
	f.tidy()

	// After the restart the check runs as if nothing had happened.
	f.host.during = nil
	if result := f.run(); !result.Changed {
		t.Errorf("result: %+v", result)
	}
}

func TestAResultForAReplacedSourceIsDropped(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	f.publish("101", "v1", "", "bus.zip", "blueprint")
	// While the host answers, the owner points the entry somewhere else.
	other := releases()
	other.Repo = "lumen/other"
	f.host.during = func() {
		f.host.during = nil
		if _, err := f.svc.Configure(ctx, f.ulli, f.entry, other); err != nil {
			t.Fatal(err)
		}
	}
	f.host.releaseErr = repohost.ErrNotFound
	f.run()
	state := f.state()
	if state.Repo != "lumen/other" || state.Status != Pending || state.Failures != 0 || !state.NextAt.Equal(f.clock) {
		t.Errorf("state: %+v, want the new source waiting for its first check", state)
	}
}

func TestOneCheckPerEntryAtATime(t *testing.T) {
	f := newFixture(t)
	if _, err := f.svc.Run(ctx, f.entry); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("entry without sync: %v, want ErrNotConfigured", err)
	}
	f.follow(releases())
	f.publish("101", "v1", "", "bus.zip", "blueprint")
	var inner error
	f.host.during = func() {
		f.host.during = nil
		_, inner = f.svc.Run(ctx, f.entry)
	}
	f.run()
	if !errors.Is(inner, ErrBusy) {
		t.Errorf("second check of the same entry: %v, want ErrBusy", inner)
	}
	if got, want := f.describe(), "v1[bus.zip=blueprint]"; got != want {
		t.Errorf("versions: %s, want %s", got, want)
	}
}

func TestANewVersionDropsTheVerifiedMark(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	f.publish("101", "v1", "", "bus.zip", "blueprint")
	f.run()
	f.exec(`UPDATE entries SET status = 'published', published_at = 1, verified_at = 5, verified_by = ? WHERE id = ?`, f.mona.UserID, f.entry)

	f.clock = f.clock.Add(24 * time.Hour)
	f.publish("102", "v2", "", "bus.zip", "something else entirely")
	f.run()
	if n := f.count(`SELECT COUNT(*) FROM entries WHERE id = ? AND verified_at IS NOT NULL`, f.entry); n != 0 {
		t.Error("the entry is still marked as verified after its files changed")
	}
}
