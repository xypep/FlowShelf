package web

import (
	"context"
	"sync"
	"time"

	"github.com/xypep/flowshelf/internal/reposync"
	"github.com/xypep/flowshelf/internal/storage"
)

// RunBackground performs periodic housekeeping until ctx is cancelled. It is
// started once by the process next to the HTTP server.
func (s *Server) RunBackground(ctx context.Context) {
	// Repository checks have their own rhythm. RunBackground returns only
	// once a check that was under way has put its entry back in order.
	var checks sync.WaitGroup
	checks.Add(1)
	go func() {
		defer checks.Done()
		s.sync.Schedule(ctx, s.log, reposync.Tick, s.syncNudge)
	}()
	// Backups run on their own clock too; the list of files they need is
	// rebuilt first, before the cleanup could remove one of them.
	if err := s.backups.Protect(ctx); err != nil {
		s.log.Error("note the files backups need", "error", err)
	}
	checks.Add(1)
	go func() {
		defer checks.Done()
		s.backups.Run(ctx, s.log, time.Minute)
	}()
	defer checks.Wait()
	s.housekeeping(ctx)
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.housekeeping(ctx)
		}
	}
}

// housekeeping runs every hourly maintenance step once.
func (s *Server) housekeeping(ctx context.Context) {
	if removed, err := s.sessions.Cleanup(ctx); err != nil {
		s.log.Error("clean up sessions", "error", err)
	} else if removed > 0 {
		s.log.Info("expired sessions removed", "count", removed)
	}
	s.limits.sweep()
	if removed, err := s.registration.Cleanup(ctx); err != nil {
		s.log.Error("clean up invites", "error", err)
	} else if removed > 0 {
		s.log.Info("stale invites removed", "count", removed)
	}
	s.syncThumbnails(ctx)
	// Idle uploads first: what they held is then free for the store's cleanup.
	if removed, err := s.uploads.Cleanup(ctx); err != nil {
		s.log.Error("clean up uploads", "error", err)
	} else if removed > 0 {
		s.log.Info("idle uploads removed", "count", removed)
	}
	if report, err := s.files.Cleanup(ctx, storage.Grace); err != nil {
		s.log.Error("clean up the file store", "error", err)
	} else if report.Any() {
		s.log.Info("file store cleaned up", "contents", report.Blobs, "bytes", report.Bytes,
			"stray_files", report.Strays, "temporary_files", report.Temp)
	}
	s.cleanImageCache(ctx)
	if rebuilt, err := s.entries.SyncSearchIndex(ctx); err != nil {
		s.log.Error("check the search index", "error", err)
	} else if rebuilt {
		s.log.Info("search index rebuilt")
	}
	if removed, err := s.tags.Cleanup(ctx); err != nil {
		s.log.Error("clean up tags", "error", err)
	} else if removed > 0 {
		s.log.Info("unused tags removed", "count", removed)
	}
}
