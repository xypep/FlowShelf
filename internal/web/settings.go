package web

import (
	"net/http"

	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/web/templates"
)

// handleGeneralSettings shows how the instance is set up: access mode,
// registration and upload limit from the config file, plus the theme.
func (s *Server) handleGeneralSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pending, err := s.users.ListPending(ctx)
	if err != nil {
		s.serverError(w, r, "list pending accounts", err)
		return
	}
	types, err := s.uploads.InstanceTypes(ctx)
	if err != nil {
		s.serverError(w, r, "load allowed file types", err)
		return
	}
	data := templates.GeneralSettings{
		Public:       s.cfg.AccessMode == config.AccessPublic,
		Registration: string(s.registration.Mode()),
		Pending:      len(pending),
		UploadLimit:  s.uploads.MaxBytes(),
		UploadTypes:  types.String(),
	}
	s.render(w, r, http.StatusOK, templates.GeneralSettingsPage(s.pageWithFlash(w, r, "Settings"), data))
}
