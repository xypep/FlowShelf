package repohost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var ctx = context.Background()

const (
	fakeToken  = "sekrit-token"
	fakeCommit = "c0ffee1234567890c0ffee1234567890c0ffee12"
)

// fake is a host that serves one repository the way the real services
// do, close enough for everything this package asks.
type fake struct {
	t      *testing.T
	kind   Kind
	server *httptest.Server
	// repo is the path of the repository ("lumen/factorio-bus").
	repo string

	mu sync.Mutex
	// private makes the repository need the token.
	private bool
	// bare removes the attachments of the release, none the release.
	bare, none bool
	// status, when set, is what every API request gets, with headers.
	status  int
	headers map[string]string
	// seen are the Authorization headers of all requests, by path.
	seen map[string]string
	// requests counts the requests that reached the host.
	requests int
}

// The files of the repository: a folder with two files and a subfolder,
// and a file at the top.
var fakeFiles = map[string]string{
	"blueprints/a.txt":       "alpha",
	"blueprints/b.txt":       "beta",
	"blueprints/old/gone.md": "old",
	"README.md":              "# Bus",
}

var fakeAssets = map[string]string{"bus.zip": "ZIPDATA", "notes.txt": "read me"}

func newFake(t *testing.T, kind Kind) *fake {
	t.Helper()
	f := &fake{t: t, kind: kind, repo: "lumen/factorio-bus", seen: map[string]string{}}
	if kind == GitLab {
		f.repo = "lumen/tools/factorio-bus"
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fake) host(t *testing.T, token string) Host {
	t.Helper()
	host, err := New(Options{Kind: f.kind, BaseURL: f.server.URL, Token: token, UserAgent: "FlowShelf-test"})
	if err != nil {
		t.Fatal(err)
	}
	return host
}

func (f *fake) set(change func(*fake)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

// authorized checks the token in the form the kind of host expects.
func (f *fake) authorized(r *http.Request) bool {
	want := "Bearer " + fakeToken
	if f.kind == Gitea {
		want = "token " + fakeToken
	}
	return r.Header.Get("Authorization") == want
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests++
	f.seen[r.URL.Path] = r.Header.Get("Authorization")
	status, headers, private := f.status, f.headers, f.private
	f.mu.Unlock()
	if r.Header.Get("User-Agent") != "FlowShelf-test" {
		http.Error(w, "who are you", http.StatusBadRequest)
		return
	}
	if f.download(w, r) {
		return
	}
	for name, value := range headers {
		w.Header().Set(name, value)
	}
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	if private && !f.authorized(r) {
		// Like the real ones: a private repository does not exist for
		// those who may not see it.
		w.WriteHeader(http.StatusNotFound)
		return
	}
	// The escaped path keeps GitLab's "%2F" apart from real slashes.
	path := r.URL.EscapedPath()
	switch f.kind {
	case GitHub:
		f.serveHub(w, r, strings.TrimPrefix(path, "/api/v3"), "per_page")
	case Gitea:
		f.serveHub(w, r, strings.TrimPrefix(path, "/api/v1"), "limit")
	case GitLab:
		f.serveLab(w, r, strings.TrimPrefix(path, "/api/v4"))
	}
}

// conditional answers 304 when the request carries the current ETag.
func conditional(w http.ResponseWriter, r *http.Request, etag string) bool {
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	return false
}

func reply(w http.ResponseWriter, doc any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(doc)
}

// under lists what lies directly below a folder: files and subfolders.
func under(folder string) (files, folders []string) {
	seen := map[string]bool{}
	for path := range fakeFiles {
		rest := path
		if folder != "" {
			if !strings.HasPrefix(path, folder+"/") {
				continue
			}
			rest = strings.TrimPrefix(path, folder+"/")
		}
		name, _, deeper := strings.Cut(rest, "/")
		switch {
		case seen[name]:
		case deeper:
			folders = append(folders, name)
		default:
			files = append(files, name)
		}
		seen[name] = true
	}
	return files, folders
}

// serveHub is GitHub and Gitea: the same documents under different roots.
func (f *fake) serveHub(w http.ResponseWriter, r *http.Request, path, limitParam string) {
	base := "/repos/" + f.repo
	rest := strings.TrimPrefix(path, base)
	if rest == path {
		http.NotFound(w, r)
		return
	}
	api := f.server.URL + strings.TrimSuffix(r.URL.EscapedPath(), path) + base
	switch {
	case rest == "":
		doc := map[string]any{
			"name": "factorio-bus", "description": "A main bus.", "html_url": f.server.URL + "/" + f.repo,
			"default_branch": "main", "owner": map[string]any{"login": "lumen"},
		}
		if f.kind == GitHub {
			doc["license"] = map[string]any{"spdx_id": "MIT"}
			w.Header().Set("X-RateLimit-Remaining", "41")
			w.Header().Set("X-RateLimit-Reset", "2000000000")
		} else {
			doc["licenses"] = []string{"MIT"}
		}
		reply(w, doc)
	case rest == "/releases/latest":
		if f.none {
			http.NotFound(w, r)
			return
		}
		if conditional(w, r, `"release-77"`) {
			return
		}
		assets := []map[string]any{}
		if !f.bare {
			for _, name := range []string{"bus.zip", "notes.txt"} {
				assets = append(assets, map[string]any{
					"id": len(assets) + 1, "name": name, "size": len(fakeAssets[name]),
					"url": api + "/releases/assets/" + name, "browser_download_url": f.server.URL + "/download/" + name,
				})
			}
		}
		reply(w, map[string]any{
			"id": 77, "tag_name": "v1.4.2", "name": "Faster belts", "body": "- red belts\n- fixes", "html_url": f.server.URL + "/" + f.repo + "/releases/v1.4.2",
			"published_at": "2026-12-01T10:00:00Z", "zipball_url": api + "/zipball/v1.4.2", "assets": assets,
		})
	case strings.HasPrefix(rest, "/releases/assets/"):
		// GitHub sends the file itself only when asked for bytes, and
		// from another place.
		if r.Header.Get("Accept") != "application/octet-stream" {
			http.Error(w, "json wanted?", http.StatusUnsupportedMediaType)
			return
		}
		http.Redirect(w, r, "/download/"+strings.TrimPrefix(rest, "/releases/assets/"), http.StatusFound)
	case rest == "/zipball/v1.4.2":
		http.Redirect(w, r, "/download/source.zip", http.StatusFound)
	case rest == "/commits":
		q := r.URL.Query()
		if q.Get(limitParam) != "1" || (q.Get("sha") != "" && q.Get("sha") != "main") {
			reply(w, []any{})
			return
		}
		files, folders := under(q.Get("path"))
		if _, isFile := fakeFiles[q.Get("path")]; !isFile && len(files)+len(folders) == 0 {
			reply(w, []any{})
			return
		}
		if conditional(w, r, `"commit-`+q.Get("path")+`"`) {
			return
		}
		reply(w, []any{map[string]any{"sha": fakeCommit, "commit": map[string]any{"message": "Add b\n\nMore belts."}}})
	case rest == "/contents" || strings.HasPrefix(rest, "/contents/"):
		folder, _ := url.PathUnescape(strings.TrimPrefix(strings.TrimPrefix(rest, "/contents"), "/"))
		if r.URL.Query().Get("ref") != fakeCommit {
			http.NotFound(w, r)
			return
		}
		if content, ok := fakeFiles[folder]; ok {
			if r.Header.Get("Accept") == "application/vnd.github.raw+json" {
				_, _ = io.WriteString(w, content)
				return
			}
			reply(w, hubEntry(folder, "file"))
			return
		}
		files, folders := under(folder)
		list := []any{}
		for _, name := range folders {
			list = append(list, hubEntry(joinPath(folder, name), "dir"))
		}
		for _, name := range files {
			list = append(list, hubEntry(joinPath(folder, name), "file"))
		}
		reply(w, list)
	case strings.HasPrefix(rest, "/raw/"):
		file, _ := url.PathUnescape(strings.TrimPrefix(rest, "/raw/"))
		content, ok := fakeFiles[file]
		if !ok || r.URL.Query().Get("ref") != fakeCommit {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, content)
	default:
		http.NotFound(w, r)
	}
}

func hubEntry(path, kind string) map[string]any {
	name := path[strings.LastIndex(path, "/")+1:]
	return map[string]any{"name": name, "path": path, "sha": "sha-" + name, "size": len(fakeFiles[path]), "type": kind}
}

func (f *fake) serveLab(w http.ResponseWriter, r *http.Request, path string) {
	base := "/projects/" + url.PathEscape(f.repo)
	rest := strings.TrimPrefix(path, base)
	if rest == path {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	switch {
	case rest == "":
		w.Header().Set("RateLimit-Remaining", "41")
		w.Header().Set("RateLimit-Reset", "2000000000")
		reply(w, map[string]any{
			"name": "factorio-bus", "description": "A main bus.", "web_url": f.server.URL + "/" + f.repo, "default_branch": "main",
			"namespace": map[string]any{"full_path": "lumen/tools"}, "license": map[string]any{"key": "mit"},
		})
	case rest == "/releases/permalink/latest":
		if f.none {
			http.NotFound(w, r)
			return
		}
		if conditional(w, r, `"release-77"`) {
			return
		}
		links := []map[string]any{}
		if !f.bare {
			links = append(links,
				map[string]any{"name": "The bus", "url": f.server.URL + "/download/bus.zip", "direct_asset_url": f.server.URL + "/download/bus.zip"},
				map[string]any{"name": "notes.txt", "url": f.server.URL + "/download/notes.txt"})
		}
		reply(w, map[string]any{
			"tag_name": "v1.4.2", "name": "Faster belts", "description": "- red belts\n- fixes", "released_at": "2026-12-01T10:00:00Z",
			"_links": map[string]any{"self": f.server.URL + "/" + f.repo + "/-/releases/v1.4.2"},
			"assets": map[string]any{
				"sources": []map[string]any{{"format": "zip", "url": f.server.URL + "/download/source.zip"}, {"format": "tar", "url": f.server.URL + "/download/source.tar"}},
				"links":   links,
			},
		})
	case rest == "/repository/commits":
		if q.Get("per_page") != "1" || (q.Get("ref_name") != "" && q.Get("ref_name") != "main") {
			reply(w, []any{})
			return
		}
		files, folders := under(q.Get("path"))
		if _, isFile := fakeFiles[q.Get("path")]; !isFile && len(files)+len(folders) == 0 {
			reply(w, []any{})
			return
		}
		if conditional(w, r, `"commit-`+q.Get("path")+`"`) {
			return
		}
		reply(w, []any{map[string]any{"id": fakeCommit, "title": "Add b", "message": "Add b\n\nMore belts."}})
	case rest == "/repository/tree":
		if q.Get("ref") != fakeCommit {
			http.NotFound(w, r)
			return
		}
		files, folders := under(q.Get("path"))
		list := []any{}
		for _, name := range folders {
			list = append(list, map[string]any{"id": "sha-" + name, "name": name, "type": "tree", "path": joinPath(q.Get("path"), name)})
		}
		for _, name := range files {
			list = append(list, map[string]any{"id": "sha-" + name, "name": name, "type": "blob", "path": joinPath(q.Get("path"), name)})
		}
		if q.Get("path") == "crowded" {
			w.Header().Set("X-Next-Page", "2")
			list = append(list, map[string]any{"id": "x", "name": "x.txt", "type": "blob", "path": "crowded/x.txt"})
		}
		reply(w, list)
	case strings.HasPrefix(rest, "/repository/files/"):
		name := strings.TrimPrefix(rest, "/repository/files/")
		raw := strings.HasSuffix(name, "/raw")
		file, _ := url.PathUnescape(strings.TrimSuffix(name, "/raw"))
		content, ok := fakeFiles[file]
		if !ok || q.Get("ref") != fakeCommit {
			http.NotFound(w, r)
			return
		}
		if raw {
			_, _ = io.WriteString(w, content)
			return
		}
		reply(w, map[string]any{"file_name": file[strings.LastIndex(file, "/")+1:], "size": len(content), "blob_id": "sha-" + file})
	default:
		http.NotFound(w, r)
	}
}

// download serves the files that live outside the API.
func (f *fake) download(w http.ResponseWriter, r *http.Request) bool {
	name := strings.TrimPrefix(r.URL.Path, "/download/")
	if name == r.URL.Path {
		return false
	}
	switch content, ok := fakeAssets[name]; {
	case ok:
		_, _ = io.WriteString(w, content)
	case name == "source.zip":
		// No Content-Length, like an archive packed on the fly.
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, "SOURCES")
	default:
		http.NotFound(w, r)
	}
	return true
}

// read fetches a file through the host and returns what came.
func read(t *testing.T, host Host, file File) (string, int64) {
	t.Helper()
	body, size, err := host.Open(ctx, file)
	if err != nil {
		t.Fatalf("open %s: %v", file.Name, err)
	}
	defer body.Close()
	data, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(data), size
}

func names(files []File) string {
	out := make([]string, len(files))
	for i, file := range files {
		out[i] = file.Name
	}
	return strings.Join(out, ",")
}

func eachKind(t *testing.T, test func(t *testing.T, f *fake)) {
	t.Helper()
	for _, kind := range Kinds {
		t.Run(string(kind), func(t *testing.T) { test(t, newFake(t, kind)) })
	}
}

func TestInfo(t *testing.T) {
	eachKind(t, func(t *testing.T, f *fake) {
		info, err := f.host(t, "").Info(ctx, f.repo)
		if err != nil {
			t.Fatal(err)
		}
		owner := "lumen"
		if f.kind == GitLab {
			owner = "lumen/tools"
		}
		if info.Name != "factorio-bus" || info.Owner != owner || info.Description != "A main bus." || info.DefaultBranch != "main" ||
			!strings.EqualFold(info.License, "MIT") || info.URL != f.server.URL+"/"+f.repo {
			t.Errorf("info = %+v", info)
		}
		if _, err := f.host(t, "").Info(ctx, "lumen/nothing"); !errors.Is(err, ErrNotFound) {
			t.Errorf("missing repository: %v, want ErrNotFound", err)
		}
	})
}

func TestLatestRelease(t *testing.T) {
	eachKind(t, func(t *testing.T, f *fake) {
		host := f.host(t, "")
		release, etag, err := host.LatestRelease(ctx, f.repo, "")
		if err != nil {
			t.Fatal(err)
		}
		wantID := "77"
		if f.kind == GitLab {
			wantID = "v1.4.2"
		}
		if release.ID != wantID || release.Tag != "v1.4.2" || release.Title != "Faster belts" || release.Notes != "- red belts\n- fixes" ||
			!release.PublishedAt.Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)) || !strings.Contains(release.URL, "v1.4.2") {
			t.Errorf("release = %+v", release)
		}
		if got := names(release.Files); got != "bus.zip,notes.txt" {
			t.Fatalf("files = %q", got)
		}
		for _, file := range release.Files {
			content, size := read(t, host, file)
			if content != fakeAssets[file.Name] || size != int64(len(content)) {
				t.Errorf("%s: %q (%d bytes announced)", file.Name, content, size)
			}
			// GitLab does not know the size of what a link points to.
			if want := int64(len(content)); f.kind != GitLab && file.Size != want {
				t.Errorf("%s: size %d, want %d", file.Name, file.Size, want)
			}
		}
		// Asked again with the ETag, the host has nothing new to say.
		if etag == "" {
			t.Fatal("no ETag came with the release")
		}
		if _, _, err := host.LatestRelease(ctx, f.repo, etag); !errors.Is(err, ErrNotModified) {
			t.Errorf("with the ETag: %v, want ErrNotModified", err)
		}
		if _, _, err := host.LatestRelease(ctx, f.repo, `"older"`); err != nil {
			t.Errorf("with an outdated ETag: %v", err)
		}
	})
}

