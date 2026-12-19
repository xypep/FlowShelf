package uploads

import (
	"context"
	"errors"
	"fmt"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/images"
	"github.com/xypep/flowshelf/internal/limits"
	"github.com/xypep/flowshelf/internal/store"
)

// PictureMaxBytes is the most one picture upload may weigh, whatever the
// limit for files is: pictures are shown, not downloaded, and every one of
// them is read by the converter.
const PictureMaxBytes = 32 << 20

var (
	// ErrNotAPicture means a finished picture upload cannot be read as a
	// picture (or is larger than images.MaxSide / images.MaxPixels). The
	// upload is removed.
	ErrNotAPicture = errors.New("uploads: not a picture that can be shown")
	// ErrNoPictures means this server cannot make preview images.
	ErrNoPictures = errors.New("uploads: pictures cannot be processed on this server")
)

// Pictures inspects picture files. *images.Service does.
type Pictures interface {
	Available() error
	Probe(ctx context.Context, path string) (images.Info, error)
}

// AcceptPictures lets the service take picture uploads and check them with
// p. Without it they are refused.
func (s *Service) AcceptPictures(p Pictures) { s.pictures = p }

// PictureRules are the rules for one picture: the formats the converter
// reads, and a size limit of its own. The file types of a category do not
// apply; they are about the files people download.
func (s *Service) PictureRules() limits.Rules {
	rules := limits.Rules{MaxBytes: PictureMaxBytes, Types: limits.Types(images.Extensions)}
	if s.maxBytes < rules.MaxBytes {
		rules.MaxBytes = s.maxBytes
	}
	return rules
}

// CreatePicture starts the upload of a picture for an entry. Besides
// PictureRules the member's storage quota applies. Whether the data is a
// picture shows when the upload is complete (see Append).
func (s *Service) CreatePicture(ctx context.Context, subject authz.Subject, filename string, size int64) (Upload, error) {
	if s.pictures == nil || s.pictures.Available() != nil {
		return Upload{}, &RuleError{Rule: ErrNoPictures}
	}
	return s.create(ctx, subject, KindImage, filename, size, func(*store.Queries) (limits.Rules, error) {
		return s.PictureRules(), nil
	})
}

// probe measures a finished picture upload. One that cannot be read is
// removed and reported as a *RuleError with ErrNotAPicture.
func (s *Service) probe(ctx context.Context, id, path string) (images.Info, error) {
	if s.pictures == nil {
		return images.Info{}, &RuleError{Rule: ErrNoPictures}
	}
	info, err := s.pictures.Probe(ctx, path)
	if errors.Is(err, images.ErrNotAnImage) {
		if removeErr := s.remove(ctx, id); removeErr != nil {
			return images.Info{}, removeErr
		}
		return images.Info{}, &RuleError{Rule: ErrNotAPicture}
	}
	if err != nil {
		return images.Info{}, fmt.Errorf("inspect picture: %w", err)
	}
	return info, nil
}
