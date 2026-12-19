package reports

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/comments"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/testutil"
	"github.com/xypep/flowshelf/internal/validation"
)

var ctx = context.Background()

// The people of the fixture. ulli owns every entry; fred has the custom
// role the family category is for.
var (
	visitor = authz.Subject{}
	root    = authz.Subject{UserID: 1, RoleKey: store.RoleAdmin, Level: authz.Admin}
	mona    = authz.Subject{UserID: 2, RoleKey: store.RoleModerator, Level: authz.Moderator}
	ulli    = authz.Subject{UserID: 3, RoleKey: store.RoleUploader, Level: authz.Uploader}
	vera    = authz.Subject{UserID: 4, RoleKey: store.RoleViewer, Level: authz.Viewer}
	otto    = authz.Subject{UserID: 5, RoleKey: store.RoleViewer, Level: authz.Viewer}
	fred    = authz.Subject{UserID: 6, RoleKey: store.RoleCustom1, Level: authz.Viewer}
)

// The content of the fixture.
const (
	farm     int64 = 1 // public entry
	secret   int64 = 2 // private entry
	album    int64 = 3 // public entry in the family category
	castle   int64 = 4 // another public entry
	rude     int64 = 1 // otto's comment on the farm
	fine     int64 = 2 // vera's comment on the farm
	inFamily int64 = 3 // fred's comment on the album
	missing  int64 = 99
)

type fixture struct {
	t        *testing.T
	db       *sql.DB
	svc      *Service
	entries  *entries.Service
	comments *comments.Service
	clock    time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	conn := testutil.NewDB(t)
	f := &fixture{t: t, db: conn, clock: time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC), entries: entries.NewService(conn)}
	f.comments = comments.NewService(conn, f.entries)
	f.svc = NewService(conn, f.entries, f.comments)
	// Every write gets a later second, so the order is always decided.
	f.svc.now = func() time.Time { f.clock = f.clock.Add(time.Second); return f.clock }
	for id, user := range map[int]struct{ name, role string }{
		1: {"root", store.RoleAdmin}, 2: {"mona", store.RoleModerator}, 3: {"ulli", store.RoleUploader},
		4: {"vera", store.RoleViewer}, 5: {"otto", store.RoleViewer}, 6: {"fred", store.RoleCustom1},
	} {
		f.exec(`INSERT INTO users (id, username, password_hash, status, role, created_at, updated_at)
			VALUES (?, ?, 'x', 'active', ?, 1, 1)`, id, user.name, user.role)
	}
	f.exec(`INSERT INTO categories (id, parent_id, slug, name, path, depth, sort, visibility, created_at, updated_at) VALUES
		(1, NULL, 'games', 'Games', 'games', 0, 0, 'inherit', 1, 1),
		(2, NULL, 'family', 'Family', 'family', 0, 1, 'roles', 1, 1)`)
	f.exec(`INSERT INTO category_roles (category_id, role_key) VALUES (2, ?)`, store.RoleCustom1)
	f.exec(`INSERT INTO entries (id, category_id, owner_id, title, visibility, status, created_at, updated_at, published_at) VALUES
		(1, 1, 3, 'Iron Farm', 'public', 'published', 1, 1, 1),
		(2, 1, 3, 'Secret Base', 'private', 'published', 1, 1, 1),
		(3, 2, 6, 'Family Album', 'public', 'published', 1, 1, 1),
		(4, 1, 3, 'Castle', 'public', 'published', 1, 1, 1)`)
	f.exec(`INSERT INTO comments (id, entry_id, author_id, body, created_at) VALUES
		(1, 1, 5, 'Buy cheap   coins at
example.test!', 10),
		(2, 1, 4, 'Works well.', 11),
		(3, 3, 6, 'Nice holiday.', 12)`)
	return f
}

func (f *fixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(query, args...); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
}

// file reports content and fails the test when that does not work.
func (f *fixture) file(who authz.Subject, target Target, reason Reason, note string) {
	f.t.Helper()
	if err := f.svc.File(ctx, who, target, Input{Reason: string(reason), Note: note}); err != nil {
		f.t.Fatalf("%v reports %+v: %v", who.UserID, target, err)
	}
}

