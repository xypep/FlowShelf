package stats

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/testutil"
)

var ctx = context.Background()

var admin = authz.Subject{UserID: 1, RoleKey: store.RoleAdmin, Level: authz.Admin}

// today is the day the fixture lives in; the clock stands at its noon.
var today = time.Date(2026, 3, 20, 0, 0, 0, 0, time.UTC)

type fixture struct {
	t   *testing.T
	db  *sql.DB
	svc *Service
	// blobs counts the contents made up so far; each gets its own hash.
	blobs int
}

// newFixture builds the tree Minecraft > Farms, Music with one owner.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	conn := testutil.NewDB(t)
	f := &fixture{t: t, db: conn, svc: NewService(conn)}
	f.svc.now = func() time.Time { return today.Add(12 * time.Hour) }
	f.exec(`INSERT INTO users (id, username, password_hash, status, role, created_at, updated_at)
		VALUES (1, 'root', 'x', 'active', ?, 1, 1)`, store.RoleAdmin)
	f.exec(`INSERT INTO categories (id, parent_id, slug, name, path, depth, sort, created_at, updated_at) VALUES
		(1, NULL, 'minecraft', 'Minecraft', 'minecraft', 0, 0, 1, 1),
		(2, 1, 'farms', 'Farms', 'minecraft/farms', 1, 0, 1, 1),
		(3, NULL, 'music', 'Music', 'music', 0, 1, 1, 1),
		(4, NULL, 'empty', 'Empty', 'empty', 0, 2, 1, 1)`)
	return f
}

func (f *fixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(query, args...); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
}

// entry files an entry; a zero day of publication leaves it a draft.
func (f *fixture) entry(id, category int64, title string, published time.Time) {
	f.t.Helper()
	if published.IsZero() {
		f.exec(`INSERT INTO entries (id, category_id, owner_id, title, created_at, updated_at)
			VALUES (?, ?, 1, ?, 1, 1)`, id, category, title)
	} else {
		f.exec(`INSERT INTO entries (id, category_id, owner_id, title, visibility, status, created_at, updated_at, published_at)
			VALUES (?, ?, 1, ?, 'public', 'published', 1, 1, ?)`, id, category, title, published.Unix())
	}
	f.exec(`INSERT INTO entry_versions (id, entry_id, label, created_at) VALUES (?, ?, 'v1', 1)`, id, id)
}

func (f *fixture) blob(size int64) string {
	f.t.Helper()
	f.blobs++
	hash := fmt.Sprintf("%064d", f.blobs)
	f.exec(`INSERT INTO blobs (hash, size, refs, created_at) VALUES (?, ?, 1, 1)`, hash, size)
	return hash
}

func (f *fixture) file(entry int64, name string, size int64) {
	f.t.Helper()
	f.exec(`INSERT INTO entry_files (entry_id, version_id, blob_hash, name, size, content_type, position, created_at)
		VALUES (?, ?, ?, ?, ?, 'application/zip', 0, 1)`, entry, entry, f.blob(size), name, size)
}

func (f *fixture) image(entry, size int64) {
	f.t.Helper()
	f.exec(`INSERT INTO entry_images (entry_id, blob_hash, size, width, height, position, created_at)
		VALUES (?, ?, ?, 10, 10, 0, 1)`, entry, f.blob(size), size)
}

// used books views and downloads of an entry, ago days before today.
func (f *fixture) used(entry int64, ago int, views, downloads int64) {
	f.t.Helper()
	f.exec(`INSERT INTO entry_daily_stats (entry_id, day, views, downloads) VALUES (?, ?, ?, ?)`,
		entry, today.AddDate(0, 0, -ago).Format(dayLayout), views, downloads)
}

// kept makes a member keep an entry as a favorite since the given moment.
func (f *fixture) kept(user, entry int64, since time.Time) {
	f.t.Helper()
	f.exec(`INSERT OR IGNORE INTO users (id, username, password_hash, status, role, created_at, updated_at)
		VALUES (?, ?, 'x', 'active', ?, 1, 1)`, user, fmt.Sprintf("member%d", user), store.RoleViewer)
	f.exec(`INSERT INTO favorites (user_id, entry_id, created_at) VALUES (?, ?, ?)`, user, entry, since.Unix())
}

func (f *fixture) overview(days int) Overview {
	f.t.Helper()
	out, err := f.svc.Overview(ctx, admin, days)
	if err != nil {
		f.t.Fatal(err)
	}
	return out
}

