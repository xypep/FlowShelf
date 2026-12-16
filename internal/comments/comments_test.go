package comments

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
	public    int64 = 1 // published, for everybody
	private   int64 = 2 // published, for ulli and the staff
	draft     int64 = 3 // not published yet
	forMember int64 = 4 // public entry in a category for members only
	missing   int64 = 99
)

type fixture struct {
	t     *testing.T
	db    *sql.DB
	svc   *Service
	clock time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	conn := testutil.NewDB(t)
	f := &fixture{t: t, db: conn, clock: time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)}
	f.svc = NewService(conn, entries.NewService(conn))
	f.svc.now = func() time.Time { return f.clock }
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
		(2, 1, 3, 'Secret Base', 'private', 'published', 1, 1, 1),
		(3, 1, 3, 'Sketch', 'public', 'draft', 1, 1, NULL),
		(4, 2, 3, 'Club Map', 'public', 'published', 1, 1, 1)`)
	return f
}

func (f *fixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(query, args...); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
}

// post writes a comment and fails the test when that does not work.
func (f *fixture) post(who authz.Subject, entry int64, body string) Comment {
	f.t.Helper()
	c, err := f.svc.Post(ctx, who, entry, body)
	if err != nil {
		f.t.Fatalf("post as %d on %d: %v", who.UserID, entry, err)
	}
	return c
}

func (f *fixture) count(entry int64) int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM comments WHERE entry_id = ?`, entry).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func bodies(t Thread) string {
	var parts []string
	for _, c := range t.Comments {
		parts = append(parts, c.AuthorName+": "+c.Body)
	}
	return strings.Join(parts, " | ")
}

func TestPostAndRead(t *testing.T) {
	f := newFixture(t)
	first := f.post(vera, public, "  Works *well*.\r\nThanks!  ")
	if first.ID == 0 || first.AuthorID != vera.UserID || first.AuthorName != "vera" || first.EntryID != public {
		t.Errorf("posted comment = %+v", first)
	}
	if first.Body != "Works *well*.\nThanks!" {
		t.Errorf("body = %q, want it trimmed with plain line breaks", first.Body)
	}
	if first.CreatedAt != f.clock.Unix() || first.EditedAt != 0 {
		t.Errorf("times = %d, %d", first.CreatedAt, first.EditedAt)
	}
	f.post(ulli, public, "Glad to hear.")
	thread, err := f.svc.Of(ctx, otto, public, false)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := bodies(thread), "vera: Works *well*.\nThanks! | ulli: Glad to hear."; got != want {
		t.Errorf("thread = %q, want %q", got, want)
	}
	if thread.Total != 2 || thread.Earlier() != 0 {
		t.Errorf("total %d, earlier %d", thread.Total, thread.Earlier())
	}
	// Other entries are not touched.
	if other, _ := f.svc.Of(ctx, ulli, private, false); other.Total != 0 || len(other.Comments) != 0 {
		t.Errorf("another entry has %d comments", other.Total)
	}
}

// Whoever may not see an entry sees none of its comments and cannot write.
func TestCommentsFollowTheEntry(t *testing.T) {
	f := newFixture(t)
	f.post(ulli, public, "on public")
	f.post(ulli, private, "on private")
	f.post(ulli, forMember, "in the club")
	secret := f.post(mona, private, "staff note")
	cases := []struct {
		who   authz.Subject
		entry int64
		reads bool
	}{
		{visitor, public, true}, {vera, public, true}, {root, public, true},
		{visitor, private, false}, {vera, private, false}, {ulli, private, true}, {mona, private, true}, {root, private, true},
		{visitor, draft, false}, {vera, draft, false}, {ulli, draft, true}, {mona, draft, true},
		{visitor, forMember, false}, {vera, forMember, true},
		{vera, missing, false}, {root, missing, false},
	}
	for _, c := range cases {
		_, err := f.svc.Of(ctx, c.who, c.entry, false)
		if c.reads && err != nil {
			t.Errorf("user %d reading entry %d: %v", c.who.UserID, c.entry, err)
		}
		if !c.reads && !errors.Is(err, ErrNotFound) {
			t.Errorf("user %d reading entry %d: error %v, want ErrNotFound", c.who.UserID, c.entry, err)
		}
	}
	// The same holds for a single comment and for every way to change it.
	for _, who := range []authz.Subject{visitor, vera, otto} {
		if _, err := f.svc.Get(ctx, who, private, secret.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("user %d get: %v", who.UserID, err)
		}
		if _, err := f.svc.Post(ctx, who, private, "hello?"); !errors.Is(err, ErrNotFound) {
			t.Errorf("user %d post: %v", who.UserID, err)
		}
		if _, err := f.svc.Edit(ctx, who, private, secret.ID, "changed"); !errors.Is(err, ErrNotFound) {
			t.Errorf("user %d edit: %v", who.UserID, err)
		}
		if err := f.svc.Delete(ctx, who, private, secret.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("user %d delete: %v", who.UserID, err)
		}
	}
	if f.count(private) != 2 {
		t.Errorf("private entry has %d comments, want 2", f.count(private))
	}
}

