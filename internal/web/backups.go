package web

import (
	"context"
	"net/http"
	"time"

	"github.com/xypep/flowshelf/internal/backup"
	"github.com/xypep/flowshelf/web/templates"
)

// handleBackupsAdmin lists the kept backups and says how to restore one.
func (s *Server) handleBackupsAdmin(w http.ResponseWriter, r *http.Request) {
	data, err := s.backupsAdmin()
	if err != nil {
		s.serverError(w, r, "list backups", err)
		return
	}
	s.render(w, r, http.StatusOK, templates.BackupsAdminPage(s.pageWithFlash(w, r, "Backups"), data))
}

func (s *Server) backupsAdmin() (templates.BackupsAdmin, error) {
	list, err := s.backups.List()
	if err != nil {
		return templates.BackupsAdmin{}, err
	}
	next, err := s.backups.Due()
	if err != nil {
		return templates.BackupsAdmin{}, err
	}
	data := templates.BackupsAdmin{
		Interval: s.backups.Interval(), Keep: s.backups.Keep(), Next: next,
		Folder: s.backups.Folder(), Now: time.Now(),
	}
	for _, b := range list {
		data.Backups = append(data.Backups, templates.BackupRow{
			Name: b.Name, CreatedAt: b.Info.CreatedAt, Reason: b.Info.Reason,
			Entries: b.Info.Counts["entries"], Files: b.Info.Files, FileBytes: b.Info.FileBytes,
			DatabaseBytes: b.DatabaseBytes,
		})
	}
	return data, nil
}

// handleBackupNow makes a backup at once. It counts towards the number
// kept, like the automatic ones.
func (s *Server) handleBackupNow(w http.ResponseWriter, r *http.Request) {
	// A closed tab does not stop the backup halfway.
	b, err := s.backups.Create(context.WithoutCancel(r.Context()), backup.Manual)
	if err != nil {
		s.serverError(w, r, "make backup", err)
		return
	}
	s.log.Info("backup made", "name", b.Name, "by", identity(r).User.Username)
	s.redirectWithFlash(w, r, templates.BackupsAdminPath, "backup-made")
}
