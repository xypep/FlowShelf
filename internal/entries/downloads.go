package entries

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/store"
)

// dayLayout is how days are written in the statistics (UTC).
const dayLayout = "2006-01-02"

// File returns one file of an entry for downloading. An entry the subject
// may not see, and a file that is not part of it, are ErrNotFound. A
// visitor without an account who can see the entry but may not download
// from it gets ErrSignInRequired.
func (s *Service) File(ctx context.Context, subject authz.Subject, entryID, fileID int64) (store.EntryFile, error) {
	tree, err := categories.LoadTree(ctx, s.q)
	if err != nil {
		return store.EntryFile{}, err
	}
	entry, err := visible(ctx, s.q, tree, subject, entryID)
	if err != nil {
		return store.EntryFile{}, err
	}
	file, err := s.q.GetFileOfEntry(ctx, store.GetFileOfEntryParams{ID: fileID, EntryID: entryID})
	if errors.Is(err, sql.ErrNoRows) {
		return store.EntryFile{}, ErrNotFound
	}
	if err != nil {
		return store.EntryFile{}, fmt.Errorf("load entry file: %w", err)
	}
	if !authz.CanDownloadFrom(subject, facts(entry), tree.ByID(entry.CategoryID).Audience) {
		return store.EntryFile{}, ErrSignInRequired
	}
	return file, nil
}

// CountDownload notes that a download of a file has started: on the file,
// on its entry and on the day. The caller has checked the right to
// download (File). A file that has disappeared meanwhile is not counted.
func (s *Service) CountDownload(ctx context.Context, entryID, fileID int64) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		counted, err := q.CountFileDownload(ctx, store.CountFileDownloadParams{ID: fileID, EntryID: entryID})
		if err != nil {
			return fmt.Errorf("count file download: %w", err)
		}
		if counted == 0 {
			return nil
		}
		if err := q.CountEntryDownload(ctx, entryID); err != nil {
			return fmt.Errorf("count entry download: %w", err)
		}
		day := s.now().UTC().Format(dayLayout)
		if err := q.CountDailyDownload(ctx, store.CountDailyDownloadParams{EntryID: entryID, Day: day}); err != nil {
			return fmt.Errorf("count download of the day: %w", err)
		}
		return nil
	})
}

// CountVersionDownload notes that a version was fetched as one ZIP: once
// on the entry and the day, and once on every file in it. The caller has
// checked the right to download.
func (s *Service) CountVersionDownload(ctx context.Context, entryID, versionID int64) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.CountVersionFileDownloads(ctx, store.CountVersionFileDownloadsParams{VersionID: versionID, EntryID: entryID}); err != nil {
			return fmt.Errorf("count file downloads: %w", err)
		}
		if err := q.CountEntryDownload(ctx, entryID); err != nil {
			return fmt.Errorf("count entry download: %w", err)
		}
		day := s.now().UTC().Format(dayLayout)
		if err := q.CountDailyDownload(ctx, store.CountDailyDownloadParams{EntryID: entryID, Day: day}); err != nil {
			return fmt.Errorf("count download of the day: %w", err)
		}
		return nil
	})
}
