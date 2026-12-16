package web

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/store"
)

// tus sends an upload request like the browser client does: with the
// protocol version and the CSRF token as headers.
func (c *client) tus(method, target string, body io.Reader, headers ...string) *httptest.ResponseRecorder {
	c.t.Helper()
	req := httptest.NewRequest(method, target, body)
	req.Header.Set("Tus-Resumable", "1.0.0")
	req.Header.Set(csrfHeader, c.csrf())
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i+1] == "" {
			req.Header.Del(headers[i])
			continue
		}
		req.Header.Set(headers[i], headers[i+1])
	}
	return c.do(req)
}

func metadata(filename string) string {
	return "filename " + base64.StdEncoding.EncodeToString([]byte(filename))
}

// startUpload creates an upload and returns its address.
func startUpload(t *testing.T, c *client, filename string, size int) string {
	t.Helper()
	rec := c.tus(http.MethodPost, "/uploads", nil, "Upload-Length", strconv.Itoa(size), "Upload-Metadata", metadata(filename))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create upload = %d %s", rec.Code, rec.Body.String())
	}
	return rec.Header().Get("Location")
}

func patch(c *client, location string, offset int, data string) *httptest.ResponseRecorder {
	return c.tus(http.MethodPatch, location, strings.NewReader(data),
		"Content-Type", "application/offset+octet-stream", "Upload-Offset", strconv.Itoa(offset))
}

func TestUploadProtocol(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	c := signedIn(t, srv, "ulli")

	rec := c.tus(http.MethodOptions, "/uploads", nil, "Tus-Resumable", "")
	if rec.Code != http.StatusNoContent || rec.Header().Get("Tus-Version") != "1.0.0" ||
		rec.Header().Get("Tus-Extension") != "creation,termination,expiration" ||
		rec.Header().Get("Tus-Max-Size") != strconv.FormatInt(srv.cfg.UploadMaxBytes, 10) {
		t.Errorf("OPTIONS = %d %v", rec.Code, rec.Header())
	}

	const content = "resumable uploads, piece by piece"
	rec = c.tus(http.MethodPost, "/uploads", nil, "Upload-Length", strconv.Itoa(len(content)), "Upload-Metadata", metadata("notes.txt")+",ignored dGVzdA==")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	location := rec.Header().Get("Location")
	if !strings.HasPrefix(location, "/uploads/") || len(location) != len("/uploads/")+32 {
		t.Fatalf("Location = %q", location)
	}
	for header, want := range map[string]string{"Tus-Resumable": "1.0.0", "Upload-Offset": "0", "Upload-Length": strconv.Itoa(len(content))} {
		if got := rec.Header().Get(header); got != want {
			t.Errorf("create: %s = %q, want %q", header, got, want)
		}
	}
	if _, err := http.ParseTime(rec.Header().Get("Upload-Expires")); err != nil {
		t.Errorf("Upload-Expires = %q", rec.Header().Get("Upload-Expires"))
	}

	rec = patch(c, location, 0, content[:12])
	if rec.Code != http.StatusNoContent || rec.Header().Get("Upload-Offset") != "12" {
		t.Fatalf("first piece = %d, offset %q: %s", rec.Code, rec.Header().Get("Upload-Offset"), rec.Body.String())
	}
	rec = c.tus(http.MethodHead, location, nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Upload-Offset") != "12" || rec.Header().Get("Upload-Length") != strconv.Itoa(len(content)) {
		t.Errorf("HEAD = %d %v", rec.Code, rec.Header())
	}
	if cache := rec.Header().Get("Cache-Control"); !strings.Contains(cache, "no-store") {
		t.Errorf("HEAD Cache-Control = %q", cache)
	}
	// The wrong position is a conflict; the upload is untouched.
	if rec := patch(c, location, 5, "xxxx"); rec.Code != http.StatusConflict {
		t.Errorf("piece at the wrong offset = %d, want 409", rec.Code)
	}
	rec = patch(c, location, 12, content[12:])
	if rec.Code != http.StatusNoContent || rec.Header().Get("Upload-Offset") != strconv.Itoa(len(content)) {
		t.Fatalf("last piece = %d, offset %q", rec.Code, rec.Header().Get("Upload-Offset"))
	}

	upload, err := srv.uploads.Get(t.Context(), subjectOf(t, srv, "ulli"), strings.TrimPrefix(location, "/uploads/"))
	sum := sha256.Sum256([]byte(content))
	if err != nil || !upload.Complete || upload.Filename != "notes.txt" || upload.BlobHash != hex.EncodeToString(sum[:]) {
		t.Fatalf("finished upload = %+v (%v)", upload, err)
	}
	file, err := srv.files.Open(upload.BlobHash)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := io.ReadAll(file)
	file.Close()
	if string(stored) != content {
		t.Errorf("stored = %q", stored)
	}

	// Termination.
	if rec := c.tus(http.MethodDelete, location, nil); rec.Code != http.StatusNoContent {
		t.Errorf("DELETE = %d", rec.Code)
	}
	if rec := c.tus(http.MethodHead, location, nil); rec.Code != http.StatusNotFound {
		t.Errorf("HEAD after DELETE = %d, want 404", rec.Code)
	}
}

