package entries

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/fields"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/testutil"
	"github.com/xypep/flowshelf/internal/validation"
)

var ctx = context.Background()

type fixture struct {
	t      *testing.T
	db     *sql.DB
	cats   *categories.Service
	fields *fields.Service
	svc    *Service
	clock  time.Time

	anon, viewer, family, ulli, olga, mona, admin authz.Subject
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	conn := testutil.NewDB(t)
	f := &fixture{t: t, db: conn, cats: categories.NewService(conn), fields: fields.NewService(conn), svc: NewService(conn),
		clock: time.Unix(1_800_000_000, 0)}
	f.svc.now = func() time.Time { return f.clock }
	f.viewer = f.user("vera", store.RoleViewer, authz.Viewer)
	f.family = f.user("fred", store.RoleCustom1, authz.Viewer)
	f.ulli = f.user("ulli", store.RoleUploader, authz.Uploader)
	f.olga = f.user("olga", store.RoleUploader, authz.Uploader)
	f.mona = f.user("mona", store.RoleModerator, authz.Moderator)
	f.admin = f.user("root", store.RoleAdmin, authz.Admin)
	return f
}

func (f *fixture) user(name, role string, level authz.Level) authz.Subject {
	f.t.Helper()
	res, err := f.db.Exec(`INSERT INTO users (username, password_hash, status, role, created_at, updated_at)
		VALUES (?, 'x', 'active', ?, 1, 1)`, name, role)
	if err != nil {
		f.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return authz.Subject{UserID: id, RoleKey: role, Level: level}
}

func (f *fixture) category(parent int64, name string, visibility store.CategoryVisibility, roles ...string) int64 {
	f.t.Helper()
	p := categories.Params{Name: name, Visibility: visibility, Roles: roles}
	if parent != 0 {
		p.ParentID = &parent
	}
	c, err := f.cats.Create(ctx, p)
	if err != nil {
		f.t.Fatalf("create category %q: %v", name, err)
	}
	return c.ID
}

func (f *fixture) define(category int64, label string, typ store.FieldType, required bool, options ...string) fields.Field {
	f.t.Helper()
	field, err := f.fields.Define(ctx, category, fields.Params{Label: label, Type: typ, Required: required, Options: options})
	if err != nil {
		f.t.Fatalf("define %q: %v", label, err)
	}
	return field
}

// input is a valid, minimal form for a category.
func input(category int64, title string) Input {
	return Input{CategoryID: category, Title: title, Visibility: store.EntryPrivate, Form: url.Values{}}
}

func published(category int64, title string, visibility store.EntryVisibility) Input {
	in := input(category, title)
	in.Visibility = visibility
	in.Publish = true
	return in
}

func (f *fixture) create(subject authz.Subject, in Input) int64 {
	f.t.Helper()
	id, err := f.svc.Create(ctx, subject, in)
	if err != nil {
		f.t.Fatalf("create %q: %v", in.Title, err)
	}
	return id
}

func (f *fixture) get(subject authz.Subject, id int64) Entry {
	f.t.Helper()
	entry, err := f.svc.Get(ctx, subject, id)
	if err != nil {
		f.t.Fatalf("get entry %d: %v", id, err)
	}
	return entry
}

func problems(t *testing.T, err error) validation.Errors {
	t.Helper()
	var errs validation.Errors
	if !errors.As(err, &errs) {
		t.Fatalf("error = %v, want validation errors", err)
	}
	return errs
}

func boolPtr(b bool) *bool { return &b }

func TestCreateStoresEverything(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	farms := f.category(games, "Farms", store.CategoryInherit)
	version := f.define(games, "Game version", store.FieldText, false)
	kind := f.define(farms, "Kind", store.FieldSelect, false, "Iron", "Gold")

	in := Input{
		CategoryID: farms, Title: "  Iron   farm \n", Description: "Line one\r\nLine two\x00  ",
		Visibility: store.EntryUnlisted, OriginalAuthor: " Ilmango ", SourceURL: " https://example.com/farm ",
		License: "CC BY 4.0", AnonymousDownload: boolPtr(true),
		Videos: "https://youtu.be/dQw4w9WgXcQ\nhttps://www.youtube.com/watch?v=abcdefghijk https://youtu.be/dQw4w9WgXcQ",
		Tags:   "Redstone, #Iron Farm, redstone",
		Form:   url.Values{version.InputName(): {"1.21"}, kind.InputName(): {fmt.Sprint(kind.Options[1].ID)}},
	}
	id := f.create(f.ulli, in)
	got := f.get(f.ulli, id)

	if got.Title != "Iron farm" || got.Description != "Line one\nLine two" {
		t.Errorf("title/description = %q / %q", got.Title, got.Description)
	}
	if got.OwnerID != f.ulli.UserID || got.OwnerName != "ulli" || got.Category.ID != farms {
		t.Errorf("owner/category = %d %q %d", got.OwnerID, got.OwnerName, got.Category.ID)
	}
	if got.Status != store.EntryDraft || got.Published() || got.PublishedAt != nil {
		t.Errorf("new entry is not a draft: %s %v", got.Status, got.PublishedAt)
	}
	if got.Visibility != store.EntryUnlisted || !got.AnonymousDownload {
		t.Errorf("visibility/anonymous = %s %v", got.Visibility, got.AnonymousDownload)
	}
	if got.OriginalAuthor != "Ilmango" || got.SourceUrl != "https://example.com/farm" || got.License != "CC BY 4.0" {
		t.Errorf("credits = %q %q %q", got.OriginalAuthor, got.SourceUrl, got.License)
	}
	if want := []string{"dQw4w9WgXcQ", "abcdefghijk"}; !reflect.DeepEqual(got.Videos, want) {
		t.Errorf("videos = %v, want %v", got.Videos, want)
	}
	if want := []string{"redstone", "iron farm"}; !reflect.DeepEqual(got.Tags, want) {
		t.Errorf("tags = %v, want %v", got.Tags, want)
	}
	if len(got.Fields) != 2 || got.Values[version.ID].Text != "1.21" || !reflect.DeepEqual(got.Values[kind.ID].Options, []int64{kind.Options[1].ID}) {
		t.Errorf("fields = %d, values = %+v", len(got.Fields), got.Values)
	}
	if got.CreatedAt != f.clock.Unix() || got.UpdatedAt != f.clock.Unix() {
		t.Errorf("timestamps = %d %d", got.CreatedAt, got.UpdatedAt)
	}
}

// A new entry is private and a draft unless the form says otherwise:
// nothing becomes visible by accident.
func TestNewEntriesArePrivateByDefault(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	id := f.create(f.ulli, input(games, "Quiet"))
	got := f.get(f.ulli, id)
	if got.Visibility != store.EntryPrivate || got.Status != store.EntryDraft || got.AnonymousDownload {
		t.Errorf("defaults = %s %s anonymous=%v", got.Visibility, got.Status, got.AnonymousDownload)
	}
	for _, other := range []authz.Subject{f.anon, f.viewer, f.olga} {
		if _, err := f.svc.Get(ctx, other, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s sees a fresh entry: %v", other.RoleKey, err)
		}
	}
	// The database default is private as well, whatever the code sends.
	if _, err := f.db.Exec(`INSERT INTO entries (category_id, owner_id, title, created_at, updated_at) VALUES (?, ?, 'raw', 1, 1)`,
		games, f.ulli.UserID); err != nil {
		t.Fatal(err)
	}
	var visibility, status string
	if err := f.db.QueryRow(`SELECT visibility, status FROM entries WHERE title = 'raw'`).Scan(&visibility, &status); err != nil {
		t.Fatal(err)
	}
	if visibility != "private" || status != "draft" {
		t.Errorf("database defaults = %s %s", visibility, status)
	}
}

func TestValidation(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	number := f.define(games, "Players", store.FieldNumber, false)

	cases := []struct {
		name   string
		change func(*Input)
		field  string
	}{
		{"no title", func(in *Input) { in.Title = " \t " }, "title"},
		{"long title", func(in *Input) { in.Title = strings.Repeat("ä", TitleMaxLen+1) }, "title"},
		{"long description", func(in *Input) { in.Description = strings.Repeat("ä", DescriptionMaxLen+1) }, "description"},
		{"unknown visibility", func(in *Input) { in.Visibility = "everyone" }, "visibility"},
		{"no visibility", func(in *Input) { in.Visibility = "" }, "visibility"},
		{"missing category", func(in *Input) { in.CategoryID = 9999 }, "category"},
		{"no category", func(in *Input) { in.CategoryID = 0 }, "category"},
		{"long author", func(in *Input) { in.OriginalAuthor = strings.Repeat("a", AuthorMaxLen+1) }, "original_author"},
		{"long license", func(in *Input) { in.License = strings.Repeat("a", LicenseMaxLen+1) }, "license"},
		{"source without scheme", func(in *Input) { in.SourceURL = "example.com/x" }, "source_url"},
		{"source with script", func(in *Input) { in.SourceURL = "javascript:alert(1)" }, "source_url"},
		{"source with data", func(in *Input) { in.SourceURL = "data:text/html,<script>alert(1)</script>" }, "source_url"},
		{"source with login", func(in *Input) { in.SourceURL = "https://user:pw@example.com" }, "source_url"},
		{"source with space", func(in *Input) { in.SourceURL = "https://example.com/a b" }, "source_url"},
		{"long source", func(in *Input) { in.SourceURL = "https://example.com/" + strings.Repeat("a", SourceMaxLen) }, "source_url"},
		{"video elsewhere", func(in *Input) { in.Videos = "https://vimeo.com/123" }, "videos"},
		{"video with script", func(in *Input) { in.Videos = "javascript:alert(1)" }, "videos"},
		{"too many videos", func(in *Input) {
			for i := range MaxVideos + 1 {
				in.Videos += fmt.Sprintf("https://youtu.be/aaaaaaaaaa%d\n", i)
			}
		}, "videos"},
		{"bad tag", func(in *Input) { in.Tags = "fine, <b>" }, "tags"},
		{"bad field value", func(in *Input) { in.Form.Set(number.InputName(), "many") }, number.InputName()},
	}
	for _, tc := range cases {
		in := input(games, "Valid title")
		tc.change(&in)
		_, err := f.svc.Create(ctx, f.ulli, in)
		if errs := problems(t, err); errs[tc.field] == "" || len(errs) != 1 {
			t.Errorf("%s: errors = %v, want exactly one for %q", tc.name, errs, tc.field)
		}
	}
	// Every problem is reported at once.
	in := Input{CategoryID: games, Title: "", Visibility: "x", SourceURL: "nope", Tags: "<", Videos: "x", Form: url.Values{}}
	_, err := f.svc.Create(ctx, f.ulli, in)
	if errs := problems(t, err); len(errs) != 5 {
		t.Errorf("errors = %v, want five", errs)
	}
	var count int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM entries`).Scan(&count); err != nil || count != 0 {
		t.Errorf("rejected entries were stored: %d, %v", count, err)
	}
	// The limits themselves are accepted.
	in = input(games, strings.Repeat("ä", TitleMaxLen))
	in.Description = strings.Repeat("ä", DescriptionMaxLen)
	f.create(f.ulli, in)
}

// A draft may be incomplete; publishing needs every required field.
func TestRequiredFieldsBlockPublishingOnly(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	version := f.define(games, "Game version", store.FieldText, true)

	draft := input(games, "Half done")
	id := f.create(f.ulli, draft)

	publish := draft
	publish.Publish = true
	if errs := problems(t, f.svc.Update(ctx, f.ulli, id, publish)); errs[version.InputName()] == "" {
		t.Errorf("publishing without the required field: %v", errs)
	}
	if f.get(f.ulli, id).Published() {
		t.Fatal("entry was published although a required field is empty")
	}
	if _, err := f.svc.Create(ctx, f.ulli, publish); err == nil {
		t.Error("creating a published entry without the required field worked")
	}

	publish.Form = url.Values{version.InputName(): {"2.0"}}
	if err := f.svc.Update(ctx, f.ulli, id, publish); err != nil {
		t.Fatal(err)
	}
	if got := f.get(f.ulli, id); !got.Published() || got.PublishedAt == nil || *got.PublishedAt != f.clock.Unix() {
		t.Errorf("published entry = %s %v", got.Status, got.PublishedAt)
	}
}

func TestUpdateReplacesContent(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	media := f.category(0, "Media", store.CategoryInherit)
	version := f.define(games, "Game version", store.FieldText, false)
	length := f.define(media, "Length", store.FieldNumber, false)

	in := published(games, "First", store.EntryPublic)
	in.Tags = "one, two"
	in.Videos = "https://youtu.be/dQw4w9WgXcQ"
	in.AnonymousDownload = boolPtr(true)
	in.Form = url.Values{version.InputName(): {"1.0"}}
	id := f.create(f.ulli, in)
	firstPublished := f.clock.Unix()

	f.clock = f.clock.Add(time.Hour)
	change := Input{
		CategoryID: media, Title: "Second", Description: "New text", Visibility: store.EntryPrivate,
		Tags: "two, three", Videos: "", Form: url.Values{length.InputName(): {"12,5"}, version.InputName(): {"stale"}},
	}
	if err := f.svc.Update(ctx, f.ulli, id, change); err != nil {
		t.Fatal(err)
	}
	got := f.get(f.ulli, id)
	if got.Title != "Second" || got.Description != "New text" || got.Category.ID != media || got.Visibility != store.EntryPrivate {
		t.Errorf("entry = %+v", got.Entry)
	}
	if got.Status != store.EntryDraft {
		t.Errorf("status = %s, want draft after saving as draft", got.Status)
	}
	if got.PublishedAt == nil || *got.PublishedAt != firstPublished {
		t.Errorf("first publication date changed: %v", got.PublishedAt)
	}
	if !got.AnonymousDownload {
		t.Error("anonymous download was reset although the form did not carry it")
	}
	if got.CreatedAt != firstPublished || got.UpdatedAt != f.clock.Unix() {
		t.Errorf("timestamps = %d %d", got.CreatedAt, got.UpdatedAt)
	}
	if want := []string{"two", "three"}; !reflect.DeepEqual(got.Tags, want) {
		t.Errorf("tags = %v, want %v", got.Tags, want)
	}
	if len(got.Videos) != 0 {
		t.Errorf("videos = %v, want none", got.Videos)
	}
	// Values follow the category: the old category's field is gone.
	if len(got.Values) != 1 || got.Values[length.ID].Number != 12.5 {
		t.Errorf("values = %+v", got.Values)
	}
	var stale int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM entry_field_values WHERE field_id = ?`, version.ID).Scan(&stale); err != nil || stale != 0 {
		t.Errorf("values of the old category are left: %d, %v", stale, err)
	}
	var tagNames string
	if err := f.db.QueryRow(`SELECT group_concat(name, ' ') FROM (SELECT name FROM tags ORDER BY name)`).Scan(&tagNames); err != nil || tagNames != "three two" {
		t.Errorf("tags table = %q, %v", tagNames, err)
	}

	off := change
	off.AnonymousDownload = boolPtr(false)
	if err := f.svc.Update(ctx, f.ulli, id, off); err != nil {
		t.Fatal(err)
	}
	if f.get(f.ulli, id).AnonymousDownload {
		t.Error("anonymous download stayed on")
	}
	// A failed update changes nothing.
	bad := change
	bad.Title = ""
	bad.Tags = "other"
	if err := f.svc.Update(ctx, f.ulli, id, bad); err == nil {
		t.Fatal("update without title worked")
	}
	if got := f.get(f.ulli, id); got.Title != "Second" || !reflect.DeepEqual(got.Tags, []string{"two", "three"}) {
		t.Errorf("failed update left traces: %q %v", got.Title, got.Tags)
	}
}

