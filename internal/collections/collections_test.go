package collections

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/testutil"
	"github.com/xypep/flowshelf/internal/validation"
)

var ctx = context.Background()

// The people of the fixture. ulli owns every entry.
var (
	visitor = authz.Subject{}
	root    = authz.Subject{UserID: 1, RoleKey: store.RoleAdmin, Level: authz.Admin}
	mona    = authz.Subject{UserID: 2, RoleKey: store.RoleModerator, Level: authz.Moderator}
	ulli    = authz.Subject{UserID: 3, RoleKey: store.RoleUploader, Level: authz.Uploader}
	vera    = authz.Subject{UserID: 4, RoleKey: store.RoleViewer, Level: authz.Viewer}
	otto    = authz.Subject{UserID: 5, RoleKey: store.RoleViewer, Level: authz.Viewer}
)

// The entries of the fixture.
const (
	public   int64 = 1 // published, for everybody
	unlisted int64 = 2 // published, for whoever has the link
	private  int64 = 3 // published, for ulli and the staff
	draft    int64 = 4 // not published yet
	inClub   int64 = 5 // public entry in a category for members only
	second   int64 = 6 // another public one
	missing  int64 = 99
)

type fixture struct {
	t       *testing.T
	db      *sql.DB
	svc     *Service
	entries *entries.Service
	clock   time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	conn := testutil.NewDB(t)
	f := &fixture{t: t, db: conn, clock: time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC), entries: entries.NewService(conn)}
	f.svc = NewService(conn, f.entries)
	// Every write gets a later second, so "changed last" is always decided.
	f.svc.now = func() time.Time { f.clock = f.clock.Add(time.Second); return f.clock }
	for id, user := range map[int]struct{ name, role string }{
		1: {"root", store.RoleAdmin}, 2: {"mona", store.RoleModerator}, 3: {"ulli", store.RoleUploader},
		4: {"vera", store.RoleViewer}, 5: {"otto", store.RoleViewer},
	} {
		f.exec(`INSERT INTO users (id, username, password_hash, status, role, created_at, updated_at)
			VALUES (?, ?, 'x', 'active', ?, 1, 1)`, id, user.name, user.role)
	}
	f.exec(`INSERT INTO categories (id, parent_id, slug, name, path, depth, sort, visibility, created_at, updated_at) VALUES
		(1, NULL, 'games', 'Games', 'games', 0, 0, 'inherit', 1, 1),
		(2, NULL, 'club', 'Club', 'club', 0, 1, 'members', 1, 1)`)
	f.exec(`INSERT INTO entries (id, category_id, owner_id, title, visibility, status, created_at, updated_at, published_at) VALUES
		(1, 1, 3, 'Iron Farm', 'public', 'published', 1, 1, 1),
		(2, 1, 3, 'Hidden Gem', 'unlisted', 'published', 1, 1, 1),
		(3, 1, 3, 'Secret Base', 'private', 'published', 1, 1, 1),
		(4, 1, 3, 'Sketch', 'public', 'draft', 1, 1, NULL),
		(5, 2, 3, 'Club Map', 'public', 'published', 1, 1, 1),
		(6, 1, 3, 'Gold Farm', 'public', 'published', 1, 1, 1)`)
	return f
}

func (f *fixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(query, args...); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
}

// create makes a collection and fails the test when that does not work.
func (f *fixture) create(who authz.Subject, name string, public bool) int64 {
	f.t.Helper()
	id, err := f.svc.Create(ctx, who, Input{Name: name, Public: public})
	if err != nil {
		f.t.Fatalf("create %q: %v", name, err)
	}
	return id
}

// fill puts entries into a collection directly, as if they had been
// added while their owner still showed them.
func (f *fixture) fill(collection int64, entryIDs ...int64) {
	f.t.Helper()
	for i, id := range entryIDs {
		f.exec(`INSERT INTO collection_entries (collection_id, entry_id, added_at) VALUES (?, ?, ?)`, collection, id, 100+i)
	}
}

// listed returns the titles a subject gets listed in a collection.
func (f *fixture) listed(who authz.Subject, collection int64) string {
	f.t.Helper()
	listing, err := f.entries.List(ctx, who, entries.ListOptions{CollectionID: collection})
	if err != nil {
		f.t.Fatal(err)
	}
	return titles(listing)
}

