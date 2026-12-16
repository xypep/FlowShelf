package entries

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/limits"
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

// filePlace describes where the files of a form will live: which entry,
// whose storage they count for and which rules apply there.
type filePlace struct {
	entryID int64 // 0 for an entry that does not exist yet
	ownerID int64
	// limited is false when there are no rules to check against (no
	// category was chosen, or the service runs without LimitFiles).
	limited bool
	rules   limits.Rules
	// moved means the entry changes its category: the files it keeps must
	// fit the rules of the new place as well.
	moved bool
}

// filePlace resolves the place for validate. current is nil for a new entry.
func (s *Service) filePlace(ctx context.Context, q *store.Queries, subject authz.Subject, current *store.Entry, node *categories.Node) (filePlace, error) {
	place := filePlace{ownerID: subject.UserID}
	if current != nil {
		place.entryID, place.ownerID = current.ID, current.OwnerID
		place.moved = node != nil && node.ID != current.CategoryID
	}
	if node == nil || s.fileRules == nil {
		return place, nil
	}
	rules, err := s.fileRules(ctx, q, node)
	if err != nil {
		return place, err
	}
	place.rules, place.limited = rules, true
	return place, nil
}

// ruleProblem words a broken upload rule for the entry form.
func ruleProblem(name string, err error) string {
	var broken *uploads.RuleError
	if !errors.As(err, &broken) {
		return name + " cannot be added."
	}
	switch broken.Rule {
	case uploads.ErrTooLarge:
		return fmt.Sprintf("%s is larger than the %s allowed per file in this category.", name, limits.FormatBytes(broken.Rules.MaxBytes))
	case uploads.ErrTypeNotAllowed:
		return fmt.Sprintf("%s has a file type that is not allowed in this category. Allowed: %s.", name, broken.Rules.Types)
	}
	return name + " cannot be added."
}

// checkFiles resolves the uploads and removals named in a form and checks
// them against the rules of the place. Problems are added to errs; only
// database failures are returned.
func checkFiles(ctx context.Context, q *store.Queries, subject authz.Subject, place filePlace, in Input, errs validation.Errors) (fileChanges, error) {
	var changes fileChanges
	var added int64
	var broken []string // one sentence per file that breaks a rule
	check := func(name string, size int64) {
		if !place.limited {
			return
		}
		if err := uploads.Check(place.rules, name, size); err != nil {
			broken = append(broken, ruleProblem(name, err))
		}
	}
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
			// The upload was checked when it started, but possibly for
			// another category, or before the rules changed.
			check(row.Filename, row.Size)
			added += row.Size
			changes.attach = append(changes.attach, row)
		}
	}

	kept := 0
	if place.entryID != 0 {
		existing, err := q.ListEntryFiles(ctx, place.entryID)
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
				continue
			}
			kept++
			if place.moved {
				check(file.Name, file.Size)
			}
		}
	}
	if len(broken) > 0 {
		errs.Add(filesField, strings.Join(broken, " "))
	}
	if kept+len(changes.attach) > MaxFiles {
		errs.Add(filesField, fmt.Sprintf("An entry can hold at most %d files.", MaxFiles))
	}
	// A member's own uploads already count for them. Files added to someone
	// else's entry (by a moderator) move into the owner's storage.
	if added > 0 && place.ownerID != subject.UserID {
		err := uploads.CheckQuota(ctx, q, place.ownerID, added)
		switch {
		case errors.Is(err, uploads.ErrQuotaExceeded):
			errs.Add(filesField, "The owner of this entry does not have enough storage left for these files.")
		case err != nil:
			return changes, err
		}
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
