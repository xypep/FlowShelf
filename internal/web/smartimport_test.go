package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/fields"
	"github.com/xypep/flowshelf/internal/smartimport"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/web/templates"
)

// blueprints is a Factorio category with fields of every kind the parser
// fills from one selection.
type blueprints struct {
	category                      int64
	version, throughput, spaceAge fields.Field
	stage                         fields.Field
	early, mid                    string // option IDs of stage
}

func newBlueprints(t *testing.T, srv *Server) blueprints {
	t.Helper()
	b := blueprints{category: addCategory(t, srv, 0, "Factorio", store.CategoryInherit)}
	define := func(p fields.Params) fields.Field {
		f, err := srv.fields.Define(context.Background(), b.category, p)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	b.version = define(fields.Params{Label: "Game version", Type: store.FieldText})
	b.throughput = define(fields.Params{Label: "Throughput", Type: store.FieldNumber, Unit: "/s"})
	b.spaceAge = define(fields.Params{Label: "Space Age required", Type: store.FieldBool})
	b.stage = define(fields.Params{Label: "Stage", Type: store.FieldSelect, Options: []string{"Early game", "Mid game"}})
	b.early = strconv.FormatInt(b.stage.Options[0].ID, 10)
	b.mid = strconv.FormatInt(b.stage.Options[1].ID, 10)
	return b
}

const forumPost = `# Main Bus 40/s Green Circuits

A 4-lane main bus feeding 40 green circuits per second from raw ore.

Tested on Factorio 2.0.28, no mods. Throughput: 40/s.

Tags: main-bus, green-circuits
Author: Nilaus
Space Age required: no
Stage: early game
License: CC BY-SA 4.0
https://factorioprints.com/view/-abc123`

// smartForm is the entry form as the smart import tab sends it: the
// marker, the category, the pasted text and the empty fields.
func smartForm(category int64, text string) url.Values {
	return url.Values{
		"smart": {"1"}, "category": {strconv.FormatInt(category, 10)}, "source_text": {text},
		"title": {""}, "description": {""}, "visibility": {"private"}, "action": {"suggest"},
	}
}

func TestSmartImportPage(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	b := newBlueprints(t, srv)
	ulli := signedIn(t, srv, "ulli")
	page := ulli.get(templates.SmartImportPath + "?category=" + strconv.FormatInt(b.category, 10)).Body.String()
	for _, want := range []string{
		`<a class="segment" href="/entries/new/smart" aria-current="page">Smart import</a>`,
		`<h2 id="smart-heading">Paste source text</h2>`,
		`name="source_text" form="entry-form"`,
		`formaction="/entries/new/smart" name="action" value="suggest" formnovalidate`,
		`<form class="panel form" id="entry-form"`,
		`<input type="hidden" name="smart" value="1">`,
		`<div class="smart-tools" data-smart-tools hidden>`,
		`data-smart-to="f-title" hidden>Title</button>`,
		`data-smart-to="f-source_url" hidden>Source</button>`,
		`data-smart-to="f-` + b.version.InputName() + `" hidden>Game version</button>`,
		`data-smart-to="f-` + b.stage.InputName() + `" hidden>Stage</button>`,
		`/static/js/smart.js`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("smart import page lacks %q", want)
		}
	}
	// Nothing read yet: no outcome, no marked text.
	for _, unwanted := range []string{"smart-outcome", "data-smart-text"} {
		if strings.Contains(page, unwanted) {
			t.Errorf("fresh page shows %q", unwanted)
		}
	}
	// The other tabs link here; the plain form loads no smart import.
	upload := ulli.get(templates.NewEntryPath).Body.String()
	if !strings.Contains(upload, `href="/entries/new/smart">Smart import</a>`) || !strings.Contains(upload, `href="/entries/new/zip">From ZIP</a>`) ||
		strings.Contains(upload, "smart.js") || strings.Contains(upload, `name="smart"`) {
		t.Error("upload tab: smart import tab missing or smart parts shown")
	}
	if zip := ulli.get(templates.EntryImportPath).Body.String(); !strings.Contains(zip, `href="/entries/new/smart">Smart import</a>`) {
		t.Error("ZIP tab does not link to smart import")
	}
}