// Who may see which entry. Rows: entry kind. Columns: the people.
func TestWhoMaySeeAnEntry(t *testing.T) {
	f := newFixture(t)
	open := f.category(0, "Open", store.CategoryInherit)
	members := f.category(0, "Members", store.CategoryMembers)
	familyOnly := f.category(0, "Family", store.CategoryRoles, store.RoleCustom1)
	below := f.category(familyOnly, "Photos", store.CategoryInherit)

	people := []struct {
		name    string
		subject authz.Subject
	}{
		{"anonymous", f.anon}, {"viewer", f.viewer}, {"family", f.family}, {"owner", f.ulli},
		{"other uploader", f.olga}, {"moderator", f.mona}, {"admin", f.admin},
	}
	cases := []struct {
		name     string
		category int64
		in       func(int64) Input
		want     string // one letter per person: y or n
	}{
		{"public, published", open, func(c int64) Input { return published(c, "a", store.EntryPublic) }, "yyyyyyy"},
		{"unlisted, published", open, func(c int64) Input { return published(c, "b", store.EntryUnlisted) }, "yyyyyyy"},
		{"private, published", open, func(c int64) Input { return published(c, "c", store.EntryPrivate) }, "nnnynyy"},
		{"public draft", open, func(c int64) Input { in := input(c, "d"); in.Visibility = store.EntryPublic; return in }, "nnnynyy"},
		{"public in members category", members, func(c int64) Input { return published(c, "e", store.EntryPublic) }, "nyyyyyy"},
		{"private in members category", members, func(c int64) Input { return published(c, "f", store.EntryPrivate) }, "nnnynyy"},
	}
	for _, tc := range cases {
		id := f.create(f.ulli, tc.in(tc.category))
		for i, person := range people {
			_, err := f.svc.Get(ctx, person.subject, id)
			if err != nil && !errors.Is(err, ErrNotFound) {
				t.Fatalf("%s / %s: %v", tc.name, person.name, err)
			}
			if got, want := err == nil, tc.want[i] == 'y'; got != want {
				t.Errorf("%s: %s sees it = %v, want %v", tc.name, person.name, got, want)
			}
		}
	}

	// A category for one role: the admin files a public entry there. Only
	// that role and admins see it, not even moderators.
	for _, category := range []int64{familyOnly, below} {
		id := f.create(f.admin, published(category, "family album", store.EntryPublic))
		for i, person := range people {
			_, err := f.svc.Get(ctx, person.subject, id)
			if got, want := err == nil, "nnynnny"[i] == 'y'; got != want {
				t.Errorf("category %d: %s sees the entry = %v, want %v", category, person.name, got, want)
			}
		}
	}
}

