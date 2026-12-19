package web

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/images"
	"github.com/xypep/flowshelf/internal/storage"
	"github.com/xypep/flowshelf/internal/store"
)

// sourceOf describes a picture of an entry to the converter. The original
// stays where the file store keeps it and is only read.
func (s *Server) sourceOf(image store.EntryImage) (images.Source, error) {
	path, err := s.files.Path(image.BlobHash)
	if err != nil {
		return images.Source{}, err
	}
	return images.Source{
		Key: image.BlobHash, Path: path,
		Info: images.Info{Width: int(image.Width), Height: int(image.Height)},
	}, nil
}

// handleEntryImage serves one preview of a picture of an entry, for example
// /e/12/images/40/card-640.avif. Only previews are served, never the
// uploaded original: they carry no metadata (camera, place, time).
//
// Who may see the entry may see its pictures; for everyone else they do
// not exist.
func (s *Server) handleEntryImage(w http.ResponseWriter, r *http.Request) {
	name, ending, _ := strings.Cut(chi.URLParam(r, "file"), ".")
	variant, knownVariant := images.VariantByName(name)
	format, knownFormat := images.ParseFormat(ending)
	entryID, imageID := positiveID(chi.URLParam(r, "id")), positiveID(chi.URLParam(r, "image"))
	if !knownVariant || !knownFormat || entryID == 0 || imageID == 0 {
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	image, err := s.entries.Image(r.Context(), subject(r), entryID, imageID)
	if errors.Is(err, entries.ErrNotFound) {
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	if err != nil {
		s.serverError(w, r, "load entry picture", err)
		return
	}
	src, err := s.sourceOf(image)
	if errors.Is(err, storage.ErrNotFound) {
		s.log.Error("picture without stored content", "entry", entryID, "picture", imageID)
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	if err != nil {
		s.serverError(w, r, "find entry picture", err)
		return
	}
	file, err := s.images.Rendition(r.Context(), src, variant, format)
	switch {
	case r.Context().Err() != nil:
		return // the visitor left while the preview was being made
	case errors.Is(err, images.ErrUnavailable):
		s.log.Error("make preview image", "error", err)
		s.renderError(w, r, http.StatusServiceUnavailable)
		return
	case err != nil:
		s.serverError(w, r, "make preview image", err)
		return
	}
	w.Header().Set("Content-Type", format.ContentType())
	// A picture never changes under its address (a new upload gets a new
	// one), so the visitor's browser may keep it. "private": whether it
	// may be seen depends on who asks.
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeFile(w, r, file)
}

// warmTimeout bounds making the previews of one entry.
const warmTimeout = 10 * time.Minute

// warmImagesOf makes the previews of an entry's pictures in the background,
// so the first visitor does not wait for them. What is missing afterwards
// is made when it is asked for.
func (s *Server) warmImagesOf(entryID int64) {
	s.background.Add(1)
	go func() {
		defer s.background.Done()
		ctx, cancel := context.WithTimeout(context.Background(), warmTimeout)
		defer cancel()
		pictures, err := s.entries.ImagesOf(ctx, entryID)
		if err != nil {
			s.log.Error("list entry pictures", "error", err)
			return
		}
		for _, picture := range pictures {
			src, err := s.sourceOf(picture)
			if err == nil {
				err = s.images.Warm(ctx, src)
			}
			if errors.Is(err, images.ErrUnavailable) {
				return
			}
			if err != nil {
				s.log.Warn("make preview images", "entry", entryID, "picture", picture.ID, "error", err)
			}
		}
	}()
}

// cleanImageCache is the hourly housekeeping step: it drops the previews
// of pictures no entry shows any more.
func (s *Server) cleanImageCache(ctx context.Context) {
	removed, err := s.images.Cleanup(ctx, func(key string) (bool, error) {
		return s.entries.ImageContentInUse(ctx, key)
	})
	if err != nil {
		s.log.Error("clean up preview images", "error", err)
	} else if removed > 0 {
		s.log.Info("unused preview images removed", "pictures", removed)
	}
}
