package web

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/store"
)

// setRules gives a category its own upload rules.
func setRules(t *testing.T, srv *Server, category int64, limit, types string) {
	t.Helper()
	tree, err := srv.categories.Tree(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p := tree.ByID(category).Params()
	p.UploadLimit, p.UploadTypes = limit, types
	if err := srv.categories.Update(context.Background(), category, p); err != nil {
		t.Fatalf("set rules: %v", err)
	}
}

func setQuota(t *testing.T, srv *Server, role, typed string) {
	t.Helper()
	if err := srv.users.SetQuotas(context.Background(), map[string]string{role: typed}); err != nil {
		t.Fatalf("set quota: %v", err)
	}
}

// createUpload starts an upload for a category (0 = none named).
func createUpload(c *client, category int64, filename string, size int) *httptest.ResponseRecorder {
	meta := metadata(filename)
	if category != 0 {
		meta += ",category " + base64.StdEncoding.EncodeToString([]byte(strconv.FormatInt(category, 10)))
	}
	return c.tus(http.MethodPost, "/uploads", nil, "Upload-Length", strconv.Itoa(size), "Upload-Metadata", meta)
}

func uploadRows(t *testing.T, srv *Server) int {
	t.Helper()
	var n int
	if err := srv.db.QueryRow(`SELECT COUNT(*) FROM uploads`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// ---- Instance limit (config) ---------------------------------------------------

func TestInstanceLimitComesFromTheConfig(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) { c.UploadMaxBytes = 2000 })
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")

	if rec := createUpload(c, 0, "fits.zip", 2000); rec.Code != http.StatusCreated {
		t.Errorf("file of exactly the limit = %d %s", rec.Code, rec.Body.String())
	}
	for _, category := range []int64{0, games} {
		rec := createUpload(c, category, "big.zip", 2001)
		if rec.Code != http.StatusRequestEntityTooLarge || strings.TrimSpace(rec.Body.String()) != "Larger than the limit of 2 KB per file." {
			t.Errorf("category %d: file above the limit = %d %q", category, rec.Code, rec.Body.String())
		}
	}
	if n := uploadRows(t, srv); n != 1 {
		t.Errorf("%d uploads exist, want 1", n)
	}
	// The form and the settings page tell the limit.
	if body := c.get("/entries/new").Body.String(); !strings.Contains(body, `data-max-bytes="2000"`) || !strings.Contains(body, "Up to 2 KB per file.") {
		t.Error("the entry form does not tell the instance limit")
	}
}

// ---- Limit per category ----------------------------------------------------------

func TestCategoryLimitOverHTTP(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) { c.UploadMaxBytes = 2000 })
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	saves := addCategory(t, srv, games, "Saves", store.CategoryInherit)
	worlds := addCategory(t, srv, games, "Worlds", store.CategoryInherit)
	setRules(t, srv, games, "10 B", "")
	setRules(t, srv, worlds, "5 KB", "")
	c := signedIn(t, srv, "ulli")

	// Named at the start of the upload, the category's limit applies at once:
	// its own, or the one it inherits.
	for _, category := range []int64{games, saves} {
		if rec := createUpload(c, category, "a.zip", 10); rec.Code != http.StatusCreated {
			t.Errorf("category %d, exactly the limit = %d %s", category, rec.Code, rec.Body.String())
		}
		rec := createUpload(c, category, "a.zip", 11)
		if rec.Code != http.StatusRequestEntityTooLarge || strings.TrimSpace(rec.Body.String()) != "Larger than the limit of 10 B per file." {
			t.Errorf("category %d, above the limit = %d %q", category, rec.Code, rec.Body.String())
		}
	}
	// A category may allow more than the instance.
	if rec := createUpload(c, worlds, "world.zip", 5000); rec.Code != http.StatusCreated {
		t.Errorf("category with a higher limit = %d %s", rec.Code, rec.Body.String())
	}
	if rec := createUpload(c, worlds, "world.zip", 5121); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("above the higher limit = %d", rec.Code)
	}

	// An upload that names no category is checked when it is attached.
	upload := finishedUpload(t, c, "save.zip", "eleven bytes")
	form := entryForm(saves, "Too big for here", "draft")
	form.Set("upload", upload)
	rec := c.post("/entries", form)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "save.zip is larger than the 10 B allowed per file in this category.") {
		t.Errorf("attach above the category limit = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `name="upload" value="`+upload+`"`) {
		t.Error("the rejected form lost the upload")
	}
	if n := countEntries(t, srv); n != 0 {
		t.Errorf("%d entries were created", n)
	}
	form.Set("category", strconv.FormatInt(worlds, 10))
	if rec := c.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Errorf("attach where it fits = %d %s", rec.Code, rec.Body.String())
	}
}

