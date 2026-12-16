package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/fields"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/youtube"
)

// subjectOf builds the acting subject for an account created by addUser.
func subjectOf(t *testing.T, srv *Server, name string) authz.Subject {
	t.Helper()
	user := userByName(t, srv, name)
	role, err := srv.queries.GetRole(context.Background(), user.Role)
	if err != nil {
		t.Fatal(err)
	}
	return authz.Subject{UserID: user.ID, RoleKey: user.Role, Level: authz.LevelOf(role.Level)}
}

// addEntry files an entry through the service, as the named account.
func addEntry(t *testing.T, srv *Server, owner string, category int64, title string, visibility store.EntryVisibility, publish bool) int64 {
	t.Helper()
	id, err := srv.entries.Create(context.Background(), subjectOf(t, srv, owner), entries.Input{
		CategoryID: category, Title: title, Visibility: visibility, Publish: publish, Form: url.Values{},
	})
	if err != nil {
		t.Fatalf("create entry %q: %v", title, err)
	}
	return id
}

func entryURL(id int64, action string) string {
	target := "/e/" + strconv.FormatInt(id, 10)
	if action != "" {
		target += "/" + action
	}
	return target
}

// entryForm is a valid form for the entry pages.
func entryForm(category int64, title, action string) url.Values {
	return url.Values{
		"category": {strconv.FormatInt(category, 10)}, "title": {title},
		"visibility": {"private"}, "action": {action},
	}
}

// signedIn returns a client signed in as an account created by addUser.
func signedIn(t *testing.T, srv *Server, name string) *client {
	t.Helper()
	c := newClient(t, srv.Handler())
	c.login(name, adminPassword)
	return c
}

// cast creates the usual accounts: vera (viewer), ulli and olga
// (uploaders), mona (moderator). root is the admin.
func cast(t *testing.T, srv *Server) {
	t.Helper()
	for name, role := range map[string]string{
		"vera": store.RoleViewer, "ulli": store.RoleUploader, "olga": store.RoleUploader, "mona": store.RoleModerator,
	} {
		addUser(t, srv, name, role, store.UserActive)
	}
}

