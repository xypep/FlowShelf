package entries

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/uploads"
	"github.com/xypep/flowshelf/internal/validation"
)

// MaxImages is how many pictures one entry can show.
const MaxImages = 20

// imagesField is the form control picture problems are reported on.
const imagesField = "images"

// imageChanges is what a form does to the pictures of an entry.
type imageChanges struct {
	// attach are finished picture uploads of the acting member, in form order.
	attach []store.Upload
	// remove are IDs of pictures of this entry.
	remove []int64
	// cover is a picture of this entry that becomes its first one (0 = the
	// order stays).
	cover int64
	// added is the size of the attached pictures in bytes.
	added int64
}

// checkImages resolves the picture uploads, removals and the cover named in
// a form. Problems are added to errs; only database failures are returned.
func checkImages(ctx context.Context, q *store.Queries, subject authz.Subject, place filePlace, in Input, errs validation.Errors) (imageChanges, error) {
	var changes imageChanges
	seen := map[string]bool{}
	for _, id := range in.Images {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		row, err := uploads.Own(ctx, q, subject, id)
		switch {
		// An upload that was not made as a picture was never checked to be
		// one: it does not exist as far as this list is concerned.
		case errors.Is(err, uploads.ErrNotFound), err == nil && row.Kind != uploads.KindImage:
			errs.Add(imagesField, "An uploaded picture is no longer available. Add it again.")
		case err != nil:
			return changes, err
		case row.BlobHash == nil || row.Width == nil || row.Height == nil:
			errs.Add(imagesField, "A picture has not finished uploading. Wait for it or remove it.")
		default:
			changes.added += row.Size
			changes.attach = append(changes.attach, row)
		}
	}

	kept := 0
	if place.entryID != 0 {
		existing, err := q.ListEntryImages(ctx, place.entryID)
		if err != nil {
			return changes, fmt.Errorf("list entry pictures: %w", err)
		}
		wanted := map[int64]bool{}
		for _, id := range in.RemoveImages {
			wanted[id] = true
		}
		first := true
		for _, image := range existing {
			if wanted[image.ID] {
				changes.remove = append(changes.remove, image.ID)
				continue
			}
			kept++
			// Only a picture that stays, and is not the cover already.
			if image.ID == in.Cover && !first {
				changes.cover = image.ID
			}
			first = false
		}
	}
	if kept+len(changes.attach) > MaxImages {
		errs.Add(imagesField, fmt.Sprintf("An entry can show at most %d pictures.", MaxImages))
	}
	return changes, nil
}

// checkOwnerQuota covers uploads that are added to someone else's entry (by
// a moderator): they move into the owner's storage and must fit there. A
// member's own uploads were counted when they started.
func checkOwnerQuota(ctx context.Context, q *store.Queries, subject authz.Subject, place filePlace, files fileChanges, pictures imageChanges, errs validation.Errors) error {
	added := files.added + pictures.added
	if added == 0 || place.ownerID == subject.UserID {
		return nil
	}
	err := uploads.CheckQuota(ctx, q, place.ownerID, added)
	switch {
	case errors.Is(err, uploads.ErrQuotaExceeded) && files.added > 0:
		errs.Add(filesField, "The owner of this entry does not have enough storage left for these files.")
	case errors.Is(err, uploads.ErrQuotaExceeded):
		errs.Add(imagesField, "The owner of this entry does not have enough storage left for these pictures.")
	case err != nil:
		return err
	}
	return nil
}

// saveImages applies the checked changes: removals, then the new pictures
// at the end, then the cover. An attached upload stops being an upload; the
// content keeps its reference through the picture (migration 0013).
func saveImages(ctx context.Context, q *store.Queries, entryID int64, changes imageChanges, now int64) error {
	for _, id := range changes.remove {
		if _, err := q.DeleteEntryImage(ctx, store.DeleteEntryImageParams{ID: id, EntryID: entryID}); err != nil {
			return fmt.Errorf("remove entry picture: %w", err)
		}
	}
	for _, upload := range changes.attach {
		_, err := q.AddEntryImage(ctx, store.AddEntryImageParams{
			EntryID: entryID, BlobHash: *upload.BlobHash, Size: upload.Size,
			Width: *upload.Width, Height: *upload.Height, Now: now,
		})
		if err != nil {
			return fmt.Errorf("attach picture: %w", err)
		}
		if _, err := q.DeleteUpload(ctx, upload.ID); err != nil {
			return fmt.Errorf("finish picture upload: %w", err)
		}
	}
	if changes.cover != 0 {
		err := q.MoveEntryImageFirst(ctx, store.MoveEntryImageFirstParams{ID: changes.cover, EntryID: entryID})
		if err != nil {
			return fmt.Errorf("set cover picture: %w", err)
		}
	}
	return nil
}

// Image returns one picture of an entry the subject may see. A picture of
// an entry that is hidden from the subject is reported like a missing one.
func (s *Service) Image(ctx context.Context, subject authz.Subject, entryID, imageID int64) (store.EntryImage, error) {
	tree, err := categories.LoadTree(ctx, s.q)
	if err != nil {
		return store.EntryImage{}, err
	}
	if _, err := visible(ctx, s.q, tree, subject, entryID); err != nil {
		return store.EntryImage{}, err
	}
	image, err := s.q.GetEntryImage(ctx, store.GetEntryImageParams{ID: imageID, EntryID: entryID})
	if errors.Is(err, sql.ErrNoRows) {
		return store.EntryImage{}, ErrNotFound
	}
	if err != nil {
		return store.EntryImage{}, fmt.Errorf("load entry picture: %w", err)
	}
	return image, nil
}

// ImagesOf lists the pictures of an entry for housekeeping, without a
// subject: what it returns must not be shown to anyone as it is.
func (s *Service) ImagesOf(ctx context.Context, entryID int64) ([]store.EntryImage, error) {
	list, err := s.q.ListEntryImages(ctx, entryID)
	if err != nil {
		return nil, fmt.Errorf("list entry pictures: %w", err)
	}
	return list, nil
}

// ImageContentInUse reports whether any entry shows the content with this
// hash as a picture.
func (s *Service) ImageContentInUse(ctx context.Context, hash string) (bool, error) {
	n, err := s.q.CountImagesOfBlob(ctx, hash)
	if err != nil {
		return false, fmt.Errorf("count pictures of content: %w", err)
	}
	return n > 0, nil
}
