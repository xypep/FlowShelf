package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/store"
)

// shared is one file of an entry, as tests address it.
type shared struct {
	entry, file int64
	name        string
}

func (s shared) url() string {
	return "/e/" + strconv.FormatInt(s.entry, 10) + "/files/" + strconv.FormatInt(s.file, 10) + "/" + url.PathEscape(s.name)
}

// entryWithFile files an entry with one file through the form, as c.
func entryWithFile(t *testing.T, c *client, srv *Server, category int64, title, visibility, action string, anonymous bool, name, content string) shared {
	t.Helper()
	form := entryForm(category, title, action)
	form.Set("visibility", visibility)
	if anonymous {
		form.Set("anonymous_download_offered", "1")
		form.Set("anonymous_download", "1")
	}
	form["upload"] = []string{finishedUpload(t, c, name, content)}
	if rec := c.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create %q = %d %s", title, rec.Code, rec.Body.String())
	}
	id := lastEntryID(t, srv)
	var fileID int64
	var stored string
	if err := srv.db.QueryRow(`SELECT id, name FROM entry_files WHERE entry_id = ?`, id).Scan(&fileID, &stored); err != nil {
		t.Fatal(err)
	}
	return shared{entry: id, file: fileID, name: stored}
}

func downloadCounts(t *testing.T, srv *Server, f shared) (file, entry int64) {
	t.Helper()
	err := srv.db.QueryRow(`SELECT f.downloads, e.downloads FROM entry_files f JOIN entries e ON e.id = f.entry_id WHERE f.id = ?`, f.file).Scan(&file, &entry)
	if err != nil {
		t.Fatal(err)
	}
	return file, entry
}

const alphabet = "0123456789abcdefghijklmnopqrstuvwxyz" // 36 bytes

func TestDownloadSendsTheFileWithTheRightHeaders(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")
	f := entryWithFile(t, c, srv, games, "Notes", "public", "publish", false, "notes.txt", alphabet)
	sum := sha256.Sum256([]byte(alphabet))
	etag := `"` + hex.EncodeToString(sum[:]) + `"`

	// The text file would be compressed as a page; a download is sent as it is.
	rec := c.get(f.url(), "Accept-Encoding", "gzip, br")
	if rec.Code != http.StatusOK || rec.Body.String() != alphabet {
		t.Fatalf("download = %d %q", rec.Code, rec.Body.String())
	}
	want := map[string]string{
		"Content-Type":           "text/plain; charset=utf-8",
		"Content-Disposition":    `attachment; filename=notes.txt`,
		"Content-Length":         "36",
		"Accept-Ranges":          "bytes",
		"Etag":                   etag,
		"Cache-Control":          "private, no-cache",
		"X-Content-Type-Options": "nosniff",
		"X-Robots-Tag":           "noindex, nofollow", // a private instance says so everywhere
		"Content-Encoding":       "",
	}
	for header, value := range want {
		if got := rec.Header().Get(header); got != value {
			t.Errorf("%s = %q, want %q", header, got, value)
		}
	}
	modified, err := http.ParseTime(rec.Header().Get("Last-Modified"))
	if err != nil || time.Since(modified) > time.Hour || time.Since(modified) < 0 {
		t.Errorf("Last-Modified = %q (%v)", rec.Header().Get("Last-Modified"), err)
	}

	// HEAD describes the file without sending it.
	req := httptest.NewRequest(http.MethodHead, f.url(), nil)
	rec = c.do(req)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") != "36" || rec.Header().Get("Etag") != etag {
		t.Errorf("HEAD = %d, %d bytes, headers %v", rec.Code, rec.Body.Len(), rec.Header())
	}
	// A copy the client already has is not sent again.
	rec = c.get(f.url(), "If-None-Match", etag)
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Errorf("If-None-Match = %d with %d bytes", rec.Code, rec.Body.Len())
	}
	rec = c.get(f.url(), "If-Modified-Since", time.Now().Add(time.Hour).UTC().Format(http.TimeFormat))
	if rec.Code != http.StatusNotModified {
		t.Errorf("If-Modified-Since = %d", rec.Code)
	}
	// Other methods do not exist for files.
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		req := httptest.NewRequest(method, f.url(), nil)
		req.Header.Set(csrfHeader, c.csrf())
		if rec := c.do(req); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s on a file = %d", method, rec.Code)
		}
	}
}