func lastEntryID(t *testing.T, srv *Server) int64 {
	t.Helper()
	var id int64
	if err := srv.db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM entries`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func countEntries(t *testing.T, srv *Server) int {
	t.Helper()
	var n int
	if err := srv.db.QueryRow(`SELECT COUNT(*) FROM entries`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// ---- Rights ------------------------------------------------------------------

func TestEntryFormNeedsUploadRights(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	form := entryForm(games, "Mine", "draft")

	anon := newClient(t, srv.Handler())
	if rec := anon.get("/entries/new"); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("anonymous form = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if rec := anon.post("/entries", form); rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous create = %d, want 401", rec.Code)
	}
	viewer := signedIn(t, srv, "vera")
	for _, rec := range []*httptest.ResponseRecorder{
		viewer.get("/entries/new"), viewer.post("/entries", form), viewer.post("/entries/fields", form),
	} {
		if rec.Code != http.StatusForbidden {
			t.Errorf("viewer = %d, want 403", rec.Code)
		}
	}
	if n := countEntries(t, srv); n != 0 {
		t.Fatalf("%d entries were created without the right to", n)
	}
	for _, name := range []string{"ulli", "mona", adminName} {
		c := signedIn(t, srv, name)
		if rec := c.get("/entries/new"); rec.Code != http.StatusOK {
			t.Errorf("%s: form = %d", name, rec.Code)
		}
		rec := c.post("/entries", form)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != entryURL(lastEntryID(t, srv), "") {
			t.Errorf("%s: create = %d %s", name, rec.Code, rec.Header().Get("Location"))
		}
	}
}

func TestEntryWritesNeedTheCSRFToken(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	id := addEntry(t, srv, "ulli", games, "Mine", store.EntryPublic, true)
	owner := signedIn(t, srv, "ulli")
	owner.csrf()

	form := entryForm(games, "Changed", "publish")
	form.Set("confirm", "yes")
	for _, target := range []string{"/entries", "/entries/fields", entryURL(id, ""), entryURL(id, "delete")} {
		if rec := owner.postRaw(target, form); rec.Code != http.StatusForbidden {
			t.Errorf("POST %s without token = %d, want 403", target, rec.Code)
		}
		wrong := url.Values{}
		for k, v := range form {
			wrong[k] = v
		}
		wrong.Set(csrfField, "forged")
		if rec := owner.postRaw(target, wrong); rec.Code != http.StatusForbidden {
			t.Errorf("POST %s with a forged token = %d, want 403", target, rec.Code)
		}
	}
	entry, err := srv.entries.Get(context.Background(), subjectOf(t, srv, "ulli"), id)
	if err != nil || entry.Title != "Mine" || countEntries(t, srv) != 1 {
		t.Errorf("a request without token changed something: %q, %v", entry.Title, err)
	}
}

// Who gets to open an entry page, on a private instance.
func TestEntryPageRights(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	open := addCategory(t, srv, 0, "Open", store.CategoryInherit)
	family := addCategory(t, srv, 0, "Family", store.CategoryRoles, store.RoleCustom1)

	ids := map[string]int64{
		"public":   addEntry(t, srv, "ulli", open, "public entry", store.EntryPublic, true),
		"unlisted": addEntry(t, srv, "ulli", open, "unlisted entry", store.EntryUnlisted, true),
		"private":  addEntry(t, srv, "ulli", open, "private entry", store.EntryPrivate, true),
		"draft":    addEntry(t, srv, "ulli", open, "draft entry", store.EntryPublic, false),
		"family":   addEntry(t, srv, adminName, family, "family entry", store.EntryPublic, true),
	}
	want := map[string]map[string]int{
		"vera":    {"public": 200, "unlisted": 200, "private": 404, "draft": 404, "family": 404},
		"olga":    {"public": 200, "unlisted": 200, "private": 404, "draft": 404, "family": 404},
		"ulli":    {"public": 200, "unlisted": 200, "private": 200, "draft": 200, "family": 404},
		"mona":    {"public": 200, "unlisted": 200, "private": 200, "draft": 200, "family": 404},
		adminName: {"public": 200, "unlisted": 200, "private": 200, "draft": 200, "family": 200},
	}
	for name, expectations := range want {
		c := signedIn(t, srv, name)
		for kind, status := range expectations {
			if rec := c.get(entryURL(ids[kind], "")); rec.Code != status {
				t.Errorf("%s opens the %s entry: %d, want %d", name, kind, rec.Code, status)
			}
		}
	}
	// Private instance: without an account every address leads to sign-in.
	anon := newClient(t, srv.Handler())
	for kind, id := range ids {
		if rec := anon.get(entryURL(id, "")); rec.Code != http.StatusSeeOther {
			t.Errorf("anonymous opens the %s entry on a private instance: %d", kind, rec.Code)
		}
	}
	if rec := signedIn(t, srv, "vera").get("/e/9999"); rec.Code != http.StatusNotFound {
		t.Errorf("missing entry = %d", rec.Code)
	}
	if rec := signedIn(t, srv, "vera").get("/e/abc"); rec.Code != http.StatusNotFound {
		t.Errorf("nonsense id = %d", rec.Code)
	}
}

// On a public instance, published public entries are there for everyone;
// everything else stays hidden, and hidden means "not found".
func TestPublicInstanceShowsOnlyPublicEntriesToVisitors(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	open := addCategory(t, srv, 0, "Open", store.CategoryInherit)
	members := addCategory(t, srv, 0, "Members", store.CategoryMembers)
	below := addCategory(t, srv, members, "Below", store.CategoryInherit)

	public := addEntry(t, srv, "ulli", open, "public entry", store.EntryPublic, true)
	unlisted := addEntry(t, srv, "ulli", open, "unlisted entry", store.EntryUnlisted, true)
	private := addEntry(t, srv, "ulli", open, "private entry", store.EntryPrivate, true)
	draft := addEntry(t, srv, "ulli", open, "draft entry", store.EntryPublic, false)
	inMembers := addEntry(t, srv, "ulli", members, "members entry", store.EntryPublic, true)
	inBelow := addEntry(t, srv, "ulli", below, "below entry", store.EntryPublic, true)

	anon := newClient(t, srv.Handler())
	for id, status := range map[int64]int{public: 200, unlisted: 200, private: 404, draft: 404, inMembers: 404, inBelow: 404} {
		if rec := anon.get(entryURL(id, "")); rec.Code != status {
			t.Errorf("visitor opens entry %d: %d, want %d", id, rec.Code, status)
		}
	}
	body := anon.get("/c/open").Body.String()
	if !strings.Contains(body, "public entry") {
		t.Error("the public entry is not listed for visitors")
	}
	for _, hidden := range []string{"unlisted entry", "private entry", "draft entry"} {
		if strings.Contains(body, hidden) {
			t.Errorf("the %s is listed for visitors", hidden)
		}
	}
	if rec := anon.get("/c/members"); rec.Code != http.StatusNotFound {
		t.Errorf("members category for a visitor = %d", rec.Code)
	}
	// A member sees the members category and what is in it.
	member := signedIn(t, srv, "vera")
	if body := member.get("/c/members").Body.String(); !strings.Contains(body, "members entry") || !strings.Contains(body, "below entry") {
		t.Error("a member does not see the entries of the members category")
	}
	for _, id := range []int64{inMembers, inBelow} {
		if rec := member.get(entryURL(id, "")); rec.Code != http.StatusOK {
			t.Errorf("member opens entry %d: %d", id, rec.Code)
		}
	}
	// Visitors get no editing tools and no way in.
	page := anon.get(entryURL(public, "")).Body.String()
	if strings.Contains(page, "Edit entry") || strings.Contains(page, entryURL(public, "edit")) {
		t.Error("a visitor is offered to edit the entry")
	}
	if rec := anon.get(entryURL(public, "edit")); rec.Code != http.StatusSeeOther {
		t.Errorf("visitor opens the edit form: %d", rec.Code)
	}
	if rec := anon.get("/library"); rec.Code != http.StatusSeeOther {
		t.Errorf("visitor opens the library: %d", rec.Code)
	}
}

func TestOnlyOwnerAndStaffChangeOrDeleteAnEntry(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)

	for name, allowed := range map[string]bool{"vera": false, "olga": false, "ulli": true, "mona": true, adminName: true} {
		id := addEntry(t, srv, "ulli", games, "Original", store.EntryPublic, true)
		c := signedIn(t, srv, name)
		page := c.get(entryURL(id, "")).Body.String()
		if got := strings.Contains(page, `href="`+entryURL(id, "edit")+`"`); got != allowed {
			t.Errorf("%s: edit link shown = %v, want %v", name, got, allowed)
		}
		wantForm, wantWrite := http.StatusForbidden, http.StatusForbidden
		if allowed {
			wantForm, wantWrite = http.StatusOK, http.StatusSeeOther
		}
		if rec := c.get(entryURL(id, "edit")); rec.Code != wantForm {
			t.Errorf("%s: edit form = %d, want %d", name, rec.Code, wantForm)
		}
		change := entryForm(games, "Changed by "+name, "publish")
		change.Set("visibility", "public")
		if rec := c.post(entryURL(id, ""), change); rec.Code != wantWrite {
			t.Errorf("%s: update = %d, want %d", name, rec.Code, wantWrite)
		}
		entry, err := srv.entries.Get(context.Background(), subjectOf(t, srv, adminName), id)
		if err != nil {
			t.Fatal(err)
		}
		if changed := entry.Title != "Original"; changed != allowed {
			t.Errorf("%s: entry changed = %v, want %v", name, changed, allowed)
		}
		if entry.OwnerID != userByName(t, srv, "ulli").ID {
			t.Errorf("%s: the owner changed", name)
		}
		if rec := c.post(entryURL(id, "delete"), url.Values{"confirm": {"yes"}}); rec.Code != wantWrite {
			t.Errorf("%s: delete = %d, want %d", name, rec.Code, wantWrite)
		}
		_, err = srv.entries.Get(context.Background(), subjectOf(t, srv, adminName), id)
		if gone := err != nil; gone != allowed {
			t.Errorf("%s: entry gone = %v, want %v", name, gone, allowed)
		}
	}

	// Somebody else's private entry: every address answers "not found".
	secret := addEntry(t, srv, "ulli", games, "Secret", store.EntryPrivate, false)
	other := signedIn(t, srv, "olga")
	for _, rec := range []*httptest.ResponseRecorder{
		other.get(entryURL(secret, "")), other.get(entryURL(secret, "edit")),
		other.post(entryURL(secret, ""), entryForm(games, "x", "draft")),
		other.post(entryURL(secret, "delete"), url.Values{"confirm": {"yes"}}),
	} {
		if rec.Code != http.StatusNotFound {
			t.Errorf("other uploader on a private entry = %d, want 404", rec.Code)
		}
	}
}

func TestDeleteNeedsConfirmation(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	id := addEntry(t, srv, "ulli", games, "Keep me", store.EntryPublic, true)
	owner := signedIn(t, srv, "ulli")

	rec := owner.post(entryURL(id, "delete"), url.Values{})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != entryURL(id, "edit") {
		t.Fatalf("unconfirmed delete = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if body := owner.get(entryURL(id, "edit")).Body.String(); !strings.Contains(body, "Tick the box") {
		t.Error("the edit page does not say why nothing was deleted")
	}
	if countEntries(t, srv) != 1 {
		t.Fatal("entry was deleted without confirmation")
	}
	rec = owner.post(entryURL(id, "delete"), url.Values{"confirm": {"yes"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/c/games" {
		t.Errorf("delete = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if countEntries(t, srv) != 0 {
		t.Error("entry is still there")
	}
	if body := owner.get("/c/games").Body.String(); !strings.Contains(body, "Entry deleted.") {
		t.Error("no confirmation after deleting")
	}
}

// ---- Form --------------------------------------------------------------------

func TestNewEntryStartsPrivateAndAsDraft(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	owner := signedIn(t, srv, "ulli")

	body := owner.get("/entries/new?category=" + strconv.FormatInt(games, 10)).Body.String()
	seen := 0
	for _, tag := range inputTag.FindAllString(body, -1) {
		a := attrs(tag)
		if a["name"] != "visibility" {
			continue
		}
		seen++
		// templ writes boolean attributes without a value.
		checked := strings.Contains(tag, " checked")
		if checked != (a["value"] == "private") {
			t.Errorf("visibility %q preselected = %v", a["value"], checked)
		}
	}
	if seen != 3 {
		t.Errorf("%d visibility options, want private, unlisted and public", seen)
	}
	if !strings.Contains(body, `<option value="`+strconv.FormatInt(games, 10)+`" selected>Games</option>`) {
		t.Error("the category from the link is not preselected")
	}

	// A form that says nothing about visibility is refused, not published.
	form := entryForm(games, "No visibility", "publish")
	form.Del("visibility")
	if rec := owner.post("/entries", form); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("create without visibility = %d", rec.Code)
	}

	rec := owner.post("/entries", entryForm(games, "First", "draft"))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create = %d", rec.Code)
	}
	id := lastEntryID(t, srv)
	page := owner.get(entryURL(id, "")).Body.String()
	for _, want := range []string{"Draft saved.", `<span class="badge badge-dashed">Draft</span>`, `<span class="badge badge-dark">Private</span>`, "<h1>First</h1>"} {
		if !strings.Contains(page, want) {
			t.Errorf("entry page lacks %q", want)
		}
	}
	if rec := signedIn(t, srv, "olga").get(entryURL(id, "")); rec.Code != http.StatusNotFound {
		t.Errorf("another member opens the fresh entry: %d", rec.Code)
	}
}

func TestEntryFormReportsProblemsAndKeepsInput(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	players := addField(t, srv, games, "Players", store.FieldNumber)
	owner := signedIn(t, srv, "ulli")

	form := url.Values{
		"category": {strconv.FormatInt(games, 10)}, "title": {""}, "description": {"Kept <b>text</b>"},
		"visibility": {"unlisted"}, "source_url": {"javascript:alert(1)"}, "videos": {"https://vimeo.com/1"},
		"tags": {"good, <bad>"}, "original_author": {"Someone"}, "license": {"MIT"},
		players.InputName(): {"many"}, "action": {"publish"},
	}
	rec := owner.post("/entries", form)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"The entry was not saved", "Enter a title.", "Enter a web address", "Use links to YouTube videos",
		"does not work as a tag", "Enter a number",
		"Kept &lt;b&gt;text&lt;/b&gt;</textarea>", `value="Someone"`, `value="MIT"`, `value="many"`,
		`name="tag" value="good" checked`, `name="tags" type="text" value="&lt;bad&gt;"`, `value="javascript:alert(1)"`, "https://vimeo.com/1</textarea>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("form lacks %q", want)
		}
	}
	if !strings.Contains(body, `value="unlisted" checked`) {
		t.Error("the chosen visibility is not kept")
	}
	if strings.Contains(body, "<b>text</b>") {
		t.Error("submitted markup is echoed unescaped")
	}
	if countEntries(t, srv) != 0 {
		t.Error("a rejected form created an entry")
	}
}

func TestCategoryFieldsInTheEntryForm(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	farms := addCategory(t, srv, games, "Farms", store.CategoryInherit)
	media := addCategory(t, srv, 0, "Media", store.CategoryInherit)
	hidden := addCategory(t, srv, 0, "Hidden", store.CategoryRoles, store.RoleCustom1)
	version := addField(t, srv, games, "Game version", store.FieldText)
	kind := addField(t, srv, farms, "Kind", store.FieldSelect, "Iron", "Gold")
	biomes := addField(t, srv, farms, "Biomes", store.FieldMultiSelect, "Plains", "Desert")
	size := addField(t, srv, farms, "Footprint", store.FieldDimensions)
	length := addField(t, srv, media, "Length", store.FieldNumber)
	secret := addField(t, srv, hidden, "Secret field", store.FieldText)
	owner := signedIn(t, srv, "ulli")

	// The category list only offers what the member can see.
	body := owner.get("/entries/new").Body.String()
	for _, want := range []string{">Games</option>", ">Games / Farms</option>", ">Media</option>", ">Choose a category</option>"} {
		if !strings.Contains(body, want) {
			t.Errorf("category list lacks %q", want)
		}
	}
	if strings.Contains(body, "Hidden") {
		t.Error("the category list offers a category the member cannot see")
	}
	if strings.Contains(body, "<fieldset class=\"fieldset\" id=\"entry-fields\">") {
		t.Error("fields are shown before a category is chosen")
	}

	// Picking a category loads its fields, inherited ones first; typed
	// values of shared fields survive the change.
	form := entryForm(farms, "", "")
	form.Set(version.InputName(), "1.21 <x>")
	form.Set(kind.InputName(), strconv.FormatInt(kind.Options[1].ID, 10))
	form.Add(biomes.InputName(), strconv.FormatInt(biomes.Options[0].ID, 10))
	form.Set(size.AxisNames()[0], "16")
	rec := owner.post("/entries/fields", form, "HX-Request", "true")
	fragment := rec.Body.String()
	if rec.Code != http.StatusOK || strings.Contains(fragment, "<html") {
		t.Fatalf("fields fragment = %d, a whole page: %v", rec.Code, strings.Contains(fragment, "<html"))
	}
	for _, want := range []string{
		`id="entry-fields"`, "<legend>Farms fields</legend>", "Game version", "Kind", "Biomes", "Footprint",
		`value="1.21 &lt;x&gt;"`, `value="` + strconv.FormatInt(kind.Options[1].ID, 10) + `" selected`,
		`value="` + strconv.FormatInt(biomes.Options[0].ID, 10) + `" checked`,
		`name="` + size.AxisNames()[0] + `"`, `aria-label="Footprint: Height"`,
	} {
		if !strings.Contains(fragment, want) {
			t.Errorf("fields fragment lacks %q", want)
		}
	}
	if strings.Index(fragment, "Game version") > strings.Index(fragment, "Kind") {
		t.Error("inherited fields do not come first")
	}
	form.Set("category", strconv.FormatInt(media, 10))
	if fragment := owner.post("/entries/fields", form).Body.String(); !strings.Contains(fragment, length.InputName()) || strings.Contains(fragment, "Game version") {
		t.Errorf("fields of another category: %s", fragment)
	}
	for _, category := range []string{strconv.FormatInt(hidden, 10), "9999", "abc", ""} {
		form.Set("category", category)
		fragment := owner.post("/entries/fields", form).Body.String()
		if strings.Contains(fragment, secret.Label) || !strings.Contains(fragment, `id="entry-fields"`) || strings.Contains(fragment, "<fieldset") {
			t.Errorf("category %q: fragment = %s", category, fragment)
		}
	}

	// Without JavaScript the same happens by sending the form; nothing is saved.
	form = entryForm(farms, "Typed so far", "fields")
	page := owner.post("/entries", form)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "<legend>Farms fields</legend>") || !strings.Contains(page.Body.String(), `value="Typed so far"`) {
		t.Errorf("loading fields without JavaScript = %d", page.Code)
	}
	if countEntries(t, srv) != 0 {
		t.Error("loading the fields saved an entry")
	}
	// Filing into the hidden category is refused like a missing one.
	if rec := owner.post("/entries", entryForm(hidden, "Sneaky", "draft")); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Choose a category.") {
		t.Errorf("filing into a hidden category = %d", rec.Code)
	}
}

func TestSavingAnEntryThroughTheForm(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	version := addField(t, srv, games, "Game version", store.FieldText)
	required, err := srv.fields.Define(context.Background(), games, fields.Params{Label: "Kind", Type: store.FieldSelect, Required: true, Options: []string{"Iron", "Gold"}})
	if err != nil {
		t.Fatal(err)
	}
	owner := signedIn(t, srv, "ulli")

	form := entryForm(games, "Iron farm", "draft")
	form.Set("description", "Makes **iron**.")
	form.Set("tags", "Redstone, Iron Farm")
	form.Set("original_author", "Ilmango")
	form.Set("source_url", "https://www.example.com/farm?x=1")
	form.Set("license", "CC BY 4.0")
	form.Set("videos", "https://youtu.be/dQw4w9WgXcQ")
	form.Set(version.InputName(), "1.21")
	if rec := owner.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("save draft = %d: a draft may leave required fields empty", rec.Code)
	}
	id := lastEntryID(t, srv)

	// Publishing needs the required field.
	form.Set("action", "publish")
	form.Set("visibility", "public")
	rec := owner.post(entryURL(id, ""), form)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Choose a value.") {
		t.Fatalf("publish without the required field = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), ">Save draft</button>") {
		t.Error("after a failed publish the form no longer treats the entry as a draft")
	}
	form.Set(required.InputName(), strconv.FormatInt(required.Options[0].ID, 10))
	if rec := owner.post(entryURL(id, ""), form); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != entryURL(id, "") {
		t.Fatalf("publish = %d", rec.Code)
	}

	page := owner.get(entryURL(id, "")).Body.String()
	for _, want := range []string{
		"Entry published.", "<h1>Iron farm</h1>", "<p>Makes <strong>iron</strong>.</p>",
		"<dt>Game version</dt>", "1.21", "<dt>Kind</dt>", "Iron",
		"<dt>Original author</dt>", "Ilmango", "<dt>License</dt>", "CC BY 4.0",
		`<a href="https://www.example.com/farm?x=1" target="_blank" rel="nofollow noopener noreferrer">`, "example.com",
		`<a class="tag-link" href="/c/games?tag=redstone">#redstone</a>`, `<a class="tag-link" href="/c/games?tag=iron+farm">#iron farm</a>`,
		`href="https://www.youtube.com/watch?v=dQw4w9WgXcQ"`, `aria-current="page">Iron farm</li>`, `<a href="/c/games">Games</a>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("entry page lacks %q", want)
		}
	}
	if strings.Contains(page, "badge-dashed") || strings.Contains(page, "badge-dark") {
		t.Error("a published public entry carries a state badge")
	}

	// The edit form shows what is stored.
	edit := owner.get(entryURL(id, "edit")).Body.String()
	for _, want := range []string{
		`value="Iron farm"`, "Makes **iron**.</textarea>", `name="tag" value="redstone" checked`, `name="tag" value="iron farm" checked`, `name="tags" type="text" value=""`, `value="Ilmango"`,
		`value="https://www.example.com/farm?x=1"`, `value="CC BY 4.0"`, "https://www.youtube.com/watch?v=dQw4w9WgXcQ</textarea>",
		`value="1.21"`, `value="` + strconv.FormatInt(required.Options[0].ID, 10) + `" selected`, `value="public" checked`,
		">Save changes</button>", ">Move to drafts</button>", ">Delete entry</button>",
	} {
		if !strings.Contains(edit, want) {
			t.Errorf("edit form lacks %q", want)
		}
	}

	// Back to drafts: gone for everybody else.
	form.Set("action", "draft")
	if rec := owner.post(entryURL(id, ""), form); rec.Code != http.StatusSeeOther {
		t.Fatalf("move to drafts = %d", rec.Code)
	}
	if page := owner.get(entryURL(id, "")).Body.String(); !strings.Contains(page, "moved to your drafts") {
		t.Error("no message after moving to drafts")
	}
	if rec := signedIn(t, srv, "olga").get(entryURL(id, "")); rec.Code != http.StatusNotFound {
		t.Errorf("another member opens the draft: %d", rec.Code)
	}
}

// A form sent by HTMX gets its redirect as a header, so the browser loads
// the target as a full page.
func TestEntryFormWorksWithHTMX(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	owner := signedIn(t, srv, "ulli")

	rec := owner.post("/entries", entryForm(games, "Boosted", "draft"), "HX-Request", "true")
	if rec.Code != http.StatusNoContent || rec.Header().Get("HX-Redirect") != entryURL(lastEntryID(t, srv), "") {
		t.Errorf("create via HTMX = %d, HX-Redirect %q", rec.Code, rec.Header().Get("HX-Redirect"))
	}
	if page := owner.get(entryURL(lastEntryID(t, srv), "")).Body.String(); !strings.Contains(page, "Draft saved.") {
		t.Error("the message is lost on the HTMX path")
	}
	rec = owner.post("/entries", entryForm(games, "", "draft"), "HX-Request", "true")
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Enter a title.") {
		t.Errorf("rejected form via HTMX = %d", rec.Code)
	}
	body := owner.get("/entries/new").Body.String()
	for _, want := range []string{`hx-boost="true"`, `hx-disabled-elt=".entry-actions .btn"`, `&#34;code&#34;:&#34;422&#34;,&#34;swap&#34;:true`} {
		if !strings.Contains(body, want) {
			t.Errorf("form page lacks %s", want)
		}
	}
}

