package entries

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/validation"
)

// Limits for what people may enter about a version.
const (
	VersionLabelMaxLen = 32
	ChangelogMaxLen    = 5000
)

// Form controls version problems are reported on.
const (
	versionField   = "version"
	changelogField = "changelog"
)

// Version is one version of an entry with its files and texts.
type Version struct {
	store.EntryVersion
	Files []store.EntryFile
	// Texts are listed without their bodies.
	Texts []Text
}

// Size is what the files of the version weigh together.
func (v Version) Size() int64 {
	var total int64
	for _, file := range v.Files {
		total += file.Size
	}
	return total
}

// VersionInput is a filled-in "new version" form.
type VersionInput struct {
	// Label names the version ("v2.3"); empty numbers it automatically.
	Label     string
	Changelog string
	// Uploads are IDs of finished uploads of the acting member that become
	// files of the new version.
	Uploads []string
	// Keep are IDs of files of the current version that the new version
	// carries over unchanged. An upload of the same name takes the place
	// of a file of the current version, kept or not.
	Keep []int64
	// KeepTexts are IDs of texts of the current version that the new
	// version carries over; Texts are texts it adds.
	KeepTexts []int64
	Texts     []TextInput
}

// versionChange is what the entry form does to the current version.
type versionChange struct {
	// id is the current version; 0 when the entry has none yet. stored is
	// the name it has.
	id     int64
	stored string
	// label is empty when the version keeps its name (or, for a version
	// that does not exist yet, gets a number).
	label     string
	changelog string
	// others are the names of the other versions, for numbering.
	others []string
	// keepOlder is false when only the current version stays.
	keepOlder bool
}

// loadVersions returns the versions of an entry with their files, newest
// first.
func loadVersions(ctx context.Context, q *store.Queries, entryID int64) ([]Version, error) {
	rows, err := q.ListEntryVersions(ctx, entryID)
	if err != nil {
		return nil, fmt.Errorf("list entry versions: %w", err)
	}
	files, err := q.ListEntryFiles(ctx, entryID)
	if err != nil {
		return nil, fmt.Errorf("list entry files: %w", err)
	}
	byVersion := map[int64][]store.EntryFile{}
	for _, file := range files {
		byVersion[file.VersionID] = append(byVersion[file.VersionID], file)
	}
	texts, err := loadTexts(ctx, q, entryID)
	if err != nil {
		return nil, err
	}
	versions := make([]Version, len(rows))
	for i, row := range rows {
		versions[i] = Version{EntryVersion: row, Files: byVersion[row.ID], Texts: texts[row.ID]}
	}
	return versions, nil
}

// cleanVersionText cleans the name and the changelog of a version and
// reports what is too long.
func cleanVersionText(label, changelog string, errs validation.Errors) (string, string) {
	label, changelog = collapse(label), cleanText(changelog)
	if utf8.RuneCountInString(label) > VersionLabelMaxLen {
		errs.Add(versionField, fmt.Sprintf("Use at most %d characters.", VersionLabelMaxLen))
	}
	if utf8.RuneCountInString(changelog) > ChangelogMaxLen {
		errs.Add(changelogField, fmt.Sprintf("Use at most %d characters.", ChangelogMaxLen))
	}
	return label, changelog
}

// labelTaken reports whether one of the labels is the given one. Names
// differing only in case count as the same.
func labelTaken(labels []string, label string) bool {
	for _, taken := range labels {
		if strings.EqualFold(taken, label) {
			return true
		}
	}
	return false
}

// numbered matches version names of the kind this package gives out, and
// what people make of them: "v2", "V2.1", "v10.0.3".
var numbered = regexp.MustCompile(`^[vV](\d{1,6})(\.\d+)*$`)

// nextLabel numbers a version that was given no name: "v1" for the first
// version of an entry, "v2" for the second. The number is higher than that
// of every numbered version the entry has, so "v2" never follows "v2.0",
// and names in use are skipped.
func nextLabel(others []string) string {
	n := len(others) + 1
	for _, label := range others {
		if m := numbered.FindStringSubmatch(label); m != nil {
			if major, err := strconv.Atoi(m[1]); err == nil && major >= n {
				n = major + 1
			}
		}
	}
	for ; ; n++ {
		label := "v" + strconv.Itoa(n)
		if !labelTaken(others, label) {
			return label
		}
	}
}

