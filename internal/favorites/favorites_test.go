package favorites

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/testutil"
)

var ctx = context.Background()

// The people of the fixture. ulli owns every entry.
var (
	visitor = authz.Subject{}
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
	missing  int64 = 99
)

type fixture struct {
	t       *testing.T
	db      *sql.DB
	svc     *Service
	entries *entries.Service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	conn := testutil.NewDB(t)
	f := &fixture{t: t, db: conn, entries: entries.NewService(conn)}
	f.svc = NewService(conn, f.entries)
	for id, user := range map[int]struct{ name, role string }{
		3: {"ulli", store.RoleUploader}, 4: {"vera", store.RoleViewer}, 5: {"otto", store.RoleViewer},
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
		(5, 2, 3, 'Club Map', 'public', 'published', 1, 1, 1)`)
	return f
}

func (f *fixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(query, args...); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
}

func titles(l entries.Listing) string {
	var names []string
	for _, item := range l.Items {
		names = append(names, item.Title)
	}
	return strings.Join(names, ", ")
}

func TestFavorites(t *testing.T) {
	f := newFixture(t)
	// Marking needs an account and an entry one can open.
	if err := f.svc.Set(ctx, visitor, public, true); !errors.Is(err, ErrForbidden) {
		t.Errorf("visitor: %v", err)
	}
	for _, entry := range []int64{private, draft, missing} {
		if err := f.svc.Set(ctx, vera, entry, true); !errors.Is(err, ErrNotFound) {
			t.Errorf("entry %d: %v, want ErrNotFound", entry, err)
		}
	}
	for _, entry := range []int64{public, unlisted, inClub} {
		for i := 0; i < 2; i++ { // twice is once
			if err := f.svc.Set(ctx, vera, entry, true); err != nil {
				t.Errorf("entry %d: %v", entry, err)
			}
		}
	}
	if err := f.svc.Set(ctx, otto, public, true); err != nil {
		t.Fatal(err)
	}
	if n, _ := f.svc.Count(ctx, public); n != 2 {
		t.Errorf("count = %d, want 2", n)
	}
	if has, _ := f.svc.Has(ctx, vera, unlisted); !has {
		t.Error("vera's favourite is not known")
	}
	if has, _ := f.svc.Has(ctx, otto, unlisted); has {
		t.Error("otto has vera's favourite")
	}
	if has, _ := f.svc.Has(ctx, visitor, public); has {
		t.Error("visitor has a favourite")
	}
	// The list is one's own, and holds what one can still open.
	list := func(who authz.Subject) string {
		t.Helper()
		listing, err := f.entries.List(ctx, who, entries.ListOptions{Favorites: true})
		if err != nil {
			t.Fatal(err)
		}
		return titles(listing)
	}
	if got := list(vera); !sameSet(got, "Iron Farm, Hidden Gem, Club Map") {
		t.Errorf("vera's favourites = %q", got)
	}
	if got := list(otto); got != "Iron Farm" {
		t.Errorf("otto's favourites = %q", got)
	}
	if got := list(visitor); got != "" {
		t.Errorf("visitor's favourites = %q", got)
	}
	if got := list(ulli); got != "" {
		t.Errorf("ulli's favourites = %q: marks of others show up", got)
	}
	// An entry that is taken back leaves the list, and returns with it.
	f.exec(`UPDATE entries SET visibility = 'private' WHERE id = ?`, unlisted)
	if got := list(vera); !sameSet(got, "Iron Farm, Club Map") {
		t.Errorf("after the entry was hidden: %q", got)
	}
	// Taking the mark away always works, also for what is hidden now.
	for i := 0; i < 2; i++ {
		if err := f.svc.Set(ctx, vera, unlisted, false); err != nil {
			t.Errorf("unmark: %v", err)
		}
	}
	if has, _ := f.svc.Has(ctx, vera, unlisted); has {
		t.Error("mark is still there")
	}
	if err := f.svc.Set(ctx, vera, public, false); err != nil {
		t.Fatal(err)
	}
	if n, _ := f.svc.Count(ctx, public); n != 1 {
		t.Errorf("count after unmarking = %d, want 1", n)
	}
}

// sameSet compares two comma-separated lists without regard to order.
func sameSet(got, want string) bool {
	count := map[string]int{}
	for _, name := range strings.Split(got, ", ") {
		count[name]++
	}
	for _, name := range strings.Split(want, ", ") {
		count[name]--
	}
	for _, n := range count {
		if n != 0 {
			return false
		}
	}
	return true
}

// The one marked last comes first.
func TestFavoritesAreListedLatestFirst(t *testing.T) {
	f := newFixture(t)
	clock := int64(1000)
	f.svc.now = func() time.Time { clock += 60; return time.Unix(clock, 0) }
	for _, entry := range []int64{inClub, public, unlisted} {
		if err := f.svc.Set(ctx, vera, entry, true); err != nil {
			t.Fatal(err)
		}
	}
	listing, err := f.entries.List(ctx, vera, entries.ListOptions{Favorites: true})
	if err != nil || titles(listing) != "Hidden Gem, Iron Farm, Club Map" || listing.Total != 3 {
		t.Errorf("favourites = %q (%d), %v", titles(listing), listing.Total, err)
	}
	// Marking again does not move an entry up.
	_ = f.svc.Set(ctx, vera, inClub, true)
	if listing, _ := f.entries.List(ctx, vera, entries.ListOptions{Favorites: true}); titles(listing) != "Hidden Gem, Iron Farm, Club Map" {
		t.Errorf("after marking again: %q", titles(listing))
	}
	// Paging works on the list.
	page, err := f.entries.List(ctx, vera, entries.ListOptions{Favorites: true, PerPage: 2, Page: 2})
	if err != nil || titles(page) != "Club Map" || page.Total != 3 {
		t.Errorf("second page = %q, %v", titles(page), err)
	}
}
