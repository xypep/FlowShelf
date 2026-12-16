package web

import (
	"context"
	"time"
)

// RunBackground performs periodic housekeeping until ctx is cancelled. It is
// started once by the process next to the HTTP server.
func (s *Server) RunBackground(ctx context.Context) {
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