// queue describes the open cases as the subject sees them:
// "entry 1 Iron Farm by ulli [vera:spam otto:broken]".
func (f *fixture) queue(who authz.Subject) string {
	f.t.Helper()
	cases, err := f.svc.Open(ctx, who)
	if err != nil {
		f.t.Fatalf("queue: %v", err)
	}
	var lines []string
	for _, c := range cases {
		var reports []string
		for _, r := range c.Reports {
			reports = append(reports, r.ReporterName+":"+string(r.Reason))
		}
		id, name := c.EntryID, c.EntryTitle
		if c.Kind == KindComment {
			id, name = c.CommentID, c.Excerpt
		}
		line := fmt.Sprintf("%s %d %s by %s [%s]", c.Kind, id, name, c.AuthorName, strings.Join(reports, " "))
		if c.Hidden {
			line += " hidden"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "; ")
}

func (f *fixture) count(who authz.Subject) int {
	f.t.Helper()
	n, err := f.svc.CountOpen(ctx, who)
	if err != nil {
		f.t.Fatalf("count: %v", err)
	}
	return n
}

// record describes what was decided, latest first: "Iron Farm:hidden by mona".
func (f *fixture) record(who authz.Subject) string {
	f.t.Helper()
	records, err := f.svc.Closed(ctx, who)
	if err != nil {
		f.t.Fatalf("record: %v", err)
	}
	var lines []string
	for _, r := range records {
		line := r.Label + ":" + string(r.Resolution)
		if r.ResolverName != "" {
			line += " by " + r.ResolverName
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "; ")
}

func (f *fixture) scalar(query string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRow(query, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func TestWhoMayReport(t *testing.T) {
	f := newFixture(t)
	spam := Input{Reason: string(ReasonSpam)}
	cases := []struct {
		name   string
		who    authz.Subject
		target Target
		want   error
	}{
		{"a visitor", visitor, EntryTarget(farm), ErrForbidden},
		{"the owner, own entry", ulli, EntryTarget(farm), ErrOwnContent},
		{"the author, own comment", otto, CommentTarget(farm, rude), ErrOwnContent},
		{"a member, private entry of someone else", vera, EntryTarget(secret), ErrNotFound},
		{"a member, entry in a category they cannot see", vera, EntryTarget(album), ErrNotFound},
		{"a member, comment in a category they cannot see", vera, CommentTarget(album, inFamily), ErrNotFound},
		{"an entry that does not exist", vera, EntryTarget(missing), ErrNotFound},
		{"a comment that does not exist", vera, CommentTarget(farm, missing), ErrNotFound},
		{"a comment under the wrong entry", vera, CommentTarget(castle, rude), ErrNotFound},
		{"an entry with a comment number", vera, Target{Kind: KindEntry, EntryID: farm, CommentID: rude}, ErrNotFound},
		{"an unknown kind of content", vera, Target{Kind: "user", EntryID: farm}, ErrNotFound},
		{"a member, public entry", vera, EntryTarget(farm), nil},
		{"a member, someone's comment", vera, CommentTarget(farm, rude), nil},
		{"the owner of the entry, a comment below it", ulli, CommentTarget(farm, rude), nil},
		{"a member of the family, their category", fred, EntryTarget(farm), nil},
		{"a moderator", mona, EntryTarget(farm), nil},
	}
	for _, c := range cases {
		if err := f.svc.File(ctx, c.who, c.target, spam); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	if got := f.scalar(`SELECT COUNT(*) FROM reports`); got != 5 {
		t.Errorf("%d reports stored, want 5", got)
	}
}

func TestReportForm(t *testing.T) {
	f := newFixture(t)
	long := strings.Repeat("ä", NoteMaxLen)
	cases := []struct {
		name   string
		target Target
		in     Input
		field  string // "" when the form is fine
	}{
		{"no reason", EntryTarget(farm), Input{Note: "Bad."}, ReasonField},
		{"an unknown reason", EntryTarget(farm), Input{Reason: "boring"}, ReasonField},
		{"a reason about files, for a comment", CommentTarget(farm, rude), Input{Reason: string(ReasonHarmful)}, ReasonField},
		{"something else, without a word", EntryTarget(farm), Input{Reason: string(ReasonOther), Note: " \n "}, NoteField},
		{"a note that is too long", EntryTarget(farm), Input{Reason: string(ReasonSpam), Note: long + "x"}, NoteField},
		{"a note of the full length", EntryTarget(farm), Input{Reason: string(ReasonSpam), Note: long}, ""},
		{"something else, explained", CommentTarget(farm, rude), Input{Reason: string(ReasonOther), Note: "  Off topic.\r\nTwice.\x00  "}, ""},
	}
	for _, c := range cases {
		err := f.svc.File(ctx, vera, c.target, c.in)
		var errs validation.Errors
		switch {
		case c.field == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.field != "" && (!errors.As(err, &errs) || errs[c.field] == "" || len(errs) != 1):
			t.Errorf("%s: %v, want a problem with %q", c.name, err, c.field)
		}
	}
	// What is stored is tidied up, and names the content as it was.
	var label, author, note string
	if err := f.db.QueryRow(`SELECT label, author_name, note FROM reports WHERE kind = 'comment'`).Scan(&label, &author, &note); err != nil {
		t.Fatal(err)
	}
	if label != "Buy cheap coins at example.test!" || author != "otto" || note != "Off topic.\nTwice." {
		t.Errorf("stored: label %q, author %q, note %q", label, author, note)
	}
	if got := f.scalar(`SELECT COUNT(*) FROM reports`); got != 2 {
		t.Errorf("%d reports stored, want 2", got)
	}
	for _, option := range ReasonsFor(KindComment) {
		if option.Reason == ReasonHarmful || option.Reason == ReasonCopyright || option.Reason == ReasonBroken {
			t.Errorf("a comment offers the reason %q", option.Reason)
		}
	}
	if len(ReasonsFor(KindEntry)) != 6 || len(ReasonsFor(KindComment)) != 3 || ReasonCopyright.Label() != "Copyright or license problem" || Reason("x").Label() != "x" {
		t.Errorf("reasons: %v / %v", ReasonsFor(KindEntry), ReasonsFor(KindComment))
	}
}

func TestOneOpenReportPerMemberAndContent(t *testing.T) {
	f := newFixture(t)
	f.file(vera, EntryTarget(farm), ReasonSpam, "")
	if err := f.svc.File(ctx, vera, EntryTarget(farm), Input{Reason: string(ReasonBroken)}); !errors.Is(err, ErrDuplicate) {
		t.Errorf("reporting twice: %v, want %v", err, ErrDuplicate)
	}
	// Somebody else, another entry and a comment below the same entry
	// are different things.
	f.file(otto, EntryTarget(farm), ReasonBroken, "")
	f.file(vera, EntryTarget(castle), ReasonSpam, "")
	f.file(vera, CommentTarget(farm, rude), ReasonSpam, "")
	if got := f.queue(mona); got != "entry 1 Iron Farm by ulli [vera:spam otto:broken]; entry 4 Castle by ulli [vera:spam]; comment 1 Buy cheap coins at example.test! by otto [vera:spam]" {
		t.Errorf("queue = %q", got)
	}
	// Once it was decided, the member may report the content again.
	if err := f.svc.Resolve(ctx, mona, EntryTarget(farm), Dismiss); err != nil {
		t.Fatal(err)
	}
	f.file(vera, EntryTarget(farm), ReasonHarmful, "Still there.")
	if got := f.queue(mona); !strings.HasSuffix(got, "entry 1 Iron Farm by ulli [vera:harmful]") {
		t.Errorf("queue after a new report = %q", got)
	}
}

func TestAMemberCannotFloodTheQueue(t *testing.T) {
	f := newFixture(t)
	for i := 0; i < MaxOpenPerMember; i++ {
		id := int64(100 + i)
		f.exec(`INSERT INTO entries (id, category_id, owner_id, title, visibility, status, created_at, updated_at, published_at)
			VALUES (?, 1, 3, ?, 'public', 'published', 1, 1, 1)`, id, fmt.Sprintf("Entry %d", i))
		f.file(vera, EntryTarget(id), ReasonSpam, "")
	}
	if err := f.svc.File(ctx, vera, EntryTarget(farm), Input{Reason: string(ReasonSpam)}); !errors.Is(err, ErrTooMany) {
		t.Errorf("one report too many: %v, want %v", err, ErrTooMany)
	}
	// Others are not held back by that.
	f.file(otto, EntryTarget(farm), ReasonSpam, "")
	// A decision makes room, and so does content that is gone.
	if err := f.svc.Resolve(ctx, mona, EntryTarget(100), Dismiss); err != nil {
		t.Fatal(err)
	}
	f.file(vera, EntryTarget(farm), ReasonSpam, "")
	f.exec(`DELETE FROM entries WHERE id = 101`)
	f.file(vera, EntryTarget(castle), ReasonSpam, "")
	if err := f.svc.File(ctx, vera, CommentTarget(farm, rude), Input{Reason: string(ReasonSpam)}); !errors.Is(err, ErrTooMany) {
		t.Errorf("full again: %v, want %v", err, ErrTooMany)
	}
}

func TestOnlyModeratorsReadAndDecide(t *testing.T) {
	f := newFixture(t)
	f.file(vera, EntryTarget(farm), ReasonSpam, "")
	for name, who := range map[string]authz.Subject{"a visitor": visitor, "a viewer": vera, "the owner": ulli, "the reporter": vera} {
		if _, err := f.svc.Open(ctx, who); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s reads the queue: %v", name, err)
		}
		if _, err := f.svc.Closed(ctx, who); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s reads the record: %v", name, err)
		}
		if f.count(who) != 0 {
			t.Errorf("%s is told how much waits", name)
		}
		for _, action := range []Action{Hide, Delete, Dismiss} {
			if err := f.svc.Resolve(ctx, who, EntryTarget(farm), action); !errors.Is(err, ErrForbidden) {
				t.Errorf("%s decides %q: %v", name, action, err)
			}
		}
		if err := f.svc.SetHidden(ctx, who, farm, true); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s hides the entry: %v", name, err)
		}
	}
	if got := f.queue(mona); got != "entry 1 Iron Farm by ulli [vera:spam]" || f.count(mona) != 1 || f.count(root) != 1 {
		t.Errorf("after refused attempts: queue %q, count %d", got, f.count(mona))
	}
	if _, err := f.entries.Get(ctx, vera, farm); err != nil {
		t.Errorf("the entry after refused attempts: %v", err)
	}
}

func TestDecisions(t *testing.T) {
	f := newFixture(t)
	f.file(vera, EntryTarget(farm), ReasonHarmful, "The jar is not what it says.")
	f.file(otto, EntryTarget(farm), ReasonBroken, "")
	f.file(vera, EntryTarget(castle), ReasonCopyright, "")
	f.file(vera, CommentTarget(farm, rude), ReasonSpam, "")
	f.file(otto, CommentTarget(farm, fine), ReasonOther, "Disagree.")
	if f.count(mona) != 4 {
		t.Fatalf("count = %d, want 4 cases", f.count(mona))
	}

	// Things a decision cannot be.
	for name, c := range map[string]struct {
		target Target
		action Action
		want   error
	}{
		"hiding a comment":            {CommentTarget(farm, rude), Hide, ErrUnsupported},
		"an unknown action":           {EntryTarget(farm), "promote", ErrUnsupported},
		"content without a report":    {EntryTarget(secret), Dismiss, ErrNothingOpen},
		"content that does not exist": {EntryTarget(missing), Dismiss, ErrNotFound},
	} {
		if err := f.svc.Resolve(ctx, mona, c.target, c.action); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}

	// Dismiss: the content stays, the report is closed.
	if err := f.svc.Resolve(ctx, mona, CommentTarget(farm, fine), Dismiss); err != nil {
		t.Fatal(err)
	}
	if _, err := f.comments.Get(ctx, vera, farm, fine); err != nil {
		t.Errorf("the comment of a dismissed report: %v", err)
	}
	// Hide: every report on the entry is closed, the entry is out of
	// sight for others, its owner keeps it.
	if err := f.svc.Resolve(ctx, mona, EntryTarget(farm), Hide); err != nil {
		t.Fatal(err)
	}
	if _, err := f.entries.Get(ctx, vera, farm); !errors.Is(err, entries.ErrNotFound) {
		t.Errorf("a viewer opens the hidden entry: %v", err)
	}
	if got, err := f.entries.Get(ctx, ulli, farm); err != nil || !got.Hidden() {
		t.Errorf("the owner opens the hidden entry: hidden %v, %v", got.Hidden(), err)
	}
	// Delete: the comment is gone for good; so is the entry.
	if err := f.svc.Resolve(ctx, root, CommentTarget(farm, rude), Delete); err != nil {
		t.Fatal(err)
	}
	if _, err := f.comments.Get(ctx, mona, farm, rude); !errors.Is(err, comments.ErrNotFound) {
		t.Errorf("the deleted comment: %v", err)
	}
	if err := f.svc.Resolve(ctx, root, EntryTarget(castle), Delete); err != nil {
		t.Fatal(err)
	}
	if _, err := f.entries.Get(ctx, root, castle); !errors.Is(err, entries.ErrNotFound) {
		t.Errorf("the deleted entry: %v", err)
	}

	if got := f.queue(mona); got != "" || f.count(mona) != 0 {
		t.Errorf("queue after all decisions = %q (%d)", got, f.count(mona))
	}
	want := "Castle:deleted by root; Buy cheap coins at example.test!:deleted by root; Iron Farm:hidden by mona; Iron Farm:hidden by mona; Works well.:dismissed by mona"
	if got := f.record(mona); got != want {
		t.Errorf("record = %q\n        want %q", got, want)
	}
	// Deciding twice finds nothing open.
	if err := f.svc.Resolve(ctx, root, CommentTarget(farm, fine), Delete); !errors.Is(err, ErrNothingOpen) {
		t.Errorf("deciding again: %v, want %v", err, ErrNothingOpen)
	}
	// (The entry above it is hidden by now: a moderator still reads it.)
	if _, err := f.comments.Get(ctx, mona, farm, fine); err != nil {
		t.Errorf("the comment after a second decision that found nothing: %v", err)
	}

	// The record knows which entries are hidden right now, and restoring
	// brings one back without reopening anything.
	records, err := f.svc.Closed(ctx, mona)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range records {
		if r.Hidden != (r.EntryID == farm) || (r.Label == "Castle") != (r.EntryID == 0) {
			t.Errorf("record %q: entry %d, hidden %v", r.Label, r.EntryID, r.Hidden)
		}
		if r.Label == "Iron Farm" && r.Reason == ReasonHarmful && (r.ReporterName != "vera" || r.Note != "The jar is not what it says." || r.ResolvedAt == 0) {
			t.Errorf("record = %+v", r)
		}
	}
	if err := f.svc.SetHidden(ctx, root, farm, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.entries.Get(ctx, vera, farm); err != nil || f.count(mona) != 0 {
		t.Errorf("restored entry: %v, %d cases", err, f.count(mona))
	}
}

// Hiding an entry from its own page is the same decision as in the queue.
func TestHidingOutsideTheQueueClosesTheReports(t *testing.T) {
	f := newFixture(t)
	f.file(vera, EntryTarget(farm), ReasonHarmful, "")
	f.file(vera, CommentTarget(farm, rude), ReasonSpam, "")
	if err := f.svc.SetHidden(ctx, mona, farm, true); err != nil {
		t.Fatal(err)
	}
	// The comment below it is a case of its own and stays open.
	if got := f.queue(mona); got != "comment 1 Buy cheap coins at example.test! by otto [vera:spam] hidden" {
		t.Errorf("queue = %q", got)
	}
	if got := f.record(mona); got != "Iron Farm:hidden by mona" {
		t.Errorf("record = %q", got)
	}
	// Hiding without any report works and records nothing.
	if err := f.svc.SetHidden(ctx, mona, castle, true); err != nil {
		t.Fatal(err)
	}
	if got := f.record(mona); got != "Iron Farm:hidden by mona" {
		t.Errorf("record after hiding an unreported entry = %q", got)
	}
	if err := f.svc.SetHidden(ctx, mona, missing, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("hiding an entry that does not exist: %v", err)
	}
}

// Content that goes away by other means takes its reports out of the queue.
func TestReportsOfContentThatIsGone(t *testing.T) {
	f := newFixture(t)
	f.file(vera, EntryTarget(castle), ReasonSpam, "")
	f.file(vera, CommentTarget(farm, rude), ReasonSpam, "")
	f.file(ulli, CommentTarget(farm, fine), ReasonOther, "No.")
	if err := f.entries.Delete(ctx, ulli, castle); err != nil {
		t.Fatal(err)
	}
	if err := f.comments.Delete(ctx, otto, farm, rude); err != nil {
		t.Fatal(err)
	}
	if got := f.queue(mona); got != "comment 2 Works well. by vera [ulli:other]" || f.count(mona) != 1 {
		t.Errorf("queue = %q (%d)", got, f.count(mona))
	}
	if got := f.record(root); got != "Buy cheap coins at example.test!:removed; Castle:removed" {
		t.Errorf("record = %q", got)
	}
	// The whole entry goes: the comment below it with it.
	if err := f.entries.Delete(ctx, mona, farm); err != nil {
		t.Fatal(err)
	}
	if got := f.queue(mona); got != "" || f.count(mona) != 0 {
		t.Errorf("queue after the entry is gone = %q", got)
	}
}

// An account that is deleted takes its name off its reports, not the
// reports themselves.
func TestAReportOutlivesItsReporter(t *testing.T) {
	f := newFixture(t)
	f.file(otto, EntryTarget(farm), ReasonBroken, "Does not load.")
	f.exec(`DELETE FROM users WHERE id = ?`, otto.UserID)
	if got := f.queue(mona); got != "entry 1 Iron Farm by ulli [:broken]" {
		t.Errorf("queue = %q", got)
	}
	if err := f.svc.Resolve(ctx, mona, EntryTarget(farm), Dismiss); err != nil {
		t.Fatal(err)
	}
	if got := f.record(mona); got != "Iron Farm:dismissed by mona" {
		t.Errorf("record = %q", got)
	}
}

// A moderator who is not let into a category gets nothing from it: no
// case, no number, no record, and no decision.
func TestModeratorsOnlyGetWhatTheyMaySee(t *testing.T) {
	f := newFixture(t)
	f.file(root, EntryTarget(album), ReasonOffensive, "")
	f.file(root, CommentTarget(album, inFamily), ReasonSpam, "")
	f.file(vera, EntryTarget(farm), ReasonSpam, "")
	if got := f.queue(mona); got != "entry 1 Iron Farm by ulli [vera:spam]" || f.count(mona) != 1 {
		t.Errorf("queue of the moderator = %q (%d)", got, f.count(mona))
	}
	if got := f.queue(root); got != "entry 3 Family Album by fred [root:offensive]; comment 3 Nice holiday. by fred [root:spam]; entry 1 Iron Farm by ulli [vera:spam]" || f.count(root) != 3 {
		t.Errorf("queue of the admin = %q (%d)", got, f.count(root))
	}
	for _, action := range []Action{Hide, Delete, Dismiss} {
		if err := f.svc.Resolve(ctx, mona, EntryTarget(album), action); !errors.Is(err, ErrNotFound) {
			t.Errorf("the moderator decides %q on what they cannot see: %v", action, err)
		}
	}
	if err := f.svc.SetHidden(ctx, mona, album, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("the moderator hides what they cannot see: %v", err)
	}
	if err := f.svc.Resolve(ctx, root, EntryTarget(album), Dismiss); err != nil {
		t.Fatal(err)
	}
	if got := f.record(mona); got != "" {
		t.Errorf("record of the moderator = %q", got)
	}
	if got := f.record(root); got != "Family Album:dismissed by root" {
		t.Errorf("record of the admin = %q", got)
	}
	// Also once the entry is gone, its reports stay with those who
	// could see it; and with admins alone once the category is gone.
	if err := f.entries.Delete(ctx, root, album); err != nil {
		t.Fatal(err)
	}
	if got := f.record(mona); got != "" {
		t.Errorf("record of the moderator after the entry is gone = %q", got)
	}
	if got := f.record(root); got != "Family Album:dismissed by root; Nice holiday.:removed" {
		t.Errorf("record of the admin after the entry is gone = %q", got)
	}
	if err := f.entries.Delete(ctx, mona, farm); err != nil {
		t.Fatal(err)
	}
	if got := f.record(mona); got != "Iron Farm:removed" {
		t.Errorf("record of the moderator = %q", got)
	}
	f.exec(`DELETE FROM entries`)
	f.exec(`DELETE FROM categories WHERE id = 1`)
	if got := f.record(mona); got != "" {
		t.Errorf("record of the moderator after the category is gone = %q", got)
	}
	if got := f.record(root); !strings.Contains(got, "Iron Farm:removed") {
		t.Errorf("record of the admin after the category is gone = %q", got)
	}
}
