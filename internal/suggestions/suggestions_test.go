package suggestions

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/testutil"
	"github.com/xypep/flowshelf/internal/validation"
)

var ctx = context.Background()

// The people of the fixture. fred has the custom role the family
// category is for.
var (
	visitor = authz.Subject{}
	root    = authz.Subject{UserID: 1, RoleKey: store.RoleAdmin, Level: authz.Admin}
	mona    = authz.Subject{UserID: 2, RoleKey: store.RoleModerator, Level: authz.Moderator}
	ulli    = authz.Subject{UserID: 3, RoleKey: store.RoleUploader, Level: authz.Uploader}
	vera    = authz.Subject{UserID: 4, RoleKey: store.RoleViewer, Level: authz.Viewer}
	fred    = authz.Subject{UserID: 6, RoleKey: store.RoleCustom1, Level: authz.Viewer}
)

// The categories of the fixture.
const (
	games     int64 = 1
	family    int64 = 2 // for fred's role only
	minecraft int64 = 3 // below games
	missing   int64 = 99
)

type fixture struct {
	t          *testing.T
	db         *sql.DB
	svc        *Service
	categories *categories.Service
	clock      time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	conn := testutil.NewDB(t)
	f := &fixture{t: t, db: conn, clock: time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC), categories: categories.NewService(conn)}
	f.svc = NewService(conn, f.categories)
	// Every write gets a later second, so the order is always decided.
	f.svc.now = func() time.Time { f.clock = f.clock.Add(time.Second); return f.clock }
	for id, user := range map[int]struct{ name, role string }{
		1: {"root", store.RoleAdmin}, 2: {"mona", store.RoleModerator}, 3: {"ulli", store.RoleUploader},
		4: {"vera", store.RoleViewer}, 6: {"fred", store.RoleCustom1},
	} {
		f.exec(`INSERT INTO users (id, username, password_hash, status, role, created_at, updated_at)
			VALUES (?, ?, 'x', 'active', ?, 1, 1)`, id, user.name, user.role)
	}
	f.exec(`INSERT INTO categories (id, parent_id, slug, name, path, depth, sort, visibility, created_at, updated_at) VALUES
		(1, NULL, 'games', 'Games', 'games', 0, 0, 'inherit', 1, 1),
		(2, NULL, 'family', 'Family', 'family', 0, 1, 'roles', 1, 1),
		(3, 1, 'minecraft', 'Minecraft', 'games/minecraft', 1, 0, 'inherit', 1, 1)`)
	f.exec(`INSERT INTO category_roles (category_id, role_key) VALUES (2, ?)`, store.RoleCustom1)
	return f
}

func (f *fixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(query, args...); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
}

// suggest stores a suggestion and fails the test when that does not work.
func (f *fixture) suggest(who authz.Subject, parent int64, name string) int64 {
	f.t.Helper()
	id, err := f.svc.Create(ctx, who, Input{ParentID: parent, Name: name, Reason: "For " + name + "."})
	if err != nil {
		f.t.Fatalf("%d suggests %q: %v", who.UserID, name, err)
	}
	return id
}

// list describes what the subject finds: "Factorio under Games by vera
// (open, 2 replies)".
func (f *fixture) list(who authz.Subject, decided bool) string {
	f.t.Helper()
	found, err := f.svc.List(ctx, who, decided)
	if err != nil {
		f.t.Fatalf("list: %v", err)
	}
	var lines []string
	for _, s := range found {
		place := "at the top"
		if s.ParentPath != "" {
			place = "under " + s.ParentPath
		}
		line := fmt.Sprintf("%s %s by %s (%s", s.Name, place, s.AuthorName, s.Status)
		if s.Replies > 0 {
			line += fmt.Sprintf(", %d replies", s.Replies)
		}
		lines = append(lines, line+")")
	}
	return strings.Join(lines, "; ")
}