// When a category is closed later, entries in it disappear even for their
// owner: an entry is never more visible than its category.
func TestClosingACategoryHidesItsEntries(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	id := f.create(f.ulli, published(games, "Soon hidden", store.EntryPublic))
	if err := f.cats.Update(ctx, games, categories.Params{Name: "Games", Visibility: store.CategoryRoles, Roles: []string{store.RoleCustom1}}); err != nil {
		t.Fatal(err)
	}
	for name, subject := range map[string]authz.Subject{"anonymous": f.anon, "viewer": f.viewer, "owner": f.ulli, "moderator": f.mona} {
		if _, err := f.svc.Get(ctx, subject, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s still sees the entry: %v", name, err)
		}
		if err := f.svc.Update(ctx, subject, id, input(games, "x")); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s can still change the entry: %v", name, err)
		}
		if err := f.svc.Delete(ctx, subject, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s can still delete the entry: %v", name, err)
		}
	}
	for name, subject := range map[string]authz.Subject{"family": f.family, "admin": f.admin} {
		if _, err := f.svc.Get(ctx, subject, id); err != nil {
			t.Errorf("%s does not see the entry: %v", name, err)
		}
	}
}

func TestWhoMayCreate(t *testing.T) {
	f := newFixture(t)
	open := f.category(0, "Open", store.CategoryInherit)
	familyOnly := f.category(0, "Family", store.CategoryRoles, store.RoleCustom1)

	for name, subject := range map[string]authz.Subject{"anonymous": f.anon, "viewer": f.viewer, "family (viewer tier)": f.family} {
		if _, err := f.svc.Create(ctx, subject, input(open, "x")); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s: create = %v, want ErrForbidden", name, err)
		}
	}
	for name, subject := range map[string]authz.Subject{"uploader": f.ulli, "moderator": f.mona, "admin": f.admin} {
		if _, err := f.svc.Create(ctx, subject, input(open, "x")); err != nil {
			t.Errorf("%s: create = %v", name, err)
		}
	}
	// Filing into a category one cannot see fails like a missing category.
	for name, subject := range map[string]authz.Subject{"uploader": f.ulli, "moderator": f.mona} {
		_, err := f.svc.Create(ctx, subject, input(familyOnly, "x"))
		if errs := problems(t, err); errs["category"] == "" {
			t.Errorf("%s files into a hidden category: %v", name, errs)
		}
	}
	if _, err := f.svc.Create(ctx, f.admin, input(familyOnly, "x")); err != nil {
		t.Errorf("admin cannot file into the restricted category: %v", err)
	}
}