func TestAdminSetsCategoryUploadRules(t *testing.T) {
	srv := newTestServer(t)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	admin := adminClient(t, srv)

	form := url.Values{"name": {"Games"}, "slug": {"games"}, "visibility": {"inherit"},
		"upload_limit": {" 1.5 gb "}, "upload_types": {"ZIP, .schematic"}}
	if rec := admin.post(catURL(games, ""), form); rec.Code != http.StatusSeeOther {
		t.Fatalf("save rules = %d %s", rec.Code, rec.Body.String())
	}
	body := admin.get(catURL(games, "")).Body.String()
	for _, want := range []string{`name="upload_limit" type="text" value="1.5 GB"`, `name="upload_types" type="text" value="zip, schematic"`} {
		if !strings.Contains(body, want) {
			t.Errorf("edit form lacks %s", want)
		}
	}
	if body := admin.get("/settings/categories").Body.String(); !strings.Contains(body, "Up to 1.5 GB · zip, schematic") {
		t.Error("the tree does not show the category's upload rules")
	}

	// What cannot be read is reported and changes nothing; the input stays.
	for field, typed := range map[string]string{"upload_limit": "huge", "upload_types": "image/*"} {
		bad := url.Values{"name": {"Games"}, "slug": {"games"}, "visibility": {"inherit"}, "upload_limit": {"1 GB"}, "upload_types": {"zip"}}
		bad.Set(field, typed)
		rec := admin.post(catURL(games, ""), bad)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s=%q: status %d, want 422", field, typed, rec.Code)
		}
		if body := rec.Body.String(); !strings.Contains(body, `value="`+typed+`"`) || !strings.Contains(body, `id="f-`+field+`-error"`) {
			t.Errorf("%s=%q: the form does not show the problem with the input", field, typed)
		}
	}
	if body := admin.get(catURL(games, "")).Body.String(); !strings.Contains(body, `value="1.5 GB"`) || !strings.Contains(body, `value="zip, schematic"`) {
		t.Error("a rejected form changed the stored rules")
	}

	// Empty fields remove the rules; a new category can have them from the start.
	form.Set("upload_limit", "")
	form.Set("upload_types", "")
	if rec := admin.post(catURL(games, ""), form); rec.Code != http.StatusSeeOther {
		t.Fatalf("clear rules = %d", rec.Code)
	}
	if body := admin.get("/settings/categories").Body.String(); strings.Contains(body, "Up to") {
		t.Error("cleared rules are still shown")
	}
	create := url.Values{"name": {"Pictures"}, "visibility": {"inherit"}, "upload_limit": {"20 MB"}, "upload_types": {"png jpg"}}
	if rec := admin.post("/settings/categories", create); rec.Code != http.StatusSeeOther {
		t.Fatalf("create with rules = %d %s", rec.Code, rec.Body.String())
	}
	if body := admin.get("/settings/categories").Body.String(); !strings.Contains(body, "Up to 20 MB · png, jpg") {
		t.Error("the new category did not get its rules")
	}
}

// ---- Allowed file types ----------------------------------------------------------

