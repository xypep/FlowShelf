package reposync

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/repohost"
	"github.com/xypep/flowshelf/internal/storage"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/testutil"
	"github.com/xypep/flowshelf/internal/uploads"
	"github.com/xypep/flowshelf/internal/validation"
)

var ctx = context.Background()

// maxFile is the size limit of the test instance.
const maxFile = 1 << 20

// testSecret is the secret key of the test instance.
const testSecret = "0123456789abcdef0123456789abcdef-test"

// fakeHost answers for a repository host.
type fakeHost struct {
	info    repohost.Info
	infoErr error
	// silent makes the host never answer the question for the repository.
	silent bool

	release     repohost.Release
	releaseETag string
	releaseErr  error

	snapshot  repohost.Snapshot
	filesETag string
	filesErr  error

	// content is what Open sends per file name; broken files end with an
	// error after the first bytes.
	content map[string]string
	broken  map[string]bool
	openErr error
	// sizeless makes Open not say the size either.
	sizeless bool

	// budget is what the host says about its request limit.
	budget repohost.Budget

	// whileOpen runs at the start of every download.
	whileOpen func()

	// calls lists what was asked, in order.
	calls []string
	// during runs inside LatestRelease and Files, as if something happened
	// while the host was answering.
	during func()
}

func (h *fakeHost) Info(ctx context.Context, _ string) (repohost.Info, error) {
	h.calls = append(h.calls, "info")
	if h.silent {
		<-ctx.Done()
		return repohost.Info{}, ctx.Err()
	}
	return h.info, h.infoErr
}

func (h *fakeHost) LatestRelease(_ context.Context, repo, etag string) (repohost.Release, string, error) {
	h.calls = append(h.calls, "release "+repo+" etag="+etag)
	if h.during != nil {
		h.during()
	}
	switch {
	case h.releaseErr != nil:
		return repohost.Release{}, "", h.releaseErr
	case etag != "" && etag == h.releaseETag:
		return repohost.Release{}, "", repohost.ErrNotModified
	}
	return h.release, h.releaseETag, nil
}

func (h *fakeHost) Files(_ context.Context, repo, ref, path, etag string) (repohost.Snapshot, string, error) {
	h.calls = append(h.calls, fmt.Sprintf("files %s ref=%s path=%s etag=%s", repo, ref, path, etag))
	if h.during != nil {
		h.during()
	}
	switch {
	case h.filesErr != nil:
		return repohost.Snapshot{}, "", h.filesErr
	case etag != "" && etag == h.filesETag:
		return repohost.Snapshot{}, "", repohost.ErrNotModified
	}
	return h.snapshot, h.filesETag, nil
}

// brokenReader sends a few bytes and then fails.
type brokenReader struct{ sent bool }

func (r *brokenReader) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		return copy(p, "abc"), nil
	}
	return 0, errors.New("connection reset")
}

func (h *fakeHost) Open(_ context.Context, file repohost.File) (io.ReadCloser, int64, error) {
	h.calls = append(h.calls, "open "+file.Name)
	if h.whileOpen != nil {
		h.whileOpen()
	}
	if h.openErr != nil {
		return nil, 0, h.openErr
	}
	if h.broken[file.Name] {
		return io.NopCloser(&brokenReader{}), file.Size, nil
	}
	body, ok := h.content[file.Name]
	if !ok {
		return nil, 0, repohost.ErrNotFound
	}
	size := int64(len(body))
	if h.sizeless {
		size = -1
	}
	return io.NopCloser(strings.NewReader(body)), size, nil
}

func (h *fakeHost) Budget() repohost.Budget { return h.budget }

// opened lists the files that were downloaded since the last call.
func (h *fakeHost) opened() []string {
	var names []string
	for _, call := range h.calls {
		if name, ok := strings.CutPrefix(call, "open "); ok {
			names = append(names, name)
		}
	}
	h.calls = nil
	return names
}

// files turns name, content pairs into files the host can send.
func (h *fakeHost) files(pairs ...string) []repohost.File {
	if h.content == nil {
		h.content = map[string]string{}
	}
	var files []repohost.File
	for i := 0; i < len(pairs); i += 2 {
		name, body := pairs[i], pairs[i+1]
		h.content[name] = body
		files = append(files, repohost.File{Name: name, Size: int64(len(body)), SHA: "sha-" + body})
	}
	return files
}

type fixture struct {
	t       *testing.T
	cats    *categories.Service
	entries *entries.Service
	uploads *uploads.Service
	files   *storage.Store
	dataDir string
	svc     *Service
	host    *fakeHost
	clock   time.Time
	// asked lists the hosts that were opened, as "name:token".
	asked []string
	// hosts answer for sources other than GitHub, by name.
	hosts map[string]*fakeHost

	vera, ulli, olga, mona, root authz.Subject
	games                        int64
	entry                        int64
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	conn := testutil.NewDB(t)
	f := &fixture{t: t, cats: categories.NewService(conn), entries: entries.NewService(conn), dataDir: t.TempDir(),
		host: &fakeHost{}, clock: time.Unix(1_800_000_000, 0)}
	f.files = storage.New(f.dataDir, conn)
	f.uploads = uploads.NewService(conn, f.files, maxFile)
	f.entries.LimitFiles(f.uploads.RulesIn)
	f.svc = NewService(conn, f.entries, f.uploads, f.files, Options{UserAgent: "FlowShelf-test", Secret: []byte(testSecret), Enabled: true})
	f.svc.now = func() time.Time { return f.clock }
	f.svc.UseHosts(func(source Source, token string) (repohost.Host, error) {
		f.asked = append(f.asked, source.Name+":"+token)
		if host, ok := f.hosts[source.Name]; ok {
			return host, nil
		}
		return f.host, nil
	})
	f.vera = f.user("vera", store.RoleViewer, authz.Viewer)
	f.ulli = f.user("ulli", store.RoleUploader, authz.Uploader)
	f.olga = f.user("olga", store.RoleUploader, authz.Uploader)
	f.mona = f.user("mona", store.RoleModerator, authz.Moderator)
	f.root = f.user("root", store.RoleAdmin, authz.Admin)
	category, err := f.cats.Create(ctx, categories.Params{Name: "Games", Visibility: store.CategoryInherit})
	if err != nil {
		t.Fatal(err)
	}
	f.games = category.ID
	f.entry = f.draft(f.ulli, "Factorio bus")
	return f
}