func TestWhoMayChangeAndDelete(t *testing.T) {
	f := newFixture(t)
	open := f.category(0, "Open", store.CategoryInherit)
	familyOnly := f.category(0, "Family", store.CategoryRoles, store.RoleCustom1)

	type attempt struct {
		name    string
		subject authz.Subject
		want    error
	}
	// The entry is public, so everybody can see it; changing is another matter.
	attempts := []attempt{
		{"anonymous", f.anon, ErrForbidden}, {"viewer", f.viewer, ErrForbidden},
		{"other uploader", f.olga, ErrForbidden},
		{"owner", f.ulli, nil}, {"moderator", f.mona, nil}, {"admin", f.admin, nil},
	}
	for _, a := range attempts {
		id := f.create(f.ulli, published(open, "Mine", store.EntryPublic))
		change := published(open, "Changed by "+a.name, store.EntryPublic)
		if err := f.svc.Update(ctx, a.subject, id, change); !errors.Is(err, a.want) {
			t.Errorf("update by %s = %v, want %v", a.name, err, a.want)
		}
		wantTitle := "Mine"
		if a.want == nil {
			wantTitle = change.Title
		}
		if got := f.get(f.admin, id); got.Title != wantTitle || got.OwnerID != f.ulli.UserID {
			t.Errorf("after update by %s: title %q owner %d", a.name, got.Title, got.OwnerID)
		}
		if err := f.svc.Delete(ctx, a.subject, id); !errors.Is(err, a.want) {
			t.Errorf("delete by %s = %v, want %v", a.name, err, a.want)
		}
		_, err := f.svc.Get(ctx, f.admin, id)
		if gone := errors.Is(err, ErrNotFound); gone != (a.want == nil) {
			t.Errorf("after delete by %s: gone = %v", a.name, gone)
		}
	}

	// A private entry of someone else does not even admit to existing.
	secret := f.create(f.ulli, input(open, "Secret"))
	for name, subject := range map[string]authz.Subject{"anonymous": f.anon, "viewer": f.viewer, "other uploader": f.olga} {
		if err := f.svc.Update(ctx, subject, secret, input(open, "x")); !errors.Is(err, ErrNotFound) {
			t.Errorf("update of a private entry by %s = %v, want ErrNotFound", name, err)
		}
		if err := f.svc.Delete(ctx, subject, secret); !errors.Is(err, ErrNotFound) {
			t.Errorf("delete of a private entry by %s = %v, want ErrNotFound", name, err)
		}
	}
	// Moving an entry into a category one cannot see is refused.
	if errs := problems(t, f.svc.Update(ctx, f.ulli, secret, input(familyOnly, "Secret"))); errs["category"] == "" {
		t.Errorf("owner moved the entry into a hidden category: %v", errs)
	}
	if err := f.svc.Update(ctx, f.ulli, 9999, input(open, "x")); !errors.Is(err, ErrNotFound) {
		t.Errorf("update of a missing entry = %v", err)
	}
	if err := f.svc.Delete(ctx, f.admin, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete of a missing entry = %v", err)
	}
}

