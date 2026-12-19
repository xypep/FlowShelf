package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/collections"
	"github.com/xypep/flowshelf/internal/reports"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/suggestions"
)

// Review of phase 5: who may write what, and what hiding an entry means
// at every address the server has.

// communityState is everything the actions of phase 5 can change, as one
// text: two states are equal when nothing was written.
func communityState(t *testing.T, srv *Server) string {
	t.Helper()
	parts := []string{
		`SELECT COALESCE(group_concat(id || ':' || body, '|'), '') FROM (SELECT id, body FROM comments ORDER BY id)`,
		`SELECT COALESCE(group_concat(user_id || ':' || entry_id, '|'), '') FROM (SELECT user_id, entry_id FROM favorites ORDER BY user_id, entry_id)`,
		`SELECT COALESCE(group_concat(id || ':' || name || ':' || public, '|'), '') FROM (SELECT id, name, public FROM collections ORDER BY id)`,
		`SELECT COALESCE(group_concat(collection_id || ':' || entry_id, '|'), '') FROM (SELECT collection_id, entry_id FROM collection_entries ORDER BY collection_id, entry_id)`,
		`SELECT COALESCE(group_concat(id || ':' || status || ':' || COALESCE(resolution, '-'), '|'), '') FROM (SELECT id, status, resolution FROM reports ORDER BY id)`,
		`SELECT COALESCE(group_concat(id || ':' || status, '|'), '') FROM (SELECT id, status FROM category_suggestions ORDER BY id)`,
		`SELECT COALESCE(group_concat(id, '|'), '') FROM (SELECT id FROM category_suggestion_messages ORDER BY id)`,
		`SELECT COUNT(*) FROM categories`,
		`SELECT COALESCE(group_concat(id || ':' || title || ':' || (verified_at IS NOT NULL) || (pinned_at IS NOT NULL) || (hidden_at IS NOT NULL), '|'), '')
			FROM (SELECT id, title, verified_at, pinned_at, hidden_at FROM entries ORDER BY id)`,
		`SELECT COUNT(*) FROM entry_versions`,
	}
	var out []string
	for _, query := range parts {
		var part string
		if err := srv.db.QueryRow(query).Scan(&part); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		out = append(out, part)
	}
	return strings.Join(out, " # ")
}

// communityWrite is one writing action of phase 5 and who may do it.
type communityWrite struct {
	name string
	// target sets up something fresh to act on and returns the address
	// and the form; it runs before every single request.
	target func(t *testing.T, srv *Server, n int) (string, url.Values)
	// may says for each of pageCast whether the action goes through.
	may [6]bool
	// unseen marks a target that does not exist for those who may not
	// act on it: they get "not found" rather than "not allowed".
	unseen bool
}