func TestWhoMayPost(t *testing.T) {
	f := newFixture(t)
	// Every member may; a visitor reads only.
	for _, who := range []authz.Subject{vera, ulli, mona, root} {
		if _, err := f.svc.Post(ctx, who, public, "hello"); err != nil {
			t.Errorf("user %d: %v", who.UserID, err)
		}
	}
	if _, err := f.svc.Post(ctx, visitor, public, "hello"); !errors.Is(err, ErrForbidden) {
		t.Errorf("visitor: %v, want ErrForbidden", err)
	}
	// A draft is not discussed, not even by those who see it.
	for _, who := range []authz.Subject{ulli, mona, root} {
		if _, err := f.svc.Post(ctx, who, draft, "note"); !errors.Is(err, ErrForbidden) {
			t.Errorf("user %d on a draft: %v, want ErrForbidden", who.UserID, err)
		}
	}
	if f.count(public) != 4 || f.count(draft) != 0 {
		t.Errorf("comments: %d public, %d draft", f.count(public), f.count(draft))
	}
}

func TestPostChecksTheText(t *testing.T) {
	f := newFixture(t)
	for name, body := range map[string]string{
		"empty": "", "blank": " \n\t ", "control characters only": "\x00\x07",
		"too long": strings.Repeat("ä", BodyMaxLen+1),
	} {
		_, err := f.svc.Post(ctx, vera, public, body)
		var errs validation.Errors
		if !errors.As(err, &errs) || errs[BodyField] == "" {
			t.Errorf("%s: error %v, want a message for the text", name, err)
		}
	}
	if f.count(public) != 0 {
		t.Fatalf("%d comments stored", f.count(public))
	}
	// The limit counts characters, not bytes, and is inclusive.
	longest := strings.Repeat("ä", BodyMaxLen)
	if c := f.post(vera, public, longest); c.Body != longest {
		t.Error("a comment of the maximum length was changed")
	}
	// What is typed is stored as typed: it is made safe when shown.
	raw := `<script>alert(1)</script> **bold**`
	if c := f.post(vera, public, raw+"\x00"); c.Body != raw {
		t.Errorf("body = %q", c.Body)
	}
}

func TestOnlyTheAuthorEdits(t *testing.T) {
	f := newFixture(t)
	c := f.post(vera, public, "frist")
	for _, who := range []authz.Subject{otto, ulli, mona, root} {
		if _, err := f.svc.Edit(ctx, who, public, c.ID, "hijacked"); !errors.Is(err, ErrForbidden) {
			t.Errorf("user %d: %v, want ErrForbidden", who.UserID, err)
		}
	}
	if _, err := f.svc.Edit(ctx, visitor, public, c.ID, "hijacked"); !errors.Is(err, ErrForbidden) {
		t.Errorf("visitor: %v, want ErrForbidden", err)
	}
	f.clock = f.clock.Add(5 * time.Minute)
	edited, err := f.svc.Edit(ctx, vera, public, c.ID, " first ")
	if err != nil {
		t.Fatal(err)
	}
	if edited.Body != "first" || edited.EditedAt != f.clock.Unix() || edited.CreatedAt != c.CreatedAt || edited.AuthorID != vera.UserID {
		t.Errorf("edited = %+v", edited)
	}
	// Saving without a change is not an edit.
	f.clock = f.clock.Add(5 * time.Minute)
	same, err := f.svc.Edit(ctx, vera, public, c.ID, "first")
	if err != nil || same.EditedAt != edited.EditedAt {
		t.Errorf("unchanged save: %+v, %v", same, err)
	}
	// The text is checked like a new one, and a bad one changes nothing.
	var errs validation.Errors
	if _, err := f.svc.Edit(ctx, vera, public, c.ID, "  "); !errors.As(err, &errs) || errs[BodyField] == "" {
		t.Errorf("empty edit: %v", err)
	}
	if got, _ := f.svc.Get(ctx, vera, public, c.ID); got.Body != "first" {
		t.Errorf("body after a refused edit = %q", got.Body)
	}
}