// ---- Markdown ----------------------------------------------------------------

func TestEntryPageNeverRunsWhatWasTyped(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	text := addField(t, srv, games, "Note", store.FieldText)
	owner := signedIn(t, srv, "ulli")

	const attack = `<script>alert("x")</script><img src=x onerror=alert(1)>`
	form := entryForm(games, "Title "+attack, "publish")
	form.Set("visibility", "public")
	form.Set("description", attack+"\n\n[click](javascript:alert(1)) ![pixel](https://evil.example/p.gif)\n\n<iframe src=\"https://evil.example\"></iframe>\n\n**fine**")
	form.Set("original_author", attack)
	form.Set("license", attack)
	form.Set("source_url", "https://example.com/\"onmouseover=\"alert(1)")
	form.Set(text.InputName(), attack)
	if rec := owner.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	id := lastEntryID(t, srv)

	for name, body := range map[string]string{
		"entry page":    newClient(t, srv.Handler()).get(entryURL(id, "")).Body.String(),
		"category page": newClient(t, srv.Handler()).get("/c/games").Body.String(),
		"edit form":     owner.get(entryURL(id, "edit")).Body.String(),
		"library":       owner.get("/library").Body.String(),
	} {
		lower := strings.ToLower(body)
		for _, bad := range []string{"<script>alert", "<img src=x", "onerror=alert(1)>", "<iframe", `href="javascript:`, `src="https://evil.example`, `"onmouseover="alert`} {
			if strings.Contains(lower, bad) {
				t.Errorf("%s contains %q", name, bad)
			}
		}
		if !strings.Contains(body, "&lt;script&gt;") {
			t.Errorf("%s does not show the typed markup as text", name)
		}
	}
	page := newClient(t, srv.Handler()).get(entryURL(id, "")).Body.String()
	if !strings.Contains(page, "<strong>fine</strong>") {
		t.Error("harmless Markdown is not rendered")
	}
	// The picture became a plain link; nothing loads from another server.
	if !strings.Contains(page, `<a href="https://evil.example/p.gif" rel="nofollow noreferrer noopener" target="_blank">pixel</a>`) {
		t.Error("the Markdown picture did not become a link")
	}
}