func TestAReleaseWithoutFilesBringsItsSources(t *testing.T) {
	eachKind(t, func(t *testing.T, f *fake) {
		f.set(func(f *fake) { f.bare = true })
		host := f.host(t, "")
		release, _, err := host.LatestRelease(ctx, f.repo, "")
		if err != nil {
			t.Fatal(err)
		}
		if got := names(release.Files); got != "factorio-bus-v1.4.2.zip" || release.Files[0].Size != -1 {
			t.Fatalf("files = %q (size %d), want the source archive of unknown size", got, release.Files[0].Size)
		}
		if content, size := read(t, host, release.Files[0]); content != "SOURCES" || size != -1 {
			t.Errorf("archive = %q (%d bytes announced)", content, size)
		}
	})
}

func TestNoRelease(t *testing.T) {
	eachKind(t, func(t *testing.T, f *fake) {
		f.set(func(f *fake) { f.none = true })
		_, _, err := f.host(t, "").LatestRelease(ctx, f.repo, "")
		if !errors.Is(err, ErrNoRelease) || Temporary(err) {
			t.Errorf("error = %v (temporary %v), want ErrNoRelease for good", err, Temporary(err))
		}
	})
}

func TestFilesOfAFolder(t *testing.T) {
	eachKind(t, func(t *testing.T, f *fake) {
		host := f.host(t, "")
		for _, ref := range []string{"", "main"} {
			snap, etag, err := host.Files(ctx, f.repo, ref, "blueprints", "")
			if err != nil {
				t.Fatalf("branch %q: %v", ref, err)
			}
			if snap.Commit != fakeCommit || snap.Message != "Add b\n\nMore belts." {
				t.Errorf("snapshot = %+v", snap)
			}
			if len(snap.Files) != 2 {
				t.Fatalf("files = %q, want the two files directly in the folder", names(snap.Files))
			}
			for _, file := range snap.Files {
				want := fakeFiles["blueprints/"+file.Name]
				if content, _ := read(t, host, file); content != want || file.SHA != "sha-"+file.Name {
					t.Errorf("%s: content %q, sha %q", file.Name, content, file.SHA)
				}
			}
			if _, _, err := host.Files(ctx, f.repo, ref, "blueprints", etag); etag == "" || !errors.Is(err, ErrNotModified) {
				t.Errorf("with the ETag %q: %v, want ErrNotModified", etag, err)
			}
		}
		// The root folder holds one file and a folder.
		snap, _, err := host.Files(ctx, f.repo, "", "", "")
		if err != nil || names(snap.Files) != "README.md" {
			t.Errorf("root = %q (%v)", names(snap.Files), err)
		}
	})
}

