// Package db opens the SQLite database and applies schema migrations.
package db

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // pure-Go SQLite driver (includes FTS5)
)

// FileName is the database file inside the data directory.
const FileName = "flowshelf.db"

// Open opens (and creates if needed) the database at path with the settings
// FlowShelf relies on: WAL journal, enforced foreign keys and a busy timeout.
// Write transactions take the write lock up front (BEGIN IMMEDIATE) so that
// concurrent writers queue on the busy timeout instead of failing mid-way.
func Open(path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}
	params := url.Values{}
	for _, pragma := range []string{
		"busy_timeout(5000)",
		"journal_mode(WAL)",
		"synchronous(NORMAL)",
		"foreign_keys(1)",
		"temp_store(MEMORY)",
		"cache_size(-8000)", // 8 MB page cache per connection
	} {
		params.Add("_pragma", pragma)
	}
	params.Set("_txlock", "immediate")

	conn, err := sql.Open("sqlite", "file:"+path+"?"+params.Encode())
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	// A few connections are enough: readers run in parallel under WAL, writers
	// serialise on the write lock anyway.
	conn.SetMaxOpenConns(4)
	conn.SetMaxIdleConns(2)
	if err := conn.PingContext(context.Background()); err != nil {
		conn.Close()
		return nil, fmt.Errorf("connect to database %s: %w", path, err)
	}
	return conn, nil
}

// InTx runs fn inside a write transaction and commits when fn returns nil.
func InTx(ctx context.Context, conn *sql.DB, fn func(tx *sql.Tx) error) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}
