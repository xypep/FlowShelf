package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/xypep/flowshelf/migrations"
)

func openTemp(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sub", FileName)
	conn, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn, path
}

func sqlFS(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, content := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(content)}
	}
	return fsys
}

func TestOpenAppliesPragmas(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()

	var journal string
	if err := conn.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journal); err != nil {
		t.Fatal(err)
	}
	if journal != "wal" {
		t.Errorf("journal_mode = %q, want wal", journal)
	}
	var foreignKeys, busyTimeout int
	if err := conn.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
		t.Fatal(err)
	}
	if foreignKeys != 1 {
		t.Errorf("foreign_keys = %d, want 1", foreignKeys)
	}
	if err := conn.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&busyTimeout); err != nil {
		t.Fatal(err)
	}
	if busyTimeout != 5000 {
		t.Errorf("busy_timeout = %d, want 5000", busyTimeout)
	}
}

func TestForeignKeysAreEnforcedOnEveryConnection(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()
	if _, err := conn.ExecContext(ctx, `CREATE TABLE parent (id INTEGER PRIMARY KEY);
		CREATE TABLE child (id INTEGER PRIMARY KEY, parent_id INTEGER NOT NULL REFERENCES parent(id));`); err != nil {
		t.Fatal(err)
	}
	// Use several pooled connections at once; each must reject the orphan row.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := conn.ExecContext(ctx, `INSERT INTO child (parent_id) VALUES (999)`); err == nil {
				t.Error("orphan insert succeeded; foreign keys are not enforced")
			}
		}()
	}
	wg.Wait()
}

func TestFTS5IsAvailable(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()
	if _, err := conn.ExecContext(ctx, `CREATE VIRTUAL TABLE probe USING fts5(body);
		INSERT INTO probe (body) VALUES ('warm beige shelf');`); err != nil {
		t.Fatalf("FTS5 not usable: %v", err)
	}
	var hits int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM probe WHERE probe MATCH 'shelf'`).Scan(&hits); err != nil || hits != 1 {
		t.Fatalf("FTS5 query: hits=%d err=%v", hits, err)
	}
}

func TestMigrateFreshDatabase(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()
	fsys := sqlFS(map[string]string{
		"0001_one.sql": `CREATE TABLE one (id INTEGER PRIMARY KEY);`,
		"0002_two.sql": `CREATE TABLE two (id INTEGER PRIMARY KEY); INSERT INTO two (id) VALUES (7);`,
		"README.md":    "ignored",
	})
	applied, err := Migrate(ctx, conn, fsys)
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if applied != 2 {
		t.Errorf("applied = %d, want 2", applied)
	}
	if v, _ := CurrentVersion(ctx, conn); v != 2 {
		t.Errorf("version = %d, want 2", v)
	}
	var id int
	if err := conn.QueryRowContext(ctx, `SELECT id FROM two`).Scan(&id); err != nil || id != 7 {
		t.Errorf("multi-statement migration not fully applied: id=%d err=%v", id, err)
	}
}

func TestMigrateIsIdempotent(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()
	fsys := sqlFS(map[string]string{"0001_one.sql": `CREATE TABLE one (id INTEGER PRIMARY KEY);`})
	for run := 1; run <= 3; run++ {
		applied, err := Migrate(ctx, conn, fsys)
		if err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		if want := map[bool]int{true: 1, false: 0}[run == 1]; applied != want {
			t.Errorf("run %d: applied = %d, want %d", run, applied, want)
		}
	}
	var rows int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&rows); err != nil || rows != 1 {
		t.Errorf("schema_migrations rows = %d (err %v), want 1", rows, err)
	}
}

func TestMigrateExistingDatabaseKeepsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	ctx := context.Background()

	// First start with the old build: one migration, then some data.
	conn, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	old := sqlFS(map[string]string{"0001_notes.sql": `CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL);`})
	if _, err := Migrate(ctx, conn, old); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO notes (body) VALUES ('keep me')`); err != nil {
		t.Fatal(err)
	}
	conn.Close()

	// Restart with a newer build that adds a second migration.
	conn, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	newer := sqlFS(map[string]string{
		"0001_notes.sql":  `CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL);`,
		"0002_pinned.sql": `ALTER TABLE notes ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0;`,
	})
	applied, err := Migrate(ctx, conn, newer)
	if err != nil {
		t.Fatalf("Migrate on existing database: %v", err)
	}
	if applied != 1 {
		t.Errorf("applied = %d, want only the new migration", applied)
	}
	var body string
	var pinned int
	if err := conn.QueryRowContext(ctx, `SELECT body, pinned FROM notes`).Scan(&body, &pinned); err != nil {
		t.Fatal(err)
	}
	if body != "keep me" || pinned != 0 {
		t.Errorf("existing row changed: body=%q pinned=%d", body, pinned)
	}
}