func TestDownloadRanges(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")
	f := entryWithFile(t, c, srv, games, "Ranges", "public", "publish", false, "data.bin", alphabet)
	sum := sha256.Sum256([]byte(alphabet))
	etag := `"` + hex.EncodeToString(sum[:]) + `"`

	cases := []struct {
		name, header string
		status       int
		body, span   string
	}{
		{"from the middle to a position", "bytes=10-19", 206, "abcdefghij", "bytes 10-19/36"},
		{"open end", "bytes=30-", 206, "uvwxyz", "bytes 30-35/36"},
		{"the last bytes", "bytes=-4", 206, "wxyz", "bytes 32-35/36"},
		{"the first byte", "bytes=0-0", 206, "0", "bytes 0-0/36"},
		{"end beyond the file", "bytes=34-999", 206, "yz", "bytes 34-35/36"},
		{"everything as a range", "bytes=0-", 206, alphabet, "bytes 0-35/36"},
		{"start beyond the file", "bytes=36-", 416, "", "bytes */36"},
		{"far beyond the file", "bytes=1000-2000", 416, "", "bytes */36"},
		{"another unit", "lines=1-2", 200, alphabet, ""},
	}
	for _, tc := range cases {
		rec := c.get(f.url(), "Range", tc.header)
		if rec.Code != tc.status {
			t.Errorf("%s: status = %d, want %d", tc.name, rec.Code, tc.status)
			continue
		}
		if got := rec.Header().Get("Content-Range"); got != tc.span {
			t.Errorf("%s: Content-Range = %q, want %q", tc.name, got, tc.span)
		}
		if tc.status != http.StatusRequestedRangeNotSatisfiable {
			if rec.Body.String() != tc.body {
				t.Errorf("%s: body = %q, want %q", tc.name, rec.Body.String(), tc.body)
			}
			if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(tc.body)) {
				t.Errorf("%s: Content-Length = %q", tc.name, got)
			}
		}
	}

	// Several ranges come as parts.
	rec := c.get(f.url(), "Range", "bytes=0-3,30-")
	mediaType, params, err := mime.ParseMediaType(rec.Header().Get("Content-Type"))
	if rec.Code != http.StatusPartialContent || err != nil || mediaType != "multipart/byteranges" {
		t.Fatalf("two ranges = %d %q (%v)", rec.Code, rec.Header().Get("Content-Type"), err)
	}
	reader := multipart.NewReader(rec.Body, params["boundary"])
	var parts []string
	for {
		part, err := reader.NextPart()
		if err != nil {
			break
		}
		data, _ := io.ReadAll(part)
		parts = append(parts, part.Header.Get("Content-Range")+"="+string(data))
	}
	if strings.Join(parts, " ") != "bytes 0-3/36=0123 bytes 30-35/36=uvwxyz" {
		t.Errorf("parts = %q", parts)
	}

	// If-Range: the range only counts while the file is the one the client
	// has a part of. Otherwise the whole file comes again.
	rec = c.get(f.url(), "Range", "bytes=20-", "If-Range", etag)
	if rec.Code != http.StatusPartialContent || rec.Body.String() != alphabet[20:] {
		t.Errorf("If-Range with the current ETag = %d %q", rec.Code, rec.Body.String())
	}
	rec = c.get(f.url(), "Range", "bytes=20-", "If-Range", `"0000"`)
	if rec.Code != http.StatusOK || rec.Body.String() != alphabet {
		t.Errorf("If-Range with an old ETag = %d %q", rec.Code, rec.Body.String())
	}
}