// checkVersion reads what the entry form says about the current version.
// versions are the stored versions of the entry, newest first.
func checkVersion(current *store.Entry, versions []store.EntryVersion, in Input, errs validation.Errors) versionChange {
	change := versionChange{keepOlder: true}
	if current != nil {
		change.keepOlder = current.KeepVersions
	}
	if in.KeepVersions != nil {
		change.keepOlder = *in.KeepVersions
	}
	change.label, change.changelog = cleanVersionText(in.VersionLabel, in.Changelog, errs)
	for i, version := range versions {
		if i == 0 {
			change.id, change.stored = version.ID, version.Label
			continue
		}
		change.others = append(change.others, version.Label)
	}
	// Names of versions that go away with this save can be used again.
	if change.keepOlder && labelTaken(change.others, change.label) {
		errs.Add(versionField, fmt.Sprintf("This entry already has a version named %s. Choose another name.", change.label))
	}
	return change
}

// saveVersion applies the entry form to the current version: the older
// versions go if they are not kept, then its name and changelog, then the
// file and text changes (removals first). An entry gets its first version
// with its first file or text, or when the form names one.
func saveVersion(ctx context.Context, q *store.Queries, entryID int64, v versionChange, files fileChanges, texts textChanges, now int64) error {
	if !v.keepOlder {
		// First, so that their names are free for the current version.
		if _, err := q.DeleteOtherVersions(ctx, store.DeleteOtherVersionsParams{EntryID: entryID, KeepID: v.id}); err != nil {
			return fmt.Errorf("remove older versions: %w", err)
		}
		v.others = nil
	}
	switch {
	case v.id == 0 && len(files.attach) == 0 && len(texts.add) == 0 && v.label == "" && v.changelog == "":
		return nil // nothing that would make a version
	case v.id == 0:
		label := v.label
		if label == "" {
			label = nextLabel(v.others)
		}
		created, err := q.CreateVersion(ctx, store.CreateVersionParams{EntryID: entryID, Label: label, Changelog: v.changelog, Now: now})
		if err != nil {
			return fmt.Errorf("create version: %w", err)
		}
		v.id = created.ID
	default:
		label := v.label
		if label == "" {
			label = v.stored // an empty name keeps the one it has
		}
		err := q.UpdateVersion(ctx, store.UpdateVersionParams{ID: v.id, EntryID: entryID, Label: label, Changelog: v.changelog})
		if err != nil {
			return fmt.Errorf("update version: %w", err)
		}
	}
	for _, id := range files.remove {
		if _, err := q.DeleteEntryFile(ctx, store.DeleteEntryFileParams{ID: id, VersionID: v.id}); err != nil {
			return fmt.Errorf("remove entry file: %w", err)
		}
	}
	if err := saveTexts(ctx, q, entryID, v.id, texts, now); err != nil {
		return err
	}
	if len(files.attach) == 0 {
		return nil
	}
	taken, err := takenNames(ctx, q, v.id)
	if err != nil {
		return err
	}
	return attachFiles(ctx, q, entryID, v.id, files.attach, taken, now)
}

// editable loads an entry the subject may change.
func editable(ctx context.Context, q *store.Queries, tree *categories.Tree, subject authz.Subject, id int64) (store.Entry, error) {
	entry, err := visible(ctx, q, tree, subject, id)
	if err != nil {
		return store.Entry{}, err
	}
	if !authz.CanOn(subject, authz.EditEntry, entry.OwnerID) {
		return store.Entry{}, ErrForbidden
	}
	return entry, nil
}

// versionFile is one file of a new version: either a file of the current
// version that is carried over, or an upload.
type versionFile struct {
	keep   *store.EntryFile
	upload *store.Upload
}

