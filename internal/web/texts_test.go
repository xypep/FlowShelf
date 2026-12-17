package web

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/store"
)

func blueprintString(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("../blueprint/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(raw))
}

// switchTexts sets the text contents setting of a category.
func switchTexts(t *testing.T, srv *Server, id int64, setting string) {
	t.Helper()
	tree, err := srv.categories.Tree(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p := tree.ByID(id).Params()
	p.TextContents = setting
	if err := srv.categories.Update(context.Background(), id, p); err != nil {
		t.Fatal(err)
	}
}

// addTextEntry files an entry with one text through the service.
func addTextEntry(t *testing.T, srv *Server, owner string, category int64, title string, visibility store.EntryVisibility, text entries.TextInput, anonymous bool) (int64, int64) {
	t.Helper()
	ctx := context.Background()
	id, err := srv.entries.Create(ctx, subjectOf(t, srv, owner), entries.Input{
		CategoryID: category, Title: title, Visibility: visibility, Publish: true, Form: url.Values{},
		Texts: []entries.TextInput{text}, AnonymousDownload: &anonymous,
	})
	if err != nil {
		t.Fatalf("create entry with text: %v", err)
	}
	entry, err := srv.entries.Get(ctx, subjectOf(t, srv, owner), id)
	if err != nil || len(entry.Texts) != 1 {
		t.Fatalf("entry texts: %v %v", entry.Texts, err)
	}
	return id, entry.Texts[0].ID
}

func textURL(entry, text int64) string {
	return entryURL(entry, "texts/"+strconv.FormatInt(text, 10))
}

func TestCategorySettingForTexts(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)

	page := admin.get("/settings/categories/" + strconv.FormatInt(games, 10)).Body.String()
	for _, want := range []string{`<legend>Text contents</legend>`, `name="text_contents" value="inherit" checked`, `Allowed`, `Not allowed`} {
		if !strings.Contains(page, want) {
			t.Errorf("category form lacks %s", want)
		}
	}
	form := url.Values{"name": {"Games"}, "visibility": {"inherit"}, "text_contents": {"on"}}
	if rec := admin.post("/settings/categories/"+strconv.FormatInt(games, 10), form); rec.Code != http.StatusSeeOther {
		t.Fatalf("save category = %d: %s", rec.Code, rec.Body.String())
	}
	tree, _ := srv.categories.Tree(context.Background())
	if !tree.ByID(games).TextsAllowed() {
		t.Error("the setting was not stored")
	}
	if list := admin.get("/settings/categories").Body.String(); !strings.Contains(list, "Text contents") {
		t.Error("the category tree does not show the setting")
	}
	form.Set("text_contents", "maybe")
	if rec := admin.post("/settings/categories/"+strconv.FormatInt(games, 10), form); rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), "Choose whether entries here can have text contents.") {
		t.Errorf("unknown setting = %d", rec.Code)
	}
	// New categories can be created with it.
	form = url.Values{"name": {"Blueprints"}, "visibility": {"inherit"}, "text_contents": {"off"}, "parent": {strconv.FormatInt(games, 10)}}
	if rec := admin.post("/settings/categories", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create category = %d", rec.Code)
	}
	tree, _ = srv.categories.Tree(context.Background())
	if tree.ByPath("games/blueprints").TextsAllowed() {
		t.Error("switched off below an allowing parent, but still allowed")
	}
}

func TestEntryFormOffersTextsWhereAllowed(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	plain := addCategory(t, srv, 0, "Mods", store.CategoryInherit)
	bps := addCategory(t, srv, 0, "Blueprints", store.CategoryInherit)
	switchTexts(t, srv, bps, categories.TextsOn)
	ulli := signedIn(t, srv, "ulli")

	if body := ulli.get("/entries/new?category=" + strconv.FormatInt(plain, 10)).Body.String(); !strings.Contains(body, `<div id="entry-texts" hidden></div>`) || strings.Contains(body, `name="text_body"`) {
		t.Error("texts offered in a category without them")
	}
	body := ulli.get("/entries/new?category=" + strconv.FormatInt(bps, 10)).Body.String()
	for _, want := range []string{`<legend>Text contents</legend>`, `name="text_title"`, `name="text_format"`, `<option value="factorio-blueprint" selected>Factorio blueprint</option>`, `name="text_body"`, `Up to 2 MB.`} {
		if !strings.Contains(body, want) {
			t.Errorf("form lacks %s", want)
		}
	}
	// Picking another category swaps the part, keeping what was typed.
	rec := ulli.post("/entries/fields", url.Values{"category": {strconv.FormatInt(bps, 10)}, "text_body": {"typed"}}, "HX-Request", "true")
	if !strings.Contains(rec.Body.String(), `id="entry-texts" hx-swap-oob="true"`) || !strings.Contains(rec.Body.String(), ">typed</textarea>") {
		t.Errorf("fields answer lacks the texts part: %s", rec.Body.String())
	}
	rec = ulli.post("/entries/fields", url.Values{"category": {strconv.FormatInt(plain, 10)}}, "HX-Request", "true")
	if !strings.Contains(rec.Body.String(), `<div id="entry-texts" hidden hx-swap-oob="true"></div>`) {
		t.Errorf("texts part not hidden for a category without texts: %s", rec.Body.String())
	}
}

