package web

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"html"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/transfer"
	"github.com/xypep/flowshelf/web/templates"
)

// postFile sends a form with a file the way a browser sends it: the fields
// in the order given (the CSRF token first, as the forms render it), the
// file last.
func (c *client) postFile(target string, fields [][2]string, filename string, content []byte, headers ...string) *httptest.ResponseRecorder {
	c.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for _, f := range fields {
		mw.WriteField(f[0], f[1])
	}
	if filename != "" || content != nil {
		w, _ := mw.CreateFormFile("file", filename)
		w.Write(content)
	}
	mw.Close()
	req := httptest.NewRequest(http.MethodPost, target, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	return c.do(req)
}

// manifestOf reads the manifest of an export.
func manifestOf(t *testing.T, data []byte) transfer.Manifest {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("not a zip: %v", err)
	}
	for _, f := range zr.File {
		if f.Name == transfer.ManifestName {
			rc, _ := f.Open()
			defer rc.Close()
			var m transfer.Manifest
			if err := json.NewDecoder(rc).Decode(&m); err != nil {
				t.Fatal(err)
			}
			return m
		}
	}
	t.Fatal("export without manifest")
	return transfer.Manifest{}
}

func TestEntryExportAndImportThroughTheBrowser(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	ulli := signedIn(t, srv, "ulli")
	f := entryWithFile(t, ulli, srv, games, "Iron farm", "public", "publish", false, "farm.txt", "version one")

	// Whoever may download exports; a visitor is sent to sign in.
	vera := signedIn(t, srv, "vera")
	rec := vera.get(templates.EntryExportURL(f.entry))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/zip" ||
		rec.Header().Get("Content-Disposition") != "attachment; filename=iron-farm-flowshelf.zip" || rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("export = %d %v", rec.Code, rec.Header())
	}
	export := rec.Body.Bytes()
	if m := manifestOf(t, export); m.Kind != transfer.KindEntry || len(m.Entries) != 1 || m.Entries[0].Title != "Iron farm" {
		t.Errorf("manifest = %+v", m)
	}
	if rec := newClient(t, srv.Handler()).get(templates.EntryExportURL(f.entry)); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("visitor export = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := vera.get(templates.EntryExportURL(9999)); rec.Code != http.StatusNotFound {
		t.Errorf("export of a missing entry = %d", rec.Code)
	}

	// The tab offers the categories; viewers have no such tab.
	olga := signedIn(t, srv, "olga")
	page := olga.get(templates.EntryImportPath).Body.String()
	for _, want := range []string{`aria-current="page">From ZIP</a>`, `enctype="multipart/form-data"`, `name="file"`, `accept=".zip,application/zip"`, ">Games</option>"} {
		if !strings.Contains(page, want) {
			t.Errorf("import tab lacks %q", want)
		}
	}
	// The token is the first part; the file comes last.
	token := [2]string{csrfField, olga.csrf()}
	rec = olga.postFile(templates.EntryImportPath, [][2]string{token, {"category", num(games)}}, "farm.zip", export)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("import = %d %s", rec.Code, rec.Body.String())
	}
	imported := lastEntryID(t, srv)
	if rec.Header().Get("Location") != entryURL(imported, "") || imported == f.entry {
		t.Errorf("import went to %q", rec.Header().Get("Location"))
	}
	page = olga.get(entryURL(imported, "")).Body.String()
	if !strings.Contains(page, "<h1>Iron farm</h1>") || toastOf(page) != "Entry imported. It is in your library now." {
		t.Errorf("imported entry page: toast %q", toastOf(page))
	}
	var owner int64
	srv.db.QueryRow(`SELECT owner_id FROM entries WHERE id = ?`, imported).Scan(&owner)
	if owner != memberID(t, srv, "olga") {
		t.Errorf("imported entry belongs to %d", owner)
	}

	// What the person can fix is said at the field.
	cases := []struct {
		name   string
		fields [][2]string
		file   string
		data   []byte
		field  string
		want   string
	}{
		{"no file", [][2]string{token, {"category", num(games)}}, "", nil, "import-file", "Choose a ZIP file."},
		{"not a zip", [][2]string{token, {"category", num(games)}}, "notes.txt", []byte("hello"), "import-file", transfer.ErrNotAnExport.Message},
		{"no category", [][2]string{token, {"category", ""}}, "farm.zip", export, "import-category", "Choose a category."},
		{"unknown category", [][2]string{token, {"category", "999"}}, "farm.zip", export, "import-category", "Choose a category you can add entries to."},
	}
	for _, tc := range cases {
		rec := olga.postFile(templates.EntryImportPath, tc.fields, tc.file, tc.data)
		body := rec.Body.String()
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(body, `<span class="field-error" id="`+tc.field+`-error">`+htmlEscape(tc.want)+`</span>`) &&
			!strings.Contains(body, `<span class="field-error">`+htmlEscape(tc.want)+`</span>`) {
			t.Errorf("%s: %d, message missing: %s", tc.name, rec.Code, between(body, "<form", "</form>"))
		}
	}
	// Without the token as first part the request is refused; viewers may not import.
	if rec := olga.postFile(templates.EntryImportPath, [][2]string{{"category", num(games)}, token}, "farm.zip", export); rec.Code != http.StatusForbidden {
		t.Errorf("token after another field = %d", rec.Code)
	}
	if rec := vera.postFile(templates.EntryImportPath, [][2]string{{csrfField, vera.csrf()}, {"category", num(games)}}, "farm.zip", export); rec.Code != http.StatusForbidden {
		t.Errorf("viewer import = %d", rec.Code)
	}
	if n := countRows(t, srv, `SELECT COUNT(*) FROM entries`); n != 2 {
		t.Errorf("%d entries after the refused imports, want 2", n)
	}
}