func TestDeleteRemovesAllParts(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	version := f.define(games, "Game version", store.FieldText, false)
	in := input(games, "Gone soon")
	in.Tags = "only-here"
	in.Videos = "https://youtu.be/dQw4w9WgXcQ"
	in.Form = url.Values{version.InputName(): {"1"}}
	id := f.create(f.ulli, in)
	if err := f.svc.Delete(ctx, f.ulli, id); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"entries", "entry_field_values", "entry_tags", "entry_videos", "tags"} {
		var n int
		if err := f.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s still has %d rows (%v)", table, n, err)
		}
	}
}

// A category that holds entries cannot be deleted; the entries stay.
func TestCategoryWithEntriesCannotBeDeleted(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	id := f.create(f.ulli, input(games, "Keeps the category"))
	if err := f.cats.Delete(ctx, games); !errors.Is(err, categories.ErrNotEmpty) {
		t.Fatalf("delete = %v, want ErrNotEmpty", err)
	}
	if err := f.svc.Delete(ctx, f.ulli, id); err != nil {
		t.Fatal(err)
	}
	if err := f.cats.Delete(ctx, games); err != nil {
		t.Errorf("empty category cannot be deleted: %v", err)
	}
}

func titles(l Listing) string {
	names := make([]string, 0, len(l.Items))
	for _, item := range l.Items {
		names = append(names, item.Title)
	}
	return strings.Join(names, ",")
}

