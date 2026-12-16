package entries

import (
	"errors"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/store"
)

// verifiedBy names who the entry says verified it: "" when it carries no
// mark, "?" when the mark has no known verifier.
func (f *fixture) verifiedBy(id int64) string {
	f.t.Helper()
	entry := f.get(f.admin, id)
	switch {
	case !entry.Verified():
		return ""
	case entry.Verifier == nil:
		return "?"
	}
	return entry.Verifier.Name + "/" + entry.Verifier.RoleName
}

func (f *fixture) verify(subject authz.Subject, id int64, on bool) {
	f.t.Helper()
	if err := f.svc.SetVerified(ctx, subject, id, on); err != nil {
		f.t.Fatalf("set verified mark of entry %d to %v: %v", id, on, err)
	}
}

func TestWhoMayVerify(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	id := f.create(f.ulli, published(games, "Farm", store.EntryPublic))
	hidden := f.create(f.ulli, published(games, "Private", store.EntryPrivate))

	refused := []struct {
		name    string
		subject authz.Subject
		entry   int64
		want    error
	}{
		{"a visitor", f.anon, id, ErrForbidden},
		{"a viewer", f.viewer, id, ErrForbidden},
		{"a member with a custom role", f.family, id, ErrForbidden},
		{"another uploader", f.olga, id, ErrForbidden},
		{"the owner", f.ulli, id, ErrForbidden},
		{"another member, private entry", f.olga, hidden, ErrNotFound},
		{"a moderator, entry that does not exist", f.mona, 9999, ErrNotFound},
	}
	for _, c := range refused {
		if err := f.svc.SetVerified(ctx, c.subject, c.entry, true); !errors.Is(err, c.want) {
			t.Errorf("%s verifies: %v, want %v", c.name, err, c.want)
		}
	}
	if got := f.verifiedBy(id) + f.verifiedBy(hidden); got != "" {
		t.Errorf("verified after refused attempts: %q", got)
	}

	f.verify(f.mona, id, true)
	if got := f.verifiedBy(id); got != "mona/Moderator" {
		t.Errorf("verified by %q, want the moderator", got)
	}
	// Nobody below a moderator takes the mark away either.
	for _, c := range refused[:5] {
		if err := f.svc.SetVerified(ctx, c.subject, id, false); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s removes the mark: %v, want %v", c.name, err, ErrForbidden)
		}
	}
	if got := f.verifiedBy(id); got != "mona/Moderator" {
		t.Errorf("verified by %q after refused attempts", got)
	}

	// An admin may as well, also on an entry only its owner sees otherwise.
	f.verify(f.admin, hidden, true)
	if got := f.verifiedBy(hidden); got != "root/Admin" {
		t.Errorf("private entry verified by %q, want the admin", got)
	}
}

func TestVerifyingKeepsTheFirstVerifier(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	id := f.create(f.ulli, published(games, "Farm", store.EntryPublic))
	updated := f.get(f.ulli, id).UpdatedAt

	f.clock = f.clock.Add(time.Hour)
	f.verify(f.mona, id, true)
	first := f.get(f.ulli, id)
	if first.VerifiedAt == nil || *first.VerifiedAt != f.clock.Unix() {
		t.Errorf("verified_at = %v, want %d", first.VerifiedAt, f.clock.Unix())
	}
	// The mark is no change of the entry: it does not move up in "newest".
	if first.UpdatedAt != updated {
		t.Errorf("updated_at moved from %d to %d", updated, first.UpdatedAt)
	}

	f.clock = f.clock.Add(time.Hour)
	f.verify(f.admin, id, true)
	again := f.get(f.ulli, id)
	if f.verifiedBy(id) != "mona/Moderator" || *again.VerifiedAt != *first.VerifiedAt {
		t.Errorf("verified again: by %q at %d, want the first mark kept", f.verifiedBy(id), *again.VerifiedAt)
	}

	// Any moderator may take the mark away, not only who set it.
	f.verify(f.admin, id, false)
	if got := f.get(f.ulli, id); got.Verified() || got.VerifiedBy != nil || got.Verifier != nil {
		t.Errorf("mark after removing: at %v by %v", got.VerifiedAt, got.VerifiedBy)
	}
	// Removing what is not there is fine, and setting it anew names the new verifier.
	f.verify(f.mona, id, false)
	f.verify(f.admin, id, true)
	if got := f.verifiedBy(id); got != "root/Admin" {
		t.Errorf("verified anew by %q", got)
	}
}

func TestDraftsCannotBeVerified(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	draft := f.create(f.mona, input(games, "Draft"))
	if err := f.svc.SetVerified(ctx, f.mona, draft, true); !errors.Is(err, ErrNotPublished) {
		t.Errorf("verify a draft: %v, want %v", err, ErrNotPublished)
	}
	if got := f.verifiedBy(draft); got != "" {
		t.Errorf("draft verified by %q", got)
	}

	// Moderators may verify what they published themselves.
	if err := f.svc.Update(ctx, f.mona, draft, published(games, "Draft", store.EntryPublic)); err != nil {
		t.Fatal(err)
	}
	f.verify(f.mona, draft, true)
	if got := f.verifiedBy(draft); got != "mona/Moderator" {
		t.Errorf("own entry verified by %q", got)
	}

	// Back to a draft, the mark goes: whoever does it.
	if err := f.svc.Update(ctx, f.mona, draft, input(games, "Draft")); err != nil {
		t.Fatal(err)
	}
	if got := f.verifiedBy(draft); got != "" {
		t.Errorf("draft again, still verified by %q", got)
	}
}

