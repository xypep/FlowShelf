package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/collections"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/web/static"
	"github.com/xypep/flowshelf/web/templates"
)

var errorAction = regexp.MustCompile(`<a class="btn btn-primary" href="([^"]*)">([^<]+)</a>`)

// errorPageOf reads an error page: its code, heading and its one action.
func errorPageOf(t *testing.T, body string) (code, heading, action string) {
	t.Helper()
	start := strings.Index(body, `<section class="panel empty error-page">`)
	if start < 0 {
		t.Fatalf("no error page in %q", body)
	}
	page := body[start : start+strings.Index(body[start:], "</section>")]
	if m := regexp.MustCompile(`<p class="error-code num">Error (\d+)</p>`).FindStringSubmatch(page); m != nil {
		code = m[1]
	}
	if m := regexp.MustCompile(`<h1>([^<]+)</h1>`).FindStringSubmatch(page); m != nil {
		heading = m[1]
	}
	actions := errorAction.FindAllStringSubmatch(page, -1)
	if len(actions) != 1 || strings.Count(page, "<a ")+strings.Count(page, "<button") != 1 {
		t.Fatalf("error page offers %d actions, want exactly one: %s", len(actions), page)
	}
	return code, heading, actions[0][2] + " -> " + actions[0][1]
}

func TestErrorPagesSayWhatHappenedAndOfferOneWayOut(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	admin := adminClient(t, srv)

	rec := admin.get("/definitely/not/here")
	code, heading, action := errorPageOf(t, rec.Body.String())
	if rec.Code != 404 || code != "404" || heading != "Page not found" || action != "Back to home -> /" {
		t.Errorf("unknown address: status %d, page %q %q %q", rec.Code, code, heading, action)
	}
	if !strings.Contains(rec.Body.String(), "<title>Page not found · FlowShelf</title>") || !strings.Contains(rec.Body.String(), `class="navbar"`) {
		t.Error("404 is not a full page with its own title")
	}

	rec = signedIn(t, srv, "vera").get("/settings/users")
	code, heading, action = errorPageOf(t, rec.Body.String())
	if rec.Code != 403 || code != "403" || heading != "Access denied" || action != "Back to home -> /" {
		t.Errorf("forbidden: status %d, page %q %q %q", rec.Code, code, heading, action)
	}

	// "/logout" only takes a form.
	rec = admin.get("/logout")
	code, heading, action = errorPageOf(t, rec.Body.String())
	if rec.Code != 405 || code != "405" || heading != "Method not allowed" || action != "Back to home -> /" {
		t.Errorf("wrong method: status %d, page %q %q %q", rec.Code, code, heading, action)
	}

	// Without a session a form cannot be sent: the page leads to the sign-in,
	// and the navbar does not offer the same link a second time.
	visitor := newClient(t, srv.Handler())
	rec = visitor.post("/settings/users", url.Values{"username": {"x"}})
	code, heading, action = errorPageOf(t, rec.Body.String())
	if rec.Code != 401 || code != "401" || heading != "Sign in required" || action != "Sign in -> /login" {
		t.Errorf("unauthorized: status %d, page %q %q %q", rec.Code, code, heading, action)
	}
	if strings.Count(rec.Body.String(), `href="/login"`) != 1 {
		t.Error("401 page links to the sign-in page more than once")
	}
}

func TestServerErrorOffersToTryAgain(t *testing.T) {
	srv := newTestServer(t)
	broken := srv.recoverer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom: secret detail") }))
	try := func(method, target string, headers ...string) (int, string, string) {
		req := httptest.NewRequest(method, target, nil)
		for i := 0; i+1 < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		rec := httptest.NewRecorder()
		broken.ServeHTTP(rec, req)
		if strings.Contains(rec.Body.String(), "boom") || strings.Contains(rec.Body.String(), "secret") {
			t.Errorf("%s %s: the page shows the cause of the failure", method, target)
		}
		_, heading, action := errorPageOf(t, rec.Body.String())
		return rec.Code, heading, action
	}
	cases := []struct {
		method, target string
		headers        []string
		action         string
	}{
		// What was only read can simply be asked for again.
		{"GET", "/c/games?sort=new&q=a+b", nil, "Try again -> /c/games?sort=new&amp;q=a+b"},
		// A path that would lead to another site is never linked.
		{"GET", "//evil.example/x", nil, "Back to home -> /"},
		// A form is not sent again by a link: back to where it came from.
		{"POST", "/settings/users", []string{"Referer", "http://example.com/settings/users?tab=1"}, "Go back -> /settings/users?tab=1"},
		{"POST", "/settings/users", []string{"Referer", "http://evil.example/settings"}, "Back to home -> /"},
		{"POST", "/settings/users", nil, "Back to home -> /"},
	}
	for _, c := range cases {
		code, heading, action := try(c.method, c.target, c.headers...)
		if code != 500 || heading != "Something went wrong" || action != c.action {
			t.Errorf("%s %s: status %d, %q, action %q, want 500 with %q", c.method, c.target, code, heading, action, c.action)
		}
	}
}