func (f *fixture) list(subject authz.Subject, opts ListOptions) Listing {
	f.t.Helper()
	listing, err := f.svc.List(ctx, subject, opts)
	if err != nil {
		f.t.Fatal(err)
	}
	return listing
}

func TestListShowsOnlyWhatMayBeListed(t *testing.T) {
	f := newFixture(t)
	open := f.category(0, "Open", store.CategoryInherit)
	sub := f.category(open, "Sub", store.CategoryInherit)
	members := f.category(0, "Members", store.CategoryMembers)
	familyOnly := f.category(0, "Family", store.CategoryRoles, store.RoleCustom1)

	add := func(subject authz.Subject, in Input) {
		f.clock = f.clock.Add(time.Minute)
		f.create(subject, in)
	}
	add(f.ulli, published(open, "public", store.EntryPublic))
	add(f.ulli, published(sub, "sub-public", store.EntryPublic))
	add(f.ulli, published(open, "unlisted", store.EntryUnlisted))
	add(f.ulli, published(open, "private", store.EntryPrivate))
	add(f.ulli, input(open, "draft"))
	add(f.ulli, published(members, "members-public", store.EntryPublic))
	add(f.admin, published(familyOnly, "family-public", store.EntryPublic))

	cases := []struct {
		name    string
		subject authz.Subject
		opts    ListOptions
		want    string
	}{
		{"anonymous", f.anon, ListOptions{}, "sub-public,public"},
		{"viewer", f.viewer, ListOptions{}, "members-public,sub-public,public"},
		{"family", f.family, ListOptions{}, "family-public,members-public,sub-public,public"},
		{"other uploader", f.olga, ListOptions{}, "members-public,sub-public,public"},
		{"owner", f.ulli, ListOptions{}, "members-public,draft,private,unlisted,sub-public,public"},
		// Staff are listed what members are (D-48).
		{"moderator", f.mona, ListOptions{}, "members-public,sub-public,public"},
		{"admin", f.admin, ListOptions{}, "family-public,members-public,sub-public,public"},
		{"category includes subcategories", f.anon, ListOptions{Category: f.node(open)}, "sub-public,public"},
		{"subcategory only", f.anon, ListOptions{Category: f.node(sub)}, "sub-public"},
		{"hidden category", f.viewer, ListOptions{Category: f.node(familyOnly)}, ""},
		{"own entries", f.ulli, ListOptions{OwnerID: f.ulli.UserID}, "members-public,draft,private,unlisted,sub-public,public"},
		{"someone's entries as a visitor", f.anon, ListOptions{OwnerID: f.ulli.UserID}, "sub-public,public"},
		{"someone's entries as another member", f.olga, ListOptions{OwnerID: f.ulli.UserID}, "members-public,sub-public,public"},
	}
	for _, tc := range cases {
		got := f.list(tc.subject, tc.opts)
		if titles(got) != tc.want {
			t.Errorf("%s:\n got  %s\n want %s", tc.name, titles(got), tc.want)
		}
		if want := len(strings.FieldsFunc(tc.want, func(r rune) bool { return r == ',' })); got.Total != want {
			t.Errorf("%s: total = %d, want %d", tc.name, got.Total, want)
		}
	}
}

