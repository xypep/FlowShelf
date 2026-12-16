package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/store"
)

// versionURL is an address below /e/{id}/versions.
func versionURL(entry int64, rest string) string {
	return entryURL(entry, "versions") + rest
}

// versionsOf loads the versions of an entry as the admin sees them.
func versionsOf(t *testing.T, srv *Server, id int64) []entries.Version {
	t.Helper()
	entry, err := srv.entries.Get(context.Background(), subjectOf(t, srv, adminName), id)
	if err != nil {
		t.Fatalf("load entry %d: %v", id, err)
	}
	return entry.Versions
}

// labels joins the version names of an entry, newest first.
func labels(t *testing.T, srv *Server, id int64) string {
	t.Helper()
	var names []string
	for _, version := range versionsOf(t, srv, id) {
		names = append(names, version.Label)
	}
	return strings.Join(names, " ")
}

// fileURL is the download address of a stored file.
func fileURL(entry int64, file store.EntryFile) string {
	return shared{entry: entry, file: file.ID, name: file.Name}.url()
}

// checkedBoxes returns the values of the ticked checkboxes of a name.
func checkedBoxes(page, name string) (ticked, all []string) {
	for _, tag := range inputTag.FindAllString(page, -1) {
		if !strings.Contains(tag, `name="`+name+`"`) || !strings.Contains(tag, `type="checkbox"`) {
			continue
		}
		value := attrs(tag)["value"]
		all = append(all, value)
		if strings.Contains(tag, " checked") {
			ticked = append(ticked, value)
		}
	}
	return ticked, all
}

// versionNames lists the versions of an entry page in their order, the
// highlighted one starred: "v2.0*,v1.0".
func versionNames(page string) string {
	var names []string
	rows := regexp.MustCompile(`(?s)<details class="disclosure version-fold( version-current)?"[^>]*>.*?<span class="version-name">([^<]*)</span>`)
	for _, m := range rows.FindAllStringSubmatch(page, -1) {
		name := m[2]
		if m[1] != "" {
			name += "*"
		}
		names = append(names, name)
	}
	return strings.Join(names, ",")
}

