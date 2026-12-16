package entries

import (
	"errors"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/store"
)

func (f *fixture) pin(id int64, on bool) {
	f.t.Helper()
	if err := f.svc.SetPinned(ctx, f.admin, id, on); err != nil {
		f.t.Fatalf("set pin of entry %d to %v: %v", id, on, err)
	}
}

// pinned lists the titles of the pinned entries the home page leads with.
func (f *fixture) pinned() string {
	f.t.Helper()
	cards, err := f.svc.Featured(ctx, f.tree(), f.viewer, Popular, 20)
	if err != nil {
		f.t.Fatal(err)
	}
	out := ""
	for _, card := range cards {
		if !card.Pinned {
			break
		}
		if out != "" {
			out += ","
		}
		out += card.Title
	}
	return out
}

func TestOnlyAdminsPin(t *testing.T) {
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
		{"the owner", f.ulli, id, ErrForbidden},
		{"a moderator", f.mona, id, ErrForbidden},
		{"another member, private entry", f.olga, hidden, ErrNotFound},
		{"an admin, entry that does not exist", f.admin, 9999, ErrNotFound},
	}
	for _, c := range refused {
		if err := f.svc.SetPinned(ctx, c.subject, c.entry, true); !errors.Is(err, c.want) {
			t.Errorf("%s pins: %v, want %v", c.name, err, c.want)
		}
	}
	if got := f.pinned(); got != "" {
		t.Errorf("pinned after refused attempts: %q", got)
	}

	f.pin(id, true)
	if got := f.get(f.viewer, id); !got.Pinned() || *got.PinnedAt != f.clock.Unix() {
		t.Errorf("pinned_at = %v, want %d", got.PinnedAt, f.clock.Unix())
	}
	// Nobody below an admin takes it down either.
	for _, c := range refused[:4] {
		if err := f.svc.SetPinned(ctx, c.subject, id, false); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s unpins: %v, want %v", c.name, err, ErrForbidden)
		}
	}
	if got := f.pinned(); got != "Farm" {
		t.Errorf("pinned = %q", got)
	}
	f.pin(id, false)
	f.pin(id, false)
	if got := f.get(f.viewer, id); got.Pinned() || f.pinned() != "" {
		t.Errorf("after unpinning: pinned_at = %v", got.PinnedAt)
	}
}

func TestOnlyWhatTheHomePageShowsCanBePinned(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	for title, in := range map[string]Input{
		"a draft":             input(games, "Draft"),
		"a public draft":      {CategoryID: games, Title: "Sketch", Visibility: store.EntryPublic, Form: input(games, "").Form},
		"a private entry":     published(games, "Private", store.EntryPrivate),
		"an unlisted entry":   published(games, "Unlisted", store.EntryUnlisted),
		"an admin's own note": published(games, "Note", store.EntryPrivate),
	} {
		id := f.create(f.admin, in)
		if err := f.svc.SetPinned(ctx, f.admin, id, true); !errors.Is(err, ErrNotPublic) {
			t.Errorf("pin %s: %v, want %v", title, err, ErrNotPublic)
		}
		if f.get(f.admin, id).Pinned() {
			t.Errorf("%s is pinned", title)
		}
		// Taking a pin down that is not there is never an error.
		if err := f.svc.SetPinned(ctx, f.admin, id, false); err != nil {
			t.Errorf("unpin %s: %v", title, err)
		}
	}
}

func TestTheLatestPinLeads(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	ids := map[string]int64{}
	for _, title := range []string{"One", "Two", "Three"} {
		ids[title] = f.create(f.ulli, published(games, title, store.EntryPublic))
	}
	f.exec("UPDATE entries SET views = 500 WHERE id = ?", ids["Three"])
	for _, title := range []string{"One", "Two"} {
		f.clock = f.clock.Add(time.Minute)
		f.pin(ids[title], true)
	}
	// Pins come before anything the ranking finds, however popular.
	if got := f.featured(f.viewer, Popular, 10); got != "Two,One,Three" || f.pinned() != "Two,One" {
		t.Errorf("featured = %q, pinned = %q", got, f.pinned())
	}
	if got := f.featured(f.viewer, Trending, 10); got != "Two,One,Three" {
		t.Errorf("trending = %q", got)
	}
	// Pinning again (a double click, a second tab) keeps the place and the
	// time; the entry does not count as changed either.
	updated := f.get(f.ulli, ids["One"]).UpdatedAt
	f.clock = f.clock.Add(time.Minute)
	f.pin(ids["One"], true)
	if got := f.get(f.ulli, ids["One"]); f.pinned() != "Two,One" || got.UpdatedAt != updated {
		t.Errorf("pinned again: %q, updated_at %d → %d", f.pinned(), updated, got.UpdatedAt)
	}
	// Taking it down and pinning it anew brings it to the front.
	f.pin(ids["One"], false)
	f.pin(ids["One"], true)
	if got := f.pinned(); got != "One,Two" {
		t.Errorf("pinned anew: %q", got)
	}
}

func TestAPinGoesWhenTheEntryLeavesTheHomePage(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	steps := []struct {
		name string
		in   Input
		kept bool
	}{
		{"the owner rewrites the text", published(games, "Better title", store.EntryPublic), true},
		{"the owner makes it unlisted", published(games, "Farm", store.EntryUnlisted), false},
		{"the owner makes it private", published(games, "Farm", store.EntryPrivate), false},
		{"the owner takes it back to the drafts", Input{CategoryID: games, Title: "Farm", Visibility: store.EntryPublic, Form: input(games, "").Form}, false},
	}
	for _, step := range steps {
		id := f.create(f.ulli, published(games, "Farm", store.EntryPublic))
		f.pin(id, true)
		if err := f.svc.Update(ctx, f.ulli, id, step.in); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if got := f.get(f.ulli, id).Pinned(); got != step.kept {
			t.Errorf("%s: pinned = %v, want %v", step.name, got, step.kept)
		}
		// Public again, the pin does not come back by itself.
		if err := f.svc.Update(ctx, f.ulli, id, published(games, "Farm", store.EntryPublic)); err != nil {
			t.Fatal(err)
		}
		if got := f.get(f.ulli, id).Pinned(); got != step.kept {
			t.Errorf("%s, then public again: pinned = %v, want %v", step.name, got, step.kept)
		}
		f.pin(id, false)
	}
}

// A pin in a category not everybody may see leads only for those who may.
func TestPinsFollowTheSightRules(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	staff := f.category(0, "Staff", store.CategoryRoles, store.RoleModerator)
	open := f.create(f.ulli, published(games, "Open", store.EntryPublic))
	internal := f.create(f.mona, published(staff, "Internal", store.EntryPublic))
	f.pin(open, true)
	f.clock = f.clock.Add(time.Minute)
	f.pin(internal, true)
	if got := f.featured(f.viewer, Popular, 10); got != "Open" {
		t.Errorf("featured for a viewer = %q", got)
	}
	if got := f.featured(f.mona, Popular, 10); got != "Internal,Open" {
		t.Errorf("featured for a moderator = %q", got)
	}
}