func TestFilesOfAFilePath(t *testing.T) {
	eachKind(t, func(t *testing.T, f *fake) {
		host := f.host(t, "")
		snap, _, err := host.Files(ctx, f.repo, "main", "blueprints/a.txt", "")
		if err != nil {
			t.Fatal(err)
		}
		if names(snap.Files) != "a.txt" || snap.Files[0].Size != 5 {
			t.Fatalf("files = %+v", snap.Files)
		}
		if content, _ := read(t, host, snap.Files[0]); content != "alpha" {
			t.Errorf("content = %q", content)
		}
		for _, missing := range []struct{ ref, path string }{{"main", "nowhere"}, {"other", "blueprints"}} {
			if _, _, err := host.Files(ctx, f.repo, missing.ref, missing.path, ""); !errors.Is(err, ErrNotFound) {
				t.Errorf("%s on %s: %v, want ErrNotFound", missing.path, missing.ref, err)
			}
		}
	})
}

func TestTheTokenOpensPrivateRepositoriesAndStaysOnTheHost(t *testing.T) {
	eachKind(t, func(t *testing.T, f *fake) {
		f.set(func(f *fake) { f.private = true })
		if _, err := f.host(t, "").Info(ctx, f.repo); !errors.Is(err, ErrNotFound) {
			t.Errorf("without a token: %v, want ErrNotFound", err)
		}
		if _, err := f.host(t, "wrong").Info(ctx, f.repo); !errors.Is(err, ErrNotFound) {
			t.Errorf("with a wrong token: %v, want ErrNotFound", err)
		}
		host := f.host(t, "  "+fakeToken+"\n")
		if _, err := host.Info(ctx, f.repo); err != nil {
			t.Fatalf("with the token: %v", err)
		}
		release, _, err := host.LatestRelease(ctx, f.repo, "")
		if err != nil {
			t.Fatal(err)
		}
		// Another machine a file lives on never sees the token: neither
		// when the host names it directly, nor when the host sends us on.
		var elsewhere []string
		other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			elsewhere = append(elsewhere, r.Header.Get("Authorization"))
			_, _ = io.WriteString(w, "from elsewhere")
		}))
		defer other.Close()
		foreign := strings.Replace(other.URL, "127.0.0.1", "localhost", 1)
		direct := release.Files[0]
		direct.location = foreign + "/file"
		// The test addresses another name on this machine, which the
		// guard refuses; the plain client shows what a request carries.
		plain, err := New(Options{Kind: f.kind, BaseURL: f.server.URL, Token: fakeToken, UserAgent: "FlowShelf-test", Client: &http.Client{}})
		if err != nil {
			t.Fatal(err)
		}
		if content, _ := read(t, plain, direct); content != "from elsewhere" {
			t.Errorf("content = %q", content)
		}
		hop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, foreign+"/moved", http.StatusFound)
		}))
		defer hop.Close()
		sentOn := release.Files[0]
		sentOn.location = hop.URL + "/file"
		if content, _ := read(t, plain, sentOn); content != "from elsewhere" {
			t.Errorf("content after being sent on = %q", content)
		}
		if len(elsewhere) != 2 || elsewhere[0] != "" || elsewhere[1] != "" {
			t.Errorf("the other machine saw Authorization %q, want none", elsewhere)
		}
	})
}