func TestSavingABlueprintThroughTheForm(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	bps := addCategory(t, srv, 0, "Blueprints", store.CategoryInherit)
	switchTexts(t, srv, bps, categories.TextsOn)
	ulli := signedIn(t, srv, "ulli")
	book := blueprintString(t, "book.txt")

	// A broken string comes back with a clear message and what was typed.
	form := entryForm(bps, "Starter base", "publish")
	form.Set("visibility", "public")
	form.Set("text_format", "factorio-blueprint")
	form.Set("text_body", book[:201])
	rec := ulli.post("/entries", form)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "This blueprint string is incomplete") ||
		!strings.Contains(rec.Body.String(), book[:201]+"</textarea>") {
		t.Fatalf("broken blueprint = %d", rec.Code)
	}
	if countEntries(t, srv) != 0 {
		t.Fatal("an entry was saved with a broken blueprint")
	}

	form.Set("text_title", "Whole book")
	form.Set("text_body", book)
	if rec := ulli.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("save = %d: %s", rec.Code, rec.Body.String())
	}
	id := lastEntryID(t, srv)
	page := ulli.get(entryURL(id, "")).Body.String()
	entry, _ := srv.entries.Get(context.Background(), subjectOf(t, srv, "ulli"), id)
	text := entry.Texts[0]
	for _, want := range []string{
		`<h2 class="panel-title" id="texts-h">Blueprint</h2>`, `<h3 class="text-name">Whole book</h3>`,
		`<p class="text-facts num">Blueprint book · 4 blueprints · 30 entities · Factorio 1.1.80</p>`,
		`data-copy-url="` + textURL(id, text.ID) + `"`, `Copy blueprint`, `Download as .txt`,
		`<pre class="text-preview"><code>` + book[:240] + `…</code></pre>`,
		"Start of the text · 1.2 KB in all",
		"1 text", // the version line
	} {
		if !strings.Contains(page, want) {
			t.Errorf("entry page lacks %s", want)
		}
	}
	// The copy button only shows with JavaScript; the download works without.
	if !strings.Contains(page, `hidden><svg`) {
		t.Error("the copy button is not hidden for pages without JavaScript")
	}

	// The text itself.
	rec = ulli.get(textURL(id, text.ID))
	if rec.Code != http.StatusOK || rec.Body.String() != book {
		t.Fatalf("text = %d, %d bytes", rec.Code, rec.Body.Len())
	}
	for header, want := range map[string]string{
		"Content-Type":           "text/plain; charset=utf-8",
		"Content-Disposition":    `attachment; filename=Whole-book.txt`,
		"X-Content-Type-Options": "nosniff",
		"Cache-Control":          "private, no-cache",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
	if rec := ulli.get(textURL(id, text.ID), "If-None-Match", `"`+text.Hash+`"`); rec.Code != http.StatusNotModified {
		t.Errorf("unchanged text sent again: %d", rec.Code)
	}

	// The edit form lists it with "Remove"; removing works.
	edit := ulli.get(entryURL(id, "edit")).Body.String()
	if !strings.Contains(edit, `name="remove_text" value="`+strconv.FormatInt(text.ID, 10)+`"`) || !strings.Contains(edit, "Factorio blueprint · 1.2 KB") {
		t.Error("edit form does not list the text")
	}
	form = entryForm(bps, "Starter base", "publish")
	form.Set("visibility", "public")
	form.Set("remove_text", strconv.FormatInt(text.ID, 10))
	if rec := ulli.post(entryURL(id, ""), form); rec.Code != http.StatusSeeOther {
		t.Fatalf("remove text = %d: %s", rec.Code, rec.Body.String())
	}
	if page := ulli.get(entryURL(id, "")).Body.String(); strings.Contains(page, "text-contents") {
		t.Error("removed text still on the page")
	}
}

