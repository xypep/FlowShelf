package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/comments"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/web/templates"
)

var htmx = []string{"HX-Request", "true"}

// thread is the fixture of the comment tests: a public instance with the
// usual accounts, each signed in once, and one published entry by ulli.
type thread struct {
	t       *testing.T
	srv     *Server
	entry   int64
	clients map[string]*client
}

func newThread(t *testing.T) *thread {
	t.Helper()
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	th := &thread{t: t, srv: srv, clients: map[string]*client{"": newClient(t, srv.Handler())}}
	th.entry = addEntry(t, srv, "ulli", games, "Iron Farm", store.EntryPublic, true)
	for _, name := range []string{"vera", "olga", "ulli", "mona", adminName} {
		th.clients[name] = signedIn(t, srv, name)
	}
	return th
}

// as returns the client of an account; "" is a visitor without one.
func (th *thread) as(name string) *client { return th.clients[name] }

// say stores a comment through the service and returns its number.
func (th *thread) say(name, body string) int64 {
	th.t.Helper()
	c, err := th.srv.comments.Post(context.Background(), subjectOf(th.t, th.srv, name), th.entry, body)
	if err != nil {
		th.t.Fatalf("comment by %s: %v", name, err)
	}
	return c.ID
}

func (th *thread) url(parts ...any) string {
	target := entryURL(th.entry, "comments")
	for _, part := range parts {
		target += "/" + fmt.Sprint(part)
	}
	return target
}

func (th *thread) page(name string) string {
	th.t.Helper()
	rec := th.as(name).get(entryURL(th.entry, ""))
	if rec.Code != http.StatusOK {
		th.t.Fatalf("entry page as %q: status %d", name, rec.Code)
	}
	return rec.Body.String()
}

// stored lists the texts of all comments of the entry, oldest first.
func (th *thread) stored() []string {
	th.t.Helper()
	rows, err := th.srv.db.Query(`SELECT body FROM comments WHERE entry_id = ? ORDER BY id`, th.entry)
	if err != nil {
		th.t.Fatal(err)
	}
	defer rows.Close()
	texts := []string{}
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			th.t.Fatal(err)
		}
		texts = append(texts, body)
	}
	return texts
}

// A comment ends where its main column does. What was typed cannot fake
// that: a <div> is never markup inside a comment.
var commentItem = regexp.MustCompile(`(?s)<li class="comment" id="comment-(\d+)">(.*?)</div></li>`)

// commentsIn returns the comments of a page by number.
func commentsIn(body string) map[int64]string {
	found := map[int64]string{}
	for _, m := range commentItem.FindAllStringSubmatch(body, -1) {
		id, _ := strconv.ParseInt(m[1], 10, 64)
		found[id] = m[2]
	}
	return found
}

// sectionOf cuts the comments section out of a page.
func sectionOf(t *testing.T, body string) string {
	t.Helper()
	start := strings.Index(body, `<section class="panel comments" id="comments"`)
	if start < 0 {
		t.Fatalf("page has no comments section")
	}
	end := strings.Index(body[start:], "</section>")
	return body[start : start+end]
}