func TestUploadRequestsAreChecked(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) { c.UploadMaxBytes = 1000 })
	cast(t, srv)
	c := signedIn(t, srv, "ulli")
	location := startUpload(t, c, "a.bin", 10)

	cases := []struct {
		name string
		rec  *httptest.ResponseRecorder
		want int
	}{
		{"no version", c.tus(http.MethodHead, location, nil, "Tus-Resumable", ""), http.StatusPreconditionFailed},
		{"other version", c.tus(http.MethodHead, location, nil, "Tus-Resumable", "0.2.2"), http.StatusPreconditionFailed},
		{"no length", c.tus(http.MethodPost, "/uploads", nil), http.StatusBadRequest},
		{"length is text", c.tus(http.MethodPost, "/uploads", nil, "Upload-Length", "big"), http.StatusBadRequest},
		{"negative length", c.tus(http.MethodPost, "/uploads", nil, "Upload-Length", "-5"), http.StatusBadRequest},
		{"over the limit", c.tus(http.MethodPost, "/uploads", nil, "Upload-Length", "1001"), http.StatusRequestEntityTooLarge},
		{"wrong content type", c.tus(http.MethodPatch, location, strings.NewReader("x"), "Content-Type", "text/plain", "Upload-Offset", "0"), http.StatusUnsupportedMediaType},
		{"no offset", c.tus(http.MethodPatch, location, strings.NewReader("x"), "Content-Type", "application/offset+octet-stream"), http.StatusBadRequest},
		{"negative offset", c.tus(http.MethodPatch, location, strings.NewReader("x"), "Content-Type", "application/offset+octet-stream", "Upload-Offset", "-1"), http.StatusBadRequest},
		{"too much data", patch(c, location, 0, "12345678901"), http.StatusRequestEntityTooLarge},
		{"unknown upload", c.tus(http.MethodHead, "/uploads/"+strings.Repeat("a", 32), nil), http.StatusNotFound},
		{"malformed id", c.tus(http.MethodHead, "/uploads/nope", nil), http.StatusNotFound},
	}
	for _, tc := range cases {
		if tc.rec.Code != tc.want {
			t.Errorf("%s = %d, want %d (%s)", tc.name, tc.rec.Code, tc.want, strings.TrimSpace(tc.rec.Body.String()))
		}
	}
	if rec := c.tus(http.MethodHead, location, nil, "Tus-Resumable", "9.9.9"); rec.Header().Get("Tus-Version") != "1.0.0" {
		t.Error("a refused version is not told which one is supported")
	}
	// Nothing of the refused requests was kept.
	if rec := c.tus(http.MethodHead, location, nil); rec.Header().Get("Upload-Offset") != "0" {
		t.Errorf("offset after refused requests = %q, want 0", rec.Header().Get("Upload-Offset"))
	}
	// Exactly the limit is fine.
	if rec := c.tus(http.MethodPost, "/uploads", nil, "Upload-Length", "1000"); rec.Code != http.StatusCreated {
		t.Errorf("upload of exactly the limit = %d", rec.Code)
	}
}

