package transfer

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/fields"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/uploads"
	"github.com/xypep/flowshelf/internal/validation"
)

// Report says what an import did.
type Report struct {
	// Category is the category an import of a category created (nil for
	// an entry import).
	Category *store.Category
	// Entries are the entries created, in the order of the export.
	Entries []Imported
	// Notes are things that did not come along, one sentence each.
	Notes []string
}

// Imported is one entry created by an import.
type Imported struct {
	ID    int64
	Title string
}

// ImportEntries imports the entries of an entry export into a category. The
// importing member owns them; every rule for new entries applies (rights in
// the category, file rules, storage quota).
func (s *Service) ImportEntries(ctx context.Context, subject authz.Subject, path string, categoryID int64) (Report, error) {
	if !authz.Can(subject, authz.CreateEntry) {
		return Report{}, entries.ErrForbidden
	}
	a, err := Open(path, KindEntry)
	if err != nil {
		return Report{}, err
	}
	defer a.Close()
	var report Report
	for _, e := range a.Manifest.Entries {
		id, err := s.importEntry(ctx, subject, a, e, categoryID, &report)
		if err != nil {
			return report, err
		}
		report.Entries = append(report.Entries, Imported{ID: id, Title: e.Title})
	}
	return report, nil
}

// ImportCategory creates the categories of a category export below parent
// (nil for the top level) and imports their entries. A category whose
// address is taken at that level gets a free one ("farms-2"). An entry that
// cannot be imported is skipped with a note; the others still come.
func (s *Service) ImportCategory(ctx context.Context, subject authz.Subject, path string, parentID *int64) (Report, error) {
	if !authz.Can(subject, authz.ManageCategories) {
		return Report{}, entries.ErrForbidden
	}
	a, err := Open(path, KindCategory)
	if err != nil {
		return Report{}, err
	}
	defer a.Close()
	cats := append([]Category(nil), a.Manifest.Categories...)
	sort.SliceStable(cats, func(i, j int) bool { return depth(cats[i].Path) < depth(cats[j].Path) })
	if len(cats) == 0 || cats[0].Path != "" {
		return Report{}, problem("The export is damaged: the exported category is missing.")
	}
	var report Report
	ids := map[string]int64{}
	for _, c := range cats {
		parent := parentID
		if c.Path != "" {
			id, ok := ids[parentPath(c.Path)]
			if !ok {
				return report, problem("The export is damaged: the category above %q is missing.", c.Path)
			}
			parent = &id
		}
		created, err := s.importCategory(ctx, c, parent, &report)
		if err != nil {
			return report, err
		}
		if c.Path == "" {
			report.Category = &created
		}
		ids[c.Path] = created.ID
	}
	for _, e := range a.Manifest.Entries {
		categoryID, ok := ids[e.Category]
		if !ok {
			report.Notes = append(report.Notes, fmt.Sprintf("“%s” was skipped: its category is not in the export.", e.Title))
			continue
		}
		id, err := s.importEntry(ctx, subject, a, e, categoryID, &report)
		var damaged *Error
		switch {
		case errors.As(err, &damaged):
			return report, err
		case err != nil:
			msg, known := entryProblem(err)
			if !known {
				return report, err
			}
			report.Notes = append(report.Notes, fmt.Sprintf("“%s” was skipped: %s", e.Title, msg))
			continue
		}
		report.Entries = append(report.Entries, Imported{ID: id, Title: e.Title})
	}
	return report, nil
}

func depth(path string) int {
	if path == "" {
		return 0
	}
	return strings.Count(path, "/") + 1
}

func parentPath(path string) string {
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[:i]
	}
	return ""
}