// paths lists the addresses of all categories.
func (f *fixture) paths() string {
	f.t.Helper()
	tree, err := f.categories.Tree(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	var paths []string
	for _, node := range tree.Flat() {
		paths = append(paths, node.Path)
	}
	return strings.Join(paths, " ")
}

func fieldErrors(t *testing.T, err error) validation.Errors {
	t.Helper()
	var problems validation.Errors
	if !errors.As(err, &problems) {
		t.Fatalf("error = %v, want problems with the form", err)
	}
	return problems
}

func TestWhoMaySuggest(t *testing.T) {
	f := newFixture(t)
	if _, err := f.svc.Create(ctx, visitor, Input{Name: "Books", Reason: "For books."}); !errors.Is(err, ErrForbidden) {
		t.Errorf("a visitor suggests: %v, want %v", err, ErrForbidden)
	}
	if _, err := f.svc.List(ctx, visitor, false); !errors.Is(err, ErrForbidden) {
		t.Errorf("a visitor reads the list: %v, want %v", err, ErrForbidden)
	}
	if _, _, err := f.svc.Get(ctx, visitor, 1); !errors.Is(err, ErrForbidden) {
		t.Errorf("a visitor opens a suggestion: %v, want %v", err, ErrForbidden)
	}
	if _, err := f.svc.Places(ctx, visitor); !errors.Is(err, ErrForbidden) {
		t.Errorf("a visitor asks for the places: %v, want %v", err, ErrForbidden)
	}
	for _, who := range []authz.Subject{vera, ulli, mona, root, fred} {
		f.suggest(who, 0, fmt.Sprintf("Books %d", who.UserID))
	}
	if got := f.list(vera, false); strings.Count(got, "Books") != 5 || !strings.HasPrefix(got, "Books 6 at the top by fred (open)") {
		t.Errorf("list, newest first = %q", got)
	}
}

func TestSuggestionForm(t *testing.T) {
	f := newFixture(t)
	f.suggest(ulli, games, "Factorio")
	long := strings.Repeat("é", ReasonMaxLen)
	for name, c := range map[string]struct {
		in    Input
		field string
		want  string
	}{
		"no name":                         {Input{Reason: "x"}, NameField, "Enter a name for the category."},
		"only blanks":                     {Input{Name: " \t ", Reason: "x"}, NameField, "Enter a name for the category."},
		"a long name":                     {Input{Name: strings.Repeat("n", categories.NameMaxLen+1), Reason: "x"}, NameField, "Use at most 80 characters."},
		"no reason":                       {Input{Name: "Books", Reason: " \n "}, ReasonField, "Say what would go in there."},
		"a long reason":                   {Input{Name: "Books", Reason: long + "é"}, ReasonField, "Use at most 500 characters."},
		"a place that does not exist":     {Input{ParentID: missing, Name: "Books", Reason: "x"}, ParentField, "Choose a category from the list."},
		"a place one cannot see":          {Input{ParentID: family, Name: "Books", Reason: "x"}, ParentField, "Choose a category from the list."},
		"a category that exists":          {Input{Name: "games", Reason: "x"}, NameField, "This category already exists."},
		"the same address":                {Input{ParentID: games, Name: "Minecraft!", Reason: "x"}, NameField, "This category already exists."},
		"suggested before":                {Input{ParentID: games, Name: " factorio ", Reason: "x"}, NameField, "This was already suggested. Join the discussion there."},
		"a hidden category is not told":   {Input{Name: "Family", Reason: "x"}, "", ""},
		"the name is free somewhere else": {Input{Name: "Factorio", Reason: "x"}, "", ""},
		"as long as allowed":              {Input{ParentID: minecraft, Name: strings.Repeat("n", categories.NameMaxLen), Reason: long}, "", ""},
	} {
		_, err := f.svc.Create(ctx, vera, c.in)
		if c.field == "" {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if problems := fieldErrors(t, err); len(problems) != 1 || problems[c.field] != c.want {
			t.Errorf("%s: problems = %v, want %s: %q", name, problems, c.field, c.want)
		}
	}
	// What is stored is tidy: one blank between words, no blank lines around.
	id, err := f.svc.Create(ctx, fred, Input{ParentID: family, Name: "  Holiday \t photos ", Reason: "\r\n From the trips.\r\nAll of them. \n"})
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := f.svc.Get(ctx, fred, id)
	if err != nil || got.Name != "Holiday photos" || got.Reason != "From the trips.\nAll of them." || got.ParentPath != "Family" || got.AuthorName != "fred" || got.Status != Open {
		t.Errorf("stored = %+v, %v", got, err)
	}
}

func TestAMemberCannotFillTheList(t *testing.T) {
	f := newFixture(t)
	for i := range MaxOpenPerMember {
		f.suggest(vera, 0, fmt.Sprintf("Shelf %d", i))
	}
	if _, err := f.svc.Create(ctx, vera, Input{Name: "One more", Reason: "x"}); !errors.Is(err, ErrTooMany) {
		t.Errorf("one more than allowed: %v, want %v", err, ErrTooMany)
	}
	// A problem with the form is told first: fixing it should not end in "too many".
	if _, err := f.svc.Create(ctx, vera, Input{Name: "", Reason: "x"}); errors.Is(err, ErrTooMany) {
		t.Error("an empty form is answered with the limit")
	}
	f.suggest(ulli, 0, "Somebody else") // the limit is per member
	// A decision makes room again.
	if err := f.svc.Decline(ctx, root, 1, ""); err != nil {
		t.Fatal(err)
	}
	f.suggest(vera, 0, "One more")
}

func TestPlacesAndListFollowTheCategoryRules(t *testing.T) {
	f := newFixture(t)
	places := func(who authz.Subject) string {
		found, err := f.svc.Places(ctx, who)
		if err != nil {
			t.Fatal(err)
		}
		var paths []string
		for _, p := range found {
			paths = append(paths, p.Path)
		}
		return strings.Join(paths, "; ")
	}
	if got := places(vera); got != "Games; Games / Minecraft" {
		t.Errorf("places of a viewer = %q", got)
	}
	if got := places(fred); got != "Games; Games / Minecraft; Family" {
		t.Errorf("places of the family = %q", got)
	}
	album := f.suggest(fred, family, "Albums")
	f.suggest(vera, minecraft, "Farms")
	for who, want := range map[authz.Subject]string{
		vera: "Farms under Games / Minecraft by vera (open)",
		fred: "Farms under Games / Minecraft by vera (open); Albums under Family by fred (open)",
		root: "Farms under Games / Minecraft by vera (open); Albums under Family by fred (open)",
	} {
		if got := f.list(who, false); got != want {
			t.Errorf("list of %d = %q, want %q", who.UserID, got, want)
		}
	}
	if _, _, err := f.svc.Get(ctx, vera, album); !errors.Is(err, ErrNotFound) {
		t.Errorf("a viewer opens the family's suggestion: %v, want %v", err, ErrNotFound)
	}
	if _, err := f.svc.Post(ctx, vera, album, "Hello?"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a viewer replies to the family's suggestion: %v, want %v", err, ErrNotFound)
	}
	if _, _, err := f.svc.Get(ctx, vera, missing); !errors.Is(err, ErrNotFound) {
		t.Errorf("a suggestion that does not exist: %v, want %v", err, ErrNotFound)
	}
}

func TestDiscussion(t *testing.T) {
	f := newFixture(t)
	id := f.suggest(vera, games, "Factorio")
	for _, c := range []struct {
		who  authz.Subject
		body string
	}{{ulli, "Yes please.\r\n\r\nI have blueprints.  "}, {vera, "Me too."}, {mona, "<b>+1</b>"}} {
		if _, err := f.svc.Post(ctx, c.who, id, c.body); err != nil {
			t.Fatalf("%d replies: %v", c.who.UserID, err)
		}
	}
	got, messages, err := f.svc.Get(ctx, vera, id)
	if err != nil || got.Replies != 3 || len(messages) != 3 {
		t.Fatalf("discussion = %+v, %d replies, %v", got, len(messages), err)
	}
	if first := messages[0]; first.AuthorName != "ulli" || first.AuthorID != ulli.UserID || first.Body != "Yes please.\n\nI have blueprints." || first.CreatedAt == 0 {
		t.Errorf("first reply = %+v", first)
	}
	if messages[2].Body != "<b>+1</b>" {
		t.Errorf("a reply is kept as typed, the page escapes it: %q", messages[2].Body)
	}

	for name, c := range map[string]struct {
		body string
		want string
	}{
		"nothing":  {" \n ", "Write a reply first."},
		"too long": {strings.Repeat("x", MessageMaxLen+1), "Use at most 1000 characters."},
	} {
		_, err := f.svc.Post(ctx, vera, id, c.body)
		if problems := fieldErrors(t, err); problems[BodyField] != c.want {
			t.Errorf("%s: %v, want %q", name, problems, c.want)
		}
	}
	if _, err := f.svc.Post(ctx, visitor, id, "Hi"); !errors.Is(err, ErrForbidden) {
		t.Errorf("a visitor replies: %v, want %v", err, ErrForbidden)
	}

	// Removing a reply is for moderators.
	for _, who := range []authz.Subject{visitor, vera, ulli} {
		if err := f.svc.DeleteMessage(ctx, who, id, messages[0].ID); !errors.Is(err, ErrForbidden) {
			t.Errorf("%d deletes a reply: %v, want %v", who.UserID, err, ErrForbidden)
		}
	}
	other := f.suggest(ulli, 0, "Books")
	if err := f.svc.DeleteMessage(ctx, mona, other, messages[0].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a reply under another suggestion: %v, want %v", err, ErrNotFound)
	}
	if err := f.svc.DeleteMessage(ctx, mona, id, messages[2].ID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.DeleteMessage(ctx, mona, id, messages[2].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting twice: %v, want %v", err, ErrNotFound)
	}
	if got := f.list(root, false); got != "Books at the top by ulli (open); Factorio under Games by vera (open, 2 replies)" {
		t.Errorf("list = %q", got)
	}

	// The discussion stays small.
	f.exec(`WITH RECURSIVE n(i) AS (SELECT 3 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO category_suggestion_messages (suggestion_id, author_id, author_name, body, created_at) SELECT ?, 3, 'ulli', 'again', 1 FROM n`, MaxMessages, id)
	_, err = f.svc.Post(ctx, vera, id, "One more")
	if problems := fieldErrors(t, err); problems[BodyField] != "This discussion is full. An admin will decide soon." {
		t.Errorf("a reply to a full discussion: %v", problems)
	}
}

func TestOnlyAdminsDecide(t *testing.T) {
	f := newFixture(t)
	id := f.suggest(vera, games, "Factorio")
	for _, who := range []authz.Subject{visitor, vera, ulli, mona} {
		if _, err := f.svc.Accept(ctx, who, id, Input{ParentID: games, Name: "Factorio"}); !errors.Is(err, ErrForbidden) {
			t.Errorf("%d accepts: %v, want %v", who.UserID, err, ErrForbidden)
		}
		if err := f.svc.Decline(ctx, who, id, ""); !errors.Is(err, ErrForbidden) {
			t.Errorf("%d declines: %v, want %v", who.UserID, err, ErrForbidden)
		}
		if err := f.svc.Delete(ctx, who, id); !errors.Is(err, ErrForbidden) {
			t.Errorf("%d deletes: %v, want %v", who.UserID, err, ErrForbidden)
		}
		if n, err := f.svc.CountOpen(ctx, who); n != 0 || err != nil {
			t.Errorf("%d is told that %d wait (%v)", who.UserID, n, err)
		}
	}
	if got := f.list(vera, false); got != "Factorio under Games by vera (open)" || f.paths() != "games games/minecraft family" {
		t.Errorf("after refused attempts: %q, categories %q", got, f.paths())
	}
	if n, err := f.svc.CountOpen(ctx, root); n != 1 || err != nil {
		t.Errorf("the admin is told that %d wait (%v)", n, err)
	}
}

func TestAccepting(t *testing.T) {
	f := newFixture(t)
	id := f.suggest(vera, games, "Factorio")
	if _, err := f.svc.Post(ctx, ulli, id, "Yes."); err != nil {
		t.Fatal(err)
	}

	// The admin confirms name and place. What clashes is said for the
	// field they see, and nothing is created or closed.
	for name, c := range map[string]struct {
		in    Input
		field string
		want  string
	}{
		"no name":              {Input{ParentID: games}, NameField, "Enter a name."},
		"an existing name":     {Input{ParentID: games, Name: "Minecraft"}, NameField, "A category with this name already exists at this place."},
		"a place that is gone": {Input{ParentID: missing, Name: "Factorio"}, ParentField, "This category does not exist any more."},
	} {
		_, err := f.svc.Accept(ctx, root, id, c.in)
		if problems := fieldErrors(t, err); len(problems) != 1 || problems[c.field] != c.want {
			t.Errorf("%s: %v, want %s: %q", name, problems, c.field, c.want)
		}
	}
	if f.paths() != "games games/minecraft family" || f.list(root, false) != "Factorio under Games by vera (open, 1 replies)" {
		t.Fatalf("after refused forms: categories %q, list %q", f.paths(), f.list(root, false))
	}

	// Accepted with another spelling, at the place that was suggested.
	created, err := f.svc.Accept(ctx, root, id, Input{ParentID: games, Name: " Factorio  Blueprints "})
	if err != nil {
		t.Fatal(err)
	}
	if created.Name != "Factorio Blueprints" || created.Path != "games/factorio-blueprints" || created.Visibility != store.CategoryInherit {
		t.Errorf("created = %+v", created)
	}
	if f.paths() != "games games/minecraft games/factorio-blueprints family" {
		t.Errorf("categories = %q", f.paths())
	}
	got, messages, err := f.svc.Get(ctx, vera, id)
	if err != nil || got.Status != Accepted || got.CategoryURL != "/c/games/factorio-blueprints" || got.DeciderName != "root" || got.DecidedAt == 0 || got.Name != "Factorio" || len(messages) != 1 {
		t.Errorf("accepted suggestion = %+v, %d replies, %v", got, len(messages), err)
	}
	if f.list(vera, false) != "" || f.list(vera, true) != "Factorio under Games by vera (accepted, 1 replies)" {
		t.Errorf("lists: open %q, decided %q", f.list(vera, false), f.list(vera, true))
	}

	// Decided is decided: no second decision, no more replies.
	if _, err := f.svc.Accept(ctx, root, id, Input{Name: "Factorio"}); !errors.Is(err, ErrClosed) {
		t.Errorf("accepting twice: %v, want %v", err, ErrClosed)
	}
	if err := f.svc.Decline(ctx, root, id, ""); !errors.Is(err, ErrClosed) {
		t.Errorf("declining what was accepted: %v, want %v", err, ErrClosed)
	}
	if _, err := f.svc.Post(ctx, vera, id, "Thanks!"); !errors.Is(err, ErrClosed) {
		t.Errorf("a reply after the decision: %v, want %v", err, ErrClosed)
	}
	if f.paths() != "games games/minecraft games/factorio-blueprints family" {
		t.Errorf("categories after a second decision = %q", f.paths())
	}
	if _, err := f.svc.Accept(ctx, root, missing, Input{Name: "Ghost"}); !errors.Is(err, ErrNotFound) || strings.Contains(f.paths(), "ghost") {
		t.Errorf("accepting what does not exist: %v, want %v", err, ErrNotFound)
	}

	// At the top level; and the category may go again without the record.
	top := f.suggest(ulli, minecraft, "Books")
	made, err := f.svc.Accept(ctx, root, top, Input{Name: "Books"})
	if err != nil || made.Path != "books" || made.ParentID != nil {
		t.Fatalf("accepted at the top: %+v, %v", made, err)
	}
	if err := f.categories.Delete(ctx, made.ID); err != nil {
		t.Fatal(err)
	}
	if got, _, err := f.svc.Get(ctx, ulli, top); err != nil || got.Status != Accepted || got.CategoryURL != "" {
		t.Errorf("accepted, category deleted since: %+v, %v", got, err)
	}
}

func TestDecliningAndDeleting(t *testing.T) {
	f := newFixture(t)
	id := f.suggest(vera, 0, "Memes")
	if err := f.svc.Decline(ctx, root, id, strings.Repeat("n", NoteMaxLen+1)); fieldErrors(t, err)[NoteField] != "Use at most 300 characters." {
		t.Errorf("a long note: %v", err)
	}
	if err := f.svc.Decline(ctx, root, id, "  Too  broad;\n use Fun. "); err != nil {
		t.Fatal(err)
	}
	got, _, err := f.svc.Get(ctx, vera, id)
	if err != nil || got.Status != Declined || got.Note != "Too broad; use Fun." || got.DeciderName != "root" || got.CategoryURL != "" {
		t.Errorf("declined = %+v, %v", got, err)
	}
	if err := f.svc.Decline(ctx, root, id, ""); !errors.Is(err, ErrClosed) {
		t.Errorf("declining twice: %v, want %v", err, ErrClosed)
	}
	if err := f.svc.Decline(ctx, root, missing, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("declining what does not exist: %v, want %v", err, ErrNotFound)
	}
	if f.paths() != "games games/minecraft family" {
		t.Errorf("categories = %q", f.paths())
	}
	// The same name may be suggested again later.
	again := f.suggest(ulli, 0, "Memes")
	if _, err := f.svc.Post(ctx, vera, again, "Still want it."); err != nil {
		t.Fatal(err)
	}
	// The record shows the latest decision first.
	if err := f.svc.Decline(ctx, root, again, ""); err != nil {
		t.Fatal(err)
	}
	if got := f.list(mona, true); got != "Memes at the top by ulli (declined, 1 replies); Memes at the top by vera (declined)" {
		t.Errorf("decided = %q", got)
	}

	// Deleting takes the discussion along, decided or not.
	for _, target := range []int64{id, again} {
		if err := f.svc.Delete(ctx, root, target); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.svc.Delete(ctx, root, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting twice: %v, want %v", err, ErrNotFound)
	}
	var left int
	if err := f.db.QueryRow(`SELECT (SELECT COUNT(*) FROM category_suggestions) + (SELECT COUNT(*) FROM category_suggestion_messages)`).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d rows left (%v)", left, err)
	}
}

func TestSuggestionsOutliveTheirPeopleButNotTheirPlace(t *testing.T) {
	f := newFixture(t)
	farms := f.suggest(vera, minecraft, "Farms")
	books := f.suggest(vera, 0, "Books")
	if _, err := f.svc.Post(ctx, ulli, books, "Good idea."); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Decline(ctx, root, books, "Not now."); err != nil {
		t.Fatal(err)
	}
	// The accounts go: the record keeps the names.
	f.exec(`DELETE FROM users WHERE id IN (?, ?)`, vera.UserID, ulli.UserID)
	f.exec(`UPDATE users SET username = 'admin' WHERE id = ?`, root.UserID)
	got, messages, err := f.svc.Get(ctx, mona, books)
	if err != nil || got.AuthorID != 0 || got.AuthorName != "vera" || got.DeciderName != "root" || len(messages) != 1 || messages[0].AuthorID != 0 || messages[0].AuthorName != "ulli" {
		t.Errorf("after the accounts are gone: %+v, %+v, %v", got, messages, err)
	}
	// The category it was meant for goes: the suggestion has no place left.
	if err := f.categories.Delete(ctx, minecraft); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.svc.Get(ctx, root, farms); !errors.Is(err, ErrNotFound) {
		t.Errorf("a suggestion below a deleted category: %v, want %v", err, ErrNotFound)
	}
	if n, _ := f.svc.CountOpen(ctx, root); n != 0 {
		t.Errorf("%d suggestions wait", n)
	}
}
