package web

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/repohost"
	"github.com/xypep/flowshelf/internal/reposync"
	"github.com/xypep/flowshelf/internal/validation"
	"github.com/xypep/flowshelf/web/templates"
)

// syncAdminData loads the sync settings page.
func (s *Server) syncAdminData(r *http.Request) (templates.SyncAdmin, error) {
	overview, err := s.sync.Overview(r.Context(), subject(r))
	if err != nil {
		return templates.SyncAdmin{}, err
	}
	data := templates.SyncAdmin{Enabled: overview.Enabled, Entries: overview.Entries, Failed: overview.Failed, NewKind: string(repohost.Gitea)}
	for _, source := range overview.Sources {
		data.Sources = append(data.Sources, templates.SyncSourceRow{
			ID: source.ID, Name: source.Name, Kind: source.Kind.Label(), Address: source.BaseURL, Entries: source.Entries,
		})
	}
	for _, kind := range repohost.Kinds {
		data.Kinds = append(data.Kinds, templates.Option{Value: string(kind), Label: kind.Label()})
	}
	return data, nil
}

// renderSyncAdmin renders the page after letting the caller put back what
// was typed into a rejected form.
func (s *Server) renderSyncAdmin(w http.ResponseWriter, r *http.Request, status int, mutate func(*templates.SyncAdmin)) {
	data, err := s.syncAdminData(r)
	if err != nil {
		s.serverError(w, r, "load sync settings", err)
		return
	}
	if mutate != nil {
		mutate(&data)
	}
	s.render(w, r, status, templates.SyncAdminPage(s.pageWithFlash(w, r, "Sync sources"), data))
}

func (s *Server) handleSyncAdmin(w http.ResponseWriter, r *http.Request) {
	s.renderSyncAdmin(w, r, http.StatusOK, nil)
}

// handleSyncSwitch pauses or resumes repository sync for the instance.
func (s *Server) handleSyncSwitch(w http.ResponseWriter, r *http.Request) {
	var on bool
	switch r.PostFormValue("enabled") {
	case "1":
		on = true
	case "0":
	default:
		s.renderError(w, r, http.StatusBadRequest)
		return
	}
	if err := s.sync.SetEnabled(r.Context(), subject(r), on); err != nil {
		if errors.Is(err, reposync.ErrForbidden) {
			s.renderError(w, r, http.StatusForbidden)
			return
		}
		s.serverError(w, r, "save sync switch", err)
		return
	}
	s.log.Info("repository sync switched", "on", on, "by", subject(r).UserID)
	flash := "sync-paused"
	if on {
		flash = "sync-resumed"
		s.nudgeSync()
	}
	s.redirectWithFlash(w, r, templates.SyncAdminPath, flash)
}

func (s *Server) handleSyncSourceAdd(w http.ResponseWriter, r *http.Request) {
	kind, name, address := r.PostFormValue("kind"), r.PostFormValue("name"), r.PostFormValue("address")
	source, err := s.sync.AddSource(r.Context(), subject(r), repohost.Kind(kind), name, address)
	var fieldErrs validation.Errors
	switch {
	case errors.As(err, &fieldErrs):
		s.renderSyncAdmin(w, r, http.StatusUnprocessableEntity, func(d *templates.SyncAdmin) {
			d.NewKind, d.NewName, d.NewAddress, d.Errors = kind, name, address, fieldErrs
		})
	case errors.Is(err, reposync.ErrForbidden):
		s.renderError(w, r, http.StatusForbidden)
	case err != nil:
		s.serverError(w, r, "add sync source", err)
	default:
		s.log.Info("sync source added", "source", source.ID, "kind", source.Kind, "by", subject(r).UserID)
		s.redirectWithFlash(w, r, templates.SyncAdminPath, "sync-source-added")
	}
}

func (s *Server) handleSyncSourceRemove(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	err = s.sync.RemoveSource(r.Context(), subject(r), id)
	switch {
	case errors.Is(err, reposync.ErrSourceInUse):
		s.redirectWithFlash(w, r, templates.SyncAdminPath, "sync-source-in-use")
	case errors.Is(err, reposync.ErrForbidden):
		s.renderError(w, r, http.StatusForbidden)
	case err != nil:
		s.serverError(w, r, "remove sync source", err)
	default:
		s.log.Info("sync source removed", "source", id, "by", subject(r).UserID)
		s.redirectWithFlash(w, r, templates.SyncAdminPath, "sync-source-removed")
	}
}

// nudgeSync asks the scheduler to look for due checks now instead of at
// its next tick.
func (s *Server) nudgeSync() {
	select {
	case s.syncNudge <- struct{}{}:
	default: // one is already waiting
	}
}