func TestSmartImportFillsTheForm(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	b := newBlueprints(t, srv)
	ulli := signedIn(t, srv, "ulli")
	before := countRows(t, srv, "SELECT count(*) FROM entries")

	rec := ulli.post(templates.SmartImportPath, smartForm(b.category, forumPost))
	if rec.Code != http.StatusOK {
		t.Fatalf("suggest = %d", rec.Code)
	}
	page := rec.Body.String()
	for _, want := range []string{
		`value="Main Bus 40/s Green Circuits"`,
		">A 4-lane main bus feeding 40 green circuits per second from raw ore.\n\nTested on Factorio 2.0.28, no mods. Throughput: 40/s.</textarea>",
		`name="tag" value="main-bus" checked`, `name="tag" value="green-circuits" checked`,
		`name="original_author" type="text" value="Nilaus"`,
		`value="https://factorioprints.com/view/-abc123"`,
		`name="license" type="text" value="CC BY-SA 4.0"`,
		`name="` + b.version.InputName() + `" type="text" value="2.0.28"`,
		`name="` + b.throughput.InputName() + `" type="text" inputmode="decimal" value="40"`,
		`<option value="no" selected>No</option>`,
		`<option value="` + b.early + `" selected>Early game</option>`,
		`<p class="smart-outcome" role="status">9 fields filled in. Check them before you save.</p>`,
		`<mark title="Recognised as Title">Main Bus 40/s Green Circuits</mark>`,
		`<mark title="Recognised as Game version">2.0.28</mark>`,
		`<mark title="Recognised as Original author">Nilaus</mark>`,
		// The pasted text stays on the page to be changed and read again.
		`<summary class="btn btn-ghost">Change the text</summary>`,
		"# Main Bus 40/s Green Circuits\n\nA 4-lane",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("suggestions lack %q", want)
		}
	}
	if strings.Contains(page, "The entry was not saved") {
		t.Error("suggestions look like a failed save")
	}
	// Suggesting stores nothing.
	if after := countRows(t, srv, "SELECT count(*) FROM entries"); after != before {
		t.Fatalf("suggest stored %d entries", after-before)
	}

	// Saving the filled form makes the entry as usual.
	form := smartForm(b.category, forumPost)
	form.Set("action", "draft")
	form.Set("title", "Main Bus 40/s Green Circuits")
	form.Set("original_author", "Nilaus")
	form.Set(b.version.InputName(), "2.0.28")
	form.Set(b.stage.InputName(), b.early)
	rec = ulli.post(templates.EntriesPath, form)
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/e/") {
		t.Fatalf("save = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if got := countRows(t, srv, "SELECT count(*) FROM entries WHERE title = 'Main Bus 40/s Green Circuits' AND original_author = 'Nilaus' AND published_at IS NULL"); got != 1 {
		t.Errorf("saved %d matching drafts", got)
	}
}