// ---- Lists -------------------------------------------------------------------

func TestCategoryPageListsEntries(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	farms := addCategory(t, srv, games, "Farms", store.CategoryInherit)
	empty := addCategory(t, srv, 0, "Empty", store.CategoryInherit)

	addEntry(t, srv, "ulli", games, "Shown to all", store.EntryPublic, true)
	addEntry(t, srv, "ulli", farms, "From below", store.EntryPublic, true)
	addEntry(t, srv, "ulli", games, "My draft", store.EntryPublic, false)
	addEntry(t, srv, "ulli", games, "My private", store.EntryPrivate, true)

	viewer := signedIn(t, srv, "vera").get("/c/games").Body.String()
	for _, want := range []string{"Shown to all", "From below", `<span class="category-count num">2 entries</span>`} {
		if !strings.Contains(viewer, want) {
			t.Errorf("viewer's list lacks %q", want)
		}
	}
	for _, hidden := range []string{"My draft", "My private", "New entry", "badge-dashed"} {
		if strings.Contains(viewer, hidden) {
			t.Errorf("viewer's list shows %q", hidden)
		}
	}
	owner := signedIn(t, srv, "ulli")
	own := owner.get("/c/games").Body.String()
	for _, want := range []string{"My draft", "My private", `<span class="badge badge-dashed">Draft</span>`, `<span class="badge badge-dark">Private</span>`,
		`<span class="category-count num">4 entries</span>`, `href="/entries/new?category=` + strconv.FormatInt(games, 10) + `"`} {
		if !strings.Contains(own, want) {
			t.Errorf("owner's list lacks %q", want)
		}
	}
	if sub := owner.get("/c/games/farms").Body.String(); !strings.Contains(sub, "From below") || strings.Contains(sub, "Shown to all") {
		t.Error("the subcategory page does not list exactly its own entries")
	}

	// Empty category: one explanation, and one button for those who can file.
	emptyOwner := owner.get("/c/empty").Body.String()
	if !strings.Contains(emptyOwner, "No entries yet") || strings.Count(emptyOwner, `href="/entries/new?category=`+strconv.FormatInt(empty, 10)+`"`) != 1 {
		t.Error("empty category: the uploader is not offered exactly one way to create an entry")
	}
	if !strings.Contains(emptyOwner, ">Create entry</a>") {
		t.Error("empty category: button is not labelled with verb and object")
	}
	if emptyViewer := signedIn(t, srv, "vera").get("/c/empty").Body.String(); !strings.Contains(emptyViewer, "No entries yet") || strings.Contains(emptyViewer, "/entries/new") {
		t.Error("empty category: a viewer is offered to create an entry")
	}
}

