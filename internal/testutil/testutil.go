// Package testutil holds helpers shared by tests across packages.
package testutil

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/migrations"
)

// NewDB returns a fully migrated database in a temporary directory that is
// removed when the test ends.
func NewDB(t testing.TB) *sql.DB {
	t.Helper()
	conn, err := db.Open(filepath.Join(t.TempDir(), db.FileName))
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	if _, err := db.Migrate(context.Background(), conn, migrations.FS); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return conn
}