func TestRateLimits(t *testing.T) {
	eachKind(t, func(t *testing.T, f *fake) {
		host := f.host(t, "")
		reset := time.Now().Add(20 * time.Minute).Truncate(time.Second)
		cases := []struct {
			name    string
			status  int
			headers map[string]string
			until   time.Time
		}{
			{"GitHub style", http.StatusForbidden, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": strconv.FormatInt(reset.Unix(), 10)}, reset},
			{"GitLab style", http.StatusTooManyRequests, map[string]string{"RateLimit-Remaining": "0", "RateLimit-Reset": strconv.FormatInt(reset.Unix(), 10)}, reset},
			{"asked to wait", http.StatusTooManyRequests, map[string]string{"Retry-After": "90"}, time.Now().Add(90 * time.Second)},
			{"no hint", http.StatusTooManyRequests, nil, time.Now().Add(time.Minute)},
		}
		for _, tc := range cases {
			f.set(func(f *fake) { f.status, f.headers = tc.status, tc.headers })
			_, err := host.Info(ctx, f.repo)
			var limit *RateLimitError
			if !errors.As(err, &limit) || !Temporary(err) {
				t.Errorf("%s: %v, want a temporary RateLimitError", tc.name, err)
				continue
			}
			if diff := limit.Until.Sub(tc.until); diff < -5*time.Second || diff > 5*time.Second {
				t.Errorf("%s: until %v, want about %v", tc.name, limit.Until, tc.until)
			}
		}
		// A plain refusal is not a rate limit.
		f.set(func(f *fake) { f.status, f.headers = http.StatusForbidden, nil })
		if _, err := host.Info(ctx, f.repo); !errors.Is(err, ErrForbidden) || Temporary(err) {
			t.Errorf("403 without limit headers: %v", err)
		}
		// What the host says about its budget is kept.
		f.set(func(f *fake) { f.status, f.headers = 0, nil })
		host = f.host(t, "")
		if host.Budget().Known {
			t.Error("a budget is known before the first answer")
		}
		if _, err := host.Info(ctx, f.repo); err != nil {
			t.Fatal(err)
		}
		budget := host.Budget()
		if f.kind == Gitea {
			if budget.Known {
				t.Errorf("budget = %+v, the host said nothing", budget)
			}
		} else if !budget.Known || budget.Remaining != 41 || budget.Reset.Unix() != 2000000000 {
			t.Errorf("budget = %+v, want 41 left until 2000000000", budget)
		}
	})
}

func TestOtherAnswers(t *testing.T) {
	eachKind(t, func(t *testing.T, f *fake) {
		host := f.host(t, fakeToken)
		cases := []struct {
			status    int
			want      error
			temporary bool
		}{
			{http.StatusUnauthorized, ErrUnauthorized, false},
			{http.StatusNotFound, ErrNotFound, false},
			{http.StatusGone, ErrNotFound, false},
			{http.StatusInternalServerError, nil, true},
			{http.StatusBadGateway, nil, true},
			{http.StatusTeapot, nil, false},
		}
		for _, tc := range cases {
			f.set(func(f *fake) { f.status = tc.status })
			_, err := host.Info(ctx, f.repo)
			var status *StatusError
			switch {
			case tc.want != nil && !errors.Is(err, tc.want):
				t.Errorf("%d: %v, want %v", tc.status, err, tc.want)
			case tc.want == nil && (!errors.As(err, &status) || status.Status != tc.status):
				t.Errorf("%d: %v, want a StatusError", tc.status, err)
			}
			if Temporary(err) != tc.temporary {
				t.Errorf("%d: temporary = %v, want %v", tc.status, Temporary(err), tc.temporary)
			}
			if strings.Contains(fmt.Sprint(err), fakeToken) {
				t.Errorf("%d: the error names the token: %v", tc.status, err)
			}
		}
		// A host that is not there at all is worth another try later.
		f.server.Close()
		if _, err := host.Info(ctx, f.repo); err == nil || !Temporary(err) || strings.Contains(err.Error(), fakeToken) {
			t.Errorf("unreachable host: %v", err)
		}
	})
}

func TestTooManyFiles(t *testing.T) {
	f := newFake(t, GitLab)
	fakeFiles["crowded/one.txt"] = "1"
	defer delete(fakeFiles, "crowded/one.txt")
	if _, _, err := f.host(t, "").Files(ctx, f.repo, "", "crowded", ""); !errors.Is(err, ErrTooManyFiles) {
		t.Errorf("a folder that takes more than one answer: %v, want ErrTooManyFiles", err)
	}
}

// The guard keeps requests away from the network this server sits in,
// except for the host an admin named.
func TestTheGuardRefusesLocalAddressesOtherThanTheHost(t *testing.T) {
	f := newFake(t, Gitea)
	host := f.host(t, "") // guarded: no client given
	release, _, err := host.LatestRelease(ctx, f.repo, "")
	if err != nil {
		t.Fatalf("the host itself must be reachable: %v", err)
	}
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a request reached the inside: %s", r.URL)
	}))
	defer inside.Close()
	port := inside.URL[strings.LastIndex(inside.URL, ":"):]
	for _, address := range []string{
		"http://localhost" + port + "/secret", "http://[::1]" + port + "/secret", "http://127.0.0.2" + port + "/secret",
		"file:///etc/passwd", "gopher://localhost/",
	} {
		file := release.Files[0]
		file.location = address
		if _, _, err := host.Open(ctx, file); !errors.Is(err, ErrRefused) || Temporary(err) {
			t.Errorf("%s: %v, want ErrRefused for good", address, err)
		}
	}
	// Being sent there by the host does not help either.
	hop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://localhost"+port+"/secret", http.StatusFound)
	}))
	defer hop.Close()
	file := release.Files[0]
	file.location = strings.Replace(hop.URL, "127.0.0.1", "localhost", 1) + "/x"
	if _, _, err := host.Open(ctx, file); !errors.Is(err, ErrRefused) {
		t.Errorf("sent on to the inside: %v, want ErrRefused", err)
	}
}