func TestEntryPageShowsTheThread(t *testing.T) {
	th := newThread(t)
	empty := sectionOf(t, th.page("vera"))
	for _, want := range []string{
		`Comments <span class="count" id="comment-count">0</span>`,
		`<p class="comments-none muted" id="comments-none">No comments yet. Be the first to say how it worked for you.</p>`,
		`<form class="comment-form comment-new" id="comment-form" method="post" action="` + th.url() + `"`,
		`name="csrf_token"`, `<label class="label" for="comment-body">Add a comment</label>`,
		`<textarea class="textarea textarea-sm" id="comment-body" name="body" rows="3" maxlength="2000" required`,
		`<button class="btn btn-primary" id="comment-submit" type="submit">Post comment</button>`,
	} {
		if !strings.Contains(empty, want) {
			t.Errorf("empty thread lacks %q", want)
		}
	}
	if len(commentsIn(empty)) != 0 {
		t.Error("empty thread lists comments")
	}

	first := th.say("vera", "Works **well** on 1.21.\n\n- no backups\n- fast")
	second := th.say("ulli", "Glad to hear, see https://example.com/notes")
	section := sectionOf(t, th.page("olga"))
	if !strings.Contains(section, `<span class="count" id="comment-count">2</span>`) {
		t.Error("count is not 2")
	}
	if !strings.Contains(section, `id="comments-none" hidden>`) {
		t.Error("the note about an empty thread is still shown")
	}
	found := commentsIn(section)
	if len(found) != 2 {
		t.Fatalf("%d comments shown, want 2", len(found))
	}
	for _, want := range []string{
		`<span class="avatar avatar-sm" aria-hidden="true">V</span>`,
		`<a class="comment-author" href="/u/vera">vera</a>`, `>just now</time>`,
		`<p>Works <strong>well</strong> on 1.21.</p>`, "<li>no backups</li>",
	} {
		if !strings.Contains(found[first], want) {
			t.Errorf("first comment lacks %q in %s", want, found[first])
		}
	}
	if !strings.Contains(found[second], `<a href="https://example.com/notes" rel="nofollow noreferrer noopener" target="_blank">https://example.com/notes</a>`) {
		t.Errorf("link in the second comment: %s", found[second])
	}
	// In the order they were written.
	if strings.Index(section, "comment-"+strconv.FormatInt(first, 10)) > strings.Index(section, "comment-"+strconv.FormatInt(second, 10)) {
		t.Error("the newer comment comes first")
	}
}

// Each reader gets exactly the controls that work for them.
func TestCommentControlsFollowTheRights(t *testing.T) {
	th := newThread(t)
	byVera := th.say("vera", "mine")
	edit := `href="` + th.url(byVera, "edit") + `"`
	remove := `action="` + th.url(byVera, "delete") + `"`
	cases := []struct {
		who          string
		edit, remove bool
	}{
		{"vera", true, true},     // the author
		{"olga", false, false},   // another member
		{"ulli", false, false},   // the owner of the entry
		{"mona", false, true},    // moderators remove, nobody rewrites
		{adminName, false, true}, //
		{"", false, false},       // a visitor
	}
	for _, c := range cases {
		item := commentsIn(th.page(c.who))[byVera]
		if item == "" {
			t.Fatalf("%q does not see the comment", c.who)
		}
		if got := strings.Contains(item, edit); got != c.edit {
			t.Errorf("%q: edit link shown = %v, want %v", c.who, got, c.edit)
		}
		if got := strings.Contains(item, remove); got != c.remove {
			t.Errorf("%q: delete form shown = %v, want %v", c.who, got, c.remove)
		}
		if c.remove && (!strings.Contains(item, `name="csrf_token"`) || !strings.Contains(item, `<button class="btn btn-danger btn-sm" type="submit">Delete comment</button>`)) {
			t.Errorf("%q: delete form is incomplete: %s", c.who, item)
		}
	}
}