// newVersion is a VersionInput that passed validation.
type newVersion struct {
	label, changelog string
	// from is the version the kept files come from (0: there is none).
	from int64
	// files are the files of the new version in their order.
	files []versionFile
	// uploads is what the new version adds, for the quota of the owner.
	uploads fileChanges
	// keepTexts are texts of the current version carried over, in their
	// order; texts are those the new version adds.
	keepTexts []int64
	texts     []newText
}

// planFiles puts the files of a new version in order: those of the current
// version first, as they were, each either kept or replaced by the upload
// of the same name; then the uploads that replace nothing. Names differing
// only in case count as the same, like everywhere else.
func planFiles(current []store.EntryFile, keep []int64, attach []store.Upload) []versionFile {
	wanted := map[int64]bool{}
	for _, id := range keep {
		wanted[id] = true
	}
	// The first upload of a name replaces; a second one of that name is
	// simply another file.
	replacement := map[string]int{}
	for i, upload := range attach {
		name := strings.ToLower(upload.Filename)
		if _, ok := replacement[name]; !ok {
			replacement[name] = i
		}
	}
	placed := map[int]bool{}
	var files []versionFile
	for i := range current {
		if at, ok := replacement[strings.ToLower(current[i].Name)]; ok && !placed[at] {
			placed[at] = true
			files = append(files, versionFile{upload: &attach[at]})
		} else if !ok && wanted[current[i].ID] {
			files = append(files, versionFile{keep: &current[i]})
		}
	}
	for i := range attach {
		if !placed[i] {
			files = append(files, versionFile{upload: &attach[i]})
		}
	}
	return files
}

// checkNewVersion cleans the input and reports every problem at once.
func (s *Service) checkNewVersion(ctx context.Context, q *store.Queries, subject authz.Subject, entry store.Entry, node *categories.Node, in VersionInput) (newVersion, error) {
	errs := validation.Errors{}
	var out newVersion
	out.label, out.changelog = cleanVersionText(in.Label, in.Changelog, errs)
	versions, err := loadVersions(ctx, q, entry.ID)
	if err != nil {
		return out, err
	}
	labels := make([]string, len(versions))
	for i, version := range versions {
		labels[i] = version.Label
	}
	switch {
	case out.label == "":
		out.label = nextLabel(labels)
	// With the history off the older versions go away, but the name must
	// still tell the new version from the one it replaces.
	case labelTaken(labels, out.label):
		errs.Add(versionField, fmt.Sprintf("This entry already has a version named %s. Choose another name.", out.label))
	}

	place, err := s.filePlace(ctx, q, subject, &entry, node)
	if err != nil {
		return out, err
	}
	rules := &ruleCheck{place: place}
	if out.uploads, err = checkUploads(ctx, q, subject, in.Uploads, rules, errs); err != nil {
		return out, err
	}
	rules.report(errs)
	var current []store.EntryFile
	if len(versions) > 0 {
		out.from, current = versions[0].ID, versions[0].Files
	}
	out.files = planFiles(current, in.Keep, out.uploads.attach)
	allowed := node != nil && node.TextsAllowed()
	out.texts = checkTextInputs(in.Texts, allowed, errs)
	if len(versions) > 0 {
		out.keepTexts = keptTexts(versions[0].Texts, in.KeepTexts)
	}
	if len(out.keepTexts)+len(out.texts) > MaxTexts {
		errs.Add(textsField, fmt.Sprintf("A version can hold at most %d texts.", MaxTexts))
	}
	switch total := len(out.files); {
	case total == 0 && len(out.keepTexts)+len(out.texts) > 0: // texts alone make a version
	case total == 0 && allowed:
		errs.Add(filesField, "Add at least one file or text to the new version.")
	case total == 0: // an earlier problem with the files keeps its message
		errs.Add(filesField, "Add at least one file to the new version.")
	case total > MaxFiles:
		errs.Add(filesField, fmt.Sprintf("A version can hold at most %d files.", MaxFiles))
	}
	if err := checkOwnerQuota(ctx, q, subject, place, out.uploads, imageChanges{}, errs); err != nil {
		return out, err
	}
	return out, errs.OrNil()
}