func TestUploadsNeedRightsAndTheCSRFToken(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	owner := signedIn(t, srv, "ulli")
	location := startUpload(t, owner, "mine.bin", 4)

	anon := newClient(t, srv.Handler())
	if rec := anon.tus(http.MethodPost, "/uploads", nil, "Upload-Length", "4"); rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous create = %d, want 401", rec.Code)
	}
	if rec := anon.tus(http.MethodPatch, location, strings.NewReader("12"), "Content-Type", "application/offset+octet-stream", "Upload-Offset", "0"); rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous write = %d, want 401", rec.Code)
	}
	viewer := signedIn(t, srv, "vera")
	if rec := viewer.tus(http.MethodPost, "/uploads", nil, "Upload-Length", "4"); rec.Code != http.StatusForbidden {
		t.Errorf("viewer create = %d, want 403", rec.Code)
	}
	// Other members, staff included, get "not found" for someone's upload.
	for _, name := range []string{"olga", "mona", adminName} {
		other := signedIn(t, srv, name)
		for method, rec := range map[string]*httptest.ResponseRecorder{
			"HEAD":   other.tus(http.MethodHead, location, nil),
			"PATCH":  patch(other, location, 0, "12"),
			"DELETE": other.tus(http.MethodDelete, location, nil),
		} {
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s %s on a foreign upload = %d, want 404", name, method, rec.Code)
			}
		}
	}
	// Without the CSRF token nothing is written or removed.
	for _, method := range []string{http.MethodPost, http.MethodPatch, http.MethodDelete} {
		target := location
		if method == http.MethodPost {
			target = "/uploads"
		}
		rec := owner.tus(method, target, strings.NewReader("12"), csrfHeader, "",
			"Upload-Length", "4", "Content-Type", "application/offset+octet-stream", "Upload-Offset", "0")
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s without the CSRF token = %d, want 403", method, rec.Code)
		}
	}
	if rec := owner.tus(http.MethodHead, location, nil); rec.Code != http.StatusOK || rec.Header().Get("Upload-Offset") != "0" {
		t.Errorf("upload after all refused attempts = %d, offset %q", rec.Code, rec.Header().Get("Upload-Offset"))
	}
}

// File data is not held to the 1 MB limit of ordinary forms, and it does
// not have to arrive in one request.
func TestUploadDataMayExceedTheFormLimit(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	c := signedIn(t, srv, "ulli")
	const size = 3<<20 + 17
	data := strings.Repeat("0123456789abcdef", size/16+1)[:size]
	location := startUpload(t, c, "three-megabytes.bin", size)

	rec := patch(c, location, 0, data[:2<<20])
	if rec.Code != http.StatusNoContent || rec.Header().Get("Upload-Offset") != strconv.Itoa(2<<20) {
		t.Fatalf("2 MB piece = %d, offset %q: %s", rec.Code, rec.Header().Get("Upload-Offset"), rec.Body.String())
	}
	rec = patch(c, location, 2<<20, data[2<<20:])
	if rec.Code != http.StatusNoContent || rec.Header().Get("Upload-Offset") != strconv.Itoa(size) {
		t.Fatalf("rest = %d, offset %q", rec.Code, rec.Header().Get("Upload-Offset"))
	}
	upload, err := srv.uploads.Get(t.Context(), subjectOf(t, srv, "ulli"), strings.TrimPrefix(location, "/uploads/"))
	sum := sha256.Sum256([]byte(data))
	if err != nil || !upload.Complete || upload.BlobHash != hex.EncodeToString(sum[:]) {
		t.Errorf("upload = %+v (%v)", upload, err)
	}
	// Ordinary forms keep their limit.
	big := strings.NewReader("title=" + strings.Repeat("x", 2<<20))
	req := httptest.NewRequest(http.MethodPost, "/entries", big)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set(csrfHeader, c.csrf())
	if rec := c.do(req); rec.Code == http.StatusSeeOther || rec.Code == http.StatusOK {
		t.Errorf("an oversized form was accepted: %d", rec.Code)
	}
}