func titles(l entries.Listing) string {
	var names []string
	for _, item := range l.Items {
		names = append(names, item.Title)
	}
	return strings.Join(names, ", ")
}

func names(list []Collection) string {
	var out []string
	for _, c := range list {
		out = append(out, c.Name)
	}
	return strings.Join(out, ", ")
}

func refused(err error, field string) bool {
	var errs validation.Errors
	return errors.As(err, &errs) && errs[field] != ""
}

func TestCreateAndRead(t *testing.T) {
	f := newFixture(t)
	id, err := f.svc.Create(ctx, vera, Input{Name: "  Starter   kits \n", Description: " For new maps.\r\nTested. ", Public: true})
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.Get(ctx, vera, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Starter kits" || got.Description != "For new maps.\nTested." || !got.Public || got.OwnerID != vera.UserID || got.OwnerName != "vera" {
		t.Errorf("collection = %+v", got)
	}
	if got.CreatedAt == 0 || got.CreatedAt != got.UpdatedAt {
		t.Errorf("times = %d, %d", got.CreatedAt, got.UpdatedAt)
	}
	// New collections are private unless asked otherwise.
	quiet := f.create(vera, "Later", false)
	if c, _ := f.svc.Get(ctx, vera, quiet); c.Public {
		t.Error("collection is public without being asked")
	}
	// A visitor has no collections.
	if _, err := f.svc.Create(ctx, visitor, Input{Name: "Mine"}); !errors.Is(err, ErrForbidden) {
		t.Errorf("visitor creates: %v", err)
	}
}

func TestCreateChecksTheInput(t *testing.T) {
	f := newFixture(t)
	f.create(vera, "Farms", false)
	cases := []struct {
		name  string
		in    Input
		field string
	}{
		{"no name", Input{Name: "  "}, NameField},
		{"name of control characters", Input{Name: "\x00\n"}, NameField},
		{"name too long", Input{Name: strings.Repeat("ä", NameMaxLen+1)}, NameField},
		{"description too long", Input{Name: "ok", Description: strings.Repeat("ä", DescriptionMaxLen+1)}, DescriptionField},
		{"name taken", Input{Name: "farms"}, NameField},
	}
	for _, c := range cases {
		if _, err := f.svc.Create(ctx, vera, c.in); !refused(err, c.field) {
			t.Errorf("%s: error %v, want a message for %s", c.name, err, c.field)
		}
	}
	// Limits are inclusive and count characters; names are per member.
	if _, err := f.svc.Create(ctx, vera, Input{Name: strings.Repeat("ä", NameMaxLen), Description: strings.Repeat("ö", DescriptionMaxLen)}); err != nil {
		t.Errorf("longest input: %v", err)
	}
	if _, err := f.svc.Create(ctx, otto, Input{Name: "Farms"}); err != nil {
		t.Errorf("same name for another member: %v", err)
	}
	if own, _ := f.svc.Own(ctx, vera); len(own) != 2 {
		t.Errorf("vera has %d collections, want 2", len(own))
	}
}

func TestMemberHasALimitedNumberOfCollections(t *testing.T) {
	f := newFixture(t)
	for i := 0; i < MaxPerMember; i++ {
		f.create(vera, fmt.Sprintf("Collection %d", i), false)
	}
	if _, err := f.svc.Create(ctx, vera, Input{Name: "One more"}); !refused(err, NameField) {
		t.Errorf("collection beyond the limit: %v", err)
	}
	if _, err := f.svc.Create(ctx, otto, Input{Name: "One more"}); err != nil {
		t.Errorf("another member: %v", err)
	}
}

