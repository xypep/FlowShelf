package web

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/users"
	"github.com/xypep/flowshelf/web/static"
	"github.com/xypep/flowshelf/web/templates"
)

// errSetupAlreadyDone signals that another request created the admin first.
var errSetupAlreadyDone = errors.New("setup already completed")

// setupComplete reports whether an admin account exists. The positive answer
// is cached for the lifetime of the process: admins cannot all disappear
// again (the last one is protected).
func (s *Server) setupComplete(r *http.Request) (bool, error) {
	if s.setupDone.Load() {
		return true, nil
	}
	exists, err := s.users.AdminExists(r.Context())
	if err != nil {
		return false, err
	}
	if exists {
		s.setupDone.Store(true)
	}
	return exists, nil
}

// setupGate sends every request to /setup until the first admin exists. Only
// the health check and static assets (needed to render the setup page) pass.
func (s *Server) setupGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" || strings.HasPrefix(r.URL.Path, static.Prefix) {
			next.ServeHTTP(w, r)
			return
		}
		done, err := s.setupComplete(r)
		if err != nil {
			s.serverError(w, r, "check setup state", err)
			return
		}
		if !done && r.URL.Path != "/setup" && r.URL.Path != templates.SetupRestorePath {
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleSetupForm(w http.ResponseWriter, r *http.Request) {
	if done, err := s.setupComplete(r); err != nil {
		s.serverError(w, r, "check setup state", err)
		return
	} else if done {
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	s.render(w, r, http.StatusOK, templates.SetupPage(s.page(r, "Set up"), templates.SetupForm{RestoreMaxBytes: s.cfg.UploadMaxBytes}))
}

func (s *Server) handleSetupSubmit(w http.ResponseWriter, r *http.Request) {
	if done, err := s.setupComplete(r); err != nil {
		s.serverError(w, r, "check setup state", err)
		return
	} else if done {
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	form := templates.SetupForm{
		Username:        r.PostFormValue("username"),
		Email:           r.PostFormValue("email"),
		RestoreMaxBytes: s.cfg.UploadMaxBytes,
	}
	password := r.PostFormValue("password")
	if password != r.PostFormValue("password_confirm") {
		form.Errors = map[string]string{"password_confirm": "The two passwords do not match."}
		s.render(w, r, http.StatusUnprocessableEntity, templates.SetupPage(s.page(r, "Set up"), form))
		return
	}

	// Check-and-create in one write transaction: two simultaneous submissions
	// cannot both become the first admin.
	var admin users.User
	err := db.InTx(r.Context(), s.db, func(tx *sql.Tx) error {
		admins, err := s.queries.WithTx(tx).CountAdmins(r.Context())
		if err != nil {
			return err
		}
		if admins > 0 {
			return errSetupAlreadyDone
		}
		admin, err = s.users.CreateTx(r.Context(), tx, users.CreateParams{
			Username: form.Username, Email: form.Email, Password: password,
			Role: store.RoleAdmin, Status: store.UserActive,
		})
		return err
	})
	var fieldErrs users.FieldErrors
	switch {
	case errors.As(err, &fieldErrs):
		form.Errors = fieldErrs
		s.render(w, r, http.StatusUnprocessableEntity, templates.SetupPage(s.page(r, "Set up"), form))
		return
	case errors.Is(err, errSetupAlreadyDone):
		s.setupDone.Store(true)
		s.renderError(w, r, http.StatusNotFound)
		return
	case err != nil:
		s.serverError(w, r, "create first admin", err)
		return
	}
	s.setupDone.Store(true)
	s.log.Info("setup completed", "admin", admin.Username)
	if err := s.signIn(w, r, admin.ID); err != nil {
		s.serverError(w, r, "start session after setup", err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