// The cast of the review instance: entry 1 is ulli's, comment 1 the
// admin's, collection 1 ulli's, suggestion 1 vera's.
func communityWrites() []communityWrite {
	ctx := context.Background()
	everyMember := [6]bool{false, true, true, true, true, true}
	staff := [6]bool{false, false, false, false, true, true}
	adminOnly := [6]bool{false, false, false, false, false, true}
	ulliOnly := [6]bool{false, false, false, true, false, false}
	fixed := func(path string, form url.Values) func(*testing.T, *Server, int) (string, url.Values) {
		return func(*testing.T, *Server, int) (string, url.Values) { return path, form }
	}
	// olgasComment puts a new comment of olga's under the entry.
	olgasComment := func(t *testing.T, srv *Server) int64 {
		comment, err := srv.comments.Post(ctx, subjectOf(t, srv, "olga"), 1, "Does it work on 1.21?")
		if err != nil {
			t.Fatal(err)
		}
		return comment.ID
	}
	// verasSuggestion files a new suggestion of vera's; the earlier ones
	// of the test go first, a member may only have a few open.
	verasSuggestion := func(t *testing.T, srv *Server, n int) (int64, string) {
		sqlExec(t, srv, `DELETE FROM category_suggestions WHERE id > 1`)
		name := fmt.Sprintf("Idea %d", n)
		id, err := srv.suggestions.Create(ctx, subjectOf(t, srv, "vera"), suggestions.Input{ParentID: 1, Name: name, Reason: "Why not."})
		if err != nil {
			t.Fatal(err)
		}
		return id, name
	}
	ullisCollection := func(t *testing.T, srv *Server, n int, public bool) int64 {
		id, err := srv.collections.Create(ctx, subjectOf(t, srv, "ulli"), collections.Input{Name: fmt.Sprintf("Short-lived %d", n), Public: public})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	return []communityWrite{
		{name: "comment on an entry", target: fixed("/e/1/comments", url.Values{"body": {"Thanks!"}}), may: everyMember},
		{name: "rewrite olga's comment", target: func(t *testing.T, srv *Server, n int) (string, url.Values) {
			return fmt.Sprintf("/e/1/comments/%d", olgasComment(t, srv)), url.Values{"body": {fmt.Sprintf("Rewritten %d", n)}}
		}, may: [6]bool{false, false, true, false, false, false}},
		{name: "delete olga's comment", target: func(t *testing.T, srv *Server, _ int) (string, url.Values) {
			return fmt.Sprintf("/e/1/comments/%d/delete", olgasComment(t, srv)), url.Values{}
		}, may: [6]bool{false, false, true, false, true, true}},
		{name: "keep an entry as a favorite", target: fixed("/e/1/favorite", url.Values{"on": {"1"}}), may: everyMember},
		{name: "create a collection", target: func(_ *testing.T, _ *Server, n int) (string, url.Values) {
			return "/collections", url.Values{"name": {fmt.Sprintf("Shelf %d", n)}}
		}, may: everyMember},
		{name: "rename ulli's collection", target: func(_ *testing.T, _ *Server, n int) (string, url.Values) {
			return "/collections/1", url.Values{"name": {fmt.Sprintf("Farms %d", n)}, "public": {"1"}}
		}, may: ulliOnly},
		{name: "take an entry out of ulli's collection", target: func(t *testing.T, srv *Server, _ int) (string, url.Values) {
			sqlExec(t, srv, `INSERT OR IGNORE INTO collection_entries (collection_id, entry_id, added_at) VALUES (1, 1, 1)`)
			return "/collections/1/entries", url.Values{"entry": {"1"}, "in": {"0"}}
		}, may: ulliOnly},
		// A public collection can be removed by the moderators; a private
		// one exists for its owner alone.
		{name: "delete ulli's public collection", target: func(t *testing.T, srv *Server, n int) (string, url.Values) {
			return fmt.Sprintf("/collections/%d/delete", ullisCollection(t, srv, n, true)), url.Values{"confirm": {"yes"}}
		}, may: [6]bool{false, false, false, true, true, true}},
		{name: "delete ulli's private collection", target: func(t *testing.T, srv *Server, n int) (string, url.Values) {
			return fmt.Sprintf("/collections/%d/delete", ullisCollection(t, srv, n, false)), url.Values{"confirm": {"yes"}}
		}, may: ulliOnly, unseen: true},
		{name: "rename ulli's private collection", target: func(t *testing.T, srv *Server, n int) (string, url.Values) {
			return fmt.Sprintf("/collections/%d", ullisCollection(t, srv, n, false)), url.Values{"name": {fmt.Sprintf("Renamed %d", n)}}
		}, may: ulliOnly, unseen: true},
		{name: "verify an entry", target: func(t *testing.T, srv *Server, _ int) (string, url.Values) {
			sqlExec(t, srv, `UPDATE entries SET verified_at = NULL, verified_by = NULL`)
			return "/e/1/verify", url.Values{"on": {"1"}}
		}, may: staff},
		{name: "pin an entry", target: func(t *testing.T, srv *Server, _ int) (string, url.Values) {
			sqlExec(t, srv, `UPDATE entries SET pinned_at = NULL`)
			return "/e/1/pin", url.Values{"on": {"1"}}
		}, may: adminOnly},
		{name: "hide an entry", target: func(t *testing.T, srv *Server, _ int) (string, url.Values) {
			sqlExec(t, srv, `UPDATE entries SET hidden_at = NULL`)
			return "/e/1/hide", url.Values{"on": {"1"}}
		}, may: staff},
		// Nobody reports what they wrote themselves.
		{name: "report ulli's entry", target: func(t *testing.T, srv *Server, _ int) (string, url.Values) {
			sqlExec(t, srv, `UPDATE entries SET hidden_at = NULL`)
			return "/e/1/report", url.Values{reports.ReasonField: {string(reports.ReasonSpam)}}
		}, may: [6]bool{false, true, true, false, true, true}},
		{name: "report the admin's comment", target: fixed("/e/1/comments/1/report", url.Values{reports.ReasonField: {string(reports.ReasonOffensive)}}),
			may: [6]bool{false, true, true, true, true, false}},
		{name: "decide a report", target: func(t *testing.T, srv *Server, _ int) (string, url.Values) {
			sqlExec(t, srv, `DELETE FROM reports`)
			if err := srv.reports.File(ctx, subjectOf(t, srv, "vera"), reports.EntryTarget(1), reports.Input{Reason: string(reports.ReasonBroken)}); err != nil {
				t.Fatal(err)
			}
			return "/moderation/resolve", url.Values{"kind": {string(reports.KindEntry)}, "entry": {"1"}, "action": {string(reports.Dismiss)}}
		}, may: staff},
		{name: "suggest a category", target: func(_ *testing.T, _ *Server, n int) (string, url.Values) {
			return "/suggestions", url.Values{
				suggestions.NameField: {fmt.Sprintf("Wish %d", n)}, suggestions.ParentField: {"1"}, suggestions.ReasonField: {"For more."},
			}
		}, may: everyMember},
		{name: "reply to a suggestion", target: fixed("/suggestions/1/replies", url.Values{suggestions.BodyField: {"Good idea."}}), may: everyMember},
		// A reply cannot be taken back by its author: it is part of a record.
		{name: "delete vera's reply", target: func(t *testing.T, srv *Server, _ int) (string, url.Values) {
			id, err := srv.suggestions.Post(ctx, subjectOf(t, srv, "vera"), 1, "Me again.")
			if err != nil {
				t.Fatal(err)
			}
			return fmt.Sprintf("/suggestions/1/replies/%d/delete", id), url.Values{}
		}, may: staff},
		{name: "accept a suggestion", target: func(t *testing.T, srv *Server, n int) (string, url.Values) {
			id, name := verasSuggestion(t, srv, n)
			return fmt.Sprintf("/suggestions/%d/accept", id), url.Values{suggestions.NameField: {name}, suggestions.ParentField: {"1"}}
		}, may: adminOnly},
		{name: "decline a suggestion", target: func(t *testing.T, srv *Server, n int) (string, url.Values) {
			id, _ := verasSuggestion(t, srv, n)
			return fmt.Sprintf("/suggestions/%d/decline", id), url.Values{suggestions.NoteField: {"Too narrow."}}
		}, may: adminOnly},
		{name: "delete a suggestion", target: func(t *testing.T, srv *Server, n int) (string, url.Values) {
			id, _ := verasSuggestion(t, srv, n)
			return fmt.Sprintf("/suggestions/%d/delete", id), url.Values{}
		}, may: adminOnly},
	}
}

// Every writing action of phase 5, tried by every kind of account: who may
// not is refused and nothing changes; who may changes something.
func TestCommunityWritesByRole(t *testing.T) {
	srv, clients, _ := reviewInstance(t, false)
	n := 0
	for _, write := range communityWrites() {
		for i, name := range pageCast {
			n++
			path, form := write.target(t, srv, n)
			before := communityState(t, srv)
			rec := clients[name].post(path, form)
			after := communityState(t, srv)
			if write.may[i] {
				if rec.Code != http.StatusSeeOther || strings.HasPrefix(rec.Header().Get("Location"), "/login") {
					t.Errorf("%s as %s: %d to %q, want it done", write.name, name, rec.Code, rec.Header().Get("Location"))
				}
				if after == before {
					t.Errorf("%s as %s: answered %d but nothing changed", write.name, name, rec.Code)
				}
				continue
			}
			want := http.StatusForbidden
			if write.unseen {
				want = http.StatusNotFound
			}
			if name == "visitor" {
				want = http.StatusUnauthorized
			}
			if rec.Code != want {
				t.Errorf("%s as %s: %d, want %d", write.name, name, rec.Code, want)
			}
			if after != before {
				t.Errorf("%s as %s: refused with %d, but something changed:\n before %s\n after  %s", write.name, name, rec.Code, before, after)
			}
		}
	}
}

// The matrix above has to know every writing route that phase 5 added:
// a new one without a row fails here.
func TestCommunityWritesCoverTheirRoutes(t *testing.T) {
	srv, _, _ := reviewInstance(t, false)
	number := regexp.MustCompile(`\d+`)
	covered := map[string]bool{}
	n := 0
	for _, write := range communityWrites() {
		n++
		path, _ := write.target(t, srv, n)
		covered[number.ReplaceAllString(path, "1")] = true
	}
	community := regexp.MustCompile(`^/(e/1/(comments|favorite|verify|pin|hide|report)|collections|suggestions|moderation)`)
	for _, route := range writingRoutes(t, srv) {
		method, path, _ := strings.Cut(route, " ")
		if method != http.MethodPost || !community.MatchString(path) {
			continue
		}
		if !covered[path] {
			t.Errorf("%s has no row in communityWrites", route)
		}
	}
}

// hiddenFixture is a public entry with everything an entry can have, on an
// instance visitors may read.
type hiddenFixture struct {
	srv                                   *Server
	entry, file, picture, version, remark int64
	fileName                              string
	shelf                                 int64
}

func newHiddenFixture(t *testing.T) hiddenFixture {
	t.Helper()
	ctx := context.Background()
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	ulli := signedIn(t, srv, "ulli")
	form := entryForm(games, "Iron Farm", "publish")
	form.Set("visibility", "public")
	form.Set("tags", "ironworks")
	form.Set("anonymous_download_offered", "1")
	form.Set("anonymous_download", "1")
	form["upload"] = []string{finishedUpload(t, ulli, "farm.txt", "blocks")}
	form["image"] = []string{finishedPicture(t, ulli, "farm.jpg", jpegPicture(t, 64, 40, 1))}
	if rec := ulli.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create entry = %d %s", rec.Code, rec.Body.String())
	}
	f := hiddenFixture{srv: srv, entry: lastEntryID(t, srv)}
	addEntry(t, srv, "ulli", games, "Gold Farm", store.EntryPublic, true)
	if err := srv.db.QueryRow(`SELECT id, name, version_id FROM entry_files WHERE entry_id = ?`, f.entry).Scan(&f.file, &f.fileName, &f.version); err != nil {
		t.Fatal(err)
	}
	f.picture = pictureIDs(t, srv, f.entry)[0]
	vera := subjectOf(t, srv, "vera")
	comment, err := srv.comments.Post(ctx, vera, f.entry, "Works for me.")
	if err != nil {
		t.Fatal(err)
	}
	f.remark = comment.ID
	if err := srv.favorites.Set(ctx, vera, f.entry, true); err != nil {
		t.Fatal(err)
	}
	if f.shelf, err = srv.collections.Create(ctx, vera, collections.Input{Name: "Loot", Public: true}); err != nil {
		t.Fatal(err)
	}
	if err := srv.collections.SetEntry(ctx, vera, f.shelf, f.entry, true); err != nil {
		t.Fatal(err)
	}
	srv.background.Wait()
	return f
}