func TestAllowedFileTypesOverHTTP(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	builds := addCategory(t, srv, games, "Builds", store.CategoryInherit)
	other := addCategory(t, srv, 0, "Other", store.CategoryInherit)
	admin := adminClient(t, srv)
	c := signedIn(t, srv, "ulli")

	// Uploaded while every type was allowed.
	early := finishedUpload(t, c, "tool.exe", "MZ")

	rec := admin.post("/settings/storage/types", url.Values{"upload_types": {" ZIP, .png *.tar.gz "}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/settings/storage" {
		t.Fatalf("save types = %d %s", rec.Code, rec.Body.String())
	}
	if body := admin.get("/settings/storage").Body.String(); !strings.Contains(body, `name="upload_types" type="text" value="zip, png, tar.gz"`) || !strings.Contains(body, "File types saved.") {
		t.Error("the settings page does not show the saved list")
	}
	setRules(t, srv, games, "", "schematic")

	cases := []struct {
		category int64
		name     string
		status   int
		message  string
	}{
		{0, "world.zip", http.StatusCreated, ""},
		{other, "Shot.PNG", http.StatusCreated, ""},
		{other, "backup.tar.gz", http.StatusCreated, ""},
		{0, "tool.exe", http.StatusUnsupportedMediaType, "This file type is not allowed here. Allowed: zip, png, tar.gz."},
		{other, "world.zip.exe", http.StatusUnsupportedMediaType, "This file type is not allowed here. Allowed: zip, png, tar.gz."},
		{other, "README", http.StatusUnsupportedMediaType, "This file type is not allowed here. Allowed: zip, png, tar.gz."},
		// The category's own list replaces the instance list, also below it.
		{games, "castle.schematic", http.StatusCreated, ""},
		{builds, "castle.schematic", http.StatusCreated, ""},
		{builds, "castle.zip", http.StatusUnsupportedMediaType, "This file type is not allowed here. Allowed: schematic."},
		{other, "castle.schematic", http.StatusUnsupportedMediaType, "This file type is not allowed here. Allowed: zip, png, tar.gz."},
	}
	for _, tc := range cases {
		rec := createUpload(c, tc.category, tc.name, 2)
		if rec.Code != tc.status || strings.TrimSpace(rec.Body.String()) != tc.message {
			t.Errorf("%s in category %d = %d %q, want %d %q", tc.name, tc.category, rec.Code, rec.Body.String(), tc.status, tc.message)
		}
	}

	// The entry form checks what was uploaded before the list, or for elsewhere.
	form := entryForm(other, "Old upload", "draft")
	form.Set("upload", early)
	rec = c.post("/entries", form)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "tool.exe has a file type that is not allowed in this category. Allowed: zip, png, tar.gz.") {
		t.Errorf("attach a type that is no longer allowed = %d", rec.Code)
	}
	zip := finishedUpload(t, c, "world.zip", "PK")
	form = entryForm(builds, "Wrong place", "draft")
	form.Set("upload", zip)
	rec = c.post("/entries", form)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "world.zip has a file type that is not allowed in this category. Allowed: schematic.") {
		t.Errorf("attach a type the category does not allow = %d", rec.Code)
	}
	form.Set("category", strconv.FormatInt(other, 10))
	if rec := c.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Errorf("attach where the type is allowed = %d %s", rec.Code, rec.Body.String())
	}

	// A list that cannot be read is rejected and changes nothing.
	rec = admin.post("/settings/storage/types", url.Values{"upload_types": {"zip, <script>"}})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `value="zip, &lt;script&gt;"`) || !strings.Contains(rec.Body.String(), `id="f-upload_types-error"`) {
		t.Errorf("unreadable list = %d", rec.Code)
	}
	if rec := createUpload(c, 0, "tool.exe", 2); rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("after a rejected change, exe = %d", rec.Code)
	}
	// An empty list allows everything again.
	if rec := admin.post("/settings/storage/types", url.Values{"upload_types": {""}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("clear types = %d", rec.Code)
	}
	if rec := createUpload(c, 0, "tool.exe", 2); rec.Code != http.StatusCreated {
		t.Errorf("exe after clearing the list = %d %s", rec.Code, rec.Body.String())
	}
}

// ---- Quota per role ----------------------------------------------------------------

