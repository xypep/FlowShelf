package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/fields"
	"github.com/xypep/flowshelf/internal/store"
)

// addField defines a field directly through the service.
func addField(t *testing.T, srv *Server, category int64, label string, typ store.FieldType, options ...string) fields.Field {
	t.Helper()
	field, err := srv.fields.Define(context.Background(), category, fields.Params{Label: label, Type: typ, Options: options})
	if err != nil {
		t.Fatalf("define field %q: %v", label, err)
	}
	return field
}

func fieldURL(id int64, action string) string {
	target := "/settings/fields/" + strconv.FormatInt(id, 10)
	if action != "" {
		target += "/" + action
	}
	return target
}

// ownFieldLabels lists the labels of a category's own fields in order.
func ownFieldLabels(t *testing.T, srv *Server, category int64) string {
	t.Helper()
	own, err := srv.fields.Own(context.Background(), category)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(own))
	for i, f := range own {
		names[i] = f.Label
	}
	return strings.Join(names, ", ")
}

func TestFieldAdminRequiresAdmin(t *testing.T) {
	srv := newTestServer(t)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	field := addField(t, srv, games, "Version", store.FieldText)
	addUser(t, srv, "mona", store.RoleModerator, store.UserActive)
	posts := []string{catURL(games, "fields"), fieldURL(field.ID, ""), fieldURL(field.ID, "up"), fieldURL(field.ID, "down"), fieldURL(field.ID, "delete")}

	anon := newClient(t, srv.Handler())
	mod := newClient(t, srv.Handler())
	mod.login("mona", adminPassword)
	if rec := anon.get(fieldURL(field.ID, "")); rec.Code != http.StatusSeeOther {
		t.Errorf("anonymous GET = %d, want 303", rec.Code)
	}
	if rec := mod.get(fieldURL(field.ID, "")); rec.Code != http.StatusForbidden {
		t.Errorf("moderator GET = %d, want 403", rec.Code)
	}
	form := url.Values{"label": {"Hacked"}, "type": {"text"}}
	for _, path := range posts {
		if rec := anon.post(path, form); rec.Code != http.StatusUnauthorized {
			t.Errorf("anonymous POST %s = %d, want 401", path, rec.Code)
		}
		if rec := mod.post(path, form); rec.Code != http.StatusForbidden {
			t.Errorf("moderator POST %s = %d, want 403", path, rec.Code)
		}
	}
	// Even the admin needs the CSRF token.
	admin := adminClient(t, srv)
	for _, path := range posts {
		if rec := admin.postRaw(path, form); rec.Code != http.StatusForbidden {
			t.Errorf("POST %s without CSRF token = %d, want 403", path, rec.Code)
		}
	}
	if got := ownFieldLabels(t, srv, games); got != "Version" {
		t.Errorf("fields changed by unauthorised requests: %s", got)
	}
}

func TestAdminAddsFields(t *testing.T) {
	srv := newTestServer(t)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	admin := adminClient(t, srv)

	if body := admin.get(catURL(games, "")).Body.String(); !strings.Contains(body, "No fields yet.") ||
		!strings.Contains(body, `<details class="disclosure">`) {
		t.Error("empty category does not show the empty field list with the folded form")
	}
	rec := admin.post(catURL(games, "fields"), url.Values{
		"label": {"MC version"}, "type": {"select"}, "options": {"1.20\r\n 1.21 \r\n\r\n"}, "required": {"1"},
	})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != catURL(games, "") {
		t.Fatalf("create = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = admin.post(catURL(games, "fields"), url.Values{"label": {"Size"}, "type": {"dimensions"}, "unit": {"blocks"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create size = %d", rec.Code)
	}
	body := admin.get(catURL(games, "")).Body.String()
	for _, want := range []string{
		"Field added.", ">MC version</a>", "Single choice · 1.20, 1.21", `<span class="badge">Required</span>`,
		">Size</a>", "Size (W × H × D) · in blocks",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("category page lacks %q", want)
		}
	}
	if got := ownFieldLabels(t, srv, games); got != "MC version, Size" {
		t.Errorf("fields = %s", got)
	}
	if rec := admin.post(catURL(9999, "fields"), url.Values{"label": {"X"}, "type": {"text"}}); rec.Code != http.StatusNotFound {
		t.Errorf("unknown category = %d, want 404", rec.Code)
	}
}