func TestPublicAddresses(t *testing.T) {
	for address, want := range map[string]bool{
		"140.82.121.3": true, "2606:50c0:8000::154": true, "1.1.1.1": true,
		"127.0.0.1": false, "::1": false, "10.0.0.5": false, "172.16.3.4": false, "192.168.1.1": false, "169.254.169.254": false,
		"100.64.0.1": false, "fe80::1": false, "fd00::1": false, "0.0.0.0": false, "::": false, "224.0.0.1": false,
		"::ffff:10.0.0.5": false, "::ffff:1.1.1.1": true,
	} {
		if got := public(netip.MustParseAddr(address)); got != want {
			t.Errorf("public(%s) = %v, want %v", address, got, want)
		}
	}
}

func TestCleanRepo(t *testing.T) {
	cases := []struct {
		kind        Kind
		base, typed string
		want        string
	}{
		{GitHub, "https://github.com", "lumen/factorio-bus", "lumen/factorio-bus"},
		{GitHub, "https://github.com", "  /lumen/factorio-bus.git/ ", "lumen/factorio-bus"},
		{GitHub, "https://github.com", "https://github.com/lumen/factorio-bus", "lumen/factorio-bus"},
		{GitHub, "https://github.com", "https://GitHub.com/lumen/factorio-bus/releases/tag/v1", "lumen/factorio-bus"},
		{Gitea, "https://codeberg.org", "https://codeberg.org/lumen/bus.git", "lumen/bus"},
		{Gitea, "https://git.example.org/forge", "https://git.example.org/forge/lumen/bus", "lumen/bus"},
		{GitLab, "https://gitlab.com", "lumen/tools/factorio-bus", "lumen/tools/factorio-bus"},
		{GitLab, "https://gitlab.com", "https://gitlab.com/lumen/tools/factorio-bus/-/releases", "lumen/tools/factorio-bus"},
		// Not a repository.
		{GitHub, "https://github.com", "", ""},
		{GitHub, "https://github.com", "lumen", ""},
		{GitHub, "https://github.com", "lumen/tools/factorio-bus", ""},
		{GitHub, "https://github.com", "lumen/..", ""},
		{GitHub, "https://github.com", "lumen/bus?x=1", ""},
		{GitHub, "https://github.com", "lumen/b us", ""},
		{GitHub, "https://github.com", "../../etc/passwd", ""},
		// The address of another host than the one selected.
		{GitHub, "https://github.com", "https://evil.example/lumen/bus", ""},
		{GitHub, "https://github.com", "https://github.com.evil.example/lumen/bus", ""},
		{GitLab, "https://gitlab.com", "a/b/c/d/e/f/g/h/i/j/k", ""},
	}
	for _, tc := range cases {
		got, err := CleanRepo(tc.kind, tc.base, tc.typed)
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("CleanRepo(%s, %q) = %q, %v; want %q", tc.kind, tc.typed, got, err, tc.want)
		}
	}
}