func TestQuotaOverHTTP(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	admin := adminClient(t, srv)
	ulli := signedIn(t, srv, "ulli")
	olga := signedIn(t, srv, "olga")
	mona := signedIn(t, srv, "mona")

	// Without a quota the form says nothing about storage.
	if body := ulli.get("/entries/new").Body.String(); strings.Contains(body, "Your storage") {
		t.Error("the form shows a storage line without a quota")
	}
	rec := admin.post("/settings/storage/quotas", url.Values{"quota_uploader": {" 1 kb "}, "quota_moderator": {""}, "quota_admin": {""}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/settings/storage" {
		t.Fatalf("save quotas = %d %s", rec.Code, rec.Body.String())
	}
	if body := admin.get("/settings/storage").Body.String(); !strings.Contains(body, `name="quota_uploader" type="text" value="1 KB"`) || !strings.Contains(body, "Quotas saved.") {
		t.Error("the settings page does not show the saved quota")
	}

	// 600 bytes in an entry, 300 on the way: 124 are left.
	file := finishedUpload(t, ulli, "a.zip", strings.Repeat("a", 600))
	form := entryForm(games, "Six hundred", "draft")
	form.Set("upload", file)
	if rec := ulli.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create entry = %d %s", rec.Code, rec.Body.String())
	}
	entry := lastEntryID(t, srv)
	open := createUpload(ulli, 0, "b.zip", 300)
	if open.Code != http.StatusCreated {
		t.Fatalf("second upload = %d %s", open.Code, open.Body.String())
	}
	rec = createUpload(ulli, games, "c.zip", 125)
	if rec.Code != http.StatusRequestEntityTooLarge || strings.TrimSpace(rec.Body.String()) != "Not enough storage left: 900 B of your 1 KB are in use." {
		t.Errorf("over the quota = %d %q", rec.Code, rec.Body.String())
	}
	if body := ulli.get("/entries/new").Body.String(); !strings.Contains(body, "Your storage: 900 B of 1 KB in use.") {
		t.Error("the form does not tell how much storage is in use")
	}
	if rec := createUpload(ulli, 0, "c.zip", 124); rec.Code != http.StatusCreated {
		t.Errorf("exactly what is left = %d %s", rec.Code, rec.Body.String())
	}
	// Another member of the role has their own kilobyte; roles without a quota are free.
	if rec := createUpload(olga, 0, "a.zip", 1024); rec.Code != http.StatusCreated {
		t.Errorf("other member = %d %s", rec.Code, rec.Body.String())
	}
	if rec := createUpload(mona, 0, "a.zip", 100000); rec.Code != http.StatusCreated {
		t.Errorf("moderator without a quota = %d %s", rec.Code, rec.Body.String())
	}

	// Cancelling an upload and deleting an entry give the room back.
	if rec := ulli.tus(http.MethodDelete, open.Header().Get("Location"), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("cancel = %d", rec.Code)
	}
	if rec := createUpload(ulli, 0, "d.zip", 300); rec.Code != http.StatusCreated {
		t.Errorf("after cancelling = %d %s", rec.Code, rec.Body.String())
	}
	if rec := createUpload(ulli, 0, "e.zip", 600); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("still full = %d", rec.Code)
	}
	if rec := ulli.post(entryURL(entry, "delete"), url.Values{"confirm": {"yes"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("delete entry = %d %s", rec.Code, rec.Body.String())
	}
	if rec := createUpload(ulli, 0, "e.zip", 600); rec.Code != http.StatusCreated {
		t.Errorf("after deleting the entry = %d %s", rec.Code, rec.Body.String())
	}

	// A moderator cannot fill a member's storage beyond the quota either.
	olgas := addEntry(t, srv, "olga", games, "Olga's", store.EntryPrivate, false)
	extra := finishedUpload(t, mona, "extra.zip", "x")
	edit := entryForm(games, "Olga's", "draft")
	edit.Set("upload", extra)
	rec = mona.post(entryURL(olgas, ""), edit)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "The owner of this entry does not have enough storage left for these files.") {
		t.Errorf("moderator adds to a full member = %d", rec.Code)
	}
}

func TestQuotaFormReportsProblems(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	setQuota(t, srv, store.RoleUploader, "5 GB")

	rec := admin.post("/settings/storage/quotas", url.Values{"quota_uploader": {"plenty"}, "quota_moderator": {"10 GB"}})
	body := rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
	for _, want := range []string{`name="quota_uploader" type="text" value="plenty"`, `id="f-quota_uploader-error"`, `name="quota_moderator" type="text" value="10 GB"`} {
		if !strings.Contains(body, want) {
			t.Errorf("rejected form lacks %s", want)
		}
	}
	if strings.Contains(body, `id="f-quota_moderator-error"`) {
		t.Error("the valid field is marked as wrong")
	}
	// Nothing was saved, also not the valid value.
	body = admin.get("/settings/storage").Body.String()
	if !strings.Contains(body, `name="quota_uploader" type="text" value="5 GB"`) || !strings.Contains(body, `name="quota_moderator" type="text" value=""`) {
		t.Error("a rejected form changed the quotas")
	}
	if rec := admin.post("/settings/storage/quotas", url.Values{"quota_wizard": {"1 GB"}}); rec.Code != http.StatusNotFound {
		t.Errorf("unknown role = %d, want 404", rec.Code)
	}
}

// ---- The settings page --------------------------------------------------------------

func TestStorageSettingsNeedAnAdmin(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	posts := map[string]url.Values{
		"/settings/storage/types":  {"upload_types": {"zip"}},
		"/settings/storage/quotas": {"quota_uploader": {"1 KB"}},
	}
	anon := newClient(t, srv.Handler())
	if rec := anon.get("/settings/storage"); rec.Code != http.StatusSeeOther {
		t.Errorf("anonymous GET = %d, want 303", rec.Code)
	}
	for path, form := range posts {
		if rec := anon.post(path, form); rec.Code != http.StatusUnauthorized {
			t.Errorf("anonymous POST %s = %d, want 401", path, rec.Code)
		}
	}
	for _, name := range []string{"vera", "ulli", "mona"} {
		c := signedIn(t, srv, name)
		if rec := c.get("/settings/storage"); rec.Code != http.StatusForbidden {
			t.Errorf("%s GET = %d, want 403", name, rec.Code)
		}
		for path, form := range posts {
			if rec := c.post(path, form); rec.Code != http.StatusForbidden {
				t.Errorf("%s POST %s = %d, want 403", name, path, rec.Code)
			}
		}
	}
	// Admins need the CSRF token like everywhere.
	admin := adminClient(t, srv)
	for path, form := range posts {
		if rec := admin.postRaw(path, form); rec.Code != http.StatusForbidden {
			t.Errorf("admin POST %s without token = %d, want 403", path, rec.Code)
		}
	}
	// Nothing of all that changed a rule.
	c := signedIn(t, srv, "ulli")
	if rec := createUpload(c, 0, "tool.exe", 2000); rec.Code != http.StatusCreated {
		t.Errorf("upload after the refused changes = %d %s", rec.Code, rec.Body.String())
	}
}

