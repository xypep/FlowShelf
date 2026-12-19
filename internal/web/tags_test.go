package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/tags"
	"github.com/xypep/flowshelf/web/templates"
)

// addTaggedEntry files an entry with tags directly in the database.
func addTaggedEntry(t *testing.T, srv *Server, category, owner int64, visibility store.EntryVisibility, status store.EntryStatus, tagList string) int64 {
	t.Helper()
	ctx := context.Background()
	entry, err := srv.queries.CreateEntry(ctx, store.CreateEntryParams{
		CategoryID: category, OwnerID: owner, Title: "Entry", Visibility: visibility, Status: status, Now: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := tags.Parse(tagList)
	if err != nil {
		t.Fatal(err)
	}
	if err := tags.Set(ctx, srv.queries, entry.ID, parsed); err != nil {
		t.Fatal(err)
	}
	return entry.ID
}

func suggest(c *client, input string) (int, string) {
	rec := c.get("/tags/suggest?tags=" + url.QueryEscape(input))
	return rec.Code, rec.Body.String()
}

func TestTagSuggestionsNeedUploadRights(t *testing.T) {
	srv := newTestServer(t)
	addUser(t, srv, "vera", store.RoleViewer, store.UserActive)
	addUser(t, srv, "ulli", store.RoleUploader, store.UserActive)

	if code, _ := suggest(newClient(t, srv.Handler()), "a"); code != http.StatusSeeOther {
		t.Errorf("anonymous = %d, want 303", code)
	}
	viewer := newClient(t, srv.Handler())
	viewer.login("vera", adminPassword)
	if code, _ := suggest(viewer, "a"); code != http.StatusForbidden {
		t.Errorf("viewer = %d, want 403", code)
	}
	uploader := newClient(t, srv.Handler())
	uploader.login("ulli", adminPassword)
	if code, body := suggest(uploader, "a"); code != http.StatusOK || body != "" {
		t.Errorf("uploader = %d %q, want 200 and no options yet", code, body)
	}
}

func TestTagSuggestionsCompleteTheLastTag(t *testing.T) {
	srv := newTestServer(t)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	owner := userByName(t, srv, adminName).ID
	addTaggedEntry(t, srv, games, owner, store.EntryPublic, store.EntryPublished, "farm, redstone")
	addTaggedEntry(t, srv, games, owner, store.EntryPublic, store.EntryPublished, "farm, factory")
	admin := adminClient(t, srv)

	cases := []struct {
		input string
		want  string
	}{
		{"f", `<option value="farm"></option><option value="factory"></option>`},
		{"FA", `<option value="farm"></option><option value="factory"></option>`},
		{"Redstone, fa", `<option value="Redstone, farm"></option><option value="Redstone, factory"></option>`},
		{"farm,  f", `<option value="farm, factory"></option>`}, // already entered tags are not offered again
		{"farm, redstone, factory, ", ``},
		{"farm, ", `<option value="farm, factory"></option><option value="farm, redstone"></option>`},
		{"zzz", ``},
		{"", `<option value="farm"></option><option value="factory"></option><option value="redstone"></option>`},
	}
	for _, c := range cases {
		code, body := suggest(admin, c.input)
		if code != http.StatusOK || body != c.want {
			t.Errorf("suggest(%q) = %d %s\nwant %s", c.input, code, body, c.want)
		}
	}
	// What was typed comes back escaped, never as markup.
	_, body := suggest(admin, `"><script>alert(1)</script>, f`)
	if strings.Contains(body, "<script>") || !strings.Contains(body, "&lt;script&gt;") {
		t.Errorf("typed text is not escaped: %s", body)
	}
	if code, body := suggest(admin, strings.Repeat("x", maxTagInput+1)); code != http.StatusOK || body != "" {
		t.Errorf("oversized input = %d %q, want 200 and nothing", code, body)
	}
}

func TestTagSuggestionsDoNotLeakHiddenTags(t *testing.T) {
	srv := newTestServer(t)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	secret := addCategory(t, srv, 0, "Secret", store.CategoryRoles, store.RoleCustom1)
	ulli := addUser(t, srv, "ulli", store.RoleUploader, store.UserActive)
	olga := addUser(t, srv, "olga", store.RoleUploader, store.UserActive)
	addUser(t, srv, "mona", store.RoleModerator, store.UserActive)
	addTaggedEntry(t, srv, games, ulli.ID, store.EntryPublic, store.EntryPublished, "x-public")
	addTaggedEntry(t, srv, games, ulli.ID, store.EntryPrivate, store.EntryPublished, "x-private")
	addTaggedEntry(t, srv, games, ulli.ID, store.EntryPublic, store.EntryDraft, "x-draft")
	addTaggedEntry(t, srv, secret, ulli.ID, store.EntryPublic, store.EntryPublished, "x-secret-category")

	cases := map[string][]string{
		"olga":    {"x-public"},                         // another uploader
		"ulli":    {"x-public", "x-private", "x-draft"}, // the owner, who cannot see the category any more
		"mona":    {"x-public"},                         // staff list what members list (D-48)
		adminName: {"x-public", "x-secret-category"},    // and admins see every category
	}
	_ = olga
	all := []string{"x-public", "x-private", "x-draft", "x-secret-category"}
	for name, allowed := range cases {
		c := newClient(t, srv.Handler())
		c.login(name, adminPassword)
		_, body := suggest(c, "x-")
		for _, tag := range all {
			want := false
			for _, a := range allowed {
				want = want || a == tag
			}
			if got := strings.Contains(body, `"`+tag+`"`); got != want {
				t.Errorf("%s: tag %s offered = %v, want %v", name, tag, got, want)
			}
		}
	}
}

func TestHousekeepingRemovesUnusedTags(t *testing.T) {
	srv := newTestServer(t)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	owner := userByName(t, srv, adminName).ID
	gone := addTaggedEntry(t, srv, games, owner, store.EntryPublic, store.EntryPublished, "orphan, kept")
	addTaggedEntry(t, srv, games, owner, store.EntryPublic, store.EntryPublished, "kept")
	if _, err := srv.db.Exec(`DELETE FROM entries WHERE id = ?`, gone); err != nil {
		t.Fatal(err)
	}
	srv.housekeeping(context.Background())
	var names string
	if err := srv.db.QueryRow(`SELECT group_concat(name, ' ') FROM tags`).Scan(&names); err != nil {
		t.Fatal(err)
	}
	if names != "kept" {
		t.Errorf("tags after housekeeping = %q, want kept", names)
	}
}

func TestTagsFieldMarkup(t *testing.T) {
	var b strings.Builder
	if err := templates.TagsField(templates.TagsFieldData{Text: `red "stone"`}).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	html := b.String()
	for _, want := range []string{
		`<label for="f-tags">`, `id="f-tags"`, `name="tags"`, `value="red &#34;stone&#34;"`,
		`list="tag-suggestions"`, `<datalist id="tag-suggestions">`, `hx-get="/tags/suggest"`,
		`hx-target="#tag-suggestions"`, `aria-describedby="f-tags-hint"`, `id="f-tags-hint"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("tag field lacks %s", want)
		}
	}
	if strings.Contains(html, "style=") || strings.Contains(html, "onclick") || strings.Contains(html, "oninput") {
		t.Error("tag field uses inline styles or handlers, which the CSP forbids")
	}

	b.Reset()
	if err := templates.TagsField(templates.TagsFieldData{Chips: []string{"iron farm", "<b>"}, Text: "a,,", Error: "Use at most 20 tags."}).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	html = b.String()
	for _, want := range []string{`class="field has-error"`, `aria-invalid`, `aria-describedby="f-tags-hint f-tags-error"`, `<span class="field-error" id="f-tags-error">Use at most 20 tags.</span>`} {
		if !strings.Contains(html, want) {
			t.Errorf("tag field with error lacks %s", want)
		}
	}

	b.Reset()
	tags := []templates.EntryTag{{Name: "redstone", URL: "/c/games?tag=redstone"}, {Name: "<b>", URL: "/c/games?tag=%3Cb%3E"}}
	if err := templates.TagLinks(tags).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	if html := b.String(); !strings.Contains(html, `<li><a class="tag-link" href="/c/games?tag=redstone">#redstone</a></li>`) || !strings.Contains(html, "#&lt;b&gt;") || strings.Contains(html, "<b>") {
		t.Errorf("tag links = %s", html)
	}
}

// tagsOfEntry reads the stored tags of an entry.
func tagsOfEntry(t *testing.T, srv *Server, id int64) []string {
	t.Helper()
	list, err := tags.OfEntry(context.Background(), srv.queries, id)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// chipsIn lists the tag chips of a form or fragment in their order.
func chipsIn(html string) string {
	var chips []string
	for _, m := range regexp.MustCompile(`<input class="visually-hidden" type="checkbox" name="tag" value="([^"]*)" checked>`).FindAllStringSubmatch(html, -1) {
		chips = append(chips, m[1])
	}
	return strings.Join(chips, "|")
}

// tagText is what stands in the text field of the tag field.
func tagText(html string) string {
	m := regexp.MustCompile(`name="tags" type="text" value="([^"]*)"`).FindStringSubmatch(html)
	if m == nil {
		return "(no text field)"
	}
	return m[1]
}

// "Add tag" turns what was typed into chips, without saving anything.
func TestAddTagReturnsChips(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	c := signedIn(t, srv, "ulli")
	before := countEntries(t, srv)

	post := func(form url.Values) (int, string) {
		t.Helper()
		rec := c.post("/entries/tags", form)
		return rec.Code, rec.Body.String()
	}
	// Typed tags join the chips that are still ticked: stored form, no duplicates.
	code, html := post(url.Values{"tag": {"redstone", "iron farm"}, "tags": {" #Farm,  Iron  FARM , 1.21"}, "title": {"ignored"}})
	if code != http.StatusOK || chipsIn(html) != "redstone|iron farm|farm|1.21" || tagText(html) != "" {
		t.Errorf("add = %d, chips %q, text %q", code, chipsIn(html), tagText(html))
	}
	for _, want := range []string{`id="f-tags-field"`, `hx-post="/entries/tags"`, `hx-target="#f-tags-field"`, "Untick a tag to remove it."} {
		if !strings.Contains(html, want) {
			t.Errorf("fragment lacks %q", want)
		}
	}
	if strings.Contains(html, "<html") || strings.Contains(html, "field-error") {
		t.Error("the answer should be the field alone, without an error")
	}
	// A chip that was unticked is not sent and so is gone.
	if _, html := post(url.Values{"tag": {"iron farm"}, "tags": {""}}); chipsIn(html) != "iron farm" {
		t.Errorf("after unticking: chips %q", chipsIn(html))
	}
	// What does not work as a tag stays in the text field, with the reason.
	_, html = post(url.Values{"tag": {"redstone"}, "tags": {"good, <bad>, way/off"}})
	if chipsIn(html) != "redstone|good" || tagText(html) != "&lt;bad&gt;, way/off" || !strings.Contains(html, "does not work as a tag") || !strings.Contains(html, `class="field has-error"`) {
		t.Errorf("bad tag: chips %q, text %q, body %s", chipsIn(html), tagText(html), html)
	}
	// Too many: all stay visible so some can be unticked.
	many := url.Values{}
	for i := 0; i < 21; i++ {
		many.Add("tag", "tag"+strconv.Itoa(i))
	}
	if _, html := post(many); len(strings.Split(chipsIn(html), "|")) != 21 || !strings.Contains(html, "Use at most 20 tags.") {
		t.Errorf("21 tags: chips %q", chipsIn(html))
	}
	// Nothing typed, nothing set: the empty field.
	if code, html := post(url.Values{}); code != http.StatusOK || chipsIn(html) != "" || strings.Contains(html, "Untick") {
		t.Errorf("empty = %d %s", code, html)
	}
	if countEntries(t, srv) != before {
		t.Error("adding tags saved an entry")
	}

	// Only who may create entries; never without the form's token.
	if rec := signedIn(t, srv, "vera").post("/entries/tags", url.Values{"tags": {"x"}}); rec.Code != http.StatusForbidden {
		t.Errorf("viewer = %d, want 403", rec.Code)
	}
	if rec := newClient(t, srv.Handler()).post("/entries/tags", url.Values{"tags": {"x"}}); rec.Code == http.StatusOK {
		t.Errorf("visitor = %d", rec.Code)
	}
	if rec := c.postRaw("/entries/tags", url.Values{"tags": {"x"}}); rec.Code != http.StatusForbidden {
		t.Errorf("without CSRF token = %d, want 403", rec.Code)
	}
}

// Chips and typed text are saved together; an unticked chip is removed.
// Without JavaScript "Add tag" and the Enter key show the form again
// instead of saving it.
func TestTagChipsThroughTheEntryForm(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")

	form := entryForm(games, "Iron farm", "tags")
	form.Set("visibility", "public")
	form.Set("description", "Kept **text**")
	form["tag"] = []string{"redstone"}
	form.Set("tags", "Iron Farm, bad/tag")
	before := countEntries(t, srv)
	rec := c.post("/entries", form)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || countEntries(t, srv) != before {
		t.Fatalf("\"Add tag\" without JavaScript = %d, entries %d → %d", rec.Code, before, countEntries(t, srv))
	}
	if chipsIn(body) != "redstone|iron farm" || tagText(body) != "bad/tag" || !strings.Contains(body, "does not work as a tag") {
		t.Errorf("refreshed form: chips %q, text %q", chipsIn(body), tagText(body))
	}
	if strings.Contains(body, "The entry was not saved") || !strings.Contains(body, "Kept **text**</textarea>") || !strings.Contains(body, `value="Iron farm"`) {
		t.Error("the refreshed form claims a failed save or lost what was typed")
	}

	// Saving: chips plus typed text.
	form.Set("action", "publish")
	form.Set("tags", "Iron Farm, compact")
	if rec := c.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	id := lastEntryID(t, srv)
	edit := c.get(entryURL(id, "edit")).Body.String()
	if chipsIn(edit) != "redstone|iron farm|compact" || tagText(edit) != "" {
		t.Errorf("edit form: chips %q, text %q", chipsIn(edit), tagText(edit))
	}

	// Editing: "iron farm" unticked, "storage" typed; Enter (the first
	// submit button) only refreshes, also on a published entry.
	form["tag"] = []string{"redstone", "compact"}
	form.Set("tags", "storage")
	form.Set("action", "tags")
	rec = c.post(entryURL(id, ""), form)
	if rec.Code != http.StatusOK || chipsIn(rec.Body.String()) != "redstone|compact|storage" {
		t.Fatalf("refresh of the edit form = %d, chips %q", rec.Code, chipsIn(rec.Body.String()))
	}
	if got := strings.Join(tagsOfEntry(t, srv, id), "|"); got != "redstone|iron farm|compact" {
		t.Errorf("tags after a refresh = %q: the refresh saved", got)
	}
	form.Set("action", "publish")
	if rec := c.post(entryURL(id, ""), form); rec.Code != http.StatusSeeOther {
		t.Fatalf("update = %d %s", rec.Code, rec.Body.String())
	}
	if got := strings.Join(tagsOfEntry(t, srv, id), "|"); got != "redstone|compact|storage" {
		t.Errorf("tags after saving = %q", got)
	}
}

// The Enter key triggers the first submit button of a form. In the entry
// form that must never be one that saves, publishes or unpublishes.
func TestEnterNeverSavesTheEntryForm(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")
	id := addEntry(t, srv, "ulli", games, "Published", store.EntryPublic, true)

	submit := regexp.MustCompile(`(?s)<button\b[^>]*type="submit"[^>]*>`)
	for name, target := range map[string]string{"new": "/entries/new", "edit": entryURL(id, "edit")} {
		page := c.get(target).Body.String()
		start := strings.Index(page, `<form class="panel form"`)
		if start < 0 {
			t.Fatalf("%s: no entry form", name)
		}
		form := page[start:]
		form = form[:strings.Index(form, "</form>")]
		// With JavaScript the <noscript> button is not part of the page.
		withJS := regexp.MustCompile(`(?s)<noscript>.*?</noscript>`).ReplaceAllString(form, "")
		for variant, html := range map[string]string{"without JavaScript": form, "with JavaScript": withJS} {
			first := attrs(submit.FindString(html))
			if first["name"] != "action" || (first["value"] != "tags" && first["value"] != "fields") {
				t.Errorf("%s form %s: Enter triggers %v", name, variant, first)
			}
			if _, ok := first["formnovalidate"]; !ok && !strings.Contains(submit.FindString(html), "formnovalidate") {
				t.Errorf("%s form %s: the refresh button validates the form", name, variant)
			}
		}
		if !strings.Contains(withJS, `value="draft"`) || !strings.Contains(withJS, `value="publish"`) {
			t.Errorf("%s form: the saving buttons are missing", name)
		}
	}
}

// The suggestions leave out what is already set as a chip.
func TestTagSuggestionsSkipChips(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	owner := userByName(t, srv, "ulli").ID
	addTaggedEntry(t, srv, games, owner, store.EntryPublic, store.EntryPublished, "farm, fabric, forge")
	c := signedIn(t, srv, "ulli")

	body := c.get("/tags/suggest?tags=f&tag=farm&tag=Forge").Body.String()
	if !strings.Contains(body, `<option value="fabric">`) || strings.Contains(body, `"farm"`) || strings.Contains(body, `"forge"`) {
		t.Errorf("suggestions with chips set = %s", body)
	}
}