func TestCategoryPagePaging(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	for i := 1; i <= entries.DefaultPerPage+3; i++ {
		addEntry(t, srv, "ulli", games, fmt.Sprintf("entry-%02d-", i), store.EntryPublic, true)
	}
	viewer := signedIn(t, srv, "vera")
	first := viewer.get("/c/games").Body.String()
	if got := strings.Count(first, `class="card" href="/e/`); got != entries.DefaultPerPage {
		t.Errorf("page 1 lists %d entries, want %d", got, entries.DefaultPerPage)
	}
	for _, want := range []string{"Page 1 of 2", `href="/c/games?page=2" rel="next"`, `aria-disabled="true">Previous page</span>`} {
		if !strings.Contains(first, want) {
			t.Errorf("page 1 lacks %q", want)
		}
	}
	second := viewer.get("/c/games?page=2").Body.String()
	if got := strings.Count(second, `class="card" href="/e/`); got != 3 {
		t.Errorf("page 2 lists %d entries, want 3", got)
	}
	for _, want := range []string{"Page 2 of 2", `href="/c/games" rel="prev"`, `aria-disabled="true">Next page</span>`} {
		if !strings.Contains(second, want) {
			t.Errorf("page 2 lacks %q", want)
		}
	}
	for _, query := range []string{"?page=99", "?page=-1", "?page=abc", "?page=0"} {
		if rec := viewer.get("/c/games" + query); rec.Code != http.StatusOK {
			t.Errorf("/c/games%s = %d", query, rec.Code)
		}
	}
}