// A download that breaks off continues where it stopped and is the same
// file in the end. It counts as one download.
func TestInterruptedDownloadContinues(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	owner := signedIn(t, srv, "ulli")
	content := strings.Repeat(alphabet, 5000) // 180 KB
	f := entryWithFile(t, owner, srv, games, "Big", "public", "publish", false, "world.zip", content)
	c := signedIn(t, srv, "vera")

	first := c.get(f.url())
	etag := first.Header().Get("Etag")
	got := first.Body.String()[:70_001] // the connection broke here
	for len(got) < len(content) {
		// Like wget -c or a browser: ask for the rest, in pieces.
		from := len(got)
		rec := c.get(f.url(), "Range", "bytes="+strconv.Itoa(from)+"-"+strconv.Itoa(from+49_999), "If-Range", etag)
		if rec.Code != http.StatusPartialContent {
			t.Fatalf("continue at %d = %d", from, rec.Code)
		}
		got += rec.Body.String()
	}
	if got != content {
		t.Error("the continued download differs from the file")
	}
	if file, entry := downloadCounts(t, srv, f); file != 1 || entry != 1 {
		t.Errorf("counted %d / %d downloads, want 1 / 1", file, entry)
	}
}

func TestWhatCountsAsADownload(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	owner := signedIn(t, srv, "ulli")
	f := entryWithFile(t, owner, srv, games, "Counted", "public", "publish", false, "data.bin", alphabet)
	sum := sha256.Sum256([]byte(alphabet))
	etag := `"` + hex.EncodeToString(sum[:]) + `"`
	c := signedIn(t, srv, "vera")

	steps := []struct {
		name    string
		method  string
		headers []string
		total   int64 // downloads counted after this request
	}{
		{"whole file", "GET", nil, 1},
		{"HEAD", "HEAD", nil, 1},
		{"from the start as a range", "GET", []string{"Range", "bytes=0-9"}, 2},
		{"from the middle", "GET", []string{"Range", "bytes=10-"}, 2},
		{"the end", "GET", []string{"Range", "bytes=-5"}, 2},
		{"several ranges from the start", "GET", []string{"Range", "bytes=0-1,5-6"}, 3},
		{"several ranges from the middle", "GET", []string{"Range", "bytes=5-6,0-1"}, 3},
		{"cached copy", "GET", []string{"If-None-Match", etag}, 3},
		{"cached copy, weak", "GET", []string{"If-None-Match", `"other", W/` + etag}, 3},
		{"continue, file unchanged", "GET", []string{"Range", "bytes=20-", "If-Range", etag}, 3},
		{"continue, file changed: all of it again", "GET", []string{"Range", "bytes=20-", "If-Range", `"old"`}, 4},
		{"wrong name in the address", "GET", []string{"X-Name", "other.bin"}, 4},
	}
	for _, step := range steps {
		target := f.url()
		if len(step.headers) == 2 && step.headers[0] == "X-Name" {
			target = strings.TrimSuffix(target, f.name) + step.headers[1]
		}
		req := httptest.NewRequest(step.method, target, nil)
		for i := 0; i+1 < len(step.headers); i += 2 {
			req.Header.Set(step.headers[i], step.headers[i+1])
		}
		c.do(req)
		if file, entry := downloadCounts(t, srv, f); file != step.total || entry != step.total {
			t.Errorf("after %q: %d / %d downloads, want %d", step.name, file, entry, step.total)
		}
	}
	// Refused requests are not counted.
	signedIn(t, srv, "olga").get(shared{entry: f.entry, file: 9999, name: f.name}.url())
	newClient(t, srv.Handler()).get(f.url())
	if file, _ := downloadCounts(t, srv, f); file != 4 {
		t.Errorf("refused requests were counted: %d", file)
	}

	// The entry page shows the counter of each file.
	page := c.get(entryURL(f.entry, "")).Body.String()
	if !strings.Contains(page, "36 B · 4 downloads") {
		t.Error("the entry page does not show the download counter")
	}
	var days int
	if err := srv.db.QueryRow(`SELECT COALESCE(SUM(downloads), 0) FROM entry_daily_stats WHERE entry_id = ?`, f.entry).Scan(&days); err != nil || days != 4 {
		t.Errorf("downloads per day sum up to %d (%v)", days, err)
	}
}

