package entries

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/uploads"
	"github.com/xypep/flowshelf/internal/validation"
)

// MaxFiles is how many files one entry can hold.
const MaxFiles = 100

// filesField is the form control file problems are reported on.
const filesField = "files"

// fileChanges is what a form does to the files of an entry.
type fileChanges struct {
	// attach are finished uploads of the acting member, in form order.
	attach []store.Upload
	// remove are IDs of files of this entry.
	remove []int64
}

// checkFiles resolves the uploads and removals named in a form. Problems
// are added to errs; only database failures are returned. entryID is 0 for
// an entry that does not exist yet.
func checkFiles(ctx context.Context, q *store.Queries, subject authz.Subject, entryID int64, in Input, errs validation.Errors) (fileChanges, error) {
	var changes fileChanges
	seen := map[string]bool{}
	for _, id := range in.Uploads {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		// Only the member's own uploads count: someone else's is "gone" too.
		row, err := uploads.Own(ctx, q, subject, id)
		switch {
		case errors.Is(err, uploads.ErrNotFound):
			errs.Add(filesField, "An uploaded file is no longer available. Add it again.")
		case err != nil:
			return changes, err
		case row.BlobHash == nil:
			errs.Add(filesField, "A file has not finished uploading. Wait for it or remove it.")
		default:
			changes.attach = append(changes.attach, row)
		}
	}

	kept := 0
	if entryID != 0 {
		existing, err := q.ListEntryFiles(ctx, entryID)
		if err != nil {
			return changes, fmt.Errorf("list entry files: %w", err)
		}
		wanted := map[int64]bool{}
		for _, id := range in.RemoveFiles {
			wanted[id] = true
		}
		for _, file := range existing {
			if wanted[file.ID] {
				changes.remove = append(changes.remove, file.ID)
			} else {
				kept++
			}
		}
	}
	if kept+len(changes.attach) > MaxFiles {
		errs.Add(filesField, fmt.Sprintf("An entry can hold at most %d files.", MaxFiles))
	}
	return changes, nil
}

// saveFiles applies the checked changes: removals first, then the new
// files. An attached upload stops being an upload; the content keeps its
// reference through the new file (see the triggers of migration 0011).
func saveFiles(ctx context.Context, q *store.Queries, entryID int64, changes fileChanges, now int64) error {
	for _, id := range changes.remove {
		if _, err := q.DeleteEntryFile(ctx, store.DeleteEntryFileParams{ID: id, EntryID: entryID}); err != nil {
			return fmt.Errorf("remove entry file: %w", err)
		}
	}
	if len(changes.attach) == 0 {
		return nil
	}
	names, err := q.EntryFileNames(ctx, entryID)
	if err != nil {
		return fmt.Errorf("list entry file names: %w", err)
	}
	taken := make(map[string]bool, len(names))
	for _, name := range names {
		taken[strings.ToLower(name)] = true
	}
	for _, upload := range changes.attach {
		name := freeName(upload.Filename, taken)
		taken[strings.ToLower(name)] = true
		_, err := q.AddEntryFile(ctx, store.AddEntryFileParams{
			EntryID: entryID, BlobHash: *upload.BlobHash, Name: name,
			Size: upload.Size, ContentType: upload.ContentType, Now: now,
		})
		if err != nil {
			return fmt.Errorf("attach file: %w", err)
		}
		if _, err := q.DeleteUpload(ctx, upload.ID); err != nil {
			return fmt.Errorf("finish upload: %w", err)
		}
	}
	return nil
}

// freeName returns name, or "name (2).ext", "name (3).ext", ... when the
// entry already has a file of that name. Names differing only in case
// count as the same: they would collide on many file systems after a
// download.
func freeName(name string, taken map[string]bool) string {
	if !taken[strings.ToLower(name)] {
		return name
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s (%d)%s", stem, n, ext)
		if !taken[strings.ToLower(candidate)] {
			return candidate
		}
	}
}