// A private collection exists for its owner alone – not for moderators,
// not for admins. A public one is for everybody.
func TestWhoSeesACollection(t *testing.T) {
	f := newFixture(t)
	hidden := f.create(vera, "Private picks", false)
	shown := f.create(vera, "Public picks", true)
	for _, who := range []authz.Subject{visitor, otto, ulli, mona, root} {
		if _, err := f.svc.Get(ctx, who, hidden); !errors.Is(err, ErrNotFound) {
			t.Errorf("user %d sees a private collection: %v", who.UserID, err)
		}
		if _, err := f.svc.Get(ctx, who, shown); err != nil {
			t.Errorf("user %d does not see a public collection: %v", who.UserID, err)
		}
	}
	if _, err := f.svc.Get(ctx, vera, hidden); err != nil {
		t.Errorf("owner: %v", err)
	}
	if _, err := f.svc.Get(ctx, vera, missing); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing collection: %v", err)
	}
	// Lists: one's own in full, of others only what is shared.
	if own, _ := f.svc.Own(ctx, vera); names(own) != "Public picks, Private picks" {
		t.Errorf("own = %q", names(own))
	}
	if shared, _ := f.svc.PublicOf(ctx, vera.UserID); names(shared) != "Public picks" {
		t.Errorf("public = %q", names(shared))
	}
	if own, _ := f.svc.Own(ctx, visitor); len(own) != 0 {
		t.Error("visitor has collections")
	}
}

func TestOnlyTheOwnerChanges(t *testing.T) {
	f := newFixture(t)
	id := f.create(vera, "Picks", true)
	for _, who := range []authz.Subject{visitor, otto, mona, root} {
		if err := f.svc.Update(ctx, who, id, Input{Name: "Hijacked", Public: true}); !errors.Is(err, ErrForbidden) {
			t.Errorf("user %d updates: %v", who.UserID, err)
		}
		if err := f.svc.SetEntry(ctx, who, id, public, true); !errors.Is(err, ErrForbidden) {
			t.Errorf("user %d adds: %v", who.UserID, err)
		}
		if err := f.svc.SetEntry(ctx, who, id, public, false); !errors.Is(err, ErrForbidden) {
			t.Errorf("user %d removes: %v", who.UserID, err)
		}
	}
	// A private one is not even there for them.
	hidden := f.create(vera, "Private", false)
	for _, who := range []authz.Subject{otto, mona, root} {
		if err := f.svc.Update(ctx, who, hidden, Input{Name: "Hijacked"}); !errors.Is(err, ErrNotFound) {
			t.Errorf("user %d updates a private collection: %v", who.UserID, err)
		}
		if err := f.svc.SetEntry(ctx, who, hidden, public, true); !errors.Is(err, ErrNotFound) {
			t.Errorf("user %d adds to a private collection: %v", who.UserID, err)
		}
		if err := f.svc.Delete(ctx, who, hidden); !errors.Is(err, ErrNotFound) {
			t.Errorf("user %d deletes a private collection: %v", who.UserID, err)
		}
	}
	if err := f.svc.Update(ctx, vera, id, Input{Name: " Best picks ", Description: "Tried all of them.", Public: false}); err != nil {
		t.Fatal(err)
	}
	got, _ := f.svc.Get(ctx, vera, id)
	if got.Name != "Best picks" || got.Description != "Tried all of them." || got.Public || got.UpdatedAt <= got.CreatedAt {
		t.Errorf("after update: %+v", got)
	}
	// The input is checked like a new one; its own name is not "taken".
	if err := f.svc.Update(ctx, vera, id, Input{Name: ""}); !refused(err, NameField) {
		t.Errorf("empty name: %v", err)
	}
	if err := f.svc.Update(ctx, vera, id, Input{Name: "private"}); !refused(err, NameField) {
		t.Errorf("name of another collection: %v", err)
	}
	if err := f.svc.Update(ctx, vera, id, Input{Name: "BEST PICKS"}); err != nil {
		t.Errorf("own name in another case: %v", err)
	}
}

func TestOwnerAndModeratorsDelete(t *testing.T) {
	f := newFixture(t)
	id := f.create(vera, "Picks", true)
	f.fill(id, public)
	for _, who := range []authz.Subject{visitor, otto, ulli} {
		if err := f.svc.Delete(ctx, who, id); !errors.Is(err, ErrForbidden) {
			t.Errorf("user %d deletes: %v", who.UserID, err)
		}
	}
	if err := f.svc.Delete(ctx, mona, id); err != nil {
		t.Errorf("moderator deletes a public collection: %v", err)
	}
	if _, err := f.svc.Get(ctx, vera, id); !errors.Is(err, ErrNotFound) {
		t.Error("collection still exists")
	}
	// The entries stay.
	if _, err := f.entries.Visible(ctx, vera, public); err != nil {
		t.Errorf("entry is gone with the collection: %v", err)
	}
	own := f.create(vera, "Mine", false)
	if err := f.svc.Delete(ctx, vera, own); err != nil {
		t.Errorf("owner deletes: %v", err)
	}
	if err := f.svc.Delete(ctx, vera, own); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting twice: %v", err)
	}
}