func TestLibraryListsOwnEntries(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	farms := addCategory(t, srv, games, "Farms", store.CategoryInherit)
	mine := addEntry(t, srv, "ulli", farms, "Mine draft", store.EntryPrivate, false)
	addEntry(t, srv, "ulli", games, "Mine public", store.EntryPublic, true)
	addEntry(t, srv, "olga", games, "Not mine", store.EntryPublic, true)

	owner := signedIn(t, srv, "ulli")
	body := owner.get("/library").Body.String()
	for _, want := range []string{
		"<h1>Library</h1>", "Mine draft", "Mine public", "Games / Farms", `<span class="badge badge-dashed">Draft</span>`,
		`<span class="badge">Public</span>`, `href="` + entryURL(mine, "edit") + `" aria-label="Edit Mine draft"`, `href="/entries/new"`,
		`aria-current="true">Library</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("library lacks %q", want)
		}
	}
	if strings.Contains(body, "Not mine") {
		t.Error("library lists somebody else's entry")
	}
	// Staff see other people's entries elsewhere, not in their own library.
	if body := signedIn(t, srv, "mona").get("/library").Body.String(); strings.Contains(body, "Mine draft") || !strings.Contains(body, "No entries yet") {
		t.Error("a moderator's library shows entries of others")
	}
	viewer := signedIn(t, srv, "vera")
	body = viewer.get("/library").Body.String()
	if !strings.Contains(body, "No entries yet") || strings.Contains(body, "/entries/new") || strings.Contains(body, ">Library</a>") {
		t.Error("a viewer's library offers to create entries")
	}
}

// ---- Access mode -------------------------------------------------------------

func TestAnonymousDownloadSwitchOnlyOnPublicInstances(t *testing.T) {
	for _, public := range []bool{false, true} {
		var srv *Server
		if public {
			srv = newTestServer(t, publicAccess)
		} else {
			srv = newTestServer(t)
		}
		cast(t, srv)
		games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
		owner := signedIn(t, srv, "ulli")

		if shown := strings.Contains(owner.get("/entries/new").Body.String(), `name="anonymous_download"`); shown != public {
			t.Errorf("public=%v: switch shown = %v", public, shown)
		}
		form := entryForm(games, "With switch", "draft")
		form.Set("anonymous_download_offered", "1")
		form.Set("anonymous_download", "1")
		if rec := owner.post("/entries", form); rec.Code != http.StatusSeeOther {
			t.Fatalf("create = %d", rec.Code)
		}
		id := lastEntryID(t, srv)
		entry, err := srv.entries.Get(context.Background(), subjectOf(t, srv, "ulli"), id)
		if err != nil {
			t.Fatal(err)
		}
		if entry.AnonymousDownload != public {
			t.Errorf("public=%v: stored switch = %v", public, entry.AnonymousDownload)
		}
		if !public {
			continue
		}
		if !strings.Contains(owner.get(entryURL(id, "edit")).Body.String(), `name="anonymous_download" value="1" checked`) {
			t.Error("the edit form does not show the stored switch")
		}
		// Unticking it switches it off again.
		form.Del("anonymous_download")
		if rec := owner.post(entryURL(id, ""), form); rec.Code != http.StatusSeeOther {
			t.Fatalf("update = %d", rec.Code)
		}
		if entry, _ := srv.entries.Get(context.Background(), subjectOf(t, srv, "ulli"), id); entry.AnonymousDownload {
			t.Error("the switch stayed on after unticking it")
		}
	}
}

func TestNavbarOffersNewEntryToUploaders(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	for name, want := range map[string]bool{"vera": false, "ulli": true, "mona": true, adminName: true} {
		body := signedIn(t, srv, name).get("/").Body.String()
		if got := strings.Contains(body, `href="/entries/new"`) && strings.Contains(body, `href="/library"`); got != want {
			t.Errorf("%s: navbar offers New entry and Library = %v, want %v", name, got, want)
		}
	}
}

// ---- Videos ------------------------------------------------------------------

// fakeYouTube stands in for the thumbnail host and counts requests.
func fakeYouTube(t *testing.T, srv *Server) *atomic.Int32 {
	t.Helper()
	var requests atomic.Int32
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if strings.Contains(r.URL.Path, "nopicture00") {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, []byte("JFIF picture")...))
	}))
	t.Cleanup(source.Close)
	srv.cfg.YouTubeThumbnails = true
	srv.thumbs = youtube.NewThumbnails(t.TempDir(), source.URL)
	return &requests
}

func TestVideosAreLinksWithALocalPicture(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	requests := fakeYouTube(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	owner := signedIn(t, srv, "ulli")

	form := entryForm(games, "With videos", "draft")
	form.Set("videos", "https://youtu.be/dQw4w9WgXcQ\nhttps://www.youtube.com/watch?v=nopicture00")
	if rec := owner.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create = %d", rec.Code)
	}
	srv.background.Wait()
	id := lastEntryID(t, srv)

	page := owner.get(entryURL(id, "")).Body.String()
	for _, want := range []string{
		`<a class="video" href="https://www.youtube.com/watch?v=dQw4w9WgXcQ" target="_blank" rel="noopener noreferrer">`,
		`<img src="/media/youtube/dQw4w9WgXcQ.jpg" alt="" loading="lazy" width="320" height="200">`,
		`href="https://www.youtube.com/watch?v=nopicture00"`, "Watch video 2 on YouTube", "(opens in a new tab)",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("entry page lacks %q", want)
		}
	}
	// No player, nothing loaded from YouTube by the browser.
	for _, bad := range []string{"<iframe", "<video", "<embed", "youtube.com/embed", "ytimg.com", "youtube-nocookie", `src="https://`, "/media/youtube/nopicture00.jpg"} {
		if strings.Contains(page, bad) {
			t.Errorf("entry page contains %q", bad)
		}
	}

	rec := owner.get("/media/youtube/dQw4w9WgXcQ.jpg")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" || !strings.HasPrefix(rec.Body.String(), "\xFF\xD8\xFF") {
		t.Errorf("picture = %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "max-age=") || strings.Contains(cc, "no-store") {
		t.Errorf("picture Cache-Control = %q", cc)
	}
	for _, missing := range []string{"nopicture00.jpg", "unknownvid00.jpg", "dQw4w9WgXcQ.png", "dQw4w9WgXcQ", "..%2f..%2fflowshelf.db.jpg", "short.jpg"} {
		if rec := owner.get("/media/youtube/" + missing); rec.Code != http.StatusNotFound {
			t.Errorf("/media/youtube/%s = %d, want 404", missing, rec.Code)
		}
	}
	// On a private instance pictures are for members, like everything else.
	if rec := newClient(t, srv.Handler()).get("/media/youtube/dQw4w9WgXcQ.jpg"); rec.Code != http.StatusSeeOther {
		t.Errorf("picture without an account = %d", rec.Code)
	}

	// Saving again does not fetch what is already there.
	before := requests.Load()
	form.Set("videos", "https://youtu.be/dQw4w9WgXcQ")
	if rec := owner.post(entryURL(id, ""), form); rec.Code != http.StatusSeeOther {
		t.Fatalf("update = %d", rec.Code)
	}
	srv.background.Wait()
	if after := requests.Load(); after != before {
		t.Errorf("the stored picture was fetched again (%d requests)", after-before)
	}

	// Housekeeping drops pictures no entry links to.
	if rec := owner.post(entryURL(id, "delete"), url.Values{"confirm": {"yes"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("delete = %d", rec.Code)
	}
	srv.housekeeping(context.Background())
	if srv.thumbs.Has("dQw4w9WgXcQ") {
		t.Error("the picture of a video nobody links to is kept")
	}
}

func TestThumbnailsAreNotFetchedWhenSwitchedOff(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	requests := fakeYouTube(t, srv)
	srv.cfg.YouTubeThumbnails = false
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	owner := signedIn(t, srv, "ulli")

	form := entryForm(games, "With video", "draft")
	form.Set("videos", "https://youtu.be/dQw4w9WgXcQ")
	if rec := owner.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create = %d", rec.Code)
	}
	srv.background.Wait()
	srv.housekeeping(context.Background())
	if got := requests.Load(); got != 0 {
		t.Errorf("%d requests went out although fetching is switched off", got)
	}
	page := owner.get(entryURL(lastEntryID(t, srv), "")).Body.String()
	if !strings.Contains(page, `href="https://www.youtube.com/watch?v=dQw4w9WgXcQ"`) || strings.Contains(page, "<img") {
		t.Error("without a picture the video should still be a link, without <img>")
	}
	// The default server never fetches in tests either.
	if plain := newTestServer(t); plain.cfg.YouTubeThumbnails {
		t.Error("test servers must not fetch from other servers")
	}
	entriesDir, _ := os.ReadDir(srv.thumbs.Path("x")[:strings.LastIndex(srv.thumbs.Path("x"), "/")])
	if len(entriesDir) != 0 {
		t.Errorf("%d files in the thumbnail directory", len(entriesDir))
	}
}
