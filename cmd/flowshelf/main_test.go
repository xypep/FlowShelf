package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/datadir"
	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/storage"
	"github.com/xypep/flowshelf/internal/transfer"
	"github.com/xypep/flowshelf/migrations"
)

// syncBuffer is a bytes.Buffer safe for use from the server goroutine and the test.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestRunVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"-version"}, &out, &errOut); code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr: %s)", code, errOut.String())
	}
	if !strings.HasPrefix(out.String(), "flowshelf ") {
		t.Fatalf("unexpected output %q", out.String())
	}
}

func TestRunUnknownFlag(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"-nope"}, &out, &errOut); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
}

func TestRunUnknownCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"dance"}, &out, &errOut); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
}

func TestRunRejectsInvalidConfig(t *testing.T) {
	t.Setenv("FLOWSHELF_ACCESS_MODE", "bogus")
	var out, errOut bytes.Buffer
	if code := run(context.Background(), nil, &out, &errOut); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "access_mode") {
		t.Fatalf("stderr should explain the problem, got %q", errOut.String())
	}
}

// freeAddr returns a loopback address with a currently unused port.
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func waitForServer(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get("http://" + addr + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("server did not become healthy in time")
}

// Starts the real server, uses it, checks the healthcheck command against it
// and verifies a clean shutdown on context cancellation.
func TestServeHealthcheckAndShutdown(t *testing.T) {
	addr := freeAddr(t)
	t.Setenv("FLOWSHELF_DATA_DIR", t.TempDir())
	t.Setenv("FLOWSHELF_LISTEN_ADDR", addr)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var logs syncBuffer
	exit := make(chan int, 1)
	go func() { exit <- run(ctx, nil, io.Discard, &logs) }()

	waitForServer(t, addr)

	resp, err := http.Get("http://" + addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "FlowShelf") {
		t.Fatalf("GET / = %d, body %q", resp.StatusCode, body)
	}

	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"healthcheck"}, &out, &errOut); code != 0 {
		t.Fatalf("healthcheck exit = %d (stderr: %s)", code, errOut.String())
	}

	cancel()
	select {
	case code := <-exit:
		if code != 0 {
			t.Fatalf("server exit code = %d, logs:\n%s", code, logs.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatal("server did not shut down")
	}
	if os.Getenv("GOMEMLIMIT") == "" &&
		!strings.Contains(logs.String(), `msg="memory limit" bytes=83886080 source=memory_limit`) {
		t.Errorf("start log does not name the default memory limit:\n%s", logs.String())
	}
	if strings.Contains(logs.String(), "secret") {
		t.Errorf("logs must not mention secrets:\n%s", logs.String())
	}

	// With the server gone the healthcheck must fail.
	if code := run(context.Background(), []string{"healthcheck"}, &out, &errOut); code != 1 {
		t.Fatalf("healthcheck against stopped server: exit = %d, want 1", code)
	}
}

func TestApplyMemoryLimit(t *testing.T) {
	before := debug.SetMemoryLimit(-1)
	t.Cleanup(func() { debug.SetMemoryLimit(before) })
	noEnv := func(string) string { return "" }

	if limit, source := applyMemoryLimit(80<<20, noEnv); limit != 80<<20 || source != "memory_limit" {
		t.Errorf("configured: %d %q", limit, source)
	}
	if got := debug.SetMemoryLimit(-1); got != 80<<20 {
		t.Errorf("runtime limit = %d, want 80 MiB", got)
	}

	if limit, source := applyMemoryLimit(0, noEnv); limit != 0 || source != "off" {
		t.Errorf("off: %d %q", limit, source)
	}
	if got := debug.SetMemoryLimit(-1); got != noMemoryLimit {
		t.Errorf("runtime limit = %d, want none", got)
	}

	// GOMEMLIMIT is read by the runtime itself; the configured value must not
	// replace what is in effect.
	debug.SetMemoryLimit(50 << 20)
	withEnv := func(k string) string {
		if k == "GOMEMLIMIT" {
			return "50MiB"
		}
		return ""
	}
	if limit, source := applyMemoryLimit(80<<20, withEnv); limit != 50<<20 || source != "GOMEMLIMIT" {
		t.Errorf("env: %d %q", limit, source)
	}
	if got := debug.SetMemoryLimit(-1); got != 50<<20 {
		t.Errorf("runtime limit = %d, the configured value replaced GOMEMLIMIT", got)
	}
}

// restore fills a new data directory from an instance export and refuses a
// directory that has accounts.
func TestRestoreCommand(t *testing.T) {
	ctx := context.Background()
	// An instance with one account and one category, exported.
	source := t.TempDir()
	conn, err := db.Open(filepath.Join(source, db.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx, conn, migrations.FS); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`INSERT INTO users (username, password_hash, status, role, created_at, updated_at) VALUES ('root', 'x', 'active', 'admin', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`INSERT INTO categories (slug, name, path, created_at, updated_at) VALUES ('games', 'Games', 'games', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	snap, err := transfer.NewInstance(conn, storage.New(source, conn), migrations.FS).Prepare(ctx, authz.Subject{UserID: 1, Level: authz.Admin})
	if err != nil {
		t.Fatal(err)
	}
	export := filepath.Join(t.TempDir(), "export.zip")
	f, err := os.Create(export)
	if err != nil {
		t.Fatal(err)
	}
	if err := snap.WriteTo(ctx, f); err != nil {
		t.Fatal(err)
	}
	f.Close()
	snap.Close()
	conn.Close()

	t.Setenv("FLOWSHELF_DATA_DIR", t.TempDir())
	var out, errOut bytes.Buffer
	if code := run(ctx, []string{"restore", export}, &out, &errOut); code != 0 {
		t.Fatalf("restore exit = %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "1 accounts, 1 categories, 0 entries, 0 files") {
		t.Errorf("output = %q", out.String())
	}
	out.Reset()
	errOut.Reset()
	if code := run(ctx, []string{"restore", export}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "already has accounts") {
		t.Errorf("second restore: exit %d, %q", code, errOut.String())
	}
	if code := run(ctx, []string{"restore"}, &out, &errOut); code != 2 {
		t.Errorf("restore without a file: exit %d", code)
	}
}

// backup, backups and restore-backup work on the data directory; a restore
// waits for the server to be stopped.
func TestBackupCommands(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	t.Setenv("FLOWSHELF_DATA_DIR", dir)
	var out, errOut bytes.Buffer
	if code := run(ctx, []string{"backups"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "no backups in") {
		t.Fatalf("backups of a new directory: exit %d, %q %q", code, out.String(), errOut.String())
	}

	conn, err := db.Open(filepath.Join(dir, db.FileName))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := db.Migrate(ctx, conn, migrations.FS); err != nil {
		t.Fatal(err)
	}
	exec := func(query string) {
		t.Helper()
		if _, err := conn.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users (username, password_hash, status, role, created_at, updated_at) VALUES ('root', 'x', 'active', 'admin', 1, 1)`)
	exec(`INSERT INTO categories (slug, name, path, created_at, updated_at) VALUES ('games', 'Games', 'games', 1, 1)`)

	out.Reset()
	if code := run(ctx, []string{"backup"}, &out, &errOut); code != 0 {
		t.Fatalf("backup: exit %d, %s", code, errOut.String())
	}
	made := regexp.MustCompile(`^backup (\d{8}-\d{6}) made: made .*, 1 accounts, 1 categories, 0 entries, 0 files \(0 B\), database `).FindStringSubmatch(out.String())
	if made == nil {
		t.Fatalf("backup output = %q", out.String())
	}
	name := made[1]
	out.Reset()
	if code := run(ctx, []string{"backups"}, &out, &errOut); code != 0 || !regexp.MustCompile(`^`+name+`\s+manual\s+made `).MatchString(out.String()) {
		t.Errorf("backups: exit %d, %q", code, out.String())
	}

	// Later changes are undone by the restore.
	exec(`DELETE FROM categories`)
	// Not while the data directory is in use.
	lock, err := datadir.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	errOut.Reset()
	if code := run(ctx, []string{"restore-backup", name}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "stop the server first") {
		t.Errorf("restore while in use: exit %d, %q", code, errOut.String())
	}
	// Nor can a second server start.
	t.Setenv("FLOWSHELF_LISTEN_ADDR", freeAddr(t))
	errOut.Reset()
	var logs syncBuffer
	if code := run(ctx, nil, io.Discard, &logs); code != 1 || !strings.Contains(logs.String(), "in use by another FlowShelf process") {
		t.Errorf("second server: exit %d, %q", code, logs.String())
	}
	lock.Release()

	out.Reset()
	errOut.Reset()
	if code := run(ctx, []string{"restore-backup", name}, &out, &errOut); code != 0 {
		t.Fatalf("restore-backup: exit %d, %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "the state before the restore is backup ") || !strings.Contains(out.String(), "restored backup "+name+": ") ||
		!strings.Contains(out.String(), "Everyone has to sign in again.") {
		t.Errorf("restore output = %q", out.String())
	}
	var categories int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM categories`).Scan(&categories); err != nil || categories != 1 {
		t.Errorf("categories after the restore: %d, %v", categories, err)
	}

	errOut.Reset()
	if code := run(ctx, []string{"restore-backup", "20000101-000000"}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "no such backup") {
		t.Errorf("unknown backup: exit %d, %q", code, errOut.String())
	}
	if code := run(ctx, []string{"restore-backup"}, &out, &errOut); code != 2 {
		t.Errorf("restore-backup without a name: exit %d", code)
	}
}
