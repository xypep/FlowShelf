package web

import (
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/repohost"
	"github.com/xypep/flowshelf/internal/reposync"
	"github.com/xypep/flowshelf/internal/store"
)

// fakeRepoHost answers for a repository host in the tests of the web
// layer: one repository with one release.
type fakeRepoHost struct {
	mu sync.Mutex
	// info describes the repository; missing makes it unknown.
	info    repohost.Info
	missing bool
	// release is the latest release, files what its attachments hold.
	release repohost.Release
	files   map[string]string
	// asked counts the questions, tokens lists the tokens they came with.
	asked  int
	tokens []string
}

// useFakeRepoHost makes the server ask the fake instead of the network.
func useFakeRepoHost(t *testing.T, srv *Server) *fakeRepoHost {
	t.Helper()
	host := &fakeRepoHost{
		info: repohost.Info{
			Name: "factorio-bus", Owner: "lumen", Description: "A main bus that scales.", License: "MIT",
			URL: "https://github.com/lumen/factorio-bus", DefaultBranch: "main",
		},
		files: map[string]string{},
	}
	srv.sync.UseHosts(func(_ reposync.Source, token string) (repohost.Host, error) {
		host.mu.Lock()
		defer host.mu.Unlock()
		host.tokens = append(host.tokens, token)
		return host, nil
	})
	return host
}

// publish makes a release with one file the latest.
func (h *fakeRepoHost) publish(id, tag, notes, name, content string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.files[name] = content
	h.release = repohost.Release{
		ID: id, Tag: tag, Notes: notes, PublishedAt: time.Now().Add(-time.Hour),
		Files: []repohost.File{{Name: name, Size: int64(len(content))}},
	}
}

func (h *fakeRepoHost) Info(context.Context, string) (repohost.Info, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked++
	if h.missing {
		return repohost.Info{}, repohost.ErrNotFound
	}
	return h.info, nil
}

func (h *fakeRepoHost) LatestRelease(context.Context, string, string) (repohost.Release, string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked++
	if h.release.ID == "" {
		return repohost.Release{}, "", repohost.ErrNoRelease
	}
	return h.release, "", nil
}

func (h *fakeRepoHost) Files(context.Context, string, string, string, string) (repohost.Snapshot, string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked++
	return repohost.Snapshot{}, "", repohost.ErrNotFound
}

func (h *fakeRepoHost) Open(_ context.Context, file repohost.File) (io.ReadCloser, int64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	content, ok := h.files[file.Name]
	if !ok {
		return nil, 0, repohost.ErrNotFound
	}
	return io.NopCloser(strings.NewReader(content)), int64(len(content)), nil
}

func (h *fakeRepoHost) Budget() repohost.Budget { return repohost.Budget{} }

// follow sets up the sync of an entry as its owner would.
func follow(t *testing.T, srv *Server, owner string, entry int64) {
	t.Helper()
	_, err := srv.sync.Configure(context.Background(), subjectOf(t, srv, owner), entry, reposync.Config{
		SourceID: 1, Repo: "lumen/factorio-bus", Mode: reposync.Releases, Interval: reposync.DefaultInterval,
	})
	if err != nil {
		t.Fatalf("configure sync: %v", err)
	}
}

func syncStatus(t *testing.T, srv *Server, entry int64) reposync.Status {
	t.Helper()
	state, ok, err := srv.sync.Of(context.Background(), entry)
	if err != nil || !ok {
		t.Fatalf("sync of entry %d: %v (configured: %v)", entry, err, ok)
	}
	return state.Status
}

// The background work of the process checks what is due right after the
// start, reacts to a nudge, and is finished when RunBackground returns.
func TestBackgroundRunsDueChecks(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	host := useFakeRepoHost(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	entry := addEntry(t, srv, "ulli", games, "Factorio bus", store.EntryPublic, false)
	follow(t, srv, "ulli", entry)
	host.publish("101", "v1.4.2", "Fixes the balancer.", "bus.zip", "blueprint")

	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.RunBackground(ctx)
	}()
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	versions := func() int {
		var n int
		if err := srv.db.QueryRow(`SELECT COUNT(*) FROM entry_versions WHERE entry_id = ?`, entry).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	waitFor("the first check", func() bool { return syncStatus(t, srv, entry) == reposync.OK && versions() == 1 })

	// "Check now" on a new release: due at once, and the nudge makes the
	// scheduler look without waiting for its tick.
	host.publish("102", "v1.5.0", "More belts.", "bus.zip", "bigger blueprint")
	if err := srv.sync.CheckNow(ctx, subjectOf(t, srv, "ulli"), entry); err != nil {
		t.Fatal(err)
	}
	srv.nudgeSync()
	waitFor("the check after the nudge", func() bool { return versions() == 2 })

	stop()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the background work did not stop")
	}
}