func TestAuthorAndModeratorsDelete(t *testing.T) {
	f := newFixture(t)
	c := f.post(vera, public, "one")
	// Not another member, and not the owner of the entry either.
	for _, who := range []authz.Subject{visitor, otto, ulli} {
		if err := f.svc.Delete(ctx, who, public, c.ID); !errors.Is(err, ErrForbidden) {
			t.Errorf("user %d: %v, want ErrForbidden", who.UserID, err)
		}
	}
	if f.count(public) != 1 {
		t.Fatal("comment is gone")
	}
	if err := f.svc.Delete(ctx, vera, public, c.ID); err != nil {
		t.Errorf("author: %v", err)
	}
	for _, staff := range []authz.Subject{mona, root} {
		c := f.post(vera, public, "again")
		if err := f.svc.Delete(ctx, staff, public, c.ID); err != nil {
			t.Errorf("user %d: %v", staff.UserID, err)
		}
	}
	if f.count(public) != 0 {
		t.Errorf("%d comments left", f.count(public))
	}
	if err := f.svc.Delete(ctx, vera, public, c.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting twice: %v", err)
	}
}

// A comment is addressed through its entry: the number of another entry's
// comment does not work, whatever the rights.
func TestCommentBelongsToItsEntry(t *testing.T) {
	f := newFixture(t)
	c := f.post(vera, public, "here")
	if _, err := f.svc.Get(ctx, vera, forMember, c.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("get: %v", err)
	}
	if _, err := f.svc.Edit(ctx, vera, forMember, c.ID, "there"); !errors.Is(err, ErrNotFound) {
		t.Errorf("edit: %v", err)
	}
	if err := f.svc.Delete(ctx, root, forMember, c.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete: %v", err)
	}
	if got, err := f.svc.Get(ctx, vera, public, c.ID); err != nil || got.Body != "here" {
		t.Errorf("comment = %+v, %v", got, err)
	}
}

func TestLongThreadsShowTheLatest(t *testing.T) {
	f := newFixture(t)
	for i := 0; i < LatestCount+5; i++ {
		f.post(vera, public, "n"+string(rune('A'+i%26))+strings.Repeat("x", i))
	}
	latest, err := f.svc.Of(ctx, vera, public, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(latest.Comments) != LatestCount || latest.Total != LatestCount+5 || latest.Earlier() != 5 {
		t.Fatalf("latest: %d of %d, %d earlier", len(latest.Comments), latest.Total, latest.Earlier())
	}
	all, err := f.svc.Of(ctx, vera, public, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Comments) != LatestCount+5 || all.Earlier() != 0 {
		t.Fatalf("all: %d, %d earlier", len(all.Comments), all.Earlier())
	}
	// Oldest first, and the latest are the end of everything.
	for i := 1; i < len(all.Comments); i++ {
		if all.Comments[i-1].ID >= all.Comments[i].ID {
			t.Fatal("comments are not in the order they were written")
		}
	}
	if latest.Comments[0].ID != all.Comments[5].ID || latest.Comments[LatestCount-1].ID != all.Comments[len(all.Comments)-1].ID {
		t.Error("the latest comments are not the last ones")
	}
}

// Comments go with their entry and with the account that wrote them.
func TestCommentsAreRemovedWithEntryAndAccount(t *testing.T) {
	f := newFixture(t)
	f.post(vera, public, "by vera")
	f.post(otto, public, "by otto")
	f.post(otto, forMember, "by otto, elsewhere")
	f.exec(`DELETE FROM users WHERE id = ?`, otto.UserID)
	if f.count(public) != 1 || f.count(forMember) != 0 {
		t.Errorf("after deleting the account: %d and %d comments", f.count(public), f.count(forMember))
	}
	if err := entries.NewService(f.db).Delete(ctx, ulli, public); err != nil {
		t.Fatal(err)
	}
	if f.count(public) != 0 {
		t.Errorf("after deleting the entry: %d comments", f.count(public))
	}
}