func TestPlainTextAndVersions(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	cfg := addCategory(t, srv, 0, "Configs", store.CategoryInherit)
	switchTexts(t, srv, cfg, categories.TextsOn)
	ulli := signedIn(t, srv, "ulli")
	id, textID := addTextEntry(t, srv, "ulli", cfg, "Keybinds", store.EntryPublic,
		entries.TextInput{Format: entries.FormatPlain, Body: "bind <F5> \"quickload\""}, false)

	page := ulli.get(entryURL(id, "")).Body.String()
	for _, want := range []string{`Copy text`, `<h3 class="text-name">Text</h3>`, `bind &lt;F5&gt; &#34;quickload&#34;</code>`, `>21 B</p>`} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	if strings.Contains(page, "<F5>") || strings.Contains(page, "text-facts") {
		t.Error("plain text page shows the wrong things")
	}

	// The new-version form keeps texts unless unticked and adds one.
	form := ulli.get(entryURL(id, "versions/new")).Body.String()
	if !strings.Contains(form, `name="keep_text" value="`+strconv.FormatInt(textID, 10)+`" checked`) {
		t.Error("new-version form does not keep the text by default")
	}
	rec := ulli.post(entryURL(id, "versions"), url.Values{
		"keep_text": {strconv.FormatInt(textID, 10)}, "text_format": {"plain"}, "text_title": {"Mouse"}, "text_body": {"sens 2.5"},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("add version = %d: %s", rec.Code, rec.Body.String())
	}
	page = ulli.get(entryURL(id, "")).Body.String()
	if !strings.Contains(page, `<h2 class="panel-title" id="texts-h">Texts <span class="count">2</span></h2>`) || !strings.Contains(page, "v2") {
		t.Error("the new version does not show both texts")
	}
	// The text of v1 stays reachable from the version list.
	if rec := ulli.get(textURL(id, textID)); rec.Code != http.StatusOK {
		t.Errorf("text of the older version = %d", rec.Code)
	}
	// An empty version is refused with the right words.
	rec = ulli.post(entryURL(id, "versions"), url.Values{})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Add at least one file or text to the new version.") {
		t.Errorf("empty version = %d", rec.Code)
	}
}

func TestTextRights(t *testing.T) {
	srv := newTestServer(t, publicAccess, func(c *config.Config) {})
	cast(t, srv)
	bps := addCategory(t, srv, 0, "Blueprints", store.CategoryInherit)
	switchTexts(t, srv, bps, categories.TextsOn)
	members := addCategory(t, srv, 0, "Members", store.CategoryMembers)
	switchTexts(t, srv, members, categories.TextsOn)
	text := entries.TextInput{Format: entries.FormatBlueprint, Body: blueprintString(t, "combinator.txt")}

	private, privateText := addTextEntry(t, srv, "ulli", bps, "Private", store.EntryPrivate, text, true)
	public, publicText := addTextEntry(t, srv, "ulli", bps, "Public", store.EntryPublic, text, false)
	open, openText := addTextEntry(t, srv, "ulli", bps, "Open", store.EntryPublic, text, true)
	inner, innerText := addTextEntry(t, srv, "ulli", members, "Inner", store.EntryPublic, text, true)
	visitor := newClient(t, srv.Handler())

	for _, tc := range []struct {
		name   string
		who    *client
		target string
		want   int
	}{
		{"owner, private", signedIn(t, srv, "ulli"), textURL(private, privateText), http.StatusOK},
		{"moderator, private", signedIn(t, srv, "mona"), textURL(private, privateText), http.StatusOK},
		{"other member, private", signedIn(t, srv, "olga"), textURL(private, privateText), http.StatusNotFound},
		{"visitor, private", visitor, textURL(private, privateText), http.StatusNotFound},
		{"viewer, public", signedIn(t, srv, "vera"), textURL(public, publicText), http.StatusOK},
		{"visitor, public without anonymous downloads", visitor, textURL(public, publicText), http.StatusSeeOther},
		{"visitor, anonymous downloads", visitor, textURL(open, openText), http.StatusOK},
		{"visitor, members-only category", visitor, textURL(inner, innerText), http.StatusNotFound},
		{"text of another entry", signedIn(t, srv, "vera"), textURL(public, openText), http.StatusNotFound},
		{"unknown text", signedIn(t, srv, "vera"), textURL(public, 9999), http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if rec := tc.who.get(tc.target); rec.Code != tc.want {
				t.Errorf("GET %s = %d, want %d", tc.target, rec.Code, tc.want)
			}
		})
	}
	// The page tells visitors to sign in instead of offering the copy.
	page := visitor.get(entryURL(public, "")).Body.String()
	if !strings.Contains(page, "Sign in to copy") || strings.Contains(page, "data-copy-url") || strings.Contains(page, "text-preview") {
		t.Error("a visitor who may not download sees the text")
	}
	if page := visitor.get(entryURL(open, "")).Body.String(); !strings.Contains(page, "Copy blueprint") {
		t.Error("anonymous downloads allowed, but no copy button")
	}
}