func TestStartingUploadsIsRateLimited(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	c := signedIn(t, srv, "ulli")
	limited := 0
	for range 70 {
		rec := c.tus(http.MethodPost, "/uploads", nil, "Upload-Length", "1")
		if rec.Code == http.StatusTooManyRequests {
			limited++
			if rec.Header().Get("Retry-After") == "" {
				t.Error("429 without Retry-After")
			}
		}
	}
	if limited != 10 {
		t.Errorf("%d of 70 creations were limited, want 10 (60 per minute)", limited)
	}
	// Someone else has an own budget.
	if rec := signedIn(t, srv, "olga").tus(http.MethodPost, "/uploads", nil, "Upload-Length", "1"); rec.Code != http.StatusCreated {
		t.Errorf("another member = %d", rec.Code)
	}
}

func TestHousekeepingRemovesIdleUploads(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	c := signedIn(t, srv, "ulli")
	idle := startUpload(t, c, "idle.bin", 10)
	patch(c, idle, 0, "12345")
	fresh := startUpload(t, c, "fresh.bin", 10)
	if _, err := srv.db.Exec("UPDATE uploads SET updated_at = updated_at - 90000 WHERE id = ?", strings.TrimPrefix(idle, "/uploads/")); err != nil {
		t.Fatal(err)
	}
	srv.housekeeping(t.Context())
	if rec := c.tus(http.MethodHead, idle, nil); rec.Code != http.StatusNotFound {
		t.Errorf("idle upload after housekeeping = %d, want 404", rec.Code)
	}
	if rec := c.tus(http.MethodHead, fresh, nil); rec.Code != http.StatusOK {
		t.Errorf("fresh upload after housekeeping = %d", rec.Code)
	}
}

// finishedUpload uploads content completely and returns the upload ID.
func finishedUpload(t *testing.T, c *client, filename, content string) string {
	t.Helper()
	location := startUpload(t, c, filename, len(content))
	if rec := patch(c, location, 0, content); rec.Code != http.StatusNoContent {
		t.Fatalf("upload %s = %d %s", filename, rec.Code, rec.Body.String())
	}
	return strings.TrimPrefix(location, "/uploads/")
}