func TestWhoMayDownloadOverHTTP(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	open := addCategory(t, srv, 0, "Open", store.CategoryInherit)
	family := addCategory(t, srv, 0, "Family", store.CategoryRoles, store.RoleCustom1)
	ulli := signedIn(t, srv, "ulli")
	admin := signedIn(t, srv, adminName)

	files := map[string]shared{
		"public":   entryWithFile(t, ulli, srv, open, "public", "public", "publish", false, "a.bin", "public content"),
		"unlisted": entryWithFile(t, ulli, srv, open, "unlisted", "unlisted", "publish", false, "a.bin", "unlisted content"),
		"private":  entryWithFile(t, ulli, srv, open, "private", "private", "publish", false, "a.bin", "private content"),
		"draft":    entryWithFile(t, ulli, srv, open, "draft", "public", "draft", false, "a.bin", "draft content"),
		"family":   entryWithFile(t, admin, srv, family, "family", "public", "publish", false, "a.bin", "family content"),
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
			rec := c.get(files[kind].url())
			if rec.Code != status {
				t.Errorf("%s downloads from the %s entry: %d, want %d", name, kind, rec.Code, status)
			}
			if got := strings.Contains(rec.Body.String(), kind+" content"); got != (status == http.StatusOK) {
				t.Errorf("%s / %s: file content sent = %v", name, kind, got)
			}
			// Asking for a part is no way around.
			if rec := c.get(files[kind].url(), "Range", "bytes=0-3"); (rec.Code == http.StatusPartialContent) != (status == http.StatusOK) {
				t.Errorf("%s asks for a part of the %s file: %d", name, kind, rec.Code)
			}
		}
	}
	// A file is only reached through its own entry.
	hidden, public := files["private"], files["public"]
	if rec := signedIn(t, srv, "vera").get(shared{entry: public.entry, file: hidden.file, name: "a.bin"}.url()); rec.Code != http.StatusNotFound {
		t.Errorf("a hidden file through a public entry: %d", rec.Code)
	}
	for _, target := range []string{"/e/x/files/1/a.bin", "/e/1/files/x/a.bin", "/e/1/files/-1/a.bin", "/e/1/files/1", "/e/1/files/1/"} {
		if rec := signedIn(t, srv, "vera").get(target); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", target, rec.Code)
		}
	}
	// Private instance: without an account every address leads to sign-in.
	anon := newClient(t, srv.Handler())
	for kind, f := range files {
		rec := anon.get(f.url())
		if rec.Code != http.StatusSeeOther || strings.Contains(rec.Body.String(), "content") {
			t.Errorf("anonymous downloads from the %s entry on a private instance: %d", kind, rec.Code)
		}
	}
}