func TestVersionsThroughTheForms(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")

	// The entry form names the first version and says what is in it.
	form := entryForm(games, "Iron farm", "publish")
	form.Set("visibility", "public")
	form.Set("version", "v1.0")
	form.Set("changelog", "First **release**.\n\n<script>alert(1)</script>")
	form.Set("keep_versions_offered", "1")
	form.Set("keep_versions", "1")
	form["upload"] = []string{finishedUpload(t, c, "farm.txt", "version one"), finishedUpload(t, c, "readme.txt", "read me")}
	if rec := c.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	id := lastEntryID(t, srv)

	page := c.get(entryURL(id, "")).Body.String()
	for _, want := range []string{
		`<span class="version-name">v1.0</span>`, "First <strong>release</strong>.",
		`href="` + versionURL(id, "/new") + `"`, "Add version",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("entry page lacks %q", want)
		}
	}
	if strings.Contains(page, "<script>alert") || versionNames(page) != "v1.0*" {
		t.Errorf("entry page runs the changelog or lists versions that do not exist: %q", versionNames(page))
	}
	// Others see the version, but not the way to add one.
	other := signedIn(t, srv, "vera").get(entryURL(id, "")).Body.String()
	if !strings.Contains(other, `<span class="version-name">v1.0</span>`) || strings.Contains(other, "Add version") {
		t.Error("another member: version missing or \"Add version\" offered")
	}

	// The edit form shows the current version and lists the versions.
	edit := c.get(entryURL(id, "edit")).Body.String()
	for _, want := range []string{
		`name="version"`, `value="v1.0"`, "First **release**.", "Keep older versions",
		`id="versions-h"`, `<span class="badge">Current</span>`, "2 files",
		`action="` + versionURL(id, "/"+strconv.FormatInt(versionsOf(t, srv, id)[0].ID, 10)+"/delete") + `"`,
	} {
		if !strings.Contains(edit, want) {
			t.Errorf("edit form lacks %q", want)
		}
	}
	if ticked, all := checkedBoxes(edit, "keep_versions"); len(all) != 1 || len(ticked) != 1 {
		t.Errorf("\"Keep older versions\": %d boxes, %d ticked", len(all), len(ticked))
	}

	// The form for a new version keeps every file unless told otherwise.
	fresh := c.get(versionURL(id, "/new"))
	if fresh.Code != http.StatusOK {
		t.Fatalf("new version form = %d", fresh.Code)
	}
	body := fresh.Body.String()
	ticked, all := checkedBoxes(body, "keep")
	if len(all) != 2 || len(ticked) != 2 {
		t.Fatalf("keep boxes: %d, ticked %d, want 2 and 2", len(all), len(ticked))
	}
	for _, want := range []string{
		"New version", "of Iron farm", "v1.0 stays available as an older version.", "data-dropzone",
		`name="category" value="` + strconv.FormatInt(games, 10) + `"`, `action="` + versionURL(id, "") + `"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("new version form lacks %q", want)
		}
	}

	// A new farm.txt replaces the old one, readme.txt is carried over.
	add := url.Values{"version": {"v2.0"}, "changelog": {"Twice the iron."}, "keep": all}
	add["upload"] = []string{finishedUpload(t, c, "farm.txt", "version two")}
	rec := c.post(versionURL(id, ""), add)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != entryURL(id, "") {
		t.Fatalf("add version = %d to %q %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	if got := labels(t, srv, id); got != "v2.0 v1.0" {
		t.Fatalf("versions = %q", got)
	}
	versions := versionsOf(t, srv, id)
	if len(versions[0].Files) != 2 || len(versions[1].Files) != 2 {
		t.Fatalf("files: new %d, old %d, want 2 and 2", len(versions[0].Files), len(versions[1].Files))
	}

	page = c.get(entryURL(id, "")).Body.String()
	for _, want := range []string{
		"Version added.", `<span class="version-name">v2.0</span>`, "Twice the iron.",
		`<span class="version-name">v1.0</span>`, "First <strong>release</strong>.",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("entry page with two versions lacks %q", want)
		}
	}
	if got := versionNames(page); got != "v2.0*,v1.0" {
		t.Errorf("versions on the page = %q: the current one is not shown first", got)
	}

	// Each version downloads its own content, also for another member.
	viewer := signedIn(t, srv, "vera")
	wantContent := map[string]string{}
	for _, file := range versions[0].Files {
		wantContent[fileURL(id, file)] = map[string]string{"farm.txt": "version two", "readme.txt": "read me"}[file.Name]
	}
	for _, file := range versions[1].Files {
		wantContent[fileURL(id, file)] = map[string]string{"farm.txt": "version one", "readme.txt": "read me"}[file.Name]
	}
	if len(wantContent) != 4 {
		t.Fatalf("%d download addresses, want 4", len(wantContent))
	}
	for target, want := range wantContent {
		if !strings.Contains(page, `href="`+target+`"`) {
			t.Errorf("entry page does not link %s", target)
		}
		if rec := viewer.get(target); rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Errorf("GET %s = %d %q, want %q", target, rec.Code, rec.Body.String(), want)
		}
	}

	// Deleting the older version: back on the edit page, files gone.
	old := versions[1]
	rec = c.post(versionURL(id, "/"+strconv.FormatInt(old.ID, 10)+"/delete"), url.Values{})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != entryURL(id, "edit") {
		t.Fatalf("delete version = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	edit = c.get(entryURL(id, "edit")).Body.String()
	if !strings.Contains(edit, "Version deleted.") || labels(t, srv, id) != "v2.0" {
		t.Errorf("after deleting: versions %q", labels(t, srv, id))
	}
	if rec := c.get(fileURL(id, old.Files[0])); rec.Code != http.StatusNotFound {
		t.Errorf("file of the deleted version = %d, want 404", rec.Code)
	}
	if rec := c.post(versionURL(id, "/"+strconv.FormatInt(old.ID, 10)+"/delete"), url.Values{}); rec.Code != http.StatusNotFound {
		t.Errorf("deleting it again = %d, want 404", rec.Code)
	}
}

func TestVersionFormReportsProblemsAndKeepsInput(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")
	f := entryWithFile(t, c, srv, games, "Farm", "public", "publish", false, "farm.txt", "one")
	second := finishedUpload(t, c, "second.txt", "another file")
	more := entryForm(games, "Farm", "publish")
	more["upload"] = []string{second}
	if rec := c.post(entryURL(f.entry, ""), more); rec.Code != http.StatusSeeOther {
		t.Fatalf("add a second file = %d", rec.Code)
	}
	files := versionsOf(t, srv, f.entry)[0].Files
	keepOnly := strconv.FormatInt(files[1].ID, 10)

	// Nothing kept, nothing new.
	rec := c.post(versionURL(f.entry, ""), url.Values{"version": {"v2"}, "changelog": {"Nothing yet"}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("version without files = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"The version was not added", "Add at least one file to the new version.",
		`value="v2"`, "Nothing yet",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("rejected form lacks %q", want)
		}
	}
	if ticked, all := checkedBoxes(body, "keep"); len(all) != 2 || len(ticked) != 0 {
		t.Errorf("keep boxes after unticking all: %d, ticked %d", len(all), len(ticked))
	}

	// A name that is taken: the upload and the choice of files stay.
	upload := finishedUpload(t, c, "farm-2.txt", "two")
	form := url.Values{"version": {"V1"}, "upload": {upload}, "keep": {keepOnly}}
	rec = c.post(versionURL(f.entry, ""), form)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("taken name = %d", rec.Code)
	}
	body = rec.Body.String()
	for _, want := range []string{
		"This entry already has a version named V1. Choose another name.",
		`name="upload" value="` + upload + `"`, "farm-2.txt", `aria-invalid`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("rejected form lacks %q", want)
		}
	}
	if ticked, _ := checkedBoxes(body, "keep"); len(ticked) != 1 || ticked[0] != keepOnly {
		t.Errorf("ticked files = %v, want only %s", ticked, keepOnly)
	}
	if got := labels(t, srv, f.entry); got != "v1" {
		t.Errorf("a rejected form changed the versions: %q", got)
	}

	// Corrected, through HTMX like the browser sends it.
	form.Set("version", "")
	rec = c.post(versionURL(f.entry, ""), form, "HX-Request", "true")
	if rec.Code != http.StatusNoContent || rec.Header().Get("HX-Redirect") != entryURL(f.entry, "") {
		t.Fatalf("add version by HTMX = %d, HX-Redirect %q", rec.Code, rec.Header().Get("HX-Redirect"))
	}
	versions := versionsOf(t, srv, f.entry)
	if labels(t, srv, f.entry) != "v2 v1" || len(versions[0].Files) != 2 {
		t.Errorf("versions = %q, files of the new one = %d", labels(t, srv, f.entry), len(versions[0].Files))
	}
}

func TestVersionWritesNeedRightsAndTheCSRFToken(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	owner := signedIn(t, srv, "ulli")
	f := entryWithFile(t, owner, srv, games, "Farm", "public", "publish", false, "farm.txt", "one")
	first := strconv.FormatInt(versionsOf(t, srv, f.entry)[0].ID, 10)
	keep := url.Values{"keep": {strconv.FormatInt(f.file, 10)}}

	// Without the token nothing is written, not even by the owner.
	owner.csrf()
	for _, target := range []string{versionURL(f.entry, ""), versionURL(f.entry, "/"+first+"/delete")} {
		if rec := owner.postRaw(target, keep); rec.Code != http.StatusForbidden {
			t.Errorf("POST %s without token = %d, want 403", target, rec.Code)
		}
		forged := url.Values{"keep": keep["keep"], csrfField: {"forged"}}
		if rec := owner.postRaw(target, forged); rec.Code != http.StatusForbidden {
			t.Errorf("POST %s with a forged token = %d, want 403", target, rec.Code)
		}
	}
	if got := labels(t, srv, f.entry); got != "v1" {
		t.Fatalf("versions after requests without token = %q", got)
	}

	// Members who may not change the entry.
	for _, name := range []string{"vera", "olga"} {
		c := signedIn(t, srv, name)
		for what, rec := range map[string]*httptest.ResponseRecorder{
			"form":   c.get(versionURL(f.entry, "/new")),
			"add":    c.post(versionURL(f.entry, ""), keep),
			"delete": c.post(versionURL(f.entry, "/"+first+"/delete"), url.Values{}),
		} {
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s: %s = %d, want 403", name, what, rec.Code)
			}
		}
	}
	// A visitor is sent to the sign-in page.
	visitor := newClient(t, srv.Handler())
	if rec := visitor.get(versionURL(f.entry, "/new")); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("visitor: form = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if got := labels(t, srv, f.entry); got != "v1" {
		t.Fatalf("versions after refused requests = %q", got)
	}

	// Somebody else's private entry: every address answers "not found".
	secret := entryWithFile(t, owner, srv, games, "Secret", "private", "draft", false, "secret.txt", "s")
	hidden := strconv.FormatInt(versionsOf(t, srv, secret.entry)[0].ID, 10)
	other := signedIn(t, srv, "olga")
	for _, rec := range []*httptest.ResponseRecorder{
		other.get(versionURL(secret.entry, "/new")),
		other.post(versionURL(secret.entry, ""), url.Values{"keep": {strconv.FormatInt(secret.file, 10)}}),
		other.post(versionURL(secret.entry, "/"+hidden+"/delete"), url.Values{}),
	} {
		if rec.Code != http.StatusNotFound {
			t.Errorf("other uploader on a private entry = %d, want 404", rec.Code)
		}
	}
	// A version cannot be deleted through another entry.
	if rec := owner.post(versionURL(f.entry, "/"+hidden+"/delete"), url.Values{}); rec.Code != http.StatusNotFound {
		t.Errorf("version of another entry = %d, want 404", rec.Code)
	}
	if got := labels(t, srv, secret.entry); got != "v1" {
		t.Errorf("the private entry lost its version: %q", got)
	}

	// The owner and the moderator may.
	if rec := owner.post(versionURL(f.entry, ""), keep); rec.Code != http.StatusSeeOther {
		t.Errorf("owner adds a version = %d", rec.Code)
	}
	mod := signedIn(t, srv, "mona")
	if rec := mod.get(versionURL(f.entry, "/new")); rec.Code != http.StatusOK {
		t.Errorf("moderator: form = %d", rec.Code)
	}
	if rec := mod.post(versionURL(f.entry, "/"+first+"/delete"), url.Values{}); rec.Code != http.StatusSeeOther {
		t.Errorf("moderator deletes a version = %d", rec.Code)
	}
	if got := labels(t, srv, f.entry); got != "v2" {
		t.Errorf("versions = %q, want v2", got)
	}
}

func TestSwitchingOffTheHistoryThroughTheForm(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")
	f := entryWithFile(t, c, srv, games, "Farm", "public", "publish", false, "farm.txt", "one")
	add := url.Values{"upload": {finishedUpload(t, c, "farm.txt", "two")}}
	if rec := c.post(versionURL(f.entry, ""), add); rec.Code != http.StatusSeeOther {
		t.Fatalf("add version = %d", rec.Code)
	}

	// The form says what switching off would cost.
	edit := c.get(entryURL(f.entry, "edit")).Body.String()
	if !strings.Contains(edit, "Switching this off removes the older version and its files when you save.") {
		t.Error("the edit form does not warn about the older version")
	}
	if !strings.Contains(edit, "These are the files of the current version, v2.") {
		t.Error("the edit form does not say which version its files belong to")
	}

	// A form that does not carry the switch (an older page, a script)
	// leaves the setting alone.
	form := entryForm(games, "Farm", "publish")
	form.Set("visibility", "public")
	form.Set("version", "v2")
	if rec := c.post(entryURL(f.entry, ""), form); rec.Code != http.StatusSeeOther {
		t.Fatalf("update = %d", rec.Code)
	}
	if got := labels(t, srv, f.entry); got != "v2 v1" {
		t.Fatalf("versions = %q", got)
	}

	// Unticked: only the current version stays.
	form.Set("keep_versions_offered", "1")
	if rec := c.post(entryURL(f.entry, ""), form); rec.Code != http.StatusSeeOther {
		t.Fatalf("update = %d", rec.Code)
	}
	if got := labels(t, srv, f.entry); got != "v2" {
		t.Fatalf("versions = %q, want v2", got)
	}
	edit = c.get(entryURL(f.entry, "edit")).Body.String()
	if ticked, all := checkedBoxes(edit, "keep_versions"); len(all) != 1 || len(ticked) != 0 {
		t.Errorf("\"Keep older versions\": %d boxes, %d ticked, want 1 and 0", len(all), len(ticked))
	}
	// The form for a new version says that the current one will go.
	body := c.get(versionURL(f.entry, "/new")).Body.String()
	if !strings.Contains(body, "This entry keeps only its newest version: v2 and the files you do not keep are removed.") {
		t.Error("the form does not say that the current version is replaced")
	}
	add = url.Values{"upload": {finishedUpload(t, c, "farm.txt", "three")}}
	if rec := c.post(versionURL(f.entry, ""), add); rec.Code != http.StatusSeeOther {
		t.Fatalf("add version = %d", rec.Code)
	}
	if got := labels(t, srv, f.entry); got != "v3" {
		t.Errorf("versions = %q, want v3", got)
	}
}

// Older versions are files of the entry like any other: the rule for
// downloads without an account applies to them too.
func TestOlderVersionsFollowTheDownloadRule(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")
	closed := entryWithFile(t, c, srv, games, "Members only", "public", "publish", false, "farm.txt", "one")
	open := entryWithFile(t, c, srv, games, "For everyone", "public", "publish", true, "farm.txt", "one")
	for _, entry := range []int64{closed.entry, open.entry} {
		add := url.Values{"upload": {finishedUpload(t, c, "farm.txt", "two "+strconv.FormatInt(entry, 10))}}
		if rec := c.post(versionURL(entry, ""), add); rec.Code != http.StatusSeeOther {
			t.Fatalf("add version = %d", rec.Code)
		}
	}
	visitor := newClient(t, srv.Handler())

	old := versionsOf(t, srv, closed.entry)[1].Files[0]
	rec := visitor.get(fileURL(closed.entry, old))
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login?next=") {
		t.Errorf("visitor, older version without the switch = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	page := visitor.get(entryURL(closed.entry, "")).Body.String()
	if len(strings.Split(versionNames(page), ",")) != 2 || !strings.Contains(page, "Sign in to download") || strings.Contains(page, `/files/`) {
		t.Error("visitor: the page must list the versions, offer the sign-in and no download address")
	}

	old = versionsOf(t, srv, open.entry)[1].Files[0]
	if rec := visitor.get(fileURL(open.entry, old)); rec.Code != http.StatusOK || rec.Body.String() != "one" {
		t.Errorf("visitor, older version with the switch = %d %q", rec.Code, rec.Body.String())
	}
	// The download of the older version is counted on its file and the entry.
	var fileDownloads, entryDownloads int64
	err := srv.db.QueryRow(`SELECT f.downloads, e.downloads FROM entry_files f JOIN entries e ON e.id = f.entry_id WHERE f.id = ?`, old.ID).Scan(&fileDownloads, &entryDownloads)
	if err != nil || fileDownloads != 1 || entryDownloads != 1 {
		t.Errorf("downloads: file %d, entry %d (%v)", fileDownloads, entryDownloads, err)
	}
}