func TestImportsAreLimitedInSize(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) { c.UploadMaxBytes = 1 << 10 })
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	olga := signedIn(t, srv, "olga")
	rec := olga.postFile(templates.EntryImportPath, [][2]string{{csrfField, olga.csrf()}, {"category", num(games)}}, "big.zip", bytes.Repeat([]byte("x"), 3<<20))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "The file is larger than 1 KB.") {
		t.Errorf("large import = %d", rec.Code)
	}
}

func TestCategoryExportAndImportThroughTheBrowser(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	addCategory(t, srv, games, "Minecraft", store.CategoryInherit)
	entryWithFile(t, signedIn(t, srv, "ulli"), srv, games, "Iron farm", "private", "publish", false, "farm.txt", "one")
	admin := adminClient(t, srv)

	edit := admin.get("/settings/categories/" + num(games)).Body.String()
	if link := tagWith(edit, `href="`+templates.CategoryExportURL(games)+`"`); link["hx-boost"] != "false" {
		t.Errorf("export link = %v", link)
	}
	rec := admin.get(templates.CategoryExportURL(games))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Disposition") != "attachment; filename=games-category-flowshelf.zip" {
		t.Fatalf("category export = %d %v", rec.Code, rec.Header())
	}
	export := rec.Body.Bytes()
	if m := manifestOf(t, export); len(m.Categories) != 2 || len(m.Entries) != 1 {
		t.Errorf("manifest = %+v", m)
	}
	for _, name := range []string{"mona", "ulli"} {
		if rec := signedIn(t, srv, name).get(templates.CategoryExportURL(games)); rec.Code != http.StatusForbidden {
			t.Errorf("%s category export = %d", name, rec.Code)
		}
	}

	page := admin.get("/settings/categories").Body.String()
	if !strings.Contains(page, `action="/settings/categories/import" enctype="multipart/form-data"`) || !strings.Contains(page, ">Top level</option>") {
		t.Error("the categories page offers no import")
	}
	rec = admin.postFile(templates.CategoryImportPath, [][2]string{{csrfField, admin.csrf()}, {"parent", num(games)}}, "games.zip", export)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("category import = %d %s", rec.Code, rec.Body.String())
	}
	var id int64
	srv.db.QueryRow(`SELECT id FROM categories WHERE path = 'games/games'`).Scan(&id)
	if id == 0 || rec.Header().Get("Location") != "/settings/categories/"+num(id) {
		t.Errorf("imported below Games: %q", rec.Header().Get("Location"))
	}
	if toast := toastOf(admin.get(rec.Header().Get("Location")).Body.String()); toast != "Category imported with its entries." {
		t.Errorf("toast = %q", toast)
	}
	if n := countRows(t, srv, `SELECT COUNT(*) FROM entries`); n != 2 {
		t.Errorf("%d entries after the import, want 2", n)
	}
	// A broken file: the reason and the way back.
	rec = admin.postFile(templates.CategoryImportPath, [][2]string{{csrfField, admin.csrf()}, {"parent", ""}}, "games.zip", []byte("nope"))
	if body := rec.Body.String(); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(body, htmlEscape(transfer.ErrNotAnExport.Message)) || !strings.Contains(body, ">Back to categories</a>") {
		t.Errorf("broken category import = %d", rec.Code)
	}
	if rec := signedIn(t, srv, "mona").postFile(templates.CategoryImportPath, [][2]string{{csrfField, admin.csrf()}}, "games.zip", export); rec.Code != http.StatusForbidden {
		t.Errorf("moderator category import = %d", rec.Code)
	}
}