func TestFieldFormErrorsKeepTheInput(t *testing.T) {
	srv := newTestServer(t)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	addField(t, srv, games, "Version", store.FieldText)
	admin := adminClient(t, srv)

	rec := admin.post(catURL(games, "fields"), url.Values{"label": {"version"}, "type": {"multiselect"}, "options": {"  "}, "unit": {"cm"}, "required": {"1"}})
	body := rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
	for _, want := range []string{
		`<details class="disclosure" open>`, "already has a field with this name", "Enter at least one option.",
		`name="label" type="text" value="version"`, `<option value="multiselect" selected>`,
		`name="required" value="1" checked`, `id="nf-label"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("form lacks %q", want)
		}
	}
	// The category's own form still shows the stored values.
	if !strings.Contains(body, `name="name" type="text" value="Games"`) {
		t.Error("category form lost its values")
	}
	if got := ownFieldLabels(t, srv, games); got != "Version" {
		t.Errorf("rejected field was stored: %s", got)
	}
}

func TestInheritedFieldsAreShownReadOnly(t *testing.T) {
	srv := newTestServer(t)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	minecraft := addCategory(t, srv, games, "Minecraft", store.CategoryInherit)
	platform := addField(t, srv, games, "Platform", store.FieldText)
	version := addField(t, srv, minecraft, "MC version", store.FieldText)

	body := adminClient(t, srv).get(catURL(minecraft, "")).Body.String()
	if !strings.Contains(body, `href="`+catURL(games, "")+`#fields">From Games</a>`) {
		t.Error("inherited field does not point to its category")
	}
	if strings.Contains(body, `action="`+fieldURL(platform.ID, "up")+`"`) || strings.Contains(body, `href="`+fieldURL(platform.ID, "")+`"`) {
		t.Error("inherited field can be changed from the subcategory")
	}
	if !strings.Contains(body, `href="`+fieldURL(version.ID, "")+`" aria-label="Edit field MC version">Edit</a>`) {
		t.Error("own field has no edit link")
	}
	if strings.Index(body, ">Platform<") > strings.Index(body, ">MC version<") {
		t.Error("inherited fields must come first")
	}
}

func TestAdminEditsField(t *testing.T) {
	srv := newTestServer(t)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	version := addField(t, srv, games, "Version", store.FieldSelect, "1.19", "1.20")
	old, current := version.Options[0].ID, version.Options[1].ID
	admin := adminClient(t, srv)

	body := admin.get(fieldURL(version.ID, "")).Body.String()
	for _, want := range []string{
		"<h1>Edit field Version</h1>", "Single choice field of Games", `name="label" type="text" value="Version"`,
		fmt.Sprintf(`name="opt-%d" value="1.19"`, old), fmt.Sprintf(`name="opt-%d" value="1.20"`, current),
		"No entry has a value for this field yet.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("edit page lacks %q", want)
		}
	}
	if strings.Contains(body, `name="type"`) || strings.Contains(body, `name="unit"`) {
		t.Error("edit page offers type or unit for a choice field")
	}

	rec := admin.post(fieldURL(version.ID, ""), url.Values{
		"label": {"MC version"}, "required": {"1"}, "type": {"number"},
		fmt.Sprintf("opt-%d", old): {""}, fmt.Sprintf("opt-%d", current): {"1.20.6"}, "options": {"1.21\n1.22"},
	})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != catURL(games, "") {
		t.Fatalf("update = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	got, err := srv.fields.Get(context.Background(), version.ID)
	if err != nil {
		t.Fatal(err)
	}
	labels := make([]string, len(got.Options))
	for i, o := range got.Options {
		labels[i] = o.Label
	}
	if got.Label != "MC version" || !got.Required || got.Type != store.FieldSelect || strings.Join(labels, ",") != "1.20.6,1.21,1.22" {
		t.Errorf("after update: %+v options %v", got.CategoryField, labels)
	}
	if got.Options[0].ID != current {
		t.Error("renamed option got a new ID; stored values would be lost")
	}
	if body := admin.get(catURL(games, "")).Body.String(); !strings.Contains(body, "Field saved.") {
		t.Error("no confirmation after saving")
	}

	// Errors come back on the same page with what was typed.
	rec = admin.post(fieldURL(version.ID, ""), url.Values{"label": {""}, fmt.Sprintf("opt-%d", current): {"1.21"}})
	body = rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(body, "Enter a name.") || !strings.Contains(body, "listed twice") {
		t.Errorf("status %d, errors missing", rec.Code)
	}
	if !strings.Contains(body, fmt.Sprintf(`name="opt-%d" value="1.21"`, current)) {
		t.Error("typed option name was not kept")
	}
	for _, path := range []string{fieldURL(9999, ""), "/settings/fields/abc"} {
		if rec := admin.get(path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}
}

func TestAdminReordersFields(t *testing.T) {
	srv := newTestServer(t)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	a := addField(t, srv, games, "A", store.FieldText)
	addField(t, srv, games, "B", store.FieldText)
	c := addField(t, srv, games, "C", store.FieldText)
	admin := adminClient(t, srv)

	body := admin.get(catURL(games, "")).Body.String()
	if !strings.Contains(body, `disabled aria-label="Move field A up"`) || !strings.Contains(body, `disabled aria-label="Move field C down"`) {
		t.Error("edge buttons are not disabled")
	}
	if rec := admin.post(fieldURL(c.ID, "up"), nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != catURL(games, "") {
		t.Fatalf("up = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	admin.post(fieldURL(a.ID, "down"), nil)
	admin.post(fieldURL(a.ID, "down"), nil)
	admin.post(fieldURL(a.ID, "down"), nil) // already last
	if got := ownFieldLabels(t, srv, games); got != "C, B, A" {
		t.Errorf("order = %s, want C, B, A", got)
	}
}

func TestAdminDeletesFieldWithItsValues(t *testing.T) {
	srv := newTestServer(t)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	note := addField(t, srv, games, "Note", store.FieldText)
	admin := adminClient(t, srv)
	ctx := context.Background()
	entry, err := srv.queries.CreateEntry(ctx, store.CreateEntryParams{
		CategoryID: games, OwnerID: userByName(t, srv, adminName).ID, Title: "Farm",
		Visibility: store.EntryPrivate, Status: store.EntryDraft, Now: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := fields.Save(ctx, srv.queries, entry.ID, []fields.Field{note}, fields.Values{note.ID: {Text: "hello"}}); err != nil {
		t.Fatal(err)
	}

	if body := admin.get(fieldURL(note.ID, "")).Body.String(); !strings.Contains(body, "1 entry has a value for this field.") {
		t.Error("edit page does not say how many entries are affected")
	}
	if rec := admin.post(fieldURL(note.ID, "delete"), nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != catURL(games, "") {
		t.Fatalf("delete = %d", rec.Code)
	}
	if body := admin.get(catURL(games, "")).Body.String(); !strings.Contains(body, "Field deleted.") || !strings.Contains(body, "No fields yet.") {
		t.Error("field still listed after deleting")
	}
	if _, err := srv.queries.GetEntry(ctx, entry.ID); err != nil {
		t.Errorf("entry was deleted along with the field: %v", err)
	}
	if values, _ := srv.queries.ListEntryFieldValues(ctx, entry.ID); len(values) != 0 {
		t.Errorf("%d values left behind", len(values))
	}
	if rec := admin.post(fieldURL(note.ID, "delete"), nil); rec.Code != http.StatusNotFound {
		t.Errorf("deleting twice = %d, want 404", rec.Code)
	}
}

func TestFieldNamesAreEscaped(t *testing.T) {
	srv := newTestServer(t)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	field := addField(t, srv, games, `<script>alert(1)</script>`, store.FieldSelect, `<img src=x onerror=1>`)
	admin := adminClient(t, srv)
	for _, path := range []string{catURL(games, ""), fieldURL(field.ID, "")} {
		body := admin.get(path).Body.String()
		if strings.Contains(body, "<script>alert(1)") || strings.Contains(body, "<img src=x") {
			t.Errorf("%s: field text is not escaped", path)
		}
		if !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
			t.Errorf("%s: field name missing", path)
		}
	}
}

func TestMovingCategoryWithClashingFieldIsRefused(t *testing.T) {
	srv := newTestServer(t)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	media := addCategory(t, srv, 0, "Media", store.CategoryInherit)
	addField(t, srv, games, "Version", store.FieldText)
	addField(t, srv, media, "version", store.FieldNumber)
	admin := adminClient(t, srv)

	rec := admin.post(catURL(games, ""), url.Values{
		"name": {"Games"}, "slug": {"games"}, "visibility": {"inherit"}, "parent": {strconv.FormatInt(media, 10)},
	})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "exists both here and under the new parent") {
		t.Errorf("status %d, clash not explained", rec.Code)
	}
	if got := categoryPaths(t, srv); got != "games media" {
		t.Errorf("tree = %s; the move must not happen", got)
	}
}
