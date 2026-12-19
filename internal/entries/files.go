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
	// added is the size of the attached files in bytes.
	added int64
}

// filePlace describes where the files of a form will live: which entry,
// whose storage they count for and which rules apply there.
type filePlace struct {
	entryID int64 // 0 for an entry that does not exist yet
	ownerID int64
	// versionID is the current version of the entry, the one whose files
	// the entry form changes; 0 when the entry has no version yet.
	versionID int64
	// keepsOlder is false when the older versions go away with this save.
	keepsOlder bool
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

// ruleCheck collects one sentence per file that breaks a rule of the place.
type ruleCheck struct {
	place  filePlace
	broken []string
}

func (c *ruleCheck) file(name string, size int64) {
	if !c.place.limited {
		return
	}
	if err := uploads.Check(c.place.rules, name, size); err != nil {
		c.broken = append(c.broken, ruleProblem(name, err))
	}
}

// report adds the collected sentences to errs.
func (c *ruleCheck) report(errs validation.Errors) {
	if len(c.broken) > 0 {
		errs.Add(filesField, strings.Join(c.broken, " "))
	}
}

// checkUploads resolves the finished uploads a form names and checks them
// against the rules of the place. Problems are added to errs or rules; only
// database failures are returned.
func checkUploads(ctx context.Context, q *store.Queries, subject authz.Subject, ids []string, rules *ruleCheck, errs validation.Errors) (fileChanges, error) {
	var changes fileChanges
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		// Only the member's own uploads count: someone else's is "gone" too.
		row, err := uploads.Own(ctx, q, subject, id)
		switch {
		// A picture upload is not a file: it was checked by other rules.
		case errors.Is(err, uploads.ErrNotFound), err == nil && row.Kind != uploads.KindFile:
			errs.Add(filesField, "An uploaded file is no longer available. Add it again.")
		case err != nil:
			return changes, err
		case row.BlobHash == nil:
			errs.Add(filesField, "A file has not finished uploading. Wait for it or remove it.")
		default:
			// The upload was checked when it started, but possibly for
			// another category, or before the rules changed.
			rules.file(row.Filename, row.Size)
			changes.added += row.Size
			changes.attach = append(changes.attach, row)
		}
	}
	return changes, nil
}

// checkFiles resolves the uploads and removals named in the entry form and
// checks them against the rules of the place. The form changes the files of
// the current version; older versions are only looked at when the entry
// moves. Problems are added to errs; only database failures are returned.
func checkFiles(ctx context.Context, q *store.Queries, subject authz.Subject, place filePlace, in Input, errs validation.Errors) (fileChanges, error) {
	rules := &ruleCheck{place: place}
	changes, err := checkUploads(ctx, q, subject, in.Uploads, rules, errs)
	if err != nil {
		return changes, err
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
			current := file.VersionID == place.versionID
			switch {
			case !current && !place.keepsOlder:
				continue // goes away with its version
			case current && wanted[file.ID]:
				changes.remove = append(changes.remove, file.ID)
				continue
			case current:
				kept++
			}
			if place.moved {
				rules.file(file.Name, file.Size)
			}
		}
	}
	rules.report(errs)
	if kept+len(changes.attach) > MaxFiles {
		errs.Add(filesField, fmt.Sprintf("A version can hold at most %d files.", MaxFiles))
	}
	return changes, nil
}

// attachFiles turns finished uploads into files of a version. taken holds
// the lower-cased names the version already uses. An attached upload stops
// being an upload; the content keeps its reference through the new file
// (see the triggers of migration 0011).
func attachFiles(ctx context.Context, q *store.Queries, entryID, versionID int64, attach []store.Upload, taken map[string]bool, now int64) error {
	for _, upload := range attach {
		name := freeName(upload.Filename, taken)
		taken[strings.ToLower(name)] = true
		_, err := q.AddEntryFile(ctx, store.AddEntryFileParams{
			EntryID: entryID, VersionID: versionID, BlobHash: *upload.BlobHash, Name: name,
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

// takenNames lists the file names of a version, lower-cased.
func takenNames(ctx context.Context, q *store.Queries, versionID int64) (map[string]bool, error) {
	files, err := q.ListVersionFiles(ctx, versionID)
	if err != nil {
		return nil, fmt.Errorf("list version files: %w", err)
	}
	taken := make(map[string]bool, len(files))
	for _, file := range files {
		taken[strings.ToLower(file.Name)] = true
	}
	return taken, nil
}

// freeName returns name, or "name (2).ext", "name (3).ext", ... when the
// version already has a file of that name. Names differing only in case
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