func TestSmartImportKeepsWhatWasTyped(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	b := newBlueprints(t, srv)
	ulli := signedIn(t, srv, "ulli")
	form := smartForm(b.category, forumPost)
	form.Set("title", "My own name")
	form.Set("description", "My own words.")
	form.Set(b.stage.InputName(), b.mid)
	form.Set("tags", "mine")
	page := ulli.post(templates.SmartImportPath, form).Body.String()
	for _, want := range []string{
		`value="My own name"`, ">My own words.</textarea>",
		`<option value="` + b.mid + `" selected>Mid game</option>`,
		`name="tag" value="mine" checked`,
		// The empty ones are still filled in.
		`name="original_author" type="text" value="Nilaus"`,
		"6 fields filled in.",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	for _, unwanted := range []string{`value="Main Bus 40/s Green Circuits"`, `name="tag" value="main-bus"`, `value="` + b.early + `" selected>Early game`} {
		if strings.Contains(page, unwanted) {
			t.Errorf("typed value replaced: %q", unwanted)
		}
	}
}

func TestSmartImportProblems(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	b := newBlueprints(t, srv)
	ulli := signedIn(t, srv, "ulli")

	// Too long: said so, nothing filled in, the form still works.
	long := smartForm(b.category, strings.Repeat("x", smartimport.MaxText+1))
	page := ulli.post(templates.SmartImportPath, long).Body.String()
	if !strings.Contains(page, `<span class="field-error" id="f-source-text-error">The text is too long. Paste at most 64 KB.</span>`) ||
		strings.Contains(page, "smart-outcome") || !strings.Contains(page, `id="entry-form"`) {
		t.Error("too long text not refused with a message")
	}

	// Nothing recognised: the text becomes the description.
	page = ulli.post(templates.SmartImportPath, smartForm(b.category, "just some words")).Body.String()
	if !strings.Contains(page, ">just some words</textarea>") || !strings.Contains(page, "No fields recognised.") {
		t.Error("unrecognised text did not go to the description")
	}

	// Without a category the parts of the entry itself are still found.
	page = ulli.post(templates.SmartImportPath, smartForm(0, forumPost)).Body.String()
	if !strings.Contains(page, `value="Main Bus 40/s Green Circuits"`) || !strings.Contains(page, "5 fields filled in.") {
		t.Error("no suggestions without a category")
	}

	// A failed save keeps the smart import tab with the pasted text.
	form := smartForm(b.category, forumPost)
	form.Set("action", "publish")
	rec := ulli.post(templates.EntriesPath, form)
	page = rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(page, "The entry was not saved") ||
		!strings.Contains(page, `aria-current="page">Smart import</a>`) || !strings.Contains(page, "# Main Bus 40/s Green Circuits") {
		t.Errorf("failed save = %d, smart import tab not kept", rec.Code)
	}
}

func TestSmartImportToolbarFollowsTheCategory(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	b := newBlueprints(t, srv)
	ulli := signedIn(t, srv, "ulli")
	category := strconv.FormatInt(b.category, 10)

	smart := ulli.post(templates.EntryFieldsPath, url.Values{"category": {category}, "smart": {"1"}}).Body.String()
	if !strings.Contains(smart, `<div class="smart-targets" id="smart-targets" role="group" aria-label="Selection to" hx-swap-oob="true">`) ||
		!strings.Contains(smart, `data-smart-to="f-`+b.throughput.InputName()+`" hidden>Throughput</button>`) {
		t.Error("new category does not bring its field buttons")
	}
	plain := ulli.post(templates.EntryFieldsPath, url.Values{"category": {category}}).Body.String()
	if strings.Contains(plain, "smart-targets") {
		t.Error("plain form gets field buttons")
	}
}

func TestSmartImportRights(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	b := newBlueprints(t, srv)
	vera := signedIn(t, srv, "vera")
	if rec := vera.post(templates.SmartImportPath, smartForm(b.category, forumPost)); rec.Code != http.StatusForbidden {
		t.Errorf("viewer suggest = %d", rec.Code)
	}
	visitor := newClient(t, srv.Handler())
	if rec := visitor.post(templates.SmartImportPath, smartForm(b.category, forumPost)); rec.Code == http.StatusOK {
		t.Errorf("visitor suggest = %d", rec.Code)
	}
	// A category the member cannot see brings no fields.
	hidden := addCategory(t, srv, 0, "Staff only", store.CategoryRoles, store.RoleModerator)
	if _, err := srv.fields.Define(context.Background(), hidden, fields.Params{Label: "Secret", Type: store.FieldText}); err != nil {
		t.Fatal(err)
	}
	ulli := signedIn(t, srv, "ulli")
	page := ulli.post(templates.SmartImportPath, smartForm(hidden, "Name: x\nSecret: 42")).Body.String()
	for _, unwanted := range []string{`hidden>Secret</button>`, "Recognised as Secret", `value="42"`} {
		if strings.Contains(page, unwanted) {
			t.Errorf("a field of a hidden category shows: %q", unwanted)
		}
	}
}