func TestPuttingEntriesIn(t *testing.T) {
	f := newFixture(t)
	id := f.create(vera, "Picks", false)
	// What vera can open goes in: public, unlisted (she has the link),
	// what is filed for members.
	for _, entry := range []int64{public, unlisted, inClub} {
		if err := f.svc.SetEntry(ctx, vera, id, entry, true); err != nil {
			t.Errorf("entry %d: %v", entry, err)
		}
	}
	// What she cannot open does not, and looks like it does not exist.
	for _, entry := range []int64{private, draft, missing} {
		if err := f.svc.SetEntry(ctx, vera, id, entry, true); !errors.Is(err, ErrNotFound) {
			t.Errorf("entry %d: %v, want ErrNotFound", entry, err)
		}
	}
	if got := f.listed(vera, id); got != "Club Map, Hidden Gem, Iron Farm" {
		t.Errorf("collection lists %q (added last first)", got)
	}
	holding, err := f.svc.Holding(ctx, vera, unlisted)
	if err != nil || !holding[id] || len(holding) != 1 {
		t.Errorf("holding = %v, %v", holding, err)
	}
	if holding, _ := f.svc.Holding(ctx, otto, unlisted); len(holding) != 0 {
		t.Errorf("another member's collections hold the entry: %v", holding)
	}
	// Twice is once; taking out works, also twice.
	before, _ := f.svc.Get(ctx, vera, id)
	if err := f.svc.SetEntry(ctx, vera, id, public, true); err != nil {
		t.Errorf("adding twice: %v", err)
	}
	if after, _ := f.svc.Get(ctx, vera, id); after.UpdatedAt != before.UpdatedAt {
		t.Error("adding what is there counts as a change")
	}
	for i := 0; i < 2; i++ {
		if err := f.svc.SetEntry(ctx, vera, id, public, false); err != nil {
			t.Errorf("removing: %v", err)
		}
	}
	if got := f.listed(vera, id); got != "Club Map, Hidden Gem" {
		t.Errorf("after removing: %q", got)
	}
	if after, _ := f.svc.Get(ctx, vera, id); after.UpdatedAt <= before.UpdatedAt {
		t.Error("removing does not count as a change")
	}
}

func TestCollectionHasRoomForALimitedNumberOfEntries(t *testing.T) {
	f := newFixture(t)
	id := f.create(vera, "Everything", false)
	f.exec(`WITH RECURSIVE n(i) AS (SELECT 100 UNION ALL SELECT i + 1 FROM n WHERE i < 100 + ? - 1)
		INSERT INTO entries (id, category_id, owner_id, title, visibility, status, created_at, updated_at, published_at)
		SELECT i, 1, 3, 'Entry ' || i, 'public', 'published', 1, 1, 1 FROM n`, MaxEntries)
	f.exec(`INSERT INTO collection_entries (collection_id, entry_id, added_at) SELECT ?, id, 1 FROM entries WHERE id >= 100`, id)
	if err := f.svc.SetEntry(ctx, vera, id, public, true); !errors.Is(err, ErrFull) {
		t.Fatalf("entry beyond the limit: %v, want ErrFull", err)
	}
	var n int
	_ = f.db.QueryRow(`SELECT COUNT(*) FROM collection_entries WHERE collection_id = ?`, id).Scan(&n)
	if n != MaxEntries {
		t.Errorf("collection holds %d entries, want %d", n, MaxEntries)
	}
	// What is in already can be "added" again, and room can be made.
	if err := f.svc.SetEntry(ctx, vera, id, 100, true); err != nil {
		t.Errorf("adding what is there to a full collection: %v", err)
	}
	if err := f.svc.SetEntry(ctx, vera, id, 100, false); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SetEntry(ctx, vera, id, public, true); err != nil {
		t.Errorf("after making room: %v", err)
	}
}