func TestDownloadWithoutAnAccount(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	open := addCategory(t, srv, 0, "Open", store.CategoryInherit)
	members := addCategory(t, srv, 0, "Members", store.CategoryMembers)
	ulli := signedIn(t, srv, "ulli")

	allowed := entryWithFile(t, ulli, srv, open, "allowed", "public", "publish", true, "free.zip", "free content")
	membersOnly := entryWithFile(t, ulli, srv, open, "members", "public", "publish", false, "members.zip", "members content")
	unlisted := entryWithFile(t, ulli, srv, open, "unlisted", "unlisted", "publish", true, "link.zip", "link content")
	private := entryWithFile(t, ulli, srv, open, "private", "private", "publish", true, "private.zip", "private content")
	draft := entryWithFile(t, ulli, srv, open, "draft", "public", "draft", true, "draft.zip", "draft content")
	closed := entryWithFile(t, ulli, srv, members, "closed", "public", "publish", true, "closed.zip", "closed content")

	anon := newClient(t, srv.Handler())
	for name, f := range map[string]shared{"allowed": allowed, "unlisted": unlisted} {
		rec := anon.get(f.url())
		if rec.Code != http.StatusOK || !strings.HasSuffix(rec.Body.String(), "content") {
			t.Errorf("visitor downloads the %s file: %d", name, rec.Code)
		}
		if rec := anon.get(f.url(), "Range", "bytes=0-3"); rec.Code != http.StatusPartialContent {
			t.Errorf("visitor asks for a part of the %s file: %d", name, rec.Code)
		}
		// Search engines list the entry, not its files.
		if got := rec.Header().Get("X-Robots-Tag"); got != "noindex" {
			t.Errorf("%s file: X-Robots-Tag = %q", name, got)
		}
	}
	// Visible entry, but the owner wants downloads for members only: sign in
	// and come back to the file.
	rec := anon.get(membersOnly.url())
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?next="+url.QueryEscape(membersOnly.url()) {
		t.Errorf("visitor downloads a members file: %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	if strings.Contains(rec.Body.String(), "members content") {
		t.Error("the file was sent along with the redirect")
	}
	if rec := anon.get(membersOnly.url(), "Range", "bytes=0-3"); rec.Code != http.StatusSeeOther {
		t.Errorf("visitor asks for a part of a members file: %d", rec.Code)
	}
	// Hidden entries do not exist, whatever their switch says.
	for name, f := range map[string]shared{"private": private, "draft": draft, "closed": closed} {
		if rec := anon.get(f.url()); rec.Code != http.StatusNotFound {
			t.Errorf("visitor downloads the %s file: %d, want 404", name, rec.Code)
		}
	}
	if file, _ := downloadCounts(t, srv, membersOnly); file != 0 {
		t.Errorf("refused downloads were counted: %d", file)
	}
	if file, _ := downloadCounts(t, srv, allowed); file != 2 {
		t.Errorf("downloads of the free file = %d, want 2 (the whole file and its start)", file)
	}

	// The entry page offers what the visitor may do.
	page := anon.get(entryURL(allowed.entry, "")).Body.String()
	if !strings.Contains(page, `href="`+allowed.url()+`"`) || strings.Contains(page, "Sign in to download") {
		t.Error("the page of the free entry does not offer the download")
	}
	page = anon.get(entryURL(membersOnly.entry, "")).Body.String()
	if strings.Contains(page, membersOnly.url()) {
		t.Error("the page links a file the visitor may not download")
	}
	wantLink := `href="/login?next=` + url.QueryEscape(entryURL(membersOnly.entry, "")) + `"`
	if !strings.Contains(page, "Downloading these files needs an account.") || !strings.Contains(page, wantLink) || !strings.Contains(page, "members.zip") {
		t.Error("the page does not tell the visitor to sign in for the download")
	}
	// A member sees the links.
	page = signedIn(t, srv, "vera").get(entryURL(membersOnly.entry, "")).Body.String()
	if !strings.Contains(page, `href="`+membersOnly.url()+`"`) || strings.Contains(page, "needs an account") {
		t.Error("a member is not offered the download")
	}
	// Download links are plain links: not fetched by HTMX, not followed by crawlers.
	link := page[strings.Index(page, `href="`+membersOnly.url()+`"`)-80:]
	link = link[strings.Index(link, "<a "):]
	link = link[:strings.Index(link, ">")]
	if !strings.Contains(link, `hx-boost="false"`) || !strings.Contains(link, `rel="nofollow"`) || !strings.Contains(link, " download") {
		t.Errorf("download link = %s", link)
	}
}

func TestDownloadNames(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")

	for _, name := range []string{"plain.zip", "with space.txt", "Über Größe.zip", "100% done #1.txt", "a+b&c=d;e.bin", "日本語.txt", "semi;colon \"quoted\".txt"} {
		f := entryWithFile(t, c, srv, games, "Names", "private", "draft", false, name, "content of "+name)
		rec := c.get(f.url())
		if rec.Code != http.StatusOK {
			t.Errorf("%q (stored as %q): %s = %d", name, f.name, f.url(), rec.Code)
			continue
		}
		_, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
		if err != nil || params["filename"] != f.name {
			t.Errorf("%q: Content-Disposition = %q → %q (%v)", f.name, rec.Header().Get("Content-Disposition"), params["filename"], err)
		}
		if !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
			t.Errorf("%q is not sent as an attachment", f.name)
		}
		// The entry page links exactly this address.
		if page := c.get(entryURL(f.entry, "")).Body.String(); !strings.Contains(page, `href="`+html.EscapeString(f.url())+`"`) {
			t.Errorf("%q: the entry page does not link %s", f.name, f.url())
		}
		// Another name is another address.
		if rec := c.get(strings.TrimSuffix(f.url(), url.PathEscape(f.name)) + "other.zip"); rec.Code != http.StatusNotFound {
			t.Errorf("%q under another name = %d", f.name, rec.Code)
		}
	}
}