func TestInstanceExportAndRestore(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	entryWithFile(t, signedIn(t, srv, "ulli"), srv, games, "Iron farm", "public", "publish", false, "farm.txt", "one")
	admin := adminClient(t, srv)

	page := admin.get(templates.InstanceExportPath).Body.String()
	for _, want := range []string{`aria-current="page">Export</a>`, "The file is confidential", `autocomplete="current-password"`, ">Download instance export</button>"} {
		if !strings.Contains(page, want) {
			t.Errorf("export page lacks %q", want)
		}
	}
	rec := admin.post(templates.InstanceExportPath, url.Values{"password": {"wrong"}})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "The password is not right.") || rec.Header().Get("Content-Type") == "application/zip" {
		t.Errorf("wrong password = %d", rec.Code)
	}
	rec = admin.post(templates.InstanceExportPath, url.Values{"password": {adminPassword}})
	disposition := rec.Header().Get("Content-Disposition")
	if rec.Code != http.StatusOK || !strings.HasSuffix(disposition, "-instance-CONFIDENTIAL.zip") {
		t.Fatalf("instance export = %d %q", rec.Code, disposition)
	}
	export := rec.Body.Bytes()
	if m := manifestOf(t, export); m.Kind != transfer.KindInstance || !m.Confidential || m.Counts["accounts"] != 5 {
		t.Errorf("manifest = %+v", m)
	}
	if rec := signedIn(t, srv, "mona").post(templates.InstanceExportPath, url.Values{"password": {adminPassword}}); rec.Code != http.StatusForbidden {
		t.Errorf("moderator instance export = %d", rec.Code)
	}

	// A new instance takes the file on its setup page.
	if !openPaths[templates.SetupRestorePath] {
		t.Error("the restore form is not open to visitors of a new instance")
	}
	fresh := newFreshServer(t)
	visitor := newClient(t, fresh.Handler())
	setup := visitor.get("/setup").Body.String()
	if !strings.Contains(setup, `action="/setup/restore" enctype="multipart/form-data"`) {
		t.Fatal("setup page offers no restore")
	}
	rec = visitor.postFile(templates.SetupRestorePath, [][2]string{{csrfField, visitor.csrf()}}, "x.zip", []byte("nope"))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), htmlEscape(transfer.ErrNotAnExport.Message)) {
		t.Errorf("broken restore = %d", rec.Code)
	}
	rec = visitor.postFile(templates.SetupRestorePath, [][2]string{{csrfField, visitor.csrf()}}, "x.zip", export)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("restore = %d %s", rec.Code, rec.Body.String())
	}
	if toast := toastOf(visitor.get("/login").Body.String()); toast != "Instance restored. Sign in with an account of the old instance." {
		t.Errorf("toast = %q", toast)
	}
	ulli := signedIn(t, fresh, "ulli")
	if page := ulli.get("/e/1").Body.String(); !strings.Contains(page, "<h1>Iron farm</h1>") {
		t.Error("the restored instance does not show the entry")
	}
	// Once restored, the setup is done: no second restore.
	if rec := visitor.postFile(templates.SetupRestorePath, [][2]string{{csrfField, visitor.csrf()}}, "x.zip", export); rec.Code != http.StatusNotFound {
		t.Errorf("second restore = %d", rec.Code)
	}
}

func TestVersionZipRights(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	f := entryWithFile(t, signedIn(t, srv, "ulli"), srv, games, "Castle", "public", "publish", false, "castle.txt", "walls")
	version := versionsOf(t, srv, f.entry)[0]
	if rec := newClient(t, srv.Handler()).get(templates.VersionZipURL(f.entry, version.ID)); rec.Code != http.StatusSeeOther {
		t.Errorf("visitor without downloads = %d", rec.Code)
	}
	vera := signedIn(t, srv, "vera")
	if rec := vera.get(templates.VersionZipURL(f.entry, version.ID)); rec.Code != http.StatusOK || zipContents(t, rec.Body.Bytes()) != "castle.txt=walls" {
		t.Errorf("member = %d", rec.Code)
	}
	if rec := vera.get(templates.VersionZipURL(f.entry, version.ID+50)); rec.Code != http.StatusNotFound {
		t.Errorf("unknown version = %d", rec.Code)
	}
}

func countRows(t *testing.T, srv *Server, query string) int {
	t.Helper()
	var n int
	if err := srv.db.QueryRow(query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func between(s, from, to string) string {
	i := strings.Index(s, from)
	if i < 0 {
		return ""
	}
	j := strings.Index(s[i:], to)
	if j < 0 {
		return s[i:]
	}
	return s[i : i+j]
}

func memberID(t *testing.T, srv *Server, username string) int64 {
	t.Helper()
	var id int64
	if err := srv.db.QueryRow(`SELECT id FROM users WHERE username = ?`, username).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// htmlEscape is how templ writes text into a page.
func htmlEscape(s string) string { return html.EscapeString(s) }
