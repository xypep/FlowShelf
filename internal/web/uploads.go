package web

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/uploads"
	"github.com/xypep/flowshelf/web/templates"
)

// Resumable uploads speak the tus protocol, version 1.0.0 (tus.io), with
// the extensions creation, termination and expiration:
//
//	POST   /uploads        Upload-Length, Upload-Metadata → 201, Location
//	HEAD   /uploads/{id}   → Upload-Offset, Upload-Length
//	PATCH  /uploads/{id}   Upload-Offset, body → 204, new Upload-Offset
//	DELETE /uploads/{id}   → 204
//
// The answers are for a program, not for a reader: plain status codes
// with a short text.
const (
	tusVersion    = "1.0.0"
	tusExtensions = "creation,termination,expiration"
	tusDataType   = "application/offset+octet-stream"
)

// isUploadData reports whether the request carries file data. Its body is
// not subject to the size limit of ordinary forms; the upload service
// counts every byte against the declared size.
func isUploadData(r *http.Request) bool {
	return r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, templates.UploadsPath+"/")
}

// tus sets the protocol headers and refuses requests of another version.
func (s *Server) tus(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tus-Resumable", tusVersion)
		if r.Method != http.MethodOptions && r.Header.Get("Tus-Resumable") != tusVersion {
			w.Header().Set("Tus-Version", tusVersion)
			http.Error(w, "unsupported tus version", http.StatusPreconditionFailed)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleUploadOptions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Tus-Version", tusVersion)
	w.Header().Set("Tus-Extension", tusExtensions)
	w.Header().Set("Tus-Max-Size", strconv.FormatInt(s.uploads.MaxBytes(), 10))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleUploadCreate(w http.ResponseWriter, r *http.Request) {
	size, err := strconv.ParseInt(r.Header.Get("Upload-Length"), 10, 64)
	if err != nil {
		http.Error(w, "Upload-Length is missing or not a number", http.StatusBadRequest)
		return
	}
	meta := uploadMetadata(r.Header.Get("Upload-Metadata"))
	var upload uploads.Upload
	if meta["purpose"] == uploads.KindImage {
		upload, err = s.uploads.CreatePicture(r.Context(), subject(r), meta["filename"], size)
	} else {
		upload, err = s.uploads.CreateIn(r.Context(), subject(r), positiveID(meta["category"]), meta["filename"], size)
	}
	if err != nil {
		s.uploadError(w, r, "create upload", err)
		return
	}
	s.uploadState(w, upload)
	w.Header().Set("Location", templates.UploadURL(upload.ID))
	w.WriteHeader(http.StatusCreated)
}

// uploadMetadata decodes the tus Upload-Metadata header: comma-separated
// pairs of a key and a base64 value. FlowShelf reads "filename",
// "category" (the ID of the category the entry form shows, so the rules of
// that category apply from the start) and "purpose" ("image" for a picture
// of the entry instead of a file). Pairs that cannot be decoded are skipped.
func uploadMetadata(header string) map[string]string {
	values := map[string]string{}
	for _, pair := range strings.Split(header, ",") {
		key, value, _ := strings.Cut(strings.TrimSpace(pair), " ")
		if key == "" {
			continue
		}
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(value))
		if err != nil {
			continue
		}
		if _, seen := values[key]; !seen {
			values[key] = string(decoded)
		}
	}
	return values
}

func (s *Server) handleUploadStatus(w http.ResponseWriter, r *http.Request) {
	upload, err := s.uploads.Get(r.Context(), subject(r), chi.URLParam(r, "id"))
	if err != nil {
		s.uploadError(w, r, "load upload", err)
		return
	}
	s.uploadState(w, upload)
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleUploadAppend(w http.ResponseWriter, r *http.Request) {
	if mediaType, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";"); strings.TrimSpace(mediaType) != tusDataType {
		http.Error(w, "Content-Type must be "+tusDataType, http.StatusUnsupportedMediaType)
		return
	}
	offset, err := strconv.ParseInt(r.Header.Get("Upload-Offset"), 10, 64)
	if err != nil || offset < 0 {
		http.Error(w, "Upload-Offset is missing or not a number", http.StatusBadRequest)
		return
	}
	upload, err := s.uploads.Append(r.Context(), subject(r), chi.URLParam(r, "id"), offset, r.Body)
	if err != nil {
		s.uploadError(w, r, "write upload", err)
		return
	}
	s.uploadState(w, upload)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleUploadCancel(w http.ResponseWriter, r *http.Request) {
	if err := s.uploads.Cancel(r.Context(), subject(r), chi.URLParam(r, "id")); err != nil {
		s.uploadError(w, r, "cancel upload", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// uploadState reports where an upload stands.
func (s *Server) uploadState(w http.ResponseWriter, upload uploads.Upload) {
	h := w.Header()
	h.Set("Upload-Offset", strconv.FormatInt(upload.Received, 10))
	h.Set("Upload-Length", strconv.FormatInt(upload.Size, 10))
	h.Set("Upload-Expires", upload.Expires.UTC().Format(http.TimeFormat))
}

// uploadError maps the errors of the upload service to status codes.
func (s *Server) uploadError(w http.ResponseWriter, r *http.Request, action string, err error) {
	status, text := http.StatusInternalServerError, ""
	var broken *uploads.RuleError
	switch {
	case errors.As(err, &broken):
		// The text is shown to the member next to the file.
		status, text = http.StatusRequestEntityTooLarge, broken.Message()
		if !errors.Is(err, uploads.ErrTooLarge) && !errors.Is(err, uploads.ErrQuotaExceeded) {
			// The wrong type, or not the picture it claims to be.
			status = http.StatusUnsupportedMediaType
		}
	case errors.Is(err, uploads.ErrNotFound):
		status, text = http.StatusNotFound, "upload not found"
	case errors.Is(err, uploads.ErrForbidden):
		status, text = http.StatusForbidden, "not allowed to upload"
	case errors.Is(err, uploads.ErrTooLarge):
		status, text = http.StatusRequestEntityTooLarge, "file is larger than allowed"
	case errors.Is(err, uploads.ErrInvalidSize):
		status, text = http.StatusBadRequest, "invalid Upload-Length"
	case errors.Is(err, uploads.ErrTooManyOpen):
		status, text = http.StatusTooManyRequests, "too many unfinished uploads"
	case errors.Is(err, uploads.ErrOffsetMismatch):
		status, text = http.StatusConflict, "Upload-Offset does not match the upload"
	case errors.Is(err, uploads.ErrBusy):
		status, text = http.StatusLocked, "upload is being written by another request"
	case errors.Is(err, uploads.ErrTooMuchData):
		status, text = http.StatusRequestEntityTooLarge, "more data than the declared size"
	case errors.Is(err, uploads.ErrInterrupted):
		// The connection is gone; the status is for the log.
		status, text = http.StatusBadRequest, "upload was interrupted"
	}
	if status == http.StatusInternalServerError {
		s.log.Error(action, "error", err, "route", routeOf(r))
		text = "internal error"
	}
	http.Error(w, text, status)
}