// address fills the parameters of a route below /e/{id} with the parts of
// the fixture, for the given entry.
func (f hiddenFixture) address(route string, entry int64) string {
	path := route
	switch {
	case strings.Contains(route, "/files/"):
		path = strings.NewReplacer("{file}", fmt.Sprint(f.file), "{name}", f.fileName).Replace(path)
	case strings.Contains(route, "/images/"):
		path = strings.NewReplacer("{image}", fmt.Sprint(f.picture), "{file}", "card-320.webp").Replace(path)
	}
	return strings.NewReplacer(
		"{id}", fmt.Sprint(entry), "{comment}", fmt.Sprint(f.remark), "{version}", fmt.Sprint(f.version),
	).Replace(path)
}

// entryRoutes lists the routes below /e/{id} as "METHOD pattern".
func entryRoutes(t *testing.T, srv *Server) []string {
	t.Helper()
	var found []string
	err := chi.Walk(srv.Handler().(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if strings.HasPrefix(route, "/e/{id}") {
			found = append(found, method+" "+route)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) < 20 {
		t.Fatalf("only %d routes of an entry found: the walk misses some", len(found))
	}
	return found
}

// Hiding is one rule in one place. This walks every address of an entry:
// to everybody but its owner and the moderators, a hidden entry answers
// exactly like one that never existed, and no request of theirs changes it.
func TestAHiddenEntryIsGoneAtEveryAddress(t *testing.T) {
	f := newHiddenFixture(t)
	srv := f.srv
	const missing = 987654
	others := map[string]*client{
		"visitor": newClient(t, srv.Handler()), "vera": signedIn(t, srv, "vera"), "olga": signedIn(t, srv, "olga"),
	}
	form := url.Values{
		"body": {"Hello"}, "on": {"1"}, "reason": {"spam"}, "confirm": {"yes"}, "title": {"Changed"},
		"label": {"v2"}, "action": {"publish"}, "category": {"1"}, "visibility": {"public"},
	}
	// ask sends the request of a route and reports status and target.
	ask := func(c *client, route string, entry int64) (int, string, string) {
		method, pattern, _ := strings.Cut(route, " ")
		path := f.address(pattern, entry)
		var rec interface {
			Result() *http.Response
		}
		var body string
		switch method {
		case http.MethodGet:
			r := c.get(path)
			rec, body = r, r.Body.String()
		case http.MethodHead:
			req, err := http.NewRequest(http.MethodHead, path, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.RequestURI = path
			r := c.do(req)
			rec, body = r, r.Body.String()
		default:
			r := c.post(path, form)
			rec, body = r, r.Body.String()
		}
		res := rec.Result()
		location := res.Header.Get("Location")
		for _, prefix := range []string{"/e/", "%2Fe%2F"} {
			location = strings.ReplaceAll(location, prefix+fmt.Sprint(entry), prefix+"N")
		}
		return res.StatusCode, location, body
	}
	routes := entryRoutes(t, srv)

	// While it is public the addresses are real: the test would prove
	// nothing if they answered 404 anyway.
	for _, route := range []string{"GET /e/{id}", "GET /e/{id}/files/{file}/{name}", "GET /e/{id}/images/{image}/{file}", "GET /e/{id}/report"} {
		who := "visitor"
		if strings.HasSuffix(route, "/report") {
			who = "olga"
		}
		if code, _, _ := ask(others[who], route, f.entry); code != http.StatusOK {
			t.Fatalf("before hiding, %s as %s = %d, want 200", route, who, code)
		}
	}

	mona := signedIn(t, srv, "mona")
	if rec := mona.post(fmt.Sprintf("/e/%d/hide", f.entry), url.Values{"on": {"1"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("hide = %d", rec.Code)
	}
	hidden := communityState(t, srv)
	for name, c := range others {
		for _, route := range routes {
			code, location, body := ask(c, route, f.entry)
			wantCode, wantLocation, _ := ask(c, route, missing)
			if code != wantCode || location != wantLocation {
				t.Errorf("%s, %s: %d %q, an entry that does not exist gives %d %q", name, route, code, location, wantCode, wantLocation)
			}
			if code == http.StatusOK || (code >= 300 && code < 400 && !strings.HasPrefix(location, "/login")) {
				t.Errorf("%s, %s: answered %d %q for a hidden entry", name, route, code, location)
			}
			for _, leak := range []string{"Iron Farm", "blocks", "Works for me.", "ironworks"} {
				if strings.Contains(body, leak) {
					t.Errorf("%s, %s: the answer contains %q", name, route, leak)
				}
			}
		}
	}
	if after := communityState(t, srv); after != hidden {
		t.Errorf("requests of others changed a hidden entry:\n before %s\n after  %s", hidden, after)
	}
	var title string
	var versions, files int
	if err := srv.db.QueryRow(`SELECT title, (SELECT COUNT(*) FROM entry_versions WHERE entry_id = e.id), (SELECT COUNT(*) FROM entry_files WHERE entry_id = e.id)
		FROM entries e WHERE id = ?`, f.entry).Scan(&title, &versions, &files); err != nil || title != "Iron Farm" || versions != 1 || files != 1 {
		t.Errorf("the hidden entry is now %q with %d versions and %d files (%v)", title, versions, files, err)
	}

	// No list, search or suggestion names it any more.
	entryLink := fmt.Sprintf(`"/e/%d"`, f.entry)
	lists := map[string][]string{
		"visitor": {"/", "/c/games", "/search?q=iron", "/u/ulli", fmt.Sprintf("/collections/%d", f.shelf)},
		"vera":    {"/", "/c/games", "/search?q=farm", "/u/ulli", "/favorites", "/collections", fmt.Sprintf("/collections/%d", f.shelf), "/library"},
		"olga":    {"/", "/c/games", "/search?q=iron", "/tags/suggest?q=iron", "/entries/new", fmt.Sprintf("/e/%d", f.entry+1)},
	}
	for name, paths := range lists {
		for _, path := range paths {
			rec := others[name].get(path)
			if rec.Code != http.StatusOK {
				t.Errorf("%s, %s = %d", name, path, rec.Code)
			}
			body := rec.Body.String()
			for _, leak := range []string{"Iron Farm", entryLink, "ironworks</", `value="ironworks"`} {
				if strings.Contains(body, leak) {
					t.Errorf("%s, %s: the page contains %q", name, path, leak)
				}
			}
		}
	}
	// Asking for it by its tag finds nothing, like a tag nobody uses.
	for _, path := range []string{"/c/games?tag=ironworks", "/search?q=ironworks"} {
		if got := cardTitles(others["visitor"].get(path).Body.String()); got != "" {
			t.Errorf("visitor, %s shows %q", path, got)
		}
	}
	for i := 0; i < 10; i++ {
		if location := others["vera"].get("/random?in=games").Header().Get("Location"); location != fmt.Sprintf("/e/%d", f.entry+1) {
			t.Fatalf("random entry leads to %q, want the one entry that is left", location)
		}
	}
	if got := cardTitles(others["vera"].get("/favorites").Body.String()); got != "" {
		t.Errorf("vera's favorites show %q", got)
	}

	// Owner and moderators still have it, with the reason on the page.
	for _, name := range []string{"ulli", "mona", adminName} {
		rec := signedIn(t, srv, name).get(fmt.Sprintf("/e/%d", f.entry))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Hidden by a moderator") {
			t.Errorf("%s: page of the hidden entry = %d, want it with the notice", name, rec.Code)
		}
	}
	// Restored, it is back for everybody, favorites and collections included.
	if rec := mona.post(fmt.Sprintf("/e/%d/hide", f.entry), url.Values{"on": {"0"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("restore = %d", rec.Code)
	}
	if code, _, _ := ask(others["visitor"], "GET /e/{id}", f.entry); code != http.StatusOK {
		t.Errorf("restored entry for a visitor = %d", code)
	}
	if got := cardTitles(others["vera"].get("/favorites").Body.String()); got != "Iron Farm" {
		t.Errorf("vera's favorites after restoring = %q", got)
	}
}

// Replies to a suggestion draw on the same budget as comments: a member
// cannot flood a discussion, whichever kind it is.
func TestSuggestionRepliesAreRateLimited(t *testing.T) {
	srv, clients, _ := reviewInstance(t, false)
	vera := clients["vera"]
	stored := func() (n int) {
		t.Helper()
		if err := srv.db.QueryRow(`SELECT COUNT(*) FROM category_suggestion_messages`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for i := 1; i <= 7; i++ {
		if rec := vera.post("/suggestions/1/replies", url.Values{suggestions.BodyField: {fmt.Sprintf("Reply %d", i)}}); rec.Code != http.StatusSeeOther {
			t.Fatalf("reply %d: status %d", i, rec.Code)
		}
	}
	for i := 1; i <= 3; i++ {
		if rec := vera.post("/e/1/comments", url.Values{"body": {fmt.Sprintf("Comment %d", i)}}); rec.Code != http.StatusSeeOther {
			t.Fatalf("comment %d: status %d", i, rec.Code)
		}
	}
	rec := vera.post("/suggestions/1/replies", url.Values{suggestions.BodyField: {"One too many"}})
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("eleventh write: status %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	rec = vera.post("/suggestions/1/replies", url.Values{suggestions.BodyField: {"Still too many"}}, htmx...)
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), `class="toast toast-danger"`) {
		t.Errorf("with HTMX: status %d, %s", rec.Code, rec.Body.String())
	}
	if got := stored(); got != 7 {
		t.Errorf("%d replies stored, want 7", got)
	}
	// Everybody has a budget of their own; reading and suggesting are not part of it.
	if rec := clients["olga"].post("/suggestions/1/replies", url.Values{suggestions.BodyField: {"Mine"}}); rec.Code != http.StatusSeeOther {
		t.Errorf("another member: status %d", rec.Code)
	}
	if rec := vera.get("/suggestions/1"); rec.Code != http.StatusOK {
		t.Errorf("reading beyond the limit: status %d", rec.Code)
	}
	if rec := vera.post("/suggestions", url.Values{
		suggestions.NameField: {"Satisfactory"}, suggestions.ParentField: {"1"}, suggestions.ReasonField: {"For factories."},
	}); rec.Code != http.StatusSeeOther {
		t.Errorf("suggesting beyond the limit: status %d", rec.Code)
	}
}