// A request sent by HTMX gets the message alone, to be shown as a toast:
// the page it came from must not be replaced by an error page.
func TestFailedHTMXRequestGetsAToast(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	cases := []struct {
		name    string
		rec     *httptest.ResponseRecorder
		status  int
		heading string
	}{
		{"unknown address", adminClient(t, srv).get("/library/nope", "HX-Request", "true"), 404, "Page not found"},
		{"forbidden", signedIn(t, srv, "vera").get("/settings/users", "HX-Request", "true"), 403, "Access denied"},
		{"forbidden form", signedIn(t, srv, "vera").post("/settings/storage/types", url.Values{"upload_types": {"zip"}}, "HX-Request", "true"), 403, "Access denied"},
	}
	for _, c := range cases {
		body := c.rec.Body.String()
		if c.rec.Code != c.status {
			t.Errorf("%s: status %d, want %d", c.name, c.rec.Code, c.status)
		}
		if !strings.HasPrefix(body, `<div class="toast toast-danger" role="alert"><p class="toast-title">`+c.heading+`</p><p>`) ||
			!strings.HasSuffix(body, "</p></div>") {
			t.Errorf("%s: body is not the toast alone: %q", c.name, body)
		}
		if strings.Contains(body, "<html") || strings.Contains(body, "navbar") {
			t.Errorf("%s: toast comes with a page around it", c.name)
		}
		// The address bar keeps the address of the page that is still shown.
		if got := c.rec.Header().Get("HX-Push-Url"); got != "false" {
			t.Errorf("%s: HX-Push-Url = %q, want false", c.name, got)
		}
		if c.rec.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("%s: answer lacks the security headers", c.name)
		}
	}
	// Without a session HTMX is sent to the sign-in page as a whole.
	rec := newClient(t, srv.Handler()).get("/library", "HX-Request", "true")
	if rec.Code != 401 || rec.Header().Get("HX-Redirect") != "/login?next=%2Flibrary" {
		t.Errorf("visitor: status %d, HX-Redirect %q", rec.Code, rec.Header().Get("HX-Redirect"))
	}
}

// HTMX has to put the message of a failed request among the toasts and
// leave the rest of the page alone; a rejected form (422) still replaces it.
func TestHTMXConfigSendsErrorsToTheToasts(t *testing.T) {
	var config struct {
		AllowEval        bool `json:"allowEval"`
		ResponseHandling []struct {
			Code         string `json:"code"`
			Swap         bool   `json:"swap"`
			Error        bool   `json:"error"`
			Target       string `json:"target"`
			SwapOverride string `json:"swapOverride"`
			Select       string `json:"select"`
			IgnoreTitle  bool   `json:"ignoreTitle"`
		} `json:"responseHandling"`
	}
	if err := json.Unmarshal([]byte(templates.HTMXConfig), &config); err != nil {
		t.Fatalf("htmx config is not JSON: %v", err)
	}
	if config.AllowEval {
		t.Error("htmx may evaluate code")
	}
	handled := map[string]int{}
	for i, h := range config.ResponseHandling {
		handled[h.Code] = i
	}
	rejected, failed := handled["422"], handled["[45].."]
	if rejected == 0 || failed == 0 || rejected > failed {
		t.Fatalf("handling order = %v: 422 has to come before the other errors", handled)
	}
	if h := config.ResponseHandling[rejected]; !h.Swap || h.Target != "" {
		t.Errorf("a rejected form is handled as %+v, want a normal swap", h)
	}
	h := config.ResponseHandling[failed]
	if !h.Swap || !h.Error || h.Target != "#toasts" || h.SwapOverride != "beforeend" || h.Select != ".toast" || !h.IgnoreTitle {
		t.Errorf("errors are handled as %+v", h)
	}
}

