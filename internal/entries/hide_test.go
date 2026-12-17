package entries

import (
	"errors"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/store"
)

func (f *fixture) hide(subject authz.Subject, id int64, on bool) {
	f.t.Helper()
	if err := f.svc.SetHidden(ctx, subject, id, on); err != nil {
		f.t.Fatalf("set hidden of entry %d to %v: %v", id, on, err)
	}
}

func TestOnlyModeratorsHide(t *testing.T) {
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
		{"another uploader", f.olga, id, ErrForbidden},
		{"the owner", f.ulli, id, ErrForbidden},
		{"another member, private entry", f.olga, hidden, ErrNotFound},
		{"a moderator, entry that does not exist", f.mona, 9999, ErrNotFound},
	}
	for _, c := range refused {
		if err := f.svc.SetHidden(ctx, c.subject, c.entry, true); !errors.Is(err, c.want) {
			t.Errorf("%s hides: %v, want %v", c.name, err, c.want)
		}
	}
	if f.get(f.ulli, id).Hidden() {
		t.Fatal("hidden after refused attempts")
	}

	f.clock = f.clock.Add(time.Hour)
	updated := f.get(f.ulli, id).UpdatedAt
	f.hide(f.mona, id, true)
	first := f.get(f.ulli, id)
	if !first.Hidden() || *first.HiddenAt != f.clock.Unix() || first.UpdatedAt != updated {
		t.Errorf("hidden_at = %v, updated_at %d → %d", first.HiddenAt, updated, first.UpdatedAt)
	}
	// Hiding again keeps the time.
	f.clock = f.clock.Add(time.Hour)
	f.hide(f.admin, id, true)
	if got := f.get(f.ulli, id); *got.HiddenAt != *first.HiddenAt {
		t.Errorf("hidden again: hidden_at moved to %d", *got.HiddenAt)
	}
	// The owner sees it but cannot bring it back; any moderator can.
	if err := f.svc.SetHidden(ctx, f.ulli, id, false); !errors.Is(err, ErrForbidden) {
		t.Errorf("the owner restores: %v, want %v", err, ErrForbidden)
	}
	f.hide(f.admin, id, false)
	f.hide(f.admin, id, false)
	if f.get(f.viewer, id).Hidden() {
		t.Error("still hidden after restoring")
	}
}

func TestAHiddenEntryIsOutOfSight(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	in := published(games, "Farm", store.EntryPublic)
	in.Uploads = []string{up.staged(f.ulli, "farm.txt", "one")}
	in.AnonymousDownload = boolPtr(true)
	id := f.create(f.ulli, in)
	link := f.create(f.ulli, published(games, "By link", store.EntryUnlisted))
	file := f.get(f.ulli, id).Versions[0].Files[0].ID
	f.verify(f.mona, id, true)
	f.pin(id, true)

	f.hide(f.mona, id, true)
	f.hide(f.mona, link, true)

	for name, subject := range map[string]authz.Subject{"a visitor": f.anon, "a viewer": f.viewer, "another uploader": f.olga} {
		for _, entry := range []int64{id, link} {
			if _, err := f.svc.Get(ctx, subject, entry); !errors.Is(err, ErrNotFound) {
				t.Errorf("%s opens hidden entry %d: %v, want %v", name, entry, err, ErrNotFound)
			}
		}
		if _, err := f.svc.File(ctx, subject, id, file); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s downloads from the hidden entry: %v", name, err)
		}
		if got := titles(f.list(subject, ListOptions{})); got != "" {
			t.Errorf("%s lists %q", name, got)
		}
		if got := f.featured(subject, Popular, 10); got != "" {
			t.Errorf("%s is shown %q on the home page", name, got)
		}
	}
	// Its owner and the moderators still see it, and it says so.
	for name, subject := range map[string]authz.Subject{"the owner": f.ulli, "a moderator": f.mona, "an admin": f.admin} {
		got, err := f.svc.Get(ctx, subject, id)
		if err != nil || !got.Hidden() {
			t.Errorf("%s opens the hidden entry: hidden %v, %v", name, got.Hidden(), err)
		}
		if _, err := f.svc.File(ctx, subject, id, file); err != nil {
			t.Errorf("%s downloads from the hidden entry: %v", name, err)
		}
	}
	// Nothing puts it forward any more, also once it is back.
	if got := f.get(f.ulli, id); got.Pinned() || got.Verified() || got.Verifier != nil {
		t.Errorf("hidden entry: pinned %v, verified %v", got.Pinned(), got.Verified())
	}
	if err := f.svc.SetPinned(ctx, f.admin, id, true); !errors.Is(err, ErrNotPublic) {
		t.Errorf("pin a hidden entry: %v, want %v", err, ErrNotPublic)
	}
	if err := f.svc.SetVerified(ctx, f.mona, id, true); !errors.Is(err, ErrNotPublished) {
		t.Errorf("verify a hidden entry: %v, want %v", err, ErrNotPublished)
	}

	// The owner may change and publish as they like: it stays hidden.
	next := published(games, "Farm, fixed", store.EntryPublic)
	if err := f.svc.Update(ctx, f.ulli, id, next); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Get(ctx, f.viewer, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("after the owner saved it again: %v, want %v", err, ErrNotFound)
	}

	f.hide(f.mona, id, false)
	if got := f.get(f.viewer, id); got.Hidden() || got.Pinned() || got.Verified() {
		t.Errorf("restored entry: hidden %v, pinned %v, verified %v", got.Hidden(), got.Pinned(), got.Verified())
	}
	if got := titles(f.list(f.viewer, ListOptions{})); got != "Farm, fixed" {
		t.Errorf("restored: a viewer lists %q", got)
	}
	// The unlisted one is still hidden: it does not open by link either.
	if _, err := f.svc.Get(ctx, f.viewer, link); !errors.Is(err, ErrNotFound) {
		t.Errorf("hidden unlisted entry by link: %v", err)
	}
}