func TestFailedMigrationRollsBack(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()
	fsys := sqlFS(map[string]string{
		"0001_ok.sql":     `CREATE TABLE ok (id INTEGER PRIMARY KEY);`,
		"0002_broken.sql": `CREATE TABLE half (id INTEGER PRIMARY KEY); CREATE TABLE ok (id INTEGER);`,
	})
	applied, err := Migrate(ctx, conn, fsys)
	if err == nil || !strings.Contains(err.Error(), "0002_broken") {
		t.Fatalf("err = %v, want failure naming the migration", err)
	}
	if applied != 1 {
		t.Errorf("applied = %d, want 1", applied)
	}
	if v, _ := CurrentVersion(ctx, conn); v != 1 {
		t.Errorf("version = %d, want 1", v)
	}
	var count int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE name = 'half'`).Scan(&count); err != nil || count != 0 {
		t.Errorf("table from failed migration still exists (count=%d err=%v)", count, err)
	}
}

func TestMigrateRejectsNewerDatabase(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()
	two := sqlFS(map[string]string{
		"0001_a.sql": `CREATE TABLE a (id INTEGER PRIMARY KEY);`,
		"0002_b.sql": `CREATE TABLE b (id INTEGER PRIMARY KEY);`,
	})
	if _, err := Migrate(ctx, conn, two); err != nil {
		t.Fatal(err)
	}
	one := sqlFS(map[string]string{"0001_a.sql": `CREATE TABLE a (id INTEGER PRIMARY KEY);`})
	if _, err := Migrate(ctx, conn, one); err == nil || !strings.Contains(err.Error(), "newer FlowShelf build") {
		t.Fatalf("err = %v, want downgrade protection", err)
	}
}

func TestLoadMigrationsRejectsGapsAndDuplicates(t *testing.T) {
	gap := sqlFS(map[string]string{"0001_a.sql": "SELECT 1;", "0003_c.sql": "SELECT 1;"})
	if _, err := LoadMigrations(gap); err == nil {
		t.Error("gap in versions was accepted")
	}
	dup := sqlFS(map[string]string{"0001_a.sql": "SELECT 1;", "0001_b.sql": "SELECT 1;"})
	if _, err := LoadMigrations(dup); err == nil {
		t.Error("duplicate version was accepted")
	}
}

// The real, embedded migrations must apply cleanly and be repeatable.
func TestEmbeddedMigrations(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()
	applied, err := Migrate(ctx, conn, migrations.FS)
	if err != nil {
		t.Fatalf("embedded migrations: %v", err)
	}
	if applied == 0 {
		t.Fatal("no embedded migrations found")
	}
	if again, err := Migrate(ctx, conn, migrations.FS); err != nil || again != 0 {
		t.Fatalf("second run: applied=%d err=%v", again, err)
	}
}

func TestInTxRollsBackOnError(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()
	if _, err := conn.ExecContext(ctx, `CREATE TABLE t (id INTEGER PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	wantErr := sql.ErrNoRows
	err := InTx(ctx, conn, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO t (id) VALUES (1)`); err != nil {
			return err
		}
		return wantErr
	})
	if err != wantErr {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	var count int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM t`).Scan(&count); err != nil || count != 0 {
		t.Errorf("rows after rollback = %d (err %v)", count, err)
	}
}