func TestConfirmationsAreToastsProblemsStayOnThePage(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	toasts := func(body string) string {
		start := strings.Index(body, `<div class="toasts" id="toasts">`)
		if start < 0 || strings.Count(body, `id="toasts"`) != 1 {
			t.Fatal("page has no single place for toasts")
		}
		if start < strings.Index(body, "</main>") {
			t.Fatal("toasts are part of the main content")
		}
		return body[start:strings.Index(body, "</body>")]
	}
	mainOf := func(body string) string {
		return body[strings.Index(body, "<main"):strings.Index(body, "</main>")]
	}
	// Every page has the place, empty when there is nothing to say.
	if got := toasts(admin.get("/").Body.String()); strings.Contains(got, `class="toast"`) {
		t.Errorf("page without a message shows a toast: %s", got)
	}
	// A confirmation: toast at the bottom, nothing at the top.
	if rec := admin.post("/settings/storage/types", url.Values{"upload_types": {"zip"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("save file types: status %d", rec.Code)
	}
	body := admin.get("/settings/storage").Body.String()
	if got := toasts(body); !strings.Contains(got, `<div class="toast" role="status"><p>File types saved.</p></div>`) {
		t.Errorf("confirmation is not a toast: %s", got)
	}
	if strings.Contains(mainOf(body), "File types saved.") || strings.Contains(mainOf(body), `class="notice`) {
		t.Error("confirmation also takes room at the top of the page")
	}
	// Shown once.
	if strings.Contains(admin.get("/settings/storage").Body.String(), "File types saved.") {
		t.Error("confirmation is shown a second time")
	}
	// A problem: notice at the top that stays, no toast.
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	addCategory(t, srv, games, "Minecraft", store.CategoryInherit)
	if rec := admin.post("/settings/categories/1/delete", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("delete category with subcategories: status %d", rec.Code)
	}
	body = admin.get("/settings/categories").Body.String()
	if !strings.Contains(mainOf(body), `<div class="notice notice-danger" role="alert"><p class="notice-title">This category has subcategories.`) {
		t.Error("problem is not a notice at the top of the page")
	}
	if strings.Contains(toasts(body), `class="toast"`) || strings.Contains(toasts(body), "subcategories") {
		t.Error("problem is shown as a toast that goes away")
	}
}

// What the style sheets promise for the states of the design guide. The
// behaviour itself is checked in the browser walkthrough.
func TestStyleSheetCoversTheStates(t *testing.T) {
	h := newTestServer(t).Handler()
	css := get(t, h, static.URL("css/base.css")).Body.String() + get(t, h, static.URL("css/components.css")).Body.String()
	squeezed := strings.Join(strings.Fields(css), " ")
	for name, want := range map[string]string{
		"reduced motion switches transitions and animations off": `@media (prefers-reduced-motion: reduce) { *, *::before, *::after { transition: none !important; animation: none !important;`,
		"toasts leave by themselves":                             `animation: toast-in var(--dur-base) var(--ease-out), toast-out var(--dur-base) var(--ease-out) 5s forwards;`,
		"a toast waits while pointed at or focused":              `.toast:hover, .toast:focus-within { animation-play-state: paused; }`,
		"toasts also leave with reduced motion":                  `.toast { animation: toast-out 0s linear 5s forwards !important; }`,
		"placeholders wait a second":                             `visibility: hidden; transition: visibility 0s linear 1s !important;`,
		"placeholders use the thumb colour":                      `background-color: var(--thumb); box-shadow: none; transition: background-color 0s linear 1s, box-shadow 0s linear 1s !important;`,
		"a working button shows a spinner":                       `animation: spin 0.7s linear infinite;`,
		"focus stays visible":                                    `:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }`,
	} {
		if !strings.Contains(squeezed, want) {
			t.Errorf("%s: style sheets lack %q", name, want)
		}
	}
	// Placeholders stand still: the only things that move by themselves are
	// the spinner and a toast coming and going.
	var moving []string
	for _, m := range regexp.MustCompile(`@keyframes ([\w-]+)`).FindAllStringSubmatch(css, -1) {
		moving = append(moving, m[1])
	}
	if got := strings.Join(moving, " "); got != "spin toast-in toast-out" {
		t.Errorf("animations = %q, want only the spinner and the toast", got)
	}
}

// An empty page says what is missing and offers one thing to do.
func TestEmptyStatesOfferOneAction(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	empty := regexp.MustCompile(`(?s)<(?:section|div) class="panel empty">(.*?)</(?:section|div)>`)
	cases := []struct {
		who, path, heading, action string
	}{
		{"vera", "/c/games", "No entries yet", `<a class="btn btn-secondary" href="/">Browse categories</a>`},
		{"ulli", "/c/games", "No entries yet", `<a class="btn btn-primary" href="/entries/new?category=1">Create entry</a>`},
		{"vera", "/library", "No entries yet", `<a class="btn btn-primary" href="/">Browse categories</a>`},
		{"ulli", "/library", "No entries yet", `<a class="btn btn-primary" href="/entries/new">Upload your first entry</a>`},
		{"vera", "/favorites", "No favorites yet", `<a class="btn btn-primary" href="/">Browse categories</a>`},
		{"vera", "/collections", "No collections yet", `<a class="btn btn-primary" href="/collections/new">Create collection</a>`},
		{"olga", "/collections/1", "Nothing in this collection yet", `<a class="btn btn-primary" href="/">Browse categories</a>`},
		{"vera", "/collections/1", "Nothing to see here", `<a class="btn btn-secondary" href="/">Browse categories</a>`},
		{"vera", "/u/vera", "No public entries yet", `<a class="btn btn-secondary" href="/">Browse categories</a>`},
		{"vera", "/search?q=zzzz", "No entries match “zzzz”", `<a class="btn btn-secondary" href="/search">Clear search</a>`},
		{"vera", "/c/games?q=zzzz", "", ""},
	}
	_ = games
	// Collection 1: olga's, shared with everybody, still empty.
	if _, err := srv.collections.Create(context.Background(), subjectOf(t, srv, "olga"), collections.Input{Name: "Later", Public: true}); err != nil {
		t.Fatalf("create collection: %v", err)
	}
	for _, c := range cases {
		body := signedIn(t, srv, c.who).get(c.path).Body.String()
		if c.heading == "" {
			// A category without entries shows its own empty state, not the one of a filter.
			if strings.Count(body, `class="panel empty"`) != 1 {
				t.Errorf("%s %s: %d empty states", c.who, c.path, strings.Count(body, `class="panel empty"`))
			}
			continue
		}
		m := empty.FindAllStringSubmatch(body, -1)
		if len(m) != 1 {
			t.Errorf("%s %s: %d empty states, want one", c.who, c.path, len(m))
			continue
		}
		state := m[0][1]
		if !strings.Contains(state, "<h2>"+c.heading+"</h2>") || !strings.Contains(state, c.action) {
			t.Errorf("%s %s: empty state lacks %q or %q: %s", c.who, c.path, c.heading, c.action, state)
		}
		if n := strings.Count(state, "<a ") + strings.Count(state, "<button"); n != 1 {
			t.Errorf("%s %s: empty state offers %d actions, want one", c.who, c.path, n)
		}
		if strings.Count(state, "<p>") != 2 {
			t.Errorf("%s %s: empty state should be one line of reason and one action: %s", c.who, c.path, state)
		}
	}
	// Uploading without any category: the one thing to do depends on who may create them.
	sqlExec(t, srv, `DELETE FROM categories`)
	for who, action := range map[string]string{
		"ulli":    `<a class="btn btn-secondary" href="/">Back to home</a>`,
		adminName: `<a class="btn btn-primary" href="/settings/categories">Create category</a>`,
	} {
		m := empty.FindAllStringSubmatch(signedIn(t, srv, who).get("/entries/new").Body.String(), -1)
		if len(m) != 1 || !strings.Contains(m[0][1], "<h2>No categories yet</h2>") || !strings.Contains(m[0][1], action) ||
			strings.Count(m[0][1], "<a ") != 1 {
			t.Errorf("%s: upload page without categories = %q", who, m)
		}
	}
}