// importCategory creates one category with its fields.
func (s *Service) importCategory(ctx context.Context, c Category, parentID *int64, report *Report) (store.Category, error) {
	params := categories.Params{
		ParentID: parentID, Name: c.Name, Slug: c.Slug, Description: c.Description,
		Visibility: store.CategoryVisibility(c.Visibility), UploadTypes: c.UploadTypes, TextContents: c.TextContents,
	}
	if c.UploadLimit > 0 {
		params.UploadLimit = fmt.Sprint(c.UploadLimit)
	}
	if params.Visibility == store.CategoryRoles {
		known, err := s.knownRoles(ctx)
		if err != nil {
			return store.Category{}, err
		}
		for _, key := range c.Roles {
			if known[key] {
				params.Roles = append(params.Roles, key)
			}
		}
		if len(params.Roles) == 0 {
			// No such role here: members is the narrowest rule left.
			params.Visibility = store.CategoryMembers
			report.Notes = append(report.Notes, fmt.Sprintf("“%s” was limited to roles this instance does not have; it is visible to members now. Check its settings.", c.Name))
		}
	}
	tree, err := s.categories.Tree(ctx)
	if err != nil {
		return store.Category{}, err
	}
	params.Name, params.Slug = freeName(tree, parentID, params.Name, params.Slug)
	created, err := s.categories.Create(ctx, params)
	if err != nil {
		var problems validation.Errors
		if errors.As(err, &problems) {
			return store.Category{}, problem("The category “%s” cannot be created: %s", c.Name, joinProblems(problems))
		}
		return store.Category{}, err
	}
	for _, f := range c.Fields {
		_, err := s.fields.Define(ctx, created.ID, fields.Params{
			Label: f.Label, Type: store.FieldType(f.Type), Required: f.Required, Unit: f.Unit, Options: f.Options,
		})
		if err != nil {
			var problems validation.Errors
			if errors.As(err, &problems) {
				report.Notes = append(report.Notes, fmt.Sprintf("The field “%s” of “%s” was skipped: %s", f.Label, c.Name, joinProblems(problems)))
				continue
			}
			return store.Category{}, err
		}
	}
	return created, nil
}

func (s *Service) knownRoles(ctx context.Context) (map[string]bool, error) {
	roles, err := s.q.ListRoles(ctx)
	if err != nil {
		return nil, fmt.Errorf("list roles: %w", err)
	}
	known := map[string]bool{}
	for _, r := range roles {
		known[r.Key] = r.Key != store.RoleAdmin
	}
	return known, nil
}

// freeName keeps name and address unless another category at that level
// uses the address; then both get a number ("Farms (2)", "farms-2").
func freeName(tree *categories.Tree, parentID *int64, name, slug string) (string, string) {
	if slug == "" {
		slug = categories.Slugify(name)
	}
	prefix := ""
	if parentID != nil {
		if parent := tree.ByID(*parentID); parent != nil {
			prefix = parent.Path + "/"
		}
	}
	if tree.ByPath(prefix+slug) == nil {
		return name, slug
	}
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s-%d", slug, n)
		if tree.ByPath(prefix+candidate) == nil {
			return fmt.Sprintf("%s (%d)", name, n), candidate
		}
	}
}

