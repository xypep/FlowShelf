package entries

import (
	"testing"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/store"
)

// shelves files one entry of every state for ulli, a public one in a
// category for staff only, and one public entry of somebody else.
func shelves(f *fixture) {
	games := f.category(0, "Games", store.CategoryInherit)
	staff := f.category(0, "Staff", store.CategoryRoles, store.RoleModerator)
	f.create(f.ulli, published(games, "Public", store.EntryPublic))
	f.create(f.ulli, published(games, "Public too", store.EntryPublic))
	f.create(f.ulli, published(games, "Unlisted", store.EntryUnlisted))
	f.create(f.ulli, published(games, "Private", store.EntryPrivate))
	draft := input(games, "Draft")
	draft.Visibility = store.EntryPublic
	f.create(f.ulli, draft)
	f.create(f.mona, published(games, "Of mona", store.EntryPublic))
	f.create(f.mona, published(staff, "Staff only", store.EntryPublic))
}

func TestListByState(t *testing.T) {
	f := newFixture(t)
	shelves(f)
	own := func(state State) ListOptions {
		return ListOptions{OwnerID: f.ulli.UserID, State: state, Sort: SortNewest}
	}
	for state, want := range map[State]string{
		StateAny:      "Draft,Private,Unlisted,Public too,Public",
		StatePublic:   "Public too,Public",
		StateUnlisted: "Unlisted",
		StatePrivate:  "Private",
		StateDraft:    "Draft",
	} {
		if got := titles(f.list(f.ulli, own(state))); got != want {
			t.Errorf("owner, state %q: %q, want %q", state, got, want)
		}
	}
	// A state narrows what the subject is listed anyway; it never shows
	// more. Others only ever get the public shelf of a member.
	for state, want := range map[State]string{
		StateAny: "Public too,Public", StatePublic: "Public too,Public",
		StateUnlisted: "", StatePrivate: "", StateDraft: "",
	} {
		for name, subject := range map[string]authz.Subject{"visitor": f.anon, "viewer": f.viewer} {
			if got := titles(f.list(subject, own(state))); got != want {
				t.Errorf("%s, state %q: %q, want %q", name, state, got, want)
			}
		}
	}
	// The public shelf of a member is the same for everyone who may see
	// the category, staff included.
	if got := titles(f.list(f.mona, own(StatePublic))); got != "Public too,Public" {
		t.Errorf("moderator, public shelf: %q", got)
	}
	if got := titles(f.list(f.viewer, ListOptions{OwnerID: f.mona.UserID, State: StatePublic})); got != "Of mona" {
		t.Errorf("viewer sees of mona: %q, want only what is in a category the viewer may see", got)
	}
}

func TestStateValid(t *testing.T) {
	for state, want := range map[State]bool{
		"": true, "public": true, "unlisted": true, "private": true, "draft": true,
		"drafts": false, "PUBLIC": false, "' OR 1=1 --": false,
	} {
		if got := state.Valid(); got != want {
			t.Errorf("Valid(%q) = %v, want %v", state, got, want)
		}
	}
	// An unknown state adds no SQL at all.
	if sql := State("' OR 1=1 --").conditionSQL("e"); sql != "" {
		t.Errorf("unknown state produced SQL: %q", sql)
	}
}

func TestCountByState(t *testing.T) {
	f := newFixture(t)
	shelves(f)
	counts, err := f.svc.CountByState(ctx, f.ulli, f.ulli.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if want := (StateCounts{All: 5, Public: 2, Unlisted: 1, Private: 1, Drafts: 1}); counts != want {
		t.Errorf("owner: %+v, want %+v", counts, want)
	}
	// The numbers match what the listing returns for each state.
	for _, state := range []State{StateAny, StatePublic, StateUnlisted, StatePrivate, StateDraft} {
		if listed := f.list(f.ulli, ListOptions{OwnerID: f.ulli.UserID, State: state}).Total; listed != counts.Of(state) {
			t.Errorf("state %q: counted %d, listed %d", state, counts.Of(state), listed)
		}
	}
	// Somebody else learns nothing about drafts and private entries.
	counts, err = f.svc.CountByState(ctx, f.viewer, f.ulli.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if want := (StateCounts{All: 2, Public: 2}); counts != want {
		t.Errorf("viewer: %+v, want %+v", counts, want)
	}
	// A member without entries has zeros, not an error.
	if counts, err := f.svc.CountByState(ctx, f.viewer, f.viewer.UserID); err != nil || counts != (StateCounts{}) {
		t.Errorf("no entries: %+v, %v", counts, err)
	}
}

func TestPublicTotals(t *testing.T) {
	f := newFixture(t)
	shelves(f)
	f.exec(`UPDATE entries SET views = 10, downloads = 3 WHERE title = 'Public'`)
	f.exec(`UPDATE entries SET views = 5, downloads = 1, verified_at = 1 WHERE title = 'Public too'`)
	// What is not public does not count, whatever its numbers are.
	f.exec(`UPDATE entries SET views = 1000, downloads = 1000, verified_at = 1 WHERE title IN ('Unlisted', 'Private', 'Draft')`)
	f.exec(`UPDATE entries SET views = 7 WHERE title = 'Of mona'`)
	f.exec(`UPDATE entries SET views = 70 WHERE title = 'Staff only'`)

	want := Totals{Entries: 2, Views: 15, Downloads: 4, Verified: 1}
	for name, subject := range map[string]authz.Subject{
		"visitor": f.anon, "viewer": f.viewer, "owner": f.ulli, "moderator": f.mona, "admin": f.admin,
	} {
		got, err := f.svc.PublicTotals(ctx, subject, f.ulli.UserID)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}
	// A category the subject cannot see adds nothing to the sums.
	if got, _ := f.svc.PublicTotals(ctx, f.viewer, f.mona.UserID); got != (Totals{Entries: 1, Views: 7}) {
		t.Errorf("viewer on mona: %+v", got)
	}
	if got, _ := f.svc.PublicTotals(ctx, f.admin, f.mona.UserID); got != (Totals{Entries: 2, Views: 77}) {
		t.Errorf("admin on mona: %+v", got)
	}
	if got, err := f.svc.PublicTotals(ctx, f.anon, f.viewer.UserID); err != nil || got != (Totals{}) {
		t.Errorf("no entries: %+v, %v", got, err)
	}
}
