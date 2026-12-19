package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/suggestions"
)

// suggest stores a suggestion through the service and returns its number.
func (s *shelf) suggest(who string, parent int64, name string) int64 {
	s.t.Helper()
	id, err := s.srv.suggestions.Create(context.Background(), subjectOf(s.t, s.srv, who), suggestions.Input{ParentID: parent, Name: name, Reason: "For " + name + "."})
	if err != nil {
		s.t.Fatalf("%s suggests %q: %v", who, name, err)
	}
	return id
}

// suggestionsStored lists the suggestions as "name:status:replies".
func (s *shelf) suggestionsStored() string {
	return s.column(`SELECT name || ':' || status || ':' || (SELECT COUNT(*) FROM category_suggestion_messages m WHERE m.suggestion_id = cs.id) FROM category_suggestions cs ORDER BY id`)
}

// suggestionCount is the number beside "Category suggestions" in the
// account menu: -1 without the link, 0 without a number.
func suggestionCount(page string) int {
	link := regexp.MustCompile(`(?s)<a class="menu-item" href="/suggestions">(.*?)</a>`).FindStringSubmatch(page)
	if link == nil {
		return -1
	}
	m := regexp.MustCompile(`<span class="menu-count num">\s*(\d+)`).FindStringSubmatch(link[1])
	if m == nil {
		return 0
	}
	n := 0
	for _, digit := range m[1] {
		n = n*10 + int(digit-'0')
	}
	return n
}

// gamesOf is the number of the fixture's only category.
func gamesOf(s *shelf) int64 {
	s.t.Helper()
	var id int64
	if err := s.srv.db.QueryRow(`SELECT id FROM categories WHERE slug = 'games'`).Scan(&id); err != nil {
		s.t.Fatal(err)
	}
	return id
}

func suggestionURL(id int64, action string) string {
	target := "/suggestions/" + num(id)
	if action != "" {
		target += "/" + action
	}
	return target
}

func TestSuggestionsAreForMembers(t *testing.T) {
	s := newShelf(t)
	games := gamesOf(s)
	id := s.suggest("vera", games, "Factorio")
	for _, target := range []string{"/suggestions", "/suggestions?show=decided", "/suggestions/new", suggestionURL(id, "")} {
		if rec := s.as("").get(target); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login?next=") {
			t.Errorf("a visitor opens %s: %d → %q", target, rec.Code, rec.Header().Get("Location"))
		}
	}
	for target, form := range map[string]url.Values{
		"/suggestions":                        {"name": {"Books"}, "reason": {"For books."}},
		suggestionURL(id, "replies"):          {"body": {"Hi"}},
		suggestionURL(id, "accept"):           {"name": {"Factorio"}},
		suggestionURL(id, "decline"):          {},
		suggestionURL(id, "delete"):           {},
		suggestionURL(id, "replies/1/delete"): {},
	} {
		if rec := s.as("").post(target, form); rec.Code != http.StatusUnauthorized {
			t.Errorf("a visitor posts to %s: %d", target, rec.Code)
		}
	}
	// The menu leads there; only those who decide get a number.
	if page := s.page("", "/"); suggestionCount(page) != -1 || strings.Contains(s.page("", "/c/games"), "Suggest a subcategory") {
		t.Error("a visitor is offered the suggestions")
	}
	for name, want := range map[string]int{"vera": 0, "olga": 0, "mona": 0, adminName: 1} {
		if got := suggestionCount(s.page(name, "/favorites")); got != want {
			t.Errorf("%q: the menu counts %d, want %d", name, got, want)
		}
	}
	// A category page offers a subcategory, with the place chosen.
	if page := s.page("vera", "/c/games"); !strings.Contains(page, `<a class="btn btn-link" href="/suggestions/new?parent=`+num(games)+`">Suggest a subcategory</a>`) {
		t.Error("the category page lacks the way to suggest a subcategory")
	}
	if got := s.suggestionsStored(); got != "Factorio:open:0" {
		t.Errorf("stored = %q", got)
	}
}