// importEntry creates one entry: the oldest version with the entry, every
// later one as a new version, then the dates of the export.
func (s *Service) importEntry(ctx context.Context, subject authz.Subject, a *Archive, e Entry, categoryID int64, report *Report) (int64, error) {
	tree, err := s.categories.Tree(ctx)
	if err != nil {
		return 0, err
	}
	node := tree.ByID(categoryID)
	if node == nil {
		return 0, entries.ErrNotFound
	}
	form, err := s.fieldForm(ctx, node, e, report)
	if err != nil {
		return 0, err
	}
	var started []string
	discard := func() {
		for _, id := range started {
			// Best effort: what stays is removed with the other idle uploads.
			_ = s.uploads.Cancel(context.WithoutCancel(ctx), subject, id)
		}
	}
	keep, publish := true, e.Status == string(store.EntryPublished)
	anonymous := e.AnonymousDownload
	in := entries.Input{
		CategoryID: categoryID, Title: e.Title, Description: e.Description,
		Visibility: store.EntryVisibility(e.Visibility), OriginalAuthor: e.OriginalAuthor,
		SourceURL: e.SourceURL, License: e.License, AnonymousDownload: &anonymous,
		Videos: videoLinks(e.Videos), Tags: strings.Join(e.Tags, ", "),
		KeepVersions: &keep, Form: form, Publish: publish,
	}
	for _, img := range e.Images {
		id, err := s.upload(ctx, subject, a, img.File, img.Name, img.Size, img.SHA256, func(name string, size int64) (uploads.Upload, error) {
			return s.uploads.CreatePicture(ctx, subject, name, size)
		})
		if err != nil {
			discard()
			return 0, err
		}
		started = append(started, id)
		in.Images = append(in.Images, id)
	}
	if len(e.Versions) > 0 {
		first := e.Versions[0]
		in.VersionLabel, in.Changelog = first.Label, first.Changelog
		ids, texts, err := s.versionContent(ctx, subject, a, first, categoryID)
		started = append(started, ids...)
		if err != nil {
			discard()
			return 0, err
		}
		in.Uploads, in.Texts = ids, texts
	}
	entryID, err := s.entries.Create(ctx, subject, in)
	if err != nil {
		discard()
		return 0, err
	}
	for _, v := range e.Versions[min(1, len(e.Versions)):] {
		if err := s.addVersion(ctx, subject, a, entryID, categoryID, v); err != nil {
			// The entry exists without its later versions: better gone than
			// half there.
			_ = s.entries.Delete(context.WithoutCancel(ctx), subject, entryID)
			return 0, err
		}
	}
	if err := s.restoreDates(ctx, entryID, e); err != nil {
		return 0, err
	}
	return entryID, nil
}

// addVersion adds a later version. Files and texts the current version
// already has (same name or title and same content) are carried over
// instead of being stored again.
func (s *Service) addVersion(ctx context.Context, subject authz.Subject, a *Archive, entryID, categoryID int64, v Version) error {
	current, err := s.entries.Get(ctx, subject, entryID)
	if err != nil {
		return err
	}
	in := entries.VersionInput{Label: v.Label, Changelog: v.Changelog}
	var fresh []File
	for _, f := range v.Files {
		if id := keptFile(current.Files, f); id != 0 {
			in.Keep = append(in.Keep, id)
		} else {
			fresh = append(fresh, f)
		}
	}
	var freshTexts []Text
	for _, t := range v.Texts {
		if id := keptText(current.Texts, t); id != 0 {
			in.KeepTexts = append(in.KeepTexts, id)
		} else {
			freshTexts = append(freshTexts, t)
		}
	}
	ids, texts, err := s.versionContent(ctx, subject, a, Version{Files: fresh, Texts: freshTexts}, categoryID)
	if err != nil {
		for _, id := range ids {
			_ = s.uploads.Cancel(context.WithoutCancel(ctx), subject, id)
		}
		return err
	}
	in.Uploads, in.Texts = ids, texts
	if err := s.entries.AddVersion(ctx, subject, entryID, in); err != nil {
		for _, id := range ids {
			_ = s.uploads.Cancel(context.WithoutCancel(ctx), subject, id)
		}
		return err
	}
	return nil
}

func keptFile(current []store.EntryFile, f File) int64 {
	for _, c := range current {
		if c.Name == f.Name && c.BlobHash == f.SHA256 {
			return c.ID
		}
	}
	return 0
}

func keptText(current []entries.Text, t Text) int64 {
	for _, c := range current {
		if c.Title == t.Title && c.Format == t.Format && c.Hash == t.SHA256 {
			return c.ID
		}
	}
	return 0
}