func (f *fixture) user(name, role string, level authz.Level) authz.Subject {
	f.t.Helper()
	res, err := f.svc.db.Exec(`INSERT INTO users (username, password_hash, status, role, created_at, updated_at)
		VALUES (?, 'x', 'active', ?, 1, 1)`, name, role)
	if err != nil {
		f.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return authz.Subject{UserID: id, RoleKey: role, Level: level}
}

func (f *fixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.svc.db.Exec(query, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) count(query string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.svc.db.QueryRow(query, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// draft creates an entry without files.
func (f *fixture) draft(owner authz.Subject, title string) int64 {
	f.t.Helper()
	id, err := f.entries.Create(ctx, owner, entries.Input{CategoryID: f.games, Title: title, Visibility: store.EntryPublic})
	if err != nil {
		f.t.Fatalf("create entry: %v", err)
	}
	return id
}

func releases() Config {
	return Config{SourceID: 1, Repo: "lumen/factorio-bus", Mode: Releases, Interval: DefaultInterval}
}

func folder() Config {
	return Config{SourceID: 1, Repo: "lumen/factorio-bus", Mode: Files, Path: "dist", Ref: "main", Interval: DefaultInterval}
}

// follow sets up the sync of the fixture's entry.
func (f *fixture) follow(c Config) {
	f.t.Helper()
	if _, err := f.svc.Configure(ctx, f.ulli, f.entry, c); err != nil {
		f.t.Fatalf("configure: %v", err)
	}
	f.host.calls = nil
}

// publish makes a release the latest one of the fake host. Its files are
// name, content pairs.
func (f *fixture) publish(id, tag, notes string, pairs ...string) {
	f.host.release = repohost.Release{ID: id, Tag: tag, Notes: notes, PublishedAt: f.clock.Add(-time.Hour), Files: f.host.files(pairs...)}
	f.host.releaseETag = `"release-` + id + fmt.Sprint(len(pairs)) + `"`
}

// commit makes a commit the newest one of the followed path.
func (f *fixture) commit(sha, message string, pairs ...string) {
	f.host.snapshot = repohost.Snapshot{Commit: sha, Message: message, Files: f.host.files(pairs...)}
	f.host.filesETag = `"commit-` + sha + `"`
}

func (f *fixture) run() Result {
	f.t.Helper()
	result, err := f.svc.Run(ctx, f.entry)
	if err != nil {
		f.t.Fatalf("run: %v", err)
	}
	return result
}

func (f *fixture) state() State {
	f.t.Helper()
	state, ok, err := f.svc.Of(ctx, f.entry)
	if err != nil || !ok {
		f.t.Fatalf("state: %v (configured: %v)", err, ok)
	}
	return state
}

// versions returns the versions of the entry as the owner sees them,
// newest first.
func (f *fixture) versions() []entries.Version {
	f.t.Helper()
	entry, err := f.entries.Get(ctx, f.ulli, f.entry)
	if err != nil {
		f.t.Fatal(err)
	}
	return entry.Versions
}

// describe renders versions as "label[name=content,...]".
func (f *fixture) describe() string {
	f.t.Helper()
	var parts []string
	for _, version := range f.versions() {
		var files []string
		for _, file := range version.Files {
			files = append(files, file.Name+"="+f.content(file.BlobHash))
		}
		parts = append(parts, version.Label+"["+strings.Join(files, ",")+"]")
	}
	return strings.Join(parts, " ")
}

func (f *fixture) content(hash string) string {
	f.t.Helper()
	file, err := f.files.Open(hash)
	if err != nil {
		f.t.Fatal(err)
	}
	defer file.Close()
	body, err := io.ReadAll(file)
	if err != nil {
		f.t.Fatal(err)
	}
	return string(body)
}

// tidy checks that a check left nothing lying around: no upload that is
// not part of a version and no temporary file.
func (f *fixture) tidy() {
	f.t.Helper()
	if n := f.count(`SELECT COUNT(*) FROM uploads`); n != 0 {
		f.t.Errorf("%d uploads were left behind", n)
	}
	dir, err := f.files.TempDir()
	if err != nil {
		f.t.Fatal(err)
	}
	left, err := os.ReadDir(dir)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, entry := range left {
		f.t.Errorf("temporary file %s was left behind", entry.Name())
	}
}

// rules sets the upload rules of the category.
func (f *fixture) rules(limit, types string) {
	f.t.Helper()
	tree, err := f.cats.Tree(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	p := tree.ByID(f.games).Params()
	p.UploadLimit, p.UploadTypes = limit, types
	if err := f.cats.Update(ctx, f.games, p); err != nil {
		f.t.Fatalf("set rules: %v", err)
	}
}

func problems(t *testing.T, err error) validation.Errors {
	t.Helper()
	var errs validation.Errors
	if !errors.As(err, &errs) {
		t.Fatalf("got %v, want validation errors", err)
	}
	return errs
}