func TestStorageSettingsPage(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) { c.UploadMaxBytes = 5 << 30 })
	cast(t, srv)
	admin := adminClient(t, srv)
	body := admin.get("/settings/storage").Body.String()
	for _, want := range []string{
		"<h1>Storage</h1>", `href="/settings/storage" aria-current="page"`,
		">5 GB</dd>", "upload_max_bytes", "Nothing is stored yet.",
		`name="upload_types" type="text" value=""`,
		`<label for="f-quota_admin">`, `<label for="f-quota_moderator">`, `<label for="f-quota_uploader">`,
		`placeholder="Unlimited"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	// Roles that cannot upload have no quota to set.
	for _, unwanted := range []string{"quota_viewer", "quota_custom1", "quota_custom2"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("page offers %s", unwanted)
		}
	}
	if strings.Count(body, `aria-current="page"`) != 1 {
		t.Error("exactly one settings tab must be current")
	}

	// A custom role that may upload gets a field; stored content is summed up.
	if err := srv.users.UpdateCustomRole(context.Background(), store.RoleCustom1, "Friends", store.LevelUploader); err != nil {
		t.Fatal(err)
	}
	c := signedIn(t, srv, "ulli")
	finishedUpload(t, c, "a.txt", "same")
	finishedUpload(t, c, "b.txt", "same")
	finishedUpload(t, c, "c.txt", "other!")
	body = admin.get("/settings/storage").Body.String()
	for _, want := range []string{`<label for="f-quota_custom1">`, "Friends", "10 B on disk in 2 files. Identical files are stored once."} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s", want)
		}
	}
}

// ---- The entry form -----------------------------------------------------------------

func TestEntryFormTellsTheRulesOfTheCategory(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) { c.UploadMaxBytes = 5 << 30 })
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	builds := addCategory(t, srv, games, "Builds", store.CategoryInherit)
	staff := addCategory(t, srv, 0, "Staff", store.CategoryRoles, store.RoleModerator)
	setRules(t, srv, games, "500 MB", "zip, schematic")
	setRules(t, srv, staff, "50 GB", "iso")
	c := signedIn(t, srv, "ulli")

	// Before a category is chosen: the rules of the instance.
	body := c.get("/entries/new").Body.String()
	if !strings.Contains(body, `data-max-bytes="5368709120"`) || !strings.Contains(body, "Up to 5 GB per file.") || strings.Contains(body, "Allowed types") {
		t.Error("new form does not show the instance rules")
	}
	if strings.Contains(body, "hx-swap-oob") {
		t.Error("a full page must not carry out-of-band parts")
	}

	// Choosing a category replaces the hint along with the fields.
	rec := c.post("/entries/fields", entryForm(builds, "", ""), "HX-Request", "true")
	part := rec.Body.String()
	for _, want := range []string{`id="entry-fields"`, `id="f-files-hint"`, `hx-swap-oob="true"`, `data-max-bytes="524288000"`, `data-max-label="500 MB"`,
		"Up to 500 MB per file.", "Allowed types: zip, schematic."} {
		if !strings.Contains(part, want) {
			t.Errorf("category change lacks %s", want)
		}
	}
	// A category the member cannot see tells nothing about itself.
	part = c.post("/entries/fields", entryForm(staff, "", ""), "HX-Request", "true").Body.String()
	if strings.Contains(part, "50 GB") || strings.Contains(part, "iso") || !strings.Contains(part, "Up to 5 GB per file.") {
		t.Error("the rules of a hidden category leak through the form")
	}

	// The edit form starts with the rules of the entry's category.
	id := addEntry(t, srv, "ulli", builds, "Castle", store.EntryPrivate, false)
	body = c.get(entryURL(id, "edit")).Body.String()
	if !strings.Contains(body, `data-max-bytes="524288000"`) || !strings.Contains(body, "Allowed types: zip, schematic.") {
		t.Error("edit form does not show the rules of the entry's category")
	}
}
