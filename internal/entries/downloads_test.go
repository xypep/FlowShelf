package entries

import (
	"errors"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/store"
)

// withFile files an entry with one file and returns the entry and file IDs.
func (f *fixture) withFile(up *uploader, owner authz.Subject, in Input, name, content string) (int64, int64) {
	f.t.Helper()
	in.Uploads = []string{up.staged(owner, name, content)}
	id := f.create(owner, in)
	return id, f.get(owner, id).Files[0].ID
}

func TestWhoMayDownload(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	open := f.category(0, "Open", store.CategoryInherit)
	members := f.category(0, "Members", store.CategoryMembers)
	familyOnly := f.category(0, "Family", store.CategoryRoles, store.RoleCustom1)

	people := []struct {
		name    string
		subject authz.Subject
	}{
		{"anonymous", f.anon}, {"viewer", f.viewer}, {"family", f.family}, {"owner", f.ulli},
		{"other uploader", f.olga}, {"moderator", f.mona}, {"admin", f.admin},
	}
	shared := func(in Input) Input { in.AnonymousDownload = boolPtr(true); return in }
	draft := func(c int64) Input { in := input(c, "draft"); in.Visibility = store.EntryPublic; return in }
	cases := []struct {
		name string
		in   Input
		// one letter per person: y = gets the file, s = has to sign in, n = not found
		want string
	}{
		{"public, downloads for members", published(open, "a", store.EntryPublic), "syyyyyy"},
		{"public, downloads without an account", shared(published(open, "b", store.EntryPublic)), "yyyyyyy"},
		{"unlisted, downloads without an account", shared(published(open, "c", store.EntryUnlisted)), "yyyyyyy"},
		{"unlisted, downloads for members", published(open, "d", store.EntryUnlisted), "syyyyyy"},
		{"private, switch on", shared(published(open, "e", store.EntryPrivate)), "nnnynyy"},
		{"draft, switch on", shared(draft(open)), "nnnynyy"},
		{"members category, switch on", shared(published(members, "f", store.EntryPublic)), "nyyyyyy"},
	}
	for _, tc := range cases {
		entryID, fileID := f.withFile(up, f.ulli, tc.in, "data.bin", tc.name)
		for i, person := range people {
			file, err := f.svc.File(ctx, person.subject, entryID, fileID)
			got := "y"
			switch {
			case errors.Is(err, ErrSignInRequired):
				got = "s"
			case errors.Is(err, ErrNotFound):
				got = "n"
			case err != nil:
				t.Fatalf("%s / %s: %v", tc.name, person.name, err)
			case file.ID != fileID || file.Name != "data.bin":
				t.Errorf("%s / %s: got file %+v", tc.name, person.name, file)
			}
			if want := string(tc.want[i]); got != want {
				t.Errorf("%s: %s gets %q, want %q", tc.name, person.name, got, want)
			}
			// What the page is told matches what the download does.
			if entry, err := f.svc.Get(ctx, person.subject, entryID); err == nil && entry.CanDownload != (got == "y") {
				t.Errorf("%s: %s is told CanDownload = %v, download says %q", tc.name, person.name, entry.CanDownload, got)
			}
		}
	}

	// A category for one role: only that role and admins, not even moderators.
	entryID, fileID := f.withFile(up, f.admin, shared(published(familyOnly, "album", store.EntryPublic)), "a.bin", "family")
	for i, person := range people {
		_, err := f.svc.File(ctx, person.subject, entryID, fileID)
		if got, want := err == nil, "nnynnny"[i] == 'y'; got != want {
			t.Errorf("family category: %s downloads = %v, want %v (%v)", person.name, got, want, err)
		}
		if err != nil && !errors.Is(err, ErrNotFound) {
			t.Errorf("family category: %s learns that the entry exists: %v", person.name, err)
		}
	}
}

