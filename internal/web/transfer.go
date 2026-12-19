package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/transfer"
	"github.com/xypep/flowshelf/internal/users"
	"github.com/xypep/flowshelf/web/templates"
)

// ---------- Forms that carry a large file ----------

// streamedPaths take a ZIP file in a form. Their body is read part by part
// while it arrives instead of being parsed into memory, and may be as large
// as one upload.
var streamedPaths = map[string]bool{
	templates.EntryImportPath:    true,
	templates.CategoryImportPath: true,
	templates.SetupRestorePath:   true,
}

func isStreamedForm(r *http.Request) bool {
	if r.Method != http.MethodPost || !streamedPaths[r.URL.Path] {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mediaType == "multipart/form-data"
}

type multipartKey struct{}

// streamedToken reads the CSRF token of a streamed form: it is the first
// part (CSRFField comes first in every form). The reader is kept for the
// handler, which goes on with the next parts.
func streamedToken(r *http.Request) (string, *http.Request) {
	mr, err := r.MultipartReader()
	if err != nil {
		return "", r
	}
	r = r.WithContext(context.WithValue(r.Context(), multipartKey{}, mr))
	part, err := mr.NextPart()
	if err != nil || part.FormName() != csrfField {
		return "", r
	}
	token, err := io.ReadAll(io.LimitReader(part, 256))
	if err != nil {
		return "", r
	}
	return string(token), r
}

const (
	maxStreamedFields = 10
	maxFieldBytes     = 4 << 10
)

// errNoFile means the form arrived without a file.
var errNoFile = errors.New("no file in the form")

// readStreamedForm reads the small fields of a streamed form and stores its
// file (the part named "file") in a temporary file of the store. The caller
// removes the file.
func (s *Server) readStreamedForm(r *http.Request) (url.Values, string, error) {
	mr, ok := r.Context().Value(multipartKey{}).(*multipart.Reader)
	if !ok {
		var err error
		if mr, err = r.MultipartReader(); err != nil {
			return nil, "", fmt.Errorf("read form: %w", err)
		}
	}
	values := url.Values{}
	for n := 0; ; n++ {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return values, "", errNoFile
		}
		if err != nil {
			return values, "", fmt.Errorf("read form: %w", err)
		}
		if part.FormName() == "file" {
			if part.FileName() == "" {
				return values, "", errNoFile
			}
			path, err := s.spool(part)
			return values, path, err
		}
		if n >= maxStreamedFields {
			return values, "", errors.New("read form: too many fields")
		}
		data, err := io.ReadAll(io.LimitReader(part, maxFieldBytes))
		if err != nil {
			return values, "", fmt.Errorf("read form: %w", err)
		}
		values.Add(part.FormName(), string(data))
	}
}

// spool writes an incoming file to the store's temporary folder.
func (s *Server) spool(part io.Reader) (string, error) {
	dir, err := s.files.TempDir()
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "import-*.zip")
	if err != nil {
		return "", fmt.Errorf("create temporary file: %w", err)
	}
	_, copyErr := io.Copy(f, part)
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		os.Remove(f.Name())
		return "", errors.Join(copyErr, closeErr)
	}
	return f.Name(), nil
}

// fileProblem words a failed file field, or returns "" when the cause is
// not the person's: the caller then answers with a server error.
func (s *Server) fileProblem(err error) string {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.Is(err, errNoFile):
		return "Choose a ZIP file."
	case errors.As(err, &tooLarge):
		return "The file is larger than " + templates.FormatBytes(s.cfg.UploadMaxBytes) + "."
	}
	if msg, ok := transfer.Problem(err); ok {
		return msg
	}
	return ""
}

// ---------- Exports ----------

// streamZip sends an archive. Once the first bytes are out the status
// cannot change any more; a failure then aborts the connection, so the
// browser reports a failed download instead of keeping a broken file.
func (s *Server) streamZip(w http.ResponseWriter, r *http.Request, name, what string, write func(context.Context, io.Writer) error) {
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", attachment(name))
	h.Set("Cache-Control", "private, no-store")
	noIndex(w)
	if err := write(r.Context(), w); err != nil {
		if r.Context().Err() == nil {
			s.log.Error("export failed", "what", what, "error", err)
		}
		panic(http.ErrAbortHandler)
	}
}