// versionContent uploads the files of a version and reads its texts. The
// IDs of the uploads that were started come back even on failure.
func (s *Service) versionContent(ctx context.Context, subject authz.Subject, a *Archive, v Version, categoryID int64) ([]string, []entries.TextInput, error) {
	var ids []string
	for _, f := range v.Files {
		id, err := s.upload(ctx, subject, a, f.File, f.Name, f.Size, f.SHA256, func(name string, size int64) (uploads.Upload, error) {
			return s.uploads.CreateIn(ctx, subject, categoryID, name, size)
		})
		if err != nil {
			return ids, nil, err
		}
		ids = append(ids, id)
	}
	var texts []entries.TextInput
	for _, t := range v.Texts {
		body, err := a.readText(t.File, t.Size, entries.TextMaxBytes)
		if err != nil {
			return ids, nil, err
		}
		texts = append(texts, entries.TextInput{Title: t.Title, Format: t.Format, Body: body})
	}
	return ids, texts, nil
}

// upload stores one member of the archive as an upload of the subject and
// checks that it holds what the manifest says.
func (s *Service) upload(ctx context.Context, subject authz.Subject, a *Archive, member, name string, size int64, hash string,
	create func(name string, size int64) (uploads.Upload, error)) (string, error) {
	f, err := a.file(member, size)
	if err != nil {
		return "", err
	}
	up, err := create(name, size)
	if err != nil {
		return "", &fileError{name: name, err: err}
	}
	if !up.Complete {
		up, err = s.appendMember(ctx, subject, up.ID, f, size)
		if err != nil {
			_ = s.uploads.Cancel(context.WithoutCancel(ctx), subject, up.ID)
			return "", err
		}
	}
	if up.BlobHash != hash {
		_ = s.uploads.Cancel(context.WithoutCancel(ctx), subject, up.ID)
		return "", problem("The export is damaged: %s does not hold what its description says.", member)
	}
	return up.ID, nil
}

func (s *Service) appendMember(ctx context.Context, subject authz.Subject, id string, f *zip.File, size int64) (uploads.Upload, error) {
	rc, err := f.Open()
	if err != nil {
		return uploads.Upload{ID: id}, problem("The export is damaged: %s cannot be read.", f.Name)
	}
	defer rc.Close()
	up, err := s.uploads.Append(ctx, subject, id, 0, io.LimitReader(rc, size+1))
	switch {
	case errors.Is(err, uploads.ErrTooMuchData), errors.Is(err, uploads.ErrInterrupted):
		return uploads.Upload{ID: id}, problem("The export is damaged: %s cannot be read.", f.Name)
	case err != nil:
		return uploads.Upload{ID: id}, err
	case !up.Complete:
		return uploads.Upload{ID: id}, problem("The export is damaged: %s is cut short.", f.Name)
	}
	return up, nil
}

// fieldForm turns the field values of the export into the form inputs of
// the target category. Values whose field or option does not exist there
// are left out with a note.
func (s *Service) fieldForm(ctx context.Context, node *categories.Node, e Entry, report *Report) (url.Values, error) {
	if len(e.Fields) == 0 {
		return nil, nil
	}
	defs, err := s.fields.Effective(ctx, node)
	if err != nil {
		return nil, err
	}
	values := fields.Values{}
	for _, fv := range e.Fields {
		def, ok := findField(defs, fv)
		if !ok {
			report.Notes = append(report.Notes, fmt.Sprintf("“%s”: the field “%s” does not exist in this category; its value was left out.", e.Title, fv.Field))
			continue
		}
		v, ok := fieldValueOf(def, fv)
		if !ok {
			report.Notes = append(report.Notes, fmt.Sprintf("“%s”: the value of “%s” does not fit this category; it was left out.", e.Title, fv.Field))
			continue
		}
		values[def.ID] = v
	}
	return fields.Encode(defs, values), nil
}

func findField(defs []fields.Field, fv FieldValue) (fields.Field, bool) {
	for _, d := range defs {
		if strings.EqualFold(d.Label, fv.Field) && string(d.Type) == fv.Type {
			return d, true
		}
	}
	return fields.Field{}, false
}