func TestEntryFormOffersTheDropzone(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) { c.UploadMaxBytes = 5 << 30 })
	cast(t, srv)
	addCategory(t, srv, 0, "Games", store.CategoryInherit)
	body := signedIn(t, srv, "ulli").get("/entries/new").Body.String()
	for _, want := range []string{
		`data-dropzone`, `data-endpoint="/uploads"`, `data-max-bytes="5368709120"`, `data-max-label="5 GB"`,
		`type="file"`, `for="f-files"`, `id="f-upload-list"`, `Up to 5 GB per file.`,
		`/static/js/upload.`, `<noscript>`, `role="status"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("form lacks %s", want)
		}
	}
	// The file input must not be sent with the form: files travel as uploads.
	if strings.Contains(body, `name="files"`) || strings.Contains(body, `multipart/form-data`) {
		t.Error("the form would send file data itself")
	}
}

func TestFilesThroughTheEntryForm(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")

	first := finishedUpload(t, c, "world.zip", "zip-bytes")
	second := finishedUpload(t, c, "notes <b>.txt", "plain notes")
	form := entryForm(games, "With files", "publish")
	form.Set("visibility", "public")
	form["upload"] = []string{first, second}
	if rec := c.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	id := lastEntryID(t, srv)

	page := c.get(entryURL(id, "")).Body.String()
	for _, want := range []string{`id="versions-h"`, "world.zip", "notes _b_.txt", "9 B", "11 B"} {
		if !strings.Contains(page, want) {
			t.Errorf("entry page lacks %q", want)
		}
	}
	// Another member sees the files of the public entry as well.
	if other := signedIn(t, srv, "vera").get(entryURL(id, "")).Body.String(); !strings.Contains(other, "world.zip") {
		t.Error("files are missing for other members")
	}

	// The edit form lists the files with a way to remove each.
	edit := c.get(entryURL(id, "edit")).Body.String()
	var fileIDs []string
	for _, tag := range inputTag.FindAllString(edit, -1) {
		if strings.Contains(tag, `name="remove_file"`) {
			fileIDs = append(fileIDs, attrs(tag)["value"])
			if strings.Contains(tag, " checked") {
				t.Error("a file is marked for removal without anyone asking")
			}
		}
	}
	if len(fileIDs) != 2 || !strings.Contains(edit, "world.zip") {
		t.Fatalf("edit form lists %d removable files, want 2", len(fileIDs))
	}

	// Remove one, add one.
	third := finishedUpload(t, c, "patch.bin", "patched!")
	form["upload"] = []string{third}
	form["remove_file"] = []string{fileIDs[0]}
	if rec := c.post(entryURL(id, ""), form); rec.Code != http.StatusSeeOther {
		t.Fatalf("update = %d %s", rec.Code, rec.Body.String())
	}
	page = c.get(entryURL(id, "")).Body.String()
	if strings.Contains(page, "world.zip") || !strings.Contains(page, "notes _b_.txt") || !strings.Contains(page, "patch.bin") {
		t.Error("files after the update are not: notes, patch")
	}
	if rec := c.tus(http.MethodHead, "/uploads/"+third, nil); rec.Code != http.StatusNotFound {
		t.Errorf("an attached upload still exists as an upload: %d", rec.Code)
	}
}

func TestRejectedEntryFormKeepsFinishedUploads(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")
	done := finishedUpload(t, c, "keep-me.zip", "kept")
	half := strings.TrimPrefix(startUpload(t, c, "half.bin", 10), "/uploads/")
	foreign := finishedUpload(t, signedIn(t, srv, "olga"), "olgas.zip", "not yours")

	form := entryForm(games, "", "draft") // no title
	form["upload"] = []string{done, half, foreign}
	rec := c.post("/entries", form)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("create = %d, want 422", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `name="upload" value="`+done+`"`) || !strings.Contains(body, "keep-me.zip") {
		t.Error("the finished upload is not kept in the form")
	}
	if !strings.Contains(body, `data-upload-remove="`+done+`"`) {
		t.Error("the kept upload cannot be removed")
	}
	for name, id := range map[string]string{"unfinished": half, "foreign": foreign} {
		if strings.Contains(body, id) {
			t.Errorf("the %s upload is carried along in the form", name)
		}
	}
	if strings.Contains(body, "olgas.zip") {
		t.Error("the name of someone else's upload is shown")
	}
	if !strings.Contains(body, `id="f-files-error"`) {
		t.Error("the file problem is not reported")
	}
	if n := countEntries(t, srv); n != 0 {
		t.Errorf("entries = %d, want none", n)
	}

	// Corrected and sent with the kept upload only.
	form.Set("title", "Now complete")
	form["upload"] = []string{done}
	if rec := c.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("second attempt = %d", rec.Code)
	}
	if page := c.get(entryURL(lastEntryID(t, srv), "")).Body.String(); !strings.Contains(page, "keep-me.zip") {
		t.Error("the kept upload did not become a file")
	}
}

func TestDeletingAnEntryReleasesItsFiles(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")
	upload := finishedUpload(t, c, "gone.bin", "soon gone")
	sum := sha256.Sum256([]byte("soon gone"))
	hash := hex.EncodeToString(sum[:])

	form := entryForm(games, "Short lived", "draft")
	form["upload"] = []string{upload}
	if rec := c.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create = %d", rec.Code)
	}
	if blob, err := srv.files.Stat(t.Context(), hash); err != nil || blob.Refs != 1 {
		t.Fatalf("content = %+v (%v), want one reference", blob, err)
	}
	if rec := c.post(entryURL(lastEntryID(t, srv), "delete"), url.Values{"confirm": {"yes"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("delete = %d", rec.Code)
	}
	blob, err := srv.files.Stat(t.Context(), hash)
	if err != nil || blob.Refs != 0 || blob.UnreferencedSince == nil {
		t.Errorf("content after deleting the entry = %+v (%v), want no reference", blob, err)
	}
}