// exportProblem answers a refused export.
func (s *Server) exportProblem(w http.ResponseWriter, r *http.Request, what string, err error) {
	switch {
	case errors.Is(err, entries.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
	case errors.Is(err, entries.ErrSignInRequired):
		s.redirectToLogin(w, r)
	case errors.Is(err, entries.ErrForbidden), errors.Is(err, transfer.ErrNotAdmin):
		s.renderError(w, r, http.StatusForbidden)
	default:
		s.serverError(w, r, "prepare "+what+" export", err)
	}
}

// handleEntryExport sends an entry in the native format.
func (s *Server) handleEntryExport(w http.ResponseWriter, r *http.Request) {
	x, err := s.transfer.PrepareEntry(r.Context(), subject(r), positiveID(chi.URLParam(r, "id")))
	if err != nil {
		s.exportProblem(w, r, "entry", err)
		return
	}
	s.streamZip(w, r, x.Name, "entry", x.WriteTo)
}

// handleCategoryExport sends a category with everything below it.
func (s *Server) handleCategoryExport(w http.ResponseWriter, r *http.Request) {
	x, err := s.transfer.PrepareCategory(r.Context(), subject(r), positiveID(chi.URLParam(r, "id")))
	if err != nil {
		s.exportProblem(w, r, "category", err)
		return
	}
	s.streamZip(w, r, x.Name, "category", x.WriteTo)
}

// handleVersionZip sends all files and texts of a version as one plain ZIP
// ("Download v2 (ZIP)"). It counts like downloading each file.
func (s *Server) handleVersionZip(w http.ResponseWriter, r *http.Request) {
	ctx, who := r.Context(), subject(r)
	entryID, versionID := positiveID(chi.URLParam(r, "id")), positiveID(chi.URLParam(r, "version"))
	e, err := s.entries.Get(ctx, who, entryID)
	if err == nil && !e.CanDownload {
		err = entries.ErrForbidden
		if who.UserID == 0 {
			err = entries.ErrSignInRequired
		}
	}
	if err != nil {
		s.exportProblem(w, r, "version", err)
		return
	}
	var version *entries.Version
	for i := range e.Versions {
		if e.Versions[i].ID == versionID {
			version = &e.Versions[i]
		}
	}
	if version == nil || len(version.Files)+len(version.Texts) == 0 {
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	var members []transfer.PlainFile
	for _, f := range version.Files {
		members = append(members, transfer.PlainFile{Name: f.Name, Hash: f.BlobHash})
	}
	for _, t := range version.Texts {
		body, err := s.entries.TextBody(ctx, who, entryID, t.ID)
		if err != nil {
			s.serverError(w, r, "read text for version zip", err)
			return
		}
		members = append(members, transfer.PlainFile{Name: textFileName(t.Name()), Text: true, Body: body.Body})
	}
	if err := s.entries.CountVersionDownload(ctx, entryID, versionID); err != nil {
		s.log.Error("count version download", "entry", entryID, "version", versionID, "error", err)
	}
	name := categories.Slugify(e.Title)
	if name == "" {
		name = "entry"
	}
	name += "-" + textFileName(version.Label)
	name = strings.TrimSuffix(name, ".txt") + ".zip"
	s.streamZip(w, r, name, "version", func(ctx context.Context, out io.Writer) error {
		return transfer.WritePlain(ctx, out, s.files, time.Unix(version.CreatedAt, 0), members)
	})
}

// handleInstanceExportPage offers the instance export to admins.
func (s *Server) handleInstanceExportPage(w http.ResponseWriter, r *http.Request) {
	if subject(r).Level != authz.Admin {
		s.renderError(w, r, http.StatusForbidden)
		return
	}
	s.render(w, r, http.StatusOK, templates.InstanceExportPage(s.page(r, "Export"), ""))
}

// handleInstanceExport sends the confidential export of the whole
// instance after asking the admin for their password again.
func (s *Server) handleInstanceExport(w http.ResponseWriter, r *http.Request) {
	who := subject(r)
	if who.Level != authz.Admin {
		s.renderError(w, r, http.StatusForbidden)
		return
	}
	id := identity(r)
	if _, err := s.users.Authenticate(r.Context(), id.User.Username, r.PostFormValue("password")); err != nil {
		if !errors.Is(err, users.ErrInvalidCredentials) {
			s.serverError(w, r, "check password for export", err)
			return
		}
		s.log.Warn("instance export refused: wrong password", "user", id.User.Username)
		s.render(w, r, http.StatusUnprocessableEntity, templates.InstanceExportPage(s.page(r, "Export"), "The password is not right."))
		return
	}
	snap, err := s.instance.Prepare(r.Context(), who)
	if err != nil {
		s.exportProblem(w, r, "instance", err)
		return
	}
	defer snap.Close()
	s.log.Info("instance exported", "user", id.User.Username)
	s.streamZip(w, r, snap.Name, "instance", snap.WriteTo)
}

// ---------- Imports ----------

// handleEntryImportForm shows the "From ZIP" tab.
func (s *Server) handleEntryImportForm(w http.ResponseWriter, r *http.Request) {
	form, err := s.entryImportForm(r)
	if err != nil {
		s.serverError(w, r, "load categories", err)
		return
	}
	if id := positiveID(r.URL.Query().Get("category")); id != 0 {
		form.CategoryID = id
	}
	s.render(w, r, http.StatusOK, templates.EntryImportPage(s.page(r, "Import entry"), form))
}

func (s *Server) entryImportForm(r *http.Request) (templates.EntryImportForm, error) {
	tree, err := s.categories.Tree(r.Context())
	if err != nil {
		return templates.EntryImportForm{}, err
	}
	return templates.EntryImportForm{Categories: fileableCategories(tree, subject(r)), MaxBytes: s.cfg.UploadMaxBytes}, nil
}

// handleEntryImport files the entry of an export in a category. Without
// notes it goes straight to the new entry.
func (s *Server) handleEntryImport(w http.ResponseWriter, r *http.Request) {
	values, path, err := s.readStreamedForm(r)
	if path != "" {
		defer os.Remove(path)
	}
	form, loadErr := s.entryImportForm(r)
	if loadErr != nil {
		s.serverError(w, r, "load categories", loadErr)
		return
	}
	form.CategoryID = positiveID(values.Get("category"))
	refuse := func(field, msg string) {
		form.Errors = map[string]string{field: msg}
		s.render(w, r, http.StatusUnprocessableEntity, templates.EntryImportPage(s.page(r, "Import entry"), form))
	}
	if form.CategoryID == 0 && err == nil {
		refuse("category", "Choose a category.")
		return
	}
	if err != nil {
		if msg := s.fileProblem(err); msg != "" {
			refuse("file", msg)
			return
		}
		s.serverError(w, r, "receive import", err)
		return
	}
	report, err := s.transfer.ImportEntries(r.Context(), subject(r), path, form.CategoryID)
	switch {
	case errors.Is(err, entries.ErrNotFound), errors.Is(err, entries.ErrForbidden):
		refuse("category", "Choose a category you can add entries to.")
		return
	case err != nil:
		if msg := s.fileProblem(err); msg != "" {
			refuse("file", msg)
			return
		}
		s.serverError(w, r, "import entry", err)
		return
	}
	first := report.Entries[0]
	s.log.Info("entry imported", "entry", first.ID, "user", identity(r).User.Username)
	if len(report.Notes) == 0 {
		s.redirectWithFlash(w, r, templates.EntryURL(first.ID), "entry-imported")
		return
	}
	s.render(w, r, http.StatusOK, templates.ImportResultPage(s.page(r, "Entry imported"), templates.ImportResult{
		Heading: "Entry imported", Lead: "“" + first.Title + "” is in your library now.", Notes: report.Notes,
		Primary: "Open entry", PrimaryURL: templates.EntryURL(first.ID),
	}))
}

// handleCategoryImport creates the categories of an export with their
// entries.
func (s *Server) handleCategoryImport(w http.ResponseWriter, r *http.Request) {
	values, path, err := s.readStreamedForm(r)
	if path != "" {
		defer os.Remove(path)
	}
	failed := func(msg string) {
		s.render(w, r, http.StatusUnprocessableEntity, templates.ImportResultPage(s.page(r, "Import category"), templates.ImportResult{
			Heading: "Import category", Problem: msg, Back: "Back to categories", BackURL: "/settings/categories",
		}))
	}
	if err != nil {
		if msg := s.fileProblem(err); msg != "" {
			failed(msg)
			return
		}
		s.serverError(w, r, "receive import", err)
		return
	}
	var parent *int64
	if id := positiveID(values.Get("parent")); id != 0 {
		parent = &id
	}
	report, err := s.transfer.ImportCategory(r.Context(), subject(r), path, parent)
	if err != nil {
		if msg := s.fileProblem(err); msg != "" {
			failed(msg)
			return
		}
		s.serverError(w, r, "import category", err)
		return
	}
	s.log.Info("category imported", "category", report.Category.ID, "entries", len(report.Entries), "user", identity(r).User.Username)
	edit := "/settings/categories/" + fmt.Sprint(report.Category.ID)
	if len(report.Notes) == 0 {
		s.redirectWithFlash(w, r, edit, "category-imported")
		return
	}
	s.render(w, r, http.StatusOK, templates.ImportResultPage(s.page(r, "Category imported"), templates.ImportResult{
		Heading: "Category imported",
		Lead:    fmt.Sprintf("“%s” is set up with %s.", report.Category.Name, entryCount(len(report.Entries))),
		Notes:   report.Notes, Primary: "Open category settings", PrimaryURL: edit,
		Back: "Back to categories", BackURL: "/settings/categories",
	}))
}

func entryCount(n int) string {
	if n == 1 {
		return "1 entry"
	}
	return fmt.Sprintf("%d entries", n)
}

// handleSetupRestore fills a new instance from an instance export. Only
// while no account exists, like the setup form itself.
func (s *Server) handleSetupRestore(w http.ResponseWriter, r *http.Request) {
	if done, err := s.setupComplete(r); err != nil {
		s.serverError(w, r, "check setup state", err)
		return
	} else if done {
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	_, path, err := s.readStreamedForm(r)
	if path != "" {
		defer os.Remove(path)
	}
	if err == nil {
		_, err = s.instance.Restore(r.Context(), path)
	}
	if err != nil {
		msg := s.fileProblem(err)
		if msg == "" {
			s.serverError(w, r, "restore instance", err)
			return
		}
		form := templates.SetupForm{RestoreError: msg, RestoreMaxBytes: s.cfg.UploadMaxBytes}
		s.render(w, r, http.StatusUnprocessableEntity, templates.SetupPage(s.page(r, "Set up"), form))
		return
	}
	s.setupDone.Store(true)
	s.log.Info("instance restored from an export")
	s.setFlash(w, "instance-restored")
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