func TestValidRange(t *testing.T) {
	for in, want := range map[int]int{7: 7, 14: 14, 90: 90, 0: 14, 30: 14, -7: 14, 365: 14} {
		if got := ValidRange(in); got != want {
			t.Errorf("ValidRange(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestOverviewIsForThoseWhoMaySeeTheInstance(t *testing.T) {
	f := newFixture(t)
	for name, subject := range map[string]authz.Subject{
		"visitor":   {},
		"viewer":    {UserID: 2, RoleKey: store.RoleViewer, Level: authz.Viewer},
		"uploader":  {UserID: 3, RoleKey: store.RoleUploader, Level: authz.Uploader},
		"moderator": {UserID: 4, RoleKey: store.RoleModerator, Level: authz.Moderator},
	} {
		if _, err := f.svc.Overview(ctx, subject, 14); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s: error = %v, want ErrForbidden", name, err)
		}
	}
	if _, err := f.svc.Overview(ctx, admin, 14); err != nil {
		t.Errorf("admin: %v", err)
	}
}

func TestOverviewOfAnEmptyInstance(t *testing.T) {
	out := newFixture(t).overview(7)
	if out.Days != 7 || len(out.PerDay) != 7 {
		t.Fatalf("days = %d with %d items, want 7 and 7", out.Days, len(out.PerDay))
	}
	if out.Entries != 0 || out.NewEntries != 0 || out.Views != 0 || out.Downloads != 0 ||
		out.Favorites != 0 || out.NewFavorites != 0 || out.StoredBytes != 0 || out.StoredFiles != 0 {
		t.Errorf("totals of an empty instance: %+v", out)
	}
	if len(out.Storage) != 0 || len(out.Top) != 0 {
		t.Errorf("storage = %v, top = %v, want none", out.Storage, out.Top)
	}
	if first, last := out.PerDay[0].Date, out.PerDay[6].Date; !first.Equal(today.AddDate(0, 0, -6)) || !last.Equal(today) {
		t.Errorf("period runs from %s to %s, want the seven days up to %s", first, last, today)
	}
}

func TestOverviewCountsThePeriod(t *testing.T) {
	f := newFixture(t)
	f.entry(1, 2, "Iron Farm", today.AddDate(0, 0, -40))
	f.entry(2, 3, "Synthwave Pack", today.AddDate(0, 0, -3))
	f.entry(3, 1, "On the first day", today.AddDate(0, 0, -6))
	f.entry(4, 1, "The day before", today.AddDate(0, 0, -7).Add(23*time.Hour))
	f.entry(5, 1, "Draft", time.Time{})
	f.used(1, 0, 5, 1)
	f.used(2, 0, 2, 0)
	f.used(1, 6, 10, 4)
	f.used(1, 7, 100, 50)
	f.used(2, 13, 7, 3)

	week := f.overview(7)
	if week.Entries != 4 || week.NewEntries != 2 {
		t.Errorf("7 days: %d entries, %d new, want 4 and 2", week.Entries, week.NewEntries)
	}
	if week.Views != 17 || week.Downloads != 5 {
		t.Errorf("7 days: %d views, %d downloads, want 17 and 5", week.Views, week.Downloads)
	}
	var views []int64
	for _, day := range week.PerDay {
		views = append(views, day.Views)
	}
	if want := []int64{10, 0, 0, 0, 0, 0, 7}; !reflect.DeepEqual(views, want) {
		t.Errorf("views per day = %v, want %v", views, want)
	}
	if got := week.PerDay[0].Downloads; got != 4 {
		t.Errorf("downloads on the first day = %d, want 4", got)
	}

	fortnight := f.overview(14)
	if fortnight.NewEntries != 3 || fortnight.Views != 124 || fortnight.Downloads != 58 {
		t.Errorf("14 days: %d new, %d views, %d downloads, want 3, 124 and 58",
			fortnight.NewEntries, fortnight.Views, fortnight.Downloads)
	}
	if quarter := f.overview(90); quarter.NewEntries != 4 || len(quarter.PerDay) != 90 {
		t.Errorf("90 days: %d new over %d days, want 4 over 90", quarter.NewEntries, len(quarter.PerDay))
	}
	if other := f.overview(30); other.Days != 14 {
		t.Errorf("a period not on offer gives %d days, want 14", other.Days)
	}
}

func TestOverviewFavorites(t *testing.T) {
	f := newFixture(t)
	f.entry(1, 2, "Iron Farm", today.AddDate(0, 0, -40))
	f.entry(2, 3, "Synthwave Pack", today.AddDate(0, 0, -3))
	f.entry(3, 1, "Draft", time.Time{})
	f.used(1, 0, 5, 0)
	f.used(2, 0, 9, 0)
	// Today, the first second of the week, the last second before it, long ago.
	f.kept(2, 1, today.Add(11*time.Hour))
	f.kept(3, 1, today.AddDate(0, 0, -6))
	f.kept(4, 1, today.AddDate(0, 0, -6).Add(-time.Second))
	f.kept(5, 1, today.AddDate(0, 0, -60))
	f.kept(2, 2, today.Add(time.Hour))
	// A favorite on a draft is still a favorite.
	f.kept(1, 3, today.AddDate(0, 0, -1))

	week := f.overview(7)
	if week.Favorites != 6 || week.NewFavorites != 4 {
		t.Errorf("7 days: %d favorites, %d new, want 6 and 4", week.Favorites, week.NewFavorites)
	}
	var perDay []int64
	for _, day := range week.PerDay {
		perDay = append(perDay, day.Favorites)
	}
	if want := []int64{1, 0, 0, 0, 0, 1, 2}; !reflect.DeepEqual(perDay, want) {
		t.Errorf("favorites per day = %v, want %v", perDay, want)
	}
	var top []string
	for _, entry := range week.Top {
		top = append(top, fmt.Sprintf("%s %d", entry.Title, entry.Favorites))
	}
	if want := []string{"Synthwave Pack 1", "Iron Farm 2"}; !reflect.DeepEqual(top, want) {
		t.Errorf("favorites of the top entries = %v, want %v", top, want)
	}
	if fortnight := f.overview(14); fortnight.Favorites != 6 || fortnight.NewFavorites != 5 {
		t.Errorf("14 days: %d favorites, %d new, want 6 and 5", fortnight.Favorites, fortnight.NewFavorites)
	}
	// Taking a favorite back takes it out of the numbers.
	f.exec(`DELETE FROM favorites WHERE user_id = 2`)
	if week := f.overview(7); week.Favorites != 4 || week.NewFavorites != 2 {
		t.Errorf("after two were taken back: %d favorites, %d new, want 4 and 2", week.Favorites, week.NewFavorites)
	}
}

func TestOverviewStorage(t *testing.T) {
	f := newFixture(t)
	f.entry(1, 2, "Iron Farm", today)
	f.entry(2, 1, "Starter Pack", time.Time{})
	f.entry(3, 3, "Synthwave Pack", today)
	f.file(1, "farm.zip", 3000)
	f.image(1, 500)
	f.file(2, "pack.zip", 1000)
	f.file(3, "music.zip", 2000)
	// Content nothing points to any more still takes up space.
	f.exec(`INSERT INTO blobs (hash, size, refs, created_at, unreferenced_since) VALUES (?, 250, 0, 1, 1)`,
		strings.Repeat("f", 64))

	out := f.overview(14)
	if out.StoredFiles != 5 || out.StoredBytes != 6750 {
		t.Errorf("stored: %d files, %d bytes, want 5 and 6750", out.StoredFiles, out.StoredBytes)
	}
	want := []CategoryStorage{
		{Name: "Minecraft", Bytes: 4500},
		{Name: "Music", Bytes: 2000},
	}
	if !reflect.DeepEqual(out.Storage, want) {
		t.Errorf("storage = %+v, want %+v", out.Storage, want)
	}
}

func TestOverviewTopEntries(t *testing.T) {
	f := newFixture(t)
	titles := []string{"", "One", "Two", "Three", "Four", "Five", "Six", "Seven"}
	for id := int64(1); id <= 7; id++ {
		f.entry(id, 2, titles[id], today)
	}
	f.used(1, 0, 10, 0)
	f.used(1, 3, 10, 2)
	f.used(2, 1, 30, 1)
	f.used(3, 2, 20, 9)
	f.used(4, 2, 5, 0)
	f.used(5, 2, 4, 0)
	f.used(6, 2, 3, 0)
	// Before the period: counts for nothing.
	f.used(6, 20, 900, 900)
	// Seven was never opened.

	var got []string
	for _, entry := range f.overview(14).Top {
		got = append(got, fmt.Sprintf("%s %d/%d", entry.Title, entry.Views, entry.Downloads))
	}
	// One and Three have the same views; downloads decide.
	want := []string{"Two 30/1", "Three 20/9", "One 20/2", "Four 5/0", "Five 4/0"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("top = %v, want %v", got, want)
	}
	top := f.overview(14).Top[0]
	if top.ID != 2 || top.Category == nil || top.Category.Name != "Farms" {
		t.Errorf("top entry = %+v, want entry 2 in Farms", top)
	}
}