func TestSuggestingACategory(t *testing.T) {
	s := newShelf(t)
	games := gamesOf(s)
	family := addCategory(t, s.srv, 0, "Family", store.CategoryRoles, store.RoleCustom1)

	// Nothing yet: the list says what this is for, with one way on.
	page := s.page("vera", "/suggestions")
	if !strings.Contains(page, "<h2>No open suggestions</h2>") || strings.Count(page, `href="/suggestions/new"`) != 1 {
		t.Error("an empty list should explain itself and offer one button")
	}

	// The form: the place comes from the link; a category one cannot
	// see is not among the choices.
	page = s.page("vera", "/suggestions/new?parent="+num(games))
	form := tagWith(page, `action="/suggestions"`)
	if form["method"] != "post" || form["hx-disabled-elt"] != ".actions .btn" {
		t.Errorf("form = %v", form)
	}
	if !strings.Contains(page, `<option value="`+num(games)+`" selected>Games</option>`) || strings.Contains(page, "Family") {
		t.Error("the form should start below Games and not offer the family's category")
	}
	if page := s.page("vera", "/suggestions/new?parent="+num(family)); !strings.Contains(page, `<option value="" selected>Top level</option>`) {
		t.Error("a place one cannot see should fall back to the top level")
	}

	// What is wrong is said beside its field; what was typed stays.
	rec := s.as("vera").post("/suggestions", url.Values{"parent": {num(games)}, "name": {"<b>Factorio</b>"}, "reason": {" "}})
	body := rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(body, `id="f-reason-error">Say what would go in there.</span>`) ||
		!strings.Contains(body, `value="&lt;b&gt;Factorio&lt;/b&gt;"`) || !strings.Contains(body, `<option value="`+num(games)+`" selected>Games</option>`) {
		t.Errorf("a form without a reason = %d", rec.Code)
	}
	rec = s.as("vera").post("/suggestions", url.Values{"parent": {num(family)}, "name": {"Games"}, "reason": {"x"}})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Choose a category from the list.") {
		t.Errorf("a place one cannot see = %d", rec.Code)
	}
	rec = s.as("vera").post("/suggestions", url.Values{"name": {"games"}, "reason": {"x"}})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `id="f-name-error">This category already exists.</span>`) {
		t.Errorf("an existing category = %d", rec.Code)
	}
	if got := s.suggestionsStored(); got != "" {
		t.Fatalf("stored after refused forms: %q", got)
	}

	rec = s.as("vera").post("/suggestions", url.Values{"parent": {num(games)}, "name": {"Factorio"}, "reason": {"Blueprints & <mods>.\nThere are many."}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/suggestions/1" {
		t.Fatalf("suggesting = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	page = s.follow("vera", rec)
	if toastOf(page) != "Suggestion sent. An admin will decide." {
		t.Errorf("message = %q", toastOf(page))
	}
	for _, want := range []string{
		`<h1 class="suggestion-title" id="suggestion-h">Factorio</h1>`, `<span class="badge">Open</span>`, `<span class="suggestion-place">In Games</span>`,
		`<a href="/u/vera">vera</a>`, `<p class="suggestion-text">Blueprints &amp; &lt;mods&gt;.` + "\nThere are many.</p>",
		"No replies yet. Say what you think of it.", ">Post reply</button>",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page of the suggestion lacks %q", want)
		}
	}
	// The decision is not hers to make.
	if strings.Contains(page, `id="decision"`) || strings.Contains(page, "Accept suggestion") {
		t.Error("a member is shown the decision")
	}
	// One main action per page: replying for members, deciding for admins.
	if !strings.Contains(page, `<button class="btn btn-primary" type="submit">Post reply</button>`) ||
		!strings.Contains(s.page(adminName, "/suggestions/1"), `<button class="btn btn-secondary" type="submit">Post reply</button>`) {
		t.Error("replying should be the main action for members only")
	}
	list := s.page("olga", "/suggestions")
	if !strings.Contains(list, `<a href="/suggestions/1">Factorio</a>`) || !strings.Contains(list, `<p class="record-line">In Games · by vera</p>`) || !strings.Contains(list, "No replies · ") {
		t.Error("the list should show the suggestion with place, author and replies")
	}

	// The same again is told so; too many are told so as well.
	rec = s.as("olga").post("/suggestions", url.Values{"parent": {num(games)}, "name": {"FACTORIO"}, "reason": {"x"}})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "This was already suggested. Join the discussion there.") {
		t.Errorf("the same suggestion again = %d", rec.Code)
	}
	for i := 1; i < suggestions.MaxOpenPerMember; i++ {
		s.suggest("vera", 0, "Shelf "+num(int64(i)))
	}
	rec = s.as("vera").post("/suggestions", url.Values{"name": {"One more"}, "reason": {"x"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/suggestions" {
		t.Fatalf("one too many = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	if page := s.follow("vera", rec); !strings.Contains(page, `<p class="notice-title">You have several suggestions waiting for a decision. Try again once some are decided.</p>`) {
		t.Error("one suggestion too many should be told so")
	}
}

func TestDiscussingASuggestion(t *testing.T) {
	s := newShelf(t)
	family := addCategory(t, s.srv, 0, "Family", store.CategoryRoles, store.RoleCustom1)
	id := s.suggest("vera", 0, "Books")
	target := suggestionURL(id, "replies")

	rec := s.as("olga").post(target, url.Values{"body": {"  Yes <i>please</i>.\r\n\r\nI have **many**. "}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != suggestionURL(id, "")+"#reply-1" {
		t.Fatalf("replying = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	s.as("ulli").post(target, url.Values{"body": {"Me too."}})
	page := s.page("vera", suggestionURL(id, ""))
	// Plain text: shown as typed, never as markup.
	if !strings.Contains(page, `<p class="comment-body suggestion-text">Yes &lt;i&gt;please&lt;/i&gt;.`+"\n\nI have **many**.</p>") ||
		!strings.Contains(page, `<li class="comment" id="reply-2">`) || !regexp.MustCompile(`Discussion\s+<span class="count num">2</span>`).MatchString(page) {
		t.Error("the discussion should show both replies as plain text")
	}
	if strings.Contains(page, "Delete reply") {
		t.Error("a member is offered to delete replies")
	}
	if !strings.Contains(s.page("vera", "/suggestions"), "2 replies · ") {
		t.Error("the list should count the replies")
	}

	// A reply that says nothing comes back with the page around it.
	rec = s.as("vera").post(target, url.Values{"body": {" \n "}})
	body := rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(body, `<span class="field-error" id="f-reply-error">Write a reply first.</span>`) || !strings.Contains(body, "Me too.") {
		t.Errorf("an empty reply = %d", rec.Code)
	}
	long := strings.Repeat("x", suggestions.MessageMaxLen+1)
	rec = s.as("vera").post(target, url.Values{"body": {long}})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), long+"</textarea>") {
		t.Errorf("a long reply = %d, and what was typed should stay", rec.Code)
	}

	// Moderators remove a reply; nobody else.
	remove := suggestionURL(id, "replies/1/delete")
	for name, want := range map[string]int{"vera": http.StatusForbidden, "olga": http.StatusForbidden} {
		if rec := s.as(name).post(remove, nil); rec.Code != want {
			t.Errorf("%q deletes a reply: %d, want %d", name, rec.Code, want)
		}
	}
	if page := s.page("mona", suggestionURL(id, "")); strings.Count(page, `action="`+suggestionURL(id, "replies/")) != 2 || !strings.Contains(page, "Remove this reply for good?") {
		t.Error("a moderator should be offered to delete each reply")
	}
	rec = s.as("mona").post(remove, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != suggestionURL(id, "")+"#discussion" {
		t.Fatalf("deleting a reply = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	if page := s.page("mona", suggestionURL(id, "")); toastOf(page) != "Reply deleted." || strings.Contains(page, "please") || !strings.Contains(page, "Me too.") {
		t.Errorf("after deleting: message %q", toastOf(page))
	}
	if rec := s.as("mona").post(remove, nil); rec.Code != http.StatusNotFound {
		t.Errorf("deleting twice = %d", rec.Code)
	}

	// A suggestion below a category one cannot see does not exist.
	hidden, err := s.srv.suggestions.Create(context.Background(), subjectOf(t, s.srv, adminName), suggestions.Input{ParentID: family, Name: "Albums", Reason: "Photos."})
	if err != nil {
		t.Fatal(err)
	}
	if rec := s.as("vera").get(suggestionURL(hidden, "")); rec.Code != http.StatusNotFound {
		t.Errorf("a suggestion below a hidden category = %d", rec.Code)
	}
	if rec := s.as("vera").post(suggestionURL(hidden, "replies"), url.Values{"body": {"Hi"}}); rec.Code != http.StatusNotFound {
		t.Errorf("a reply below a hidden category = %d", rec.Code)
	}
	if strings.Contains(s.page("vera", "/suggestions"), "Albums") || !strings.Contains(s.page(adminName, "/suggestions"), "Albums") {
		t.Error("the list should follow the rules of the categories")
	}
	if rec := s.as("vera").get(suggestionURL(999, "")); rec.Code != http.StatusNotFound {
		t.Errorf("a suggestion that does not exist = %d", rec.Code)
	}
}

func TestDecidingASuggestion(t *testing.T) {
	s := newShelf(t)
	games := gamesOf(s)
	factorio, memes, spam := s.suggest("vera", games, "Factorio"), s.suggest("olga", 0, "Memes"), s.suggest("olga", 0, "Buy coins")
	s.as("ulli").post(suggestionURL(factorio, "replies"), url.Values{"body": {"Yes."}})

	// Deciding is for admins: moderators and members are told no.
	for _, name := range []string{"vera", "ulli", "mona"} {
		for action, form := range map[string]url.Values{"accept": {"name": {"Factorio"}, "parent": {num(games)}}, "decline": {}, "delete": {}} {
			if rec := s.as(name).post(suggestionURL(factorio, action), form); rec.Code != http.StatusForbidden {
				t.Errorf("%q posts %s: %d", name, action, rec.Code)
			}
		}
		if page := s.page(name, suggestionURL(factorio, "")); strings.Contains(page, `id="decision"`) {
			t.Errorf("%q is shown the decision", name)
		}
	}
	if got, paths := s.suggestionsStored(), categoryPaths(t, s.srv); got != "Factorio:open:1,Memes:open:0,Buy coins:open:0" || paths != "games" {
		t.Fatalf("after refused attempts: %q, categories %q", got, paths)
	}

	// The admin sees name and place as they would be created, and is
	// pointed to what waits.
	page := s.page(adminName, suggestionURL(factorio, ""))
	if suggestionCount(page) != 3 || !strings.Contains(page, `name="name" type="text" value="Factorio"`) || !strings.Contains(page, `<option value="`+num(games)+`" selected>Games</option>`) {
		t.Errorf("the decision should start from the suggestion; the menu counts %d", suggestionCount(page))
	}
	if settings := s.page(adminName, "/settings/categories"); !strings.Contains(settings, "3 category suggestions wait for a decision.") || !strings.Contains(settings, `href="/suggestions">Review suggestions</a>`) {
		t.Error("the category settings should point to the suggestions")
	}

	// A name that clashes is said beside the field; nothing happens.
	rec := s.as(adminName).post(suggestionURL(factorio, "accept"), url.Values{"name": {"Games"}})
	body := rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(body, `id="accept-name-error">A category with this name already exists at this place.</span>`) ||
		!strings.Contains(body, `<option value="" selected>Top level</option>`) || !strings.Contains(body, "Yes.") {
		t.Errorf("accepting with a name that exists = %d", rec.Code)
	}
	if paths := categoryPaths(t, s.srv); paths != "games" {
		t.Fatalf("categories after a refused form = %q", paths)
	}

	// Accept, under a better name.
	rec = s.as(adminName).post(suggestionURL(factorio, "accept"), url.Values{"name": {"Factorio Blueprints"}, "parent": {num(games)}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != suggestionURL(factorio, "") {
		t.Fatalf("accepting = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	page = s.follow(adminName, rec)
	if toastOf(page) != "Suggestion accepted. The category was created." || categoryPaths(t, s.srv) != "games games/factorio-blueprints" {
		t.Errorf("after accepting: message %q, categories %q", toastOf(page), categoryPaths(t, s.srv))
	}
	member := s.page("vera", suggestionURL(factorio, ""))
	for _, want := range []string{`<span class="badge badge-success">Accepted</span>`, `<p class="notice-title">Accepted by ` + adminName + ` · `, `<a href="/c/games/factorio-blueprints">Open the category</a>`, "The discussion is closed.", "Yes."} {
		if !strings.Contains(member, want) {
			t.Errorf("the accepted suggestion lacks %q", want)
		}
	}
	if strings.Contains(member, "Post reply") {
		t.Error("a decided suggestion still takes replies")
	}
	if rec := s.as(adminName).get("/c/games/factorio-blueprints"); rec.Code != http.StatusOK {
		t.Errorf("the new category = %d", rec.Code)
	}

	// Decided is decided: a reply or a second decision is told so.
	for action, form := range map[string]url.Values{"replies": {"body": {"Thanks!"}}, "decline": {}, "accept": {"name": {"Again"}}} {
		who := adminName
		if action == "replies" {
			who = "vera"
		}
		rec := s.as(who).post(suggestionURL(factorio, action), form)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != suggestionURL(factorio, "") {
			t.Fatalf("%s after the decision = %d → %q", action, rec.Code, rec.Header().Get("Location"))
		}
		if page := s.follow(who, rec); !strings.Contains(page, `<p class="notice-title">This suggestion was already decided.</p>`) {
			t.Errorf("%s after the decision should be told so", action)
		}
	}

	// Decline, with a word.
	rec = s.as(adminName).post(suggestionURL(memes, "decline"), url.Values{"note": {strings.Repeat("n", suggestions.NoteMaxLen+1)}})
	if body := rec.Body.String(); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(body, `id="decline-note-error">Use at most 300 characters.</span>`) || !strings.Contains(body, `<details class="suggestion-other" open>`) {
		t.Errorf("declining with a long note = %d", rec.Code)
	}
	rec = s.as(adminName).post(suggestionURL(memes, "decline"), url.Values{"note": {"Too broad, use <Fun>."}})
	page = s.follow(adminName, rec)
	if toastOf(page) != "Suggestion declined." || !strings.Contains(page, `<p class="notice-title">Declined by `+adminName+` · `) || !strings.Contains(page, "<p>Too broad, use &lt;Fun&gt;.</p>") {
		t.Errorf("after declining: message %q", toastOf(page))
	}
	// Once decided, an admin can only remove it.
	if strings.Contains(page, "Accept suggestion") || strings.Contains(page, "Decline suggestion") || !strings.Contains(page, "Remove this suggestion and its discussion for good?") {
		t.Error("a decided suggestion should offer the admin nothing but to delete it")
	}

	// Delete what should not stand in the list at all.
	rec = s.as(adminName).post(suggestionURL(spam, "delete"), nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/suggestions" {
		t.Fatalf("deleting = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	page = s.follow(adminName, rec)
	if toastOf(page) != "Suggestion deleted." || suggestionCount(page) != 0 || !strings.Contains(page, "<h2>No open suggestions</h2>") {
		t.Errorf("after deleting: message %q, %d waiting", toastOf(page), suggestionCount(page))
	}
	if rec := s.as(adminName).post(suggestionURL(spam, "delete"), nil); rec.Code != http.StatusNotFound {
		t.Errorf("deleting twice = %d", rec.Code)
	}
	if got := s.suggestionsStored(); got != "Factorio:accepted:1,Memes:declined:0" {
		t.Errorf("stored = %q", got)
	}

	// The record: latest decision first, each with its outcome.
	record := s.page("olga", "/suggestions?show=decided")
	var outcomes []string
	for _, m := range regexp.MustCompile(`<p class="record-title"><a href="[^"]*">([^<]*)</a>(?s:.*?)<span class="badge[^"]*">([^<]*)</span>`).FindAllStringSubmatch(record, -1) {
		outcomes = append(outcomes, m[1]+"="+m[2])
	}
	if got := strings.Join(outcomes, ","); got != "Memes=Declined,Factorio=Accepted" && got != "Factorio=Accepted,Memes=Declined" {
		t.Errorf("record = %q", got)
	}
	if !strings.Contains(record, `<p class="record-line">In Games · by vera</p>`) || !strings.Contains(record, "1 reply · ") {
		t.Error("the record should keep place, author and replies")
	}
}