// AddVersion gives an entry a new current version: the files of the
// current version that the input keeps, plus the uploads it names. The
// version it replaces stays as an older version, unless the entry keeps
// only the newest one.
func (s *Service) AddVersion(ctx context.Context, subject authz.Subject, entryID int64, in VersionInput) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		tree, err := categories.LoadTree(ctx, q)
		if err != nil {
			return err
		}
		entry, err := editable(ctx, q, tree, subject, entryID)
		if err != nil {
			return err
		}
		checked, err := s.checkNewVersion(ctx, q, subject, entry, tree.ByID(entry.CategoryID), in)
		if err != nil {
			return err
		}
		before, err := contentsOf(ctx, q, entryID)
		if err != nil {
			return err
		}
		now := s.now().Unix()
		version, err := q.CreateVersion(ctx, store.CreateVersionParams{
			EntryID: entryID, Label: checked.label, Changelog: checked.changelog, Now: now,
		})
		if err != nil {
			return fmt.Errorf("create version: %w", err)
		}
		taken := make(map[string]bool, len(checked.files))
		for _, file := range checked.files {
			if file.upload != nil {
				if err := attachFiles(ctx, q, entryID, version.ID, []store.Upload{*file.upload}, taken, now); err != nil {
					return err
				}
				continue
			}
			_, err := q.CopyFileToVersion(ctx, store.CopyFileToVersionParams{
				ID: file.keep.ID, FromVersion: checked.from, ToVersion: version.ID, Now: now,
			})
			if err != nil {
				return fmt.Errorf("carry file over: %w", err)
			}
			taken[strings.ToLower(file.keep.Name)] = true
		}
		for _, id := range checked.keepTexts {
			_, err := q.CopyTextToVersion(ctx, store.CopyTextToVersionParams{ID: id, FromVersion: checked.from, ToVersion: version.ID, Now: now})
			if err != nil {
				return fmt.Errorf("carry text over: %w", err)
			}
		}
		if err := saveTexts(ctx, q, entryID, version.ID, textChanges{add: checked.texts}, now); err != nil {
			return err
		}
		if !entry.KeepVersions {
			if _, err := q.DeleteOtherVersions(ctx, store.DeleteOtherVersionsParams{EntryID: entryID, KeepID: version.ID}); err != nil {
				return fmt.Errorf("remove older versions: %w", err)
			}
		}
		if err := dropStaleMark(ctx, q, subject, entry, before, false); err != nil {
			return err
		}
		return touch(ctx, q, entryID, now)
	})
}

// DeleteVersion removes a version of an entry with its files. When it was
// the current one, the version before it becomes current.
func (s *Service) DeleteVersion(ctx context.Context, subject authz.Subject, entryID, versionID int64) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		tree, err := categories.LoadTree(ctx, q)
		if err != nil {
			return err
		}
		if _, err := editable(ctx, q, tree, subject, entryID); err != nil {
			return err
		}
		removed, err := q.DeleteVersion(ctx, store.DeleteVersionParams{ID: versionID, EntryID: entryID})
		if err != nil {
			return fmt.Errorf("delete version: %w", err)
		}
		if removed == 0 {
			return ErrNotFound
		}
		return touch(ctx, q, entryID, s.now().Unix())
	})
}

// keptTexts returns the texts of the current version that keep names, in
// the order of the version.
func keptTexts(current []Text, keep []int64) []int64 {
	wanted := map[int64]bool{}
	for _, id := range keep {
		wanted[id] = true
	}
	var out []int64
	for _, text := range current {
		if wanted[text.ID] {
			out = append(out, text.ID)
		}
	}
	return out
}

// touch marks the entry as changed now.
func touch(ctx context.Context, q *store.Queries, entryID, now int64) error {
	if err := q.TouchEntry(ctx, store.TouchEntryParams{ID: entryID, Now: now}); err != nil {
		return fmt.Errorf("mark entry as changed: %w", err)
	}
	return nil
}