func TestCleanPathAndRef(t *testing.T) {
	for typed, want := range map[string]string{
		"": "", " / ": "", "blueprints": "blueprints", "/blueprints/v2/": "blueprints/v2", "docs/My file (1).txt": "docs/My file (1).txt",
	} {
		if got, err := CleanPath(typed); err != nil || got != want {
			t.Errorf("CleanPath(%q) = %q, %v; want %q", typed, got, err, want)
		}
	}
	for _, typed := range []string{"..", "a/../b", "a//b", "./a", "a\\b", "a\x00b", "a\nb", strings.Repeat("a/", 250)} {
		if got, err := CleanPath(typed); err == nil {
			t.Errorf("CleanPath(%q) = %q, want an error", typed, got)
		}
	}
	for typed, want := range map[string]string{"": "", " main ": "main", "release/1.x": "release/1.x", "v1.4.2": "v1.4.2"} {
		if got, err := CleanRef(typed); err != nil || got != want {
			t.Errorf("CleanRef(%q) = %q, %v; want %q", typed, got, err, want)
		}
	}
	for _, typed := range []string{"a..b", "-rf", "/main", "main/", "ma in", "main?x", "main~1", strings.Repeat("a", 201)} {
		if got, err := CleanRef(typed); err == nil {
			t.Errorf("CleanRef(%q) = %q, want an error", typed, got)
		}
	}
}