func fieldValueOf(def fields.Field, fv FieldValue) (fields.Value, bool) {
	switch def.Type {
	case store.FieldText:
		return fields.Value{Text: fv.Text}, fv.Text != ""
	case store.FieldNumber:
		if fv.Number == nil {
			return fields.Value{}, false
		}
		return fields.Value{Number: *fv.Number}, true
	case store.FieldBool:
		if fv.Bool == nil {
			return fields.Value{}, false
		}
		return fields.Value{Bool: *fv.Bool}, true
	case store.FieldSelect, store.FieldMultiSelect:
		var ids []int64
		for _, label := range fv.Options {
			found := false
			for _, o := range def.Options {
				if strings.EqualFold(o.Label, label) {
					ids, found = append(ids, o.ID), true
					break
				}
			}
			if !found {
				return fields.Value{}, false
			}
		}
		return fields.Value{Options: ids}, len(ids) > 0
	case store.FieldDimensions:
		if len(fv.Size) < 2 || len(fv.Size) > 3 {
			return fields.Value{}, false
		}
		var size [3]float64
		copy(size[:], fv.Size)
		return fields.Value{Size: size}, true
	}
	return fields.Value{}, false
}

func videoLinks(ids []string) string {
	links := make([]string, len(ids))
	for i, id := range ids {
		links[i] = "https://www.youtube.com/watch?v=" + id
	}
	return strings.Join(links, "\n")
}

// restoreDates gives the imported entry the dates of the export.
func (s *Service) restoreDates(ctx context.Context, entryID int64, e Entry) error {
	params := store.RestoreEntryDatesParams{
		ID: entryID, CreatedAt: e.CreatedAt.Unix(), UpdatedAt: e.UpdatedAt.Unix(), KeepVersions: e.KeepVersions,
	}
	if e.PublishedAt != nil && e.Status == string(store.EntryPublished) {
		at := e.PublishedAt.Unix()
		params.PublishedAt = &at
	} else if e.Status == string(store.EntryPublished) {
		at := e.CreatedAt.Unix()
		params.PublishedAt = &at
	}
	if err := s.q.RestoreEntryDates(ctx, params); err != nil {
		return fmt.Errorf("restore entry dates: %w", err)
	}
	for _, v := range e.Versions {
		if err := s.q.RestoreVersionDate(ctx, store.RestoreVersionDateParams{EntryID: entryID, Label: v.Label, CreatedAt: v.CreatedAt.Unix()}); err != nil {
			return fmt.Errorf("restore version date: %w", err)
		}
	}
	return nil
}

// fileError is a refusal of one file of an entry by the upload rules.
type fileError struct {
	name string
	err  error
}

func (e *fileError) Error() string { return e.name + ": " + e.err.Error() }
func (e *fileError) Unwrap() error { return e.err }

// entryProblem words a refusal of the services for the import report.
func entryProblem(err error) (string, bool) {
	var problems validation.Errors
	var rule *uploads.RuleError
	var file *fileError
	if errors.As(err, &file) {
		msg, ok := entryProblem(file.err)
		return "“" + file.name + "”: " + msg, ok
	}
	switch {
	case errors.As(err, &problems):
		return joinProblems(problems), true
	case errors.As(err, &rule):
		return rule.Message(), true
	case errors.Is(err, uploads.ErrTooManyOpen):
		return "it has more files and pictures than can be uploaded at once.", true
	case errors.Is(err, entries.ErrForbidden), errors.Is(err, entries.ErrNotFound):
		return "you cannot add entries to its category.", true
	}
	return "", false
}

// Problem words an import error for the person who started it; ok is false
// for errors that are not about the archive or its content.
func Problem(err error) (string, bool) {
	var damaged *Error
	if errors.As(err, &damaged) {
		return damaged.Message, true
	}
	return entryProblem(err)
}

func joinProblems(problems validation.Errors) string {
	keys := make([]string, 0, len(problems))
	for k := range problems {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, strings.TrimSuffix(problems[k], "."))
	}
	return strings.Join(parts, "; ") + "."
}