func (f *fixture) node(id int64) *categories.Node {
	f.t.Helper()
	tree, err := f.cats.Tree(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	return tree.ByID(id)
}

func TestListPagesAndRows(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	for i := 1; i <= 5; i++ {
		f.clock = f.clock.Add(time.Minute)
		in := published(games, fmt.Sprintf("entry %d", i), store.EntryPublic)
		in.Description = "# Heading\n\nSome **bold** text with a [link](https://example.com)."
		f.create(f.ulli, in)
	}
	first := f.list(f.anon, ListOptions{PerPage: 2})
	if titles(first) != "entry 5,entry 4" || first.Total != 5 || first.Pages() != 3 || first.Page != 1 {
		t.Errorf("page 1 = %s (total %d, pages %d)", titles(first), first.Total, first.Pages())
	}
	if last := f.list(f.anon, ListOptions{PerPage: 2, Page: 3}); titles(last) != "entry 1" {
		t.Errorf("page 3 = %s", titles(last))
	}
	// Past the end: the last page. Nonsense: the first.
	if beyond := f.list(f.anon, ListOptions{PerPage: 2, Page: 99}); titles(beyond) != "entry 1" || beyond.Page != 3 {
		t.Errorf("page 99 = %s (page %d)", titles(beyond), beyond.Page)
	}
	if neg := f.list(f.anon, ListOptions{PerPage: -5, Page: -1}); neg.Page != 1 || neg.PerPage != DefaultPerPage || len(neg.Items) != 5 {
		t.Errorf("negative paging = page %d, per page %d, %d items", neg.Page, neg.PerPage, len(neg.Items))
	}
	if huge := f.list(f.anon, ListOptions{PerPage: 100000}); huge.PerPage != MaxPerPage {
		t.Errorf("per page = %d, want the maximum %d", huge.PerPage, MaxPerPage)
	}
	row := first.Items[0]
	if row.OwnerName != "ulli" || row.Category.ID != games || row.Status != store.EntryPublished || row.Visibility != store.EntryPublic {
		t.Errorf("row = %+v", row)
	}
	if row.Excerpt != "Some bold text with a link." {
		t.Errorf("excerpt = %q", row.Excerpt)
	}
	if empty := f.list(f.anon, ListOptions{Category: f.node(f.category(0, "Empty", store.CategoryInherit))}); empty.Total != 0 || empty.Pages() != 1 || len(empty.Items) != 0 {
		t.Errorf("empty listing = %+v", empty)
	}
}

func TestListAppliesFieldFilters(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	version := f.define(games, "Game version", store.FieldText, false)
	players := f.define(games, "Players", store.FieldNumber, false)
	for _, e := range []struct {
		title, version, players string
	}{{"old", "1.20", "2"}, {"new", "1.21", "4"}, {"big", "1.21", "64"}} {
		in := published(games, e.title, store.EntryPublic)
		in.Form = url.Values{version.InputName(): {e.version}, players.InputName(): {e.players}}
		f.clock = f.clock.Add(time.Minute)
		f.create(f.ulli, in)
	}
	effective, err := f.fields.Effective(ctx, f.node(games))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		version.InputName() + "=1.21":                                    "big,new",
		players.InputName() + "_max=4":                                   "new,old",
		version.InputName() + "=1.21&" + players.InputName() + "_min=10": "big",
		version.InputName() + "=9":                                       "",
		version.InputName() + "=%25":                                     "",
		"unknown=1":                                                      "big,new,old",
		version.InputName() + "=" + url.QueryEscape("' OR 1=1 --"):       "",
	}
	for query, want := range cases {
		values, err := url.ParseQuery(query)
		if err != nil {
			t.Fatal(err)
		}
		got := f.list(f.anon, ListOptions{Category: f.node(games), Filter: fields.ParseFilter(effective, values)})
		if titles(got) != want || got.Total != len(got.Items) {
			t.Errorf("filter %s: got %q (total %d), want %q", query, titles(got), got.Total, want)
		}
	}
}

func TestVideoIDs(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	a := input(games, "a")
	a.Videos = "https://youtu.be/dQw4w9WgXcQ https://youtu.be/abcdefghijk"
	b := input(games, "b")
	b.Videos = "https://youtu.be/dQw4w9WgXcQ"
	f.create(f.ulli, a)
	f.create(f.ulli, b)
	ids, err := f.svc.VideoIDs(ctx)
	if err != nil || !reflect.DeepEqual(ids, []string{"abcdefghijk", "dQw4w9WgXcQ"}) {
		t.Errorf("VideoIDs = %v, %v", ids, err)
	}
}