// Files that a browser would run are sent as attachments without a type
// that invites it to.
func TestDownloadsAreNeverShownAsPages(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")
	cases := map[string]string{
		"page.html":   "<!DOCTYPE html><html><script>alert(1)</script></html>",
		"vector.svg":  `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
		"feed.xml":    `<?xml version="1.0"?><rss></rss>`,
		"picture.png": "\x89PNG\r\n\x1a\n0000",
		"notes.txt":   "plain text",
	}
	for name, content := range cases {
		f := entryWithFile(t, c, srv, games, name, "private", "draft", false, name, content)
		rec := c.get(f.url())
		contentType := rec.Header().Get("Content-Type")
		for _, active := range []string{"html", "xml", "svg", "javascript"} {
			if strings.Contains(contentType, active) {
				t.Errorf("%s is sent as %q", name, contentType)
			}
		}
		if !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: headers = %v", name, rec.Header())
		}
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
			t.Errorf("%s: Content-Security-Policy = %q", name, csp)
		}
		if rec.Body.String() != content {
			t.Errorf("%s: the content was changed", name)
		}
	}
	if got := downloadType("image/png"); got != "image/png" {
		t.Errorf("a picture is sent as %q", got)
	}
	if got := downloadType(""); got != "application/octet-stream" {
		t.Errorf("an unknown type is sent as %q", got)
	}
	if got := downloadType("Text/HTML; charset=utf-8"); got != "application/octet-stream" {
		t.Errorf("HTML is sent as %q", got)
	}
}

// zeroes is a reader of n zero bytes.
type zeroes struct{ left int64 }

func (z *zeroes) Read(p []byte) (int, error) {
	if z.left == 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > z.left {
		p = p[:z.left]
	}
	clear(p)
	z.left -= int64(len(p))
	return len(p), nil
}

// A large file is copied from disk to the connection; memory does not grow
// with its size.
func TestLargeDownloadIsStreamed(t *testing.T) {
	const size = 256 << 20
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	ctx := context.Background()
	ulli := subjectOf(t, srv, "ulli")
	upload, err := srv.uploads.Create(ctx, ulli, "large.bin", size)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.uploads.Append(ctx, ulli, upload.ID, 0, &zeroes{left: size}); err != nil {
		t.Fatal(err)
	}
	anonymous := true
	id, err := srv.entries.Create(ctx, ulli, entries.Input{
		CategoryID: games, Title: "Large", Visibility: store.EntryPublic, Publish: true, Form: url.Values{},
		Uploads: []string{upload.ID}, AnonymousDownload: &anonymous,
	})
	if err != nil {
		t.Fatal(err)
	}
	var fileID int64
	if err := srv.db.QueryRow(`SELECT id FROM entry_files WHERE entry_id = ?`, id).Scan(&fileID); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(srv.Handler())
	defer server.Close()
	target := server.URL + shared{entry: id, file: fileID, name: "large.bin"}.url()

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	res, err := http.Get(target)
	if err != nil {
		t.Fatal(err)
	}
	n, err := io.Copy(io.Discard, res.Body)
	res.Body.Close()
	runtime.ReadMemStats(&after)
	if err != nil || n != size || res.StatusCode != http.StatusOK || res.ContentLength != size {
		t.Fatalf("download: %d bytes, status %d, length %d (%v)", n, res.StatusCode, res.ContentLength, err)
	}
	allocated := int64(after.TotalAlloc - before.TotalAlloc)
	t.Logf("%d MB downloaded: %d KB allocated in total", size>>20, allocated>>10)
	if allocated > 16<<20 {
		t.Errorf("downloading %d MB allocated %d MB, want a small constant", size>>20, allocated>>20)
	}

	// The second half alone, like a download that continues.
	req, _ := http.NewRequest(http.MethodGet, target, nil)
	req.Header.Set("Range", "bytes="+strconv.Itoa(size/2)+"-")
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	n, err = io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if err != nil || n != size/2 || res.StatusCode != http.StatusPartialContent {
		t.Errorf("second half: %d bytes, status %d (%v)", n, res.StatusCode, err)
	}
}
