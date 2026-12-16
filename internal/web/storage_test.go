package web

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/storage"
	"github.com/xypep/flowshelf/internal/store"
)

func TestHousekeepingCleansTheFileStore(t *testing.T) {
	srv := newTestServer(t)
	ctx := context.Background()

	kept, err := srv.files.Put(ctx, strings.NewReader("attached to something"))
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.Ref(ctx, srv.queries, kept.Hash); err != nil {
		t.Fatal(err)
	}
	orphan, err := srv.files.Put(ctx, strings.NewReader("nothing points here"))
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := srv.files.Put(ctx, strings.NewReader("just uploaded"))
	if err != nil {
		t.Fatal(err)
	}
	// The orphan lost its last reference longer ago than the grace period.
	long := time.Now().Add(-storage.Grace - time.Hour).Unix()
	if _, err := srv.db.Exec("UPDATE blobs SET unreferenced_since = ? WHERE hash = ?", long, orphan.Hash); err != nil {
		t.Fatal(err)
	}
	// The stored content lives below the configured data directory.
	if _, err := os.Stat(filepath.Join(srv.cfg.DataDir, "blobs", kept.Hash[:2], kept.Hash)); err != nil {
		t.Fatalf("content is not below the data directory: %v", err)
	}

	srv.housekeeping(ctx)

	if _, err := srv.files.Open(orphan.Hash); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("orphaned content after housekeeping: %v, want ErrNotFound", err)
	}
	if _, err := srv.files.Stat(ctx, orphan.Hash); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("orphaned row after housekeeping: %v, want ErrNotFound", err)
	}
	for name, blob := range map[string]storage.Blob{"referenced": kept, "fresh": fresh} {
		f, err := srv.files.Open(blob.Hash)
		if err != nil {
			t.Errorf("%s content was removed: %v", name, err)
			continue
		}
		f.Close()
	}
	var row store.Blob
	if row, err = srv.files.Stat(ctx, kept.Hash); err != nil || row.Refs != 1 {
		t.Errorf("referenced row = %+v (%v)", row, err)
	}
}