// A collection never shows an entry to someone who may not see it. The
// owner's own view also holds what is reachable by link.
func TestCollectionListsWhatTheReaderMaySee(t *testing.T) {
	f := newFixture(t)
	id := f.create(vera, "Everything of ulli", true)
	// As if added while each of them was still public.
	f.fill(id, public, unlisted, private, draft, inClub)
	cases := []struct {
		who  authz.Subject
		want string
		size int
	}{
		{visitor, "Iron Farm", 1},
		{otto, "Club Map, Iron Farm", 2},
		{vera, "Club Map, Hidden Gem, Iron Farm", 3},                      // the owner of the collection
		{ulli, "Club Map, Sketch, Secret Base, Hidden Gem, Iron Farm", 5}, // the owner of the entries
		{mona, "Club Map, Iron Farm", 2},                                  // staff read like members (D-48)
	}
	for _, c := range cases {
		if got := f.listed(c.who, id); got != c.want {
			t.Errorf("user %d is listed %q, want %q", c.who.UserID, got, c.want)
		}
		sizes, err := f.entries.CollectionSizes(ctx, c.who, vera.UserID, []int64{id})
		if err != nil || sizes[id] != c.size {
			t.Errorf("user %d: size %d (%v), want %d", c.who.UserID, sizes[id], err, c.size)
		}
	}
	// Sizes of several at once; an empty one counts 0, a foreign id nothing.
	other := f.create(vera, "Empty", true)
	ottos := f.create(otto, "Otto's", true)
	f.fill(ottos, public)
	sizes, err := f.entries.CollectionSizes(ctx, otto, vera.UserID, []int64{id, other, ottos})
	if err != nil || sizes[id] != 2 || sizes[other] != 0 || sizes[ottos] != 0 {
		t.Errorf("sizes = %v, %v", sizes, err)
	}
	// Other narrowing still applies inside a collection.
	f.exec(`UPDATE entries SET verified_at = 1 WHERE id = ?`, public)
	listing, err := f.entries.List(ctx, otto, entries.ListOptions{CollectionID: id, VerifiedOnly: true})
	if err != nil || titles(listing) != "Iron Farm" || listing.Total != 1 {
		t.Errorf("verified entries of a collection: %q, %v", titles(listing), err)
	}
	// So does a search: the hit must be in the collection and listed for the reader.
	if err := f.entries.RebuildSearchIndex(ctx); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		who   authz.Subject
		query string
		want  string
	}{
		{otto, "iron", "Iron Farm"},
		{otto, "gem", ""},           // unlisted: in the collection, not listed for a guest of it
		{vera, "gem", "Hidden Gem"}, // the owner finds what they put in
		{vera, "secret", ""},        // private entry of somebody else
		{otto, "second", ""},        // not in this collection
	} {
		found, err := f.entries.List(ctx, c.who, entries.ListOptions{CollectionID: id, Query: c.query})
		if err != nil || titles(found) != c.want {
			t.Errorf("search %q in the collection as %d = %q, %v; want %q", c.query, c.who.UserID, titles(found), err, c.want)
		}
	}
	if got := f.listed(otto, missing); got != "" {
		t.Errorf("missing collection lists %q", got)
	}
}

// Marks and collections go with the account; entries leave them when
// they are deleted.
func TestCleanup(t *testing.T) {
	f := newFixture(t)
	id := f.create(vera, "Picks", true)
	f.fill(id, public, second)
	f.exec(`INSERT INTO favorites (user_id, entry_id, created_at) VALUES (?, ?, 1), (?, ?, 1)`, vera.UserID, public, otto.UserID, public)
	if err := f.entries.Delete(ctx, ulli, public); err != nil {
		t.Fatal(err)
	}
	if got := f.listed(vera, id); got != "Gold Farm" {
		t.Errorf("after deleting an entry: %q", got)
	}
	var marks int
	_ = f.db.QueryRow(`SELECT COUNT(*) FROM favorites`).Scan(&marks)
	if marks != 0 {
		t.Errorf("%d marks left for a deleted entry", marks)
	}
	f.exec(`INSERT INTO favorites (user_id, entry_id, created_at) VALUES (?, ?, 1)`, vera.UserID, second)
	f.exec(`DELETE FROM users WHERE id = ?`, vera.UserID)
	var left int
	_ = f.db.QueryRow(`SELECT (SELECT COUNT(*) FROM collections) + (SELECT COUNT(*) FROM collection_entries) + (SELECT COUNT(*) FROM favorites)`).Scan(&left)
	if left != 0 {
		t.Errorf("%d rows left of a deleted account", left)
	}
}