func TestPostingAComment(t *testing.T) {
	th := newThread(t)
	rec := th.as("vera").post(th.url(), url.Values{"body": {"  First!  "}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status %d, want 303", rec.Code)
	}
	if got := th.stored(); len(got) != 1 || got[0] != "First!" {
		t.Fatalf("stored = %q", got)
	}
	var id int64
	for id = range commentsIn(th.page("vera")) {
	}
	if want := fmt.Sprintf("%s#comment-%d", entryURL(th.entry, ""), id); rec.Header().Get("Location") != want {
		t.Errorf("redirect to %q, want %q", rec.Header().Get("Location"), want)
	}
	// The address of the comment leads there as well.
	if rec := th.as("").get(th.url(id)); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != fmt.Sprintf("%s#comment-%d", entryURL(th.entry, ""), id) {
		t.Errorf("comment address: status %d to %q", rec.Code, rec.Header().Get("Location"))
	}
}

// With HTMX the answer is the new comment for the end of the list, plus
// what it makes out of date: the count, the note, and an empty form.
func TestPostingACommentWithHTMX(t *testing.T) {
	th := newThread(t)
	th.say("ulli", "earlier")
	rec := th.as("vera").post(th.url(), url.Values{"body": {"Second *one*"}}, htmx...)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "<html") || strings.Contains(body, "<nav") || strings.Contains(body, "earlier") {
		t.Fatalf("answer is more than the new comment: %s", body)
	}
	items := commentsIn(body)
	if len(items) != 1 || !strings.HasPrefix(strings.TrimSpace(body), `<li class="comment" id="comment-`) {
		t.Fatalf("answer does not start with exactly the new comment: %s", body)
	}
	for _, item := range items {
		if !strings.Contains(item, "<p>Second <em>one</em></p>") || !strings.Contains(item, `href="/u/vera"`) {
			t.Errorf("new comment: %s", item)
		}
	}
	for _, want := range []string{
		`<span class="count" id="comment-count" hx-swap-oob="true">2</span>`,
		`id="comments-none" hidden hx-swap-oob="true"`,
		`<form class="comment-form comment-new" id="comment-form" method="post" action="` + th.url() + `" hx-post="` + th.url() + `" hx-target="#comment-list" hx-swap="beforeend" hx-disabled-elt="find button" hx-swap-oob="true">`,
		`name="body" rows="3" maxlength="2000" required aria-describedby="comment-body-hint"></textarea>`,
		// The keyboard focus goes back to the button that was pressed.
		`<button class="btn btn-primary" id="comment-submit" type="submit" autofocus>Post comment</button>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %q", want)
		}
	}
	// The form on the page asks for exactly this kind of answer.
	form := sectionOf(t, th.page("vera"))
	if !strings.Contains(form, `hx-post="`+th.url()+`" hx-target="#comment-list" hx-swap="beforeend" hx-disabled-elt="find button">`) || !strings.Contains(form, `<ol class="comment-list" id="comment-list" aria-live="polite" aria-relevant="additions">`) {
		t.Error("form and list on the page do not match the answer")
	}
}

func TestCommentingNeedsAnAccount(t *testing.T) {
	th := newThread(t)
	th.say("vera", "hello")
	// A visitor reads, and is shown the way to an account instead of a form.
	section := sectionOf(t, th.page(""))
	if len(commentsIn(section)) != 1 {
		t.Error("visitor does not see the comment")
	}
	if strings.Contains(section, "<form") || strings.Contains(section, "<textarea") {
		t.Error("visitor gets a form")
	}
	if want := `<a class="btn btn-secondary" href="/login?next=` + url.QueryEscape(entryURL(th.entry, "")) + `">Sign in to comment</a>`; !strings.Contains(section, want) {
		t.Errorf("visitor is not offered to sign in: %s", section)
	}
	if rec := th.as("").post(th.url(), url.Values{"body": {"spam"}}); rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Sign in required") {
		t.Errorf("visitor posting: status %d, want 401 with the request to sign in", rec.Code)
	}
	if rec := th.as("").post(th.url(), url.Values{"body": {"spam"}}, htmx...); rec.Code != http.StatusUnauthorized || rec.Header().Get("HX-Redirect") != "/login" {
		t.Errorf("visitor posting with HTMX: status %d, HX-Redirect %q", rec.Code, rec.Header().Get("HX-Redirect"))
	}
	// On a private instance there is nothing to read without an account either.
	private := newTestServer(t)
	cast(t, private)
	entry := addEntry(t, private, "ulli", addCategory(t, private, 0, "Games", store.CategoryInherit), "Iron Farm", store.EntryPublic, true)
	visitor := newClient(t, private.Handler())
	if rec := visitor.get(entryURL(entry, "comments/1")); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("private instance: status %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if got := th.stored(); len(got) != 1 {
		t.Errorf("stored = %q", got)
	}
}

func TestCommentWritesNeedTheCSRFToken(t *testing.T) {
	th := newThread(t)
	id := th.say("vera", "original")
	vera := th.as("vera")
	for _, target := range []string{th.url(), th.url(id), th.url(id, "delete")} {
		if rec := vera.postRaw(target, url.Values{"body": {"forged"}}); rec.Code != http.StatusForbidden {
			t.Errorf("POST %s without token: status %d, want 403", target, rec.Code)
		}
		if rec := vera.postRaw(target, url.Values{"body": {"forged"}, csrfField: {"wrong"}}); rec.Code != http.StatusForbidden {
			t.Errorf("POST %s with a wrong token: status %d, want 403", target, rec.Code)
		}
	}
	if got := th.stored(); len(got) != 1 || got[0] != "original" {
		t.Errorf("stored = %q", got)
	}
}

// Whoever may not open the entry gets "not found" from every address of
// its comments; a draft has a thread nobody can add to.
func TestCommentsFollowTheEntry(t *testing.T) {
	th := newThread(t)
	games := addCategory(t, th.srv, 0, "Private things", store.CategoryInherit)
	hidden := addEntry(t, th.srv, "ulli", games, "Secret Base", store.EntryPrivate, true)
	note, err := th.srv.comments.Post(context.Background(), subjectOf(t, th.srv, "ulli"), hidden, "note to self")
	if err != nil {
		t.Fatal(err)
	}
	base := entryURL(hidden, "comments")
	one := base + "/" + strconv.FormatInt(note.ID, 10)
	for _, who := range []string{"vera", "olga"} {
		c := th.as(who)
		for _, target := range []string{one, one + "/edit"} {
			if rec := c.get(target); rec.Code != http.StatusNotFound {
				t.Errorf("%s GET %s: status %d, want 404", who, target, rec.Code)
			}
		}
		for _, target := range []string{base, one, one + "/delete"} {
			rec := c.post(target, url.Values{"body": {"let me in"}})
			if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "note to self") {
				t.Errorf("%s POST %s: status %d, want 404", who, target, rec.Code)
			}
		}
	}
	// Staff sees it and may remove it, but not rewrite it.
	if rec := th.as("mona").get(one); rec.Code != http.StatusSeeOther {
		t.Errorf("moderator: status %d", rec.Code)
	}
	var texts int
	_ = th.srv.db.QueryRow(`SELECT COUNT(*) FROM comments WHERE entry_id = ? AND body = 'note to self'`, hidden).Scan(&texts)
	if texts != 1 {
		t.Errorf("the hidden comment was changed or removed")
	}

	draft := addEntry(t, th.srv, "ulli", games, "Sketch", store.EntryPublic, false)
	page := th.as("ulli").get(entryURL(draft, "")).Body.String()
	section := sectionOf(t, page)
	if !strings.Contains(section, "Comments open once the entry is published.") || strings.Contains(section, "<form") {
		t.Errorf("draft: %s", section)
	}
	if rec := th.as("ulli").post(entryURL(draft, "comments"), url.Values{"body": {"note"}}); rec.Code != http.StatusForbidden {
		t.Errorf("comment on a draft: status %d, want 403", rec.Code)
	}
}

func TestRefusedCommentKeepsWhatWasTyped(t *testing.T) {
	th := newThread(t)
	vera := th.as("vera")
	long := strings.Repeat("x", comments.BodyMaxLen+1)
	for name, c := range map[string]struct{ body, message string }{
		"empty":    {"   ", "Write something before you post."},
		"too long": {long, "Keep it to 2000 characters; this has 2001."},
	} {
		rec := vera.post(th.url(), url.Values{"body": {c.body}})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: status %d, want 422", name, rec.Code)
		}
		section := sectionOf(t, rec.Body.String())
		if !strings.Contains(rec.Body.String(), "<h1>Iron Farm</h1>") {
			t.Errorf("%s: answer is not the entry page", name)
		}
		if !strings.Contains(section, `<span class="field-error" id="comment-body-error">`+c.message+`</span>`) ||
			!strings.Contains(section, `aria-invalid="true" aria-describedby="comment-body-hint comment-body-error">`+c.body+`</textarea>`) {
			t.Errorf("%s: form does not show the problem with the text typed: %s", name, section[max(0, len(section)-900):])
		}
		// With HTMX only the form is replaced, and nothing joins the list.
		rec = vera.post(th.url(), url.Values{"body": {c.body}}, htmx...)
		fragment := rec.Body.String()
		if rec.Code != http.StatusUnprocessableEntity || !strings.HasPrefix(strings.TrimSpace(fragment), `<form class="comment-form comment-new has-error" id="comment-form"`) ||
			!strings.Contains(fragment, `hx-swap-oob="true"`) || !strings.Contains(fragment, c.message) || strings.Contains(fragment, "<li") ||
			!strings.Contains(fragment, ` required autofocus aria-invalid="true"`) {
			t.Errorf("%s with HTMX: status %d, %s", name, rec.Code, fragment[:min(len(fragment), 400)])
		}
	}
	if got := th.stored(); len(got) != 0 {
		t.Errorf("stored = %q", got)
	}
	// A refused comment does not count as a visit of the entry.
	var views int
	_ = th.srv.db.QueryRow(`SELECT views FROM entries WHERE id = ?`, th.entry).Scan(&views)
	if views != 0 {
		t.Errorf("views = %d", views)
	}
}

// A comment is typed by anyone with an account and read by everybody.
func TestCommentsNeverRunWhatWasTyped(t *testing.T) {
	th := newThread(t)
	attack := `<script>alert(1)</script> <img src=x onerror=alert(2)> [x](javascript:alert(3)) ` +
		`![t](https://evil.example/t.gif) <a href="https://evil.example" onclick="alert(4)">y</a> </li></ol></section><h1>gone</h1>`
	id := th.say("vera", attack)
	check := func(where, body string) {
		t.Helper()
		item := commentsIn(body)[id]
		if item == "" {
			t.Fatalf("%s: comment not found", where)
		}
		for _, bad := range []string{"<script", "<img", "onerror=alert(2)>", "javascript:", `src="https://evil`, " onclick=", "<h1>gone"} {
			if strings.Contains(stripText(item), bad) {
				t.Errorf("%s: comment contains %q: %s", where, bad, item)
			}
		}
		if !strings.Contains(item, "&lt;script&gt;alert(1)&lt;/script&gt;") {
			t.Errorf("%s: what was typed is not shown as text: %s", where, item)
		}
	}
	check("entry page", th.page(""))
	check("comment alone", th.as("vera").get(th.url(id), htmx...).Body.String())
	// The form that changes it holds the text as typed, escaped.
	form := th.as("vera").get(th.url(id, "edit")).Body.String()
	if strings.Contains(form, "<script>alert(1)") || !strings.Contains(form, "&lt;script&gt;alert(1)&lt;/script&gt; &lt;img src=x") {
		t.Error("edit form does not escape the text")
	}
	// The same through the form, in the answer to HTMX.
	rec := th.as("olga").post(th.url(), url.Values{"body": {attack}}, htmx...)
	if strings.Contains(stripText(rec.Body.String()), "<script") || strings.Contains(stripText(rec.Body.String()), "<img") {
		t.Errorf("answer to HTMX carries markup that was typed: %s", rec.Body.String())
	}
}

// stripText keeps only the markup of a page: what stands between tags is
// text and may contain anything.
func stripText(html string) string {
	var b strings.Builder
	inTag := false
	for _, r := range html {
		switch {
		case r == '<':
			inTag = true
			b.WriteRune(r)
		case r == '>':
			inTag = false
			b.WriteRune(r)
		case inTag:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func TestEditingAComment(t *testing.T) {
	th := newThread(t)
	id := th.say("vera", "frist *post*")
	vera := th.as("vera")
	// The form: a page of its own, holding the text as typed.
	rec := vera.get(th.url(id, "edit"))
	page := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("edit page: status %d", rec.Code)
	}
	for _, want := range []string{
		"<h1>Edit comment</h1>", `<a href="` + entryURL(th.entry, "") + `">Iron Farm</a>`,
		`<form class="comment-form" method="post" action="` + th.url(id) + `"`, `name="csrf_token"`,
		`>frist *post*</textarea>`, `<button class="btn btn-primary" type="submit">Save comment</button>`,
		`<a class="btn btn-ghost" href="` + th.url(id) + `"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("edit page lacks %q", want)
		}
	}
	if rec.Header().Get("X-Robots-Tag") == "" {
		t.Error("edit page may be indexed")
	}
	// With HTMX the form comes alone, to take the place of the comment.
	fragment := vera.get(th.url(id, "edit"), htmx...).Body.String()
	if !strings.HasPrefix(strings.TrimSpace(fragment), fmt.Sprintf(`<li class="comment" id="comment-%d">`, id)) || strings.Contains(fragment, "<html") || !strings.Contains(fragment, "frist *post*</textarea>") {
		t.Errorf("edit form for HTMX: %s", fragment)
	}

	// Nobody else rewrites a comment, whatever their role.
	for _, who := range []string{"olga", "ulli", "mona", adminName} {
		if rec := th.as(who).get(th.url(id, "edit")); rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "<textarea") {
			t.Errorf("%s opens the form: status %d", who, rec.Code)
		}
		if rec := th.as(who).post(th.url(id), url.Values{"body": {"hijacked"}}); rec.Code != http.StatusForbidden {
			t.Errorf("%s saves: status %d", who, rec.Code)
		}
	}
	if rec := th.as("").get(th.url(id, "edit")); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("visitor opens the form: status %d", rec.Code)
	}
	if got := th.stored(); got[0] != "frist *post*" {
		t.Fatalf("stored = %q", got)
	}

	// A refused text comes back with the problem, on the page and for HTMX.
	rec = vera.post(th.url(id), url.Values{"body": {" "}})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "<h1>Edit comment</h1>") || !strings.Contains(rec.Body.String(), "Write something before you post.") {
		t.Errorf("empty text: status %d", rec.Code)
	}
	rec = vera.post(th.url(id), url.Values{"body": {" "}}, htmx...)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Write something before you post.") || strings.Contains(rec.Body.String(), "<html") {
		t.Errorf("empty text with HTMX: status %d", rec.Code)
	}

	// Saving: back to the comment, which says that it was changed.
	rec = vera.post(th.url(id), url.Values{"body": {"first *post*"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != fmt.Sprintf("%s#comment-%d", entryURL(th.entry, ""), id) {
		t.Fatalf("save: status %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	item := commentsIn(th.page("olga"))[id]
	if !strings.Contains(item, "<p>first <em>post</em></p>") || !strings.Contains(item, "· edited</span>") {
		t.Errorf("edited comment: %s", item)
	}
	// With HTMX the answer is the comment as it now reads.
	rec = vera.post(th.url(id), url.Values{"body": {"first post, really"}}, htmx...)
	fragment = rec.Body.String()
	if rec.Code != http.StatusOK || len(commentsIn(fragment)) != 1 || !strings.Contains(fragment, "<p>first post, really</p>") || strings.Contains(fragment, "<textarea") || strings.Contains(fragment, "<html") {
		t.Errorf("save with HTMX: status %d, %s", rec.Code, fragment)
	}
	// It takes over the keyboard focus from the form that is gone; a page
	// that is loaded as a whole never moves the focus into the thread.
	if !strings.Contains(fragment, `hx-push-url="false" autofocus>Edit`) {
		t.Errorf("the saved comment does not take the focus: %s", fragment)
	}
	if strings.Contains(sectionOf(t, th.page("vera")), "autofocus") {
		t.Error("the entry page moves the focus into the thread")
	}
	// Cancel with HTMX: the comment itself, unchanged.
	fragment = vera.get(th.url(id), htmx...).Body.String()
	if len(commentsIn(fragment)) != 1 || !strings.Contains(fragment, "<p>first post, really</p>") || strings.Contains(fragment, "<html") {
		t.Errorf("comment for HTMX: %s", fragment)
	}
}

func TestDeletingAComment(t *testing.T) {
	th := newThread(t)
	one, two, three := th.say("vera", "one"), th.say("vera", "two"), th.say("olga", "three")
	// Not another member, not the owner of the entry, not a visitor.
	for _, who := range []string{"olga", "ulli"} {
		if rec := th.as(who).post(th.url(one, "delete"), nil); rec.Code != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", who, rec.Code)
		}
	}
	if rec := th.as("").post(th.url(one, "delete"), nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("visitor: status %d, want 401", rec.Code)
	}
	if got := th.stored(); len(got) != 3 {
		t.Fatalf("stored = %q", got)
	}
	// The author: back to the thread, with a word that it worked.
	rec := th.as("vera").post(th.url(one, "delete"), nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != entryURL(th.entry, "")+"#comments" {
		t.Fatalf("author: status %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	page := th.page("vera")
	if !strings.Contains(page, `<div class="toast" role="status"><p>Comment deleted.</p></div>`) {
		t.Error("no confirmation after deleting")
	}
	if found := commentsIn(page); len(found) != 2 || found[one] != "" {
		t.Errorf("thread after deleting: %d comments", len(found))
	}
	// A moderator removes what others wrote; with HTMX the answer is the
	// thread as it is now and the confirmation.
	rec = th.as("mona").post(th.url(three, "delete"), nil, htmx...)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || strings.Contains(body, "<html") {
		t.Fatalf("moderator with HTMX: status %d", rec.Code)
	}
	if !strings.HasPrefix(strings.TrimSpace(body), `<section class="panel comments" id="comments"`) ||
		!strings.Contains(body, `<span class="count" id="comment-count">1</span>`) ||
		!strings.Contains(body, `<div hx-swap-oob="beforeend:#toasts"><div class="toast" role="status"><p>Comment deleted.</p></div></div>`) {
		t.Errorf("answer to HTMX: %s", body)
	}
	if found := commentsIn(body); len(found) != 1 || found[two] == "" {
		t.Errorf("thread in the answer: %d comments", len(found))
	}
	if rec.Header().Get("Set-Cookie") != "" && strings.Contains(rec.Header().Get("Set-Cookie"), flashCookie) {
		t.Error("the confirmation would show up a second time on the next page")
	}
	// Gone is gone.
	if rec := th.as("mona").post(th.url(three, "delete"), nil); rec.Code != http.StatusNotFound {
		t.Errorf("deleting twice: status %d", rec.Code)
	}
	if got := th.stored(); len(got) != 1 || got[0] != "two" {
		t.Errorf("stored = %q", got)
	}
}

// Ten comments a minute per member (D-9); changing one counts as well.
func TestCommentsAreRateLimited(t *testing.T) {
	th := newThread(t)
	vera := th.as("vera")
	first := th.say("vera", "0")
	for i := 1; i <= 9; i++ {
		if rec := vera.post(th.url(), url.Values{"body": {strconv.Itoa(i)}}); rec.Code != http.StatusSeeOther {
			t.Fatalf("comment %d: status %d", i, rec.Code)
		}
	}
	if rec := vera.post(th.url(first), url.Values{"body": {"0, changed"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("edit within the limit: status %d", rec.Code)
	}
	rec := vera.post(th.url(), url.Values{"body": {"one too many"}})
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("eleventh write: status %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	if rec := vera.post(th.url(first), url.Values{"body": {"again"}}); rec.Code != http.StatusTooManyRequests {
		t.Errorf("edit beyond the limit: status %d", rec.Code)
	}
	// With HTMX the refusal is a toast; the page stays.
	rec = vera.post(th.url(), url.Values{"body": {"still too many"}}, htmx...)
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), `class="toast toast-danger"`) || !strings.Contains(rec.Body.String(), "Too many requests") {
		t.Errorf("with HTMX: status %d, %s", rec.Code, rec.Body.String())
	}
	if got := th.stored(); len(got) != 10 || got[0] != "0, changed" || got[9] != "9" {
		t.Errorf("stored = %q", got)
	}
	// Everybody has a budget of their own, and reading is never limited.
	if rec := th.as("olga").post(th.url(), url.Values{"body": {"mine"}}); rec.Code != http.StatusSeeOther {
		t.Errorf("another member: status %d", rec.Code)
	}
	if rec := vera.get(entryURL(th.entry, "")); rec.Code != http.StatusOK {
		t.Errorf("reading: status %d", rec.Code)
	}
	// Removing is not writing: tidying up stays possible.
	if rec := vera.post(th.url(first, "delete"), nil); rec.Code != http.StatusSeeOther {
		t.Errorf("delete beyond the limit: status %d", rec.Code)
	}
}

// A long thread shows the latest comments and offers the earlier ones.
func TestLongThreadShowsTheLatest(t *testing.T) {
	th := newThread(t)
	var ids []int64
	for i := 0; i < comments.LatestCount+3; i++ {
		ids = append(ids, th.say("vera", "number "+strconv.Itoa(i)))
	}
	all := entryURL(th.entry, "") + "?comments=all"
	section := sectionOf(t, th.page("olga"))
	found := commentsIn(section)
	if len(found) != comments.LatestCount || found[ids[2]] != "" || found[ids[3]] == "" || found[ids[len(ids)-1]] == "" {
		t.Fatalf("%d comments shown, want the latest %d", len(found), comments.LatestCount)
	}
	for _, want := range []string{
		fmt.Sprintf(`<span class="count" id="comment-count">%d</span>`, len(ids)),
		`href="` + all + `#comments" hx-get="` + all + `" hx-target="#comments" hx-select="#comments" hx-swap="outerHTML" hx-push-url="false">Show 3 earlier comments</a>`,
	} {
		if !strings.Contains(section, want) {
			t.Errorf("section lacks %q", want)
		}
	}
	rec := th.as("olga").get(all)
	whole := sectionOf(t, rec.Body.String())
	if len(commentsIn(whole)) != len(ids) || strings.Contains(whole, "earlier comment") {
		t.Errorf("whole thread: %d comments", len(commentsIn(whole)))
	}
	if rec.Header().Get("X-Robots-Tag") == "" {
		t.Error("the page with the whole thread may be indexed as a page of its own")
	}
	// Unfolding the thread is not another visit: olga looked once.
	var views int
	_ = th.srv.db.QueryRow(`SELECT views FROM entries WHERE id = ?`, th.entry).Scan(&views)
	if views != 1 {
		t.Errorf("views = %d, want 1", views)
	}
	// The address of a comment leads to where it is shown.
	for id, want := range map[int64]string{
		ids[0]:          fmt.Sprintf("%s#comment-%d", all, ids[0]),
		ids[len(ids)-1]: fmt.Sprintf("%s#comment-%d", entryURL(th.entry, ""), ids[len(ids)-1]),
	} {
		if rec := th.as("olga").get(th.url(id)); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
			t.Errorf("comment %d: status %d to %q, want %q", id, rec.Code, rec.Header().Get("Location"), want)
		}
	}
	// One earlier comment is spelled as one.
	th2 := newThread(t)
	for i := 0; i < comments.LatestCount+1; i++ {
		th2.say("vera", "n")
	}
	if !strings.Contains(th2.page("olga"), ">Show 1 earlier comment</a>") {
		t.Error("singular label missing")
	}
}

func TestUnknownCommentsAreNotFound(t *testing.T) {
	th := newThread(t)
	id := th.say("vera", "here")
	other := addEntry(t, th.srv, "ulli", addCategory(t, th.srv, 0, "Music", store.CategoryInherit), "Song", store.EntryPublic, true)
	vera := th.as("vera")
	for _, target := range []string{
		th.url(999), th.url(999, "edit"), th.url("abc"), th.url("0"), th.url(-1),
		// The comment exists, but under another entry.
		entryURL(other, "comments/"+strconv.FormatInt(id, 10)), entryURL(other, "comments/"+strconv.FormatInt(id, 10)+"/edit"),
		entryURL(999, "comments/"+strconv.FormatInt(id, 10)),
	} {
		if rec := vera.get(target); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", target, rec.Code)
		}
	}
	for _, target := range []string{th.url(999), th.url(999, "delete"), entryURL(other, "comments/"+strconv.FormatInt(id, 10)), entryURL(other, "comments/"+strconv.FormatInt(id, 10)+"/delete"), entryURL(999, "comments")} {
		if rec := vera.post(target, url.Values{"body": {"x"}}); rec.Code != http.StatusNotFound {
			t.Errorf("POST %s: status %d, want 404", target, rec.Code)
		}
	}
	if got := th.stored(); len(got) != 1 || got[0] != "here" {
		t.Errorf("stored = %q", got)
	}
}

// The form promises the limit the service enforces.
func TestCommentFormKnowsTheLimit(t *testing.T) {
	if templates.CommentBodyMax != comments.BodyMaxLen {
		t.Errorf("form allows %d characters, the service %d", templates.CommentBodyMax, comments.BodyMaxLen)
	}
}

// A refused field says so to assistive technology: aria-invalid needs the
// value "true", a bare attribute reads as "false".
func TestRefusedFieldsAreMarkedInvalid(t *testing.T) {
	th := newThread(t)
	pages := map[string]string{
		"comment":   th.as("vera").post(th.url(), url.Values{"body": {" "}}).Body.String(),
		"new entry": th.as("ulli").post(templates.EntriesPath, url.Values{"title": {""}, "videos": {"not a link"}, "action": {"publish"}}).Body.String(),
		"sign in":   th.as("").post("/login", url.Values{"username": {""}, "password": {""}}).Body.String(),
	}
	marked := 0
	for name, page := range pages {
		marked += strings.Count(page, `aria-invalid="true"`)
		if strings.Count(page, "aria-invalid") != strings.Count(page, `aria-invalid="true"`) {
			t.Errorf("%s: aria-invalid without the value true", name)
		}
	}
	if marked < 3 {
		t.Errorf("only %d fields marked invalid on pages with refused input", marked)
	}
}