func TestCleanBaseURLAndKinds(t *testing.T) {
	for typed, want := range map[string]string{
		"https://codeberg.org": "https://codeberg.org", " https://git.example.org/forge/ ": "https://git.example.org/forge",
		"http://forgejo.lan:3000": "http://forgejo.lan:3000",
	} {
		if got, err := CleanBaseURL(typed); err != nil || got != want {
			t.Errorf("CleanBaseURL(%q) = %q, %v; want %q", typed, got, err, want)
		}
	}
	for _, typed := range []string{"", "codeberg.org", "ftp://codeberg.org", "https://user:pw@codeberg.org", "https://codeberg.org/?x=1", "https://codeberg.org/#x", "https://"} {
		if got, err := CleanBaseURL(typed); err == nil {
			t.Errorf("CleanBaseURL(%q) = %q, want an error", typed, got)
		}
	}
	if _, err := New(Options{Kind: "svn", BaseURL: "https://example.org"}); err == nil {
		t.Error("an unknown kind of host was accepted")
	}
	if _, err := New(Options{Kind: GitHub, BaseURL: "nonsense"}); err == nil {
		t.Error("a host without an address was accepted")
	}
	for _, kind := range Kinds {
		if !kind.Valid() || kind.Label() == string(kind) {
			t.Errorf("kind %q: valid %v, label %q", kind, kind.Valid(), kind.Label())
		}
	}
	if Kind("svn").Valid() {
		t.Error("svn counts as a kind")
	}
}

// github.com is the one host whose API lives under another name.
func TestGitHubDotComUsesItsAPIHost(t *testing.T) {
	host, err := New(Options{Kind: GitHub, BaseURL: "https://github.com", Token: "t"})
	if err != nil {
		t.Fatal(err)
	}
	g := host.(*github)
	if g.api != "https://api.github.com" || g.host != "api.github.com" || g.authorization != "Bearer t" {
		t.Errorf("api %q, token host %q, authorization %q", g.api, g.host, g.authorization)
	}
	enterprise, _ := New(Options{Kind: GitHub, BaseURL: "https://git.corp.example"})
	if got := enterprise.(*github).api; got != "https://git.corp.example/api/v3" {
		t.Errorf("enterprise api = %q", got)
	}
}