func TestTheMarkVouchesForTheFiles(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	in := published(games, "Farm", store.EntryPublic)
	in.Uploads = []string{up.staged(f.ulli, "farm.txt", "one"), up.staged(f.ulli, "readme.txt", "read")}
	id := f.create(f.ulli, in)
	save := func(subject authz.Subject, change func(*Input)) {
		t.Helper()
		next := published(games, "Farm", store.EntryPublic)
		change(&next)
		if err := f.svc.Update(ctx, subject, id, next); err != nil {
			t.Fatal(err)
		}
	}
	version := func(subject authz.Subject, v VersionInput) {
		t.Helper()
		if err := f.svc.AddVersion(ctx, subject, id, v); err != nil {
			t.Fatal(err)
		}
	}
	current := func() Version { return f.get(f.ulli, id).Versions[0] }

	steps := []struct {
		name string
		do   func()
		kept bool
	}{
		{"the owner rewrites the text", func() {
			save(f.ulli, func(in *Input) { in.Title, in.Description, in.Tags = "Iron farm", "Better words.", "iron" })
		}, true},
		{"the owner takes a file away", func() {
			save(f.ulli, func(in *Input) { in.RemoveFiles = []int64{fileID(t, current(), "readme.txt")} })
		}, true},
		{"the owner uploads the same content under another name", func() {
			save(f.ulli, func(in *Input) { in.Uploads = []string{up.staged(f.ulli, "copy.txt", "one")} })
		}, true},
		{"the owner adds a version of the files already there", func() {
			version(f.ulli, VersionInput{Label: "v2", Keep: []int64{fileID(t, current(), "farm.txt")}})
		}, true},
		{"the owner deletes the older version", func() {
			versions := f.get(f.ulli, id).Versions
			if err := f.svc.DeleteVersion(ctx, f.ulli, id, versions[len(versions)-1].ID); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"a moderator adds a file", func() {
			save(f.mona, func(in *Input) { in.Uploads = []string{up.staged(f.mona, "fix.txt", "fixed")} })
		}, true},
		{"a moderator adds a version with a new file", func() {
			version(f.mona, VersionInput{Label: "v3", Uploads: []string{up.staged(f.mona, "farm.txt", "three")}})
		}, true},
		{"the owner adds a file nobody looked at", func() {
			save(f.ulli, func(in *Input) { in.Uploads = []string{up.staged(f.ulli, "extra.txt", "unseen")} })
		}, false},
	}
	f.verify(f.mona, id, true)
	for _, step := range steps {
		step.do()
		if got := f.verifiedBy(id) != ""; got != step.kept {
			t.Fatalf("%s: verified = %v, want %v", step.name, got, step.kept)
		}
	}

	// A new version with a new file takes the mark away just the same.
	f.verify(f.mona, id, true)
	version(f.ulli, VersionInput{Label: "v4", Uploads: []string{up.staged(f.ulli, "farm.txt", "four")}})
	if got := f.verifiedBy(id); got != "" {
		t.Errorf("new version by the owner, still verified by %q", got)
	}
	// Without a mark there is nothing to lose, and none appears.
	save(f.ulli, func(in *Input) { in.Uploads = []string{up.staged(f.ulli, "more.txt", "more")} })
	if got := f.verifiedBy(id); got != "" {
		t.Errorf("verified by %q without anyone verifying", got)
	}
}

func TestTheMarkOutlivesItsVerifier(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	id := f.create(f.ulli, published(games, "Farm", store.EntryPublic))
	f.verify(f.mona, id, true)
	if _, err := f.db.Exec(`DELETE FROM users WHERE id = ?`, f.mona.UserID); err != nil {
		t.Fatal(err)
	}
	if got := f.verifiedBy(id); got != "?" {
		t.Errorf("verifier deleted: verified by %q, want the mark without a name", got)
	}
	if l := f.list(f.viewer, ListOptions{VerifiedOnly: true}); titles(l) != "Farm" {
		t.Errorf("verified only = %q", titles(l))
	}
}

func TestVerifiedOnlyListsMarkedEntries(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	farm := f.create(f.ulli, published(games, "Farm", store.EntryPublic))
	f.create(f.ulli, published(games, "Castle", store.EntryPublic))
	if l := f.list(f.viewer, ListOptions{VerifiedOnly: true}); titles(l) != "" {
		t.Errorf("verified only before any mark = %q", titles(l))
	}
	f.verify(f.mona, farm, true)
	if l := f.list(f.viewer, ListOptions{VerifiedOnly: true}); titles(l) != "Farm" {
		t.Errorf("verified only = %q", titles(l))
	}
	f.verify(f.mona, farm, false)
	if l := f.list(f.viewer, ListOptions{VerifiedOnly: true}); titles(l) != "" {
		t.Errorf("verified only after removing the mark = %q", titles(l))
	}
}
