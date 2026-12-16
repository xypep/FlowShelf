package web

import (
	"errors"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/storage"
	"github.com/xypep/flowshelf/internal/store"
)

// activeTypes are content types a browser would run or render as a page.
// Downloads are always sent as attachments; these are also stripped of
// their type, so not even a browser that ignores that would show them.
var activeTypes = []string{"text/html", "application/xhtml+xml", "image/svg+xml", "text/xml", "application/xml", "text/javascript", "application/javascript"}

// downloadType is the Content-Type a stored file is sent with.
func downloadType(stored string) string {
	mediaType, _, _ := strings.Cut(stored, ";")
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	if mediaType == "" {
		return "application/octet-stream"
	}
	for _, active := range activeTypes {
		if mediaType == active {
			return "application/octet-stream"
		}
	}
	return stored
}

// attachment is the Content-Disposition for saving a file under its name
// (RFC 6266; names outside ASCII are sent in the filename* form).
func attachment(name string) string {
	if value := mime.FormatMediaType("attachment", map[string]string{"filename": name}); value != "" {
		return value
	}
	return "attachment"
}

// fileETag identifies the content of a file: its SHA-256. It is a strong
// validator, so clients can continue a download with If-Range.
func fileETag(file store.EntryFile) string { return `"` + file.BlobHash + `"` }

// startsDownload reports whether the request will be answered with the
// beginning of the file. That is what counts as one download: continuing
// after an interruption (Range from the middle), checking a cached copy
// (304) and HEAD do not.
func startsDownload(r *http.Request, etag string, modified time.Time) bool {
	if r.Method != http.MethodGet {
		return false
	}
	for _, candidate := range strings.Split(r.Header.Get("If-None-Match"), ",") {
		candidate = strings.TrimPrefix(strings.TrimSpace(candidate), "W/")
		if candidate == etag || candidate == "*" {
			return false // the client has the file already
		}
	}
	ranges := r.Header.Get("Range")
	if condition := r.Header.Get("If-Range"); condition != "" && condition != etag && condition != modified.UTC().Format(http.TimeFormat) {
		ranges = "" // the file changed for the client: it gets all of it again
	}
	if ranges == "" {
		return true
	}
	spec, ok := strings.CutPrefix(ranges, "bytes=")
	if !ok {
		return true // not a range the server understands: the whole file is sent
	}
	first, _, _ := strings.Cut(spec, ",")
	start, _, _ := strings.Cut(strings.TrimSpace(first), "-")
	return strings.TrimLeft(start, "0") == "" && start != ""
}

// handleDownload sends a file of an entry, for example
// /e/12/files/40/world.zip. Requests for parts of the file (Range) are
// answered, so an interrupted download continues where it stopped. The
// file is streamed from disk.
//
// Who may see the entry may download, except visitors without an account:
// they need the owner's permission for this entry and are sent to the
// sign-in page otherwise.
func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	entryID, fileID := positiveID(chi.URLParam(r, "id")), positiveID(chi.URLParam(r, "file"))
	file, err := s.entries.File(r.Context(), subject(r), entryID, fileID)
	switch {
	case errors.Is(err, entries.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
		return
	case errors.Is(err, entries.ErrSignInRequired):
		s.redirectToLogin(w, r)
		return
	case err != nil:
		s.serverError(w, r, "load file for download", err)
		return
	}
	// The name is part of the address so that tools save the file under
	// it. An address with another name is not this file.
	if !sameName(chi.URLParam(r, "name"), file.Name) {
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	content, err := s.files.Open(file.BlobHash)
	if errors.Is(err, storage.ErrNotFound) {
		s.log.Error("file without stored content", "entry", entryID, "file", fileID)
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	if err != nil {
		s.serverError(w, r, "open file for download", err)
		return
	}
	defer content.Close()

	etag, modified := fileETag(file), time.Unix(file.CreatedAt, 0)
	h := w.Header()
	h.Set("Content-Type", downloadType(file.ContentType))
	h.Set("Content-Disposition", attachment(file.Name))
	h.Set("ETag", etag)
	// May be kept by the browser, but whether it may still be read is
	// asked every time.
	h.Set("Cache-Control", "private, no-cache")
	noIndex(w) // search engines list the entry, not its files
	if startsDownload(r, etag, modified) {
		// A counter that cannot be written must not stop the download.
		if err := s.entries.CountDownload(r.Context(), entryID, fileID); err != nil {
			s.log.Error("count download", "error", err)
		}
	}
	// A range in a unit other than bytes is to be ignored (RFC 9110, 14.2),
	// not refused.
	if ranges := r.Header.Get("Range"); ranges != "" && !strings.HasPrefix(ranges, "bytes=") {
		r.Header.Del("Range")
	}
	// ServeContent answers Range, If-Range and the conditional headers and
	// copies from the file without loading it.
	http.ServeContent(w, r, "", modified, content)
}

// sameName compares the name in a download address with the name of the
// file. The router hands the segment over encoded or decoded, depending on
// how the client wrote it.
func sameName(segment, name string) bool {
	if segment == name {
		return true
	}
	decoded, err := url.PathUnescape(segment)
	return err == nil && decoded == name
}