func TestAFileIsOnlyFoundThroughItsOwnEntry(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	open := f.category(0, "Open", store.CategoryInherit)
	publicID, publicFile := f.withFile(up, f.ulli, published(open, "public", store.EntryPublic), "public.bin", "public")
	secretID, secretFile := f.withFile(up, f.ulli, published(open, "secret", store.EntryPrivate), "secret.bin", "secret")

	if _, err := f.svc.File(ctx, f.viewer, publicID, secretFile); !errors.Is(err, ErrNotFound) {
		t.Errorf("a hidden file through a public entry: %v", err)
	}
	if _, err := f.svc.File(ctx, f.ulli, secretID, publicFile); !errors.Is(err, ErrNotFound) {
		t.Errorf("a file through another entry: %v", err)
	}
	for _, ids := range [][2]int64{{publicID, 424242}, {424242, publicFile}, {0, 0}, {-1, publicFile}} {
		if _, err := f.svc.File(ctx, f.ulli, ids[0], ids[1]); !errors.Is(err, ErrNotFound) {
			t.Errorf("File(%d, %d) = %v, want ErrNotFound", ids[0], ids[1], err)
		}
	}
	// A visitor is not told that a hidden entry would need an account.
	if _, err := f.svc.File(ctx, f.anon, secretID, secretFile); !errors.Is(err, ErrNotFound) {
		t.Errorf("anonymous asks for a hidden file: %v", err)
	}
}

func TestDownloadsAreCounted(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	open := f.category(0, "Open", store.CategoryInherit)
	in := published(open, "Counted", store.EntryPublic)
	in.Uploads = []string{up.staged(f.ulli, "a.bin", "aaa"), up.staged(f.ulli, "b.bin", "bbb")}
	id := f.create(f.ulli, in)
	before := f.get(f.ulli, id)
	a, b := before.Files[0].ID, before.Files[1].ID
	otherID, otherFile := f.withFile(up, f.ulli, published(open, "Other", store.EntryPublic), "c.bin", "ccc")

	count := func(entryID, fileID int64) {
		t.Helper()
		if err := f.svc.CountDownload(ctx, entryID, fileID); err != nil {
			t.Fatal(err)
		}
	}
	f.clock = time.Date(2026, 12, 16, 23, 59, 0, 0, time.UTC)
	count(id, a)
	count(id, a)
	count(id, b)
	f.clock = f.clock.Add(2 * time.Minute) // the next day
	count(id, b)
	count(otherID, otherFile)
	// What does not belong together is not counted.
	count(id, otherFile)
	count(otherID, a)
	count(id, 424242)
	count(424242, a)

	after := f.get(f.ulli, id)
	if after.Downloads != 4 || after.Files[0].Downloads != 2 || after.Files[1].Downloads != 2 {
		t.Errorf("counters = entry %d, files %d and %d; want 4, 2, 2", after.Downloads, after.Files[0].Downloads, after.Files[1].Downloads)
	}
	if other := f.get(f.ulli, otherID); other.Downloads != 1 || other.Files[0].Downloads != 1 {
		t.Errorf("other entry = %d / %d, want 1 / 1", other.Downloads, other.Files[0].Downloads)
	}
	// Counting is not a change of the entry.
	if after.UpdatedAt != before.UpdatedAt {
		t.Errorf("updated_at moved from %d to %d", before.UpdatedAt, after.UpdatedAt)
	}
	days, err := f.svc.q.DailyDownloads(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(days) != 2 || days[0].Day != "2026-12-16" || days[0].Downloads != 3 || days[1].Day != "2026-12-17" || days[1].Downloads != 1 {
		t.Errorf("per day = %+v", days)
	}

	// Editing the entry keeps the counters; deleting it removes the days.
	if err := f.svc.Update(ctx, f.ulli, id, published(open, "Counted, edited", store.EntryPublic)); err != nil {
		t.Fatal(err)
	}
	if got := f.get(f.ulli, id); got.Downloads != 4 || got.Files[0].Downloads != 2 {
		t.Errorf("counters after an edit = %d / %d", got.Downloads, got.Files[0].Downloads)
	}
	if err := f.svc.Delete(ctx, f.ulli, id); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM entry_daily_stats WHERE entry_id = ?`, id).Scan(&left); err != nil || left != 0 {
		t.Errorf("days left after deleting the entry: %d (%v)", left, err)
	}
}
