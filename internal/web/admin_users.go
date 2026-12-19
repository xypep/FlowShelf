package web

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/registration"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/users"
	"github.com/xypep/flowshelf/web/templates"
)

const usersAdminPath = "/settings/users"

// usersAdminData loads everything the "Users & roles" page shows.
func (s *Server) usersAdminData(r *http.Request) (templates.UsersAdmin, error) {
	ctx := r.Context()
	mode := s.registration.Mode()
	data := templates.UsersAdmin{
		RegistrationMode: string(mode),
		InviteNeeded:     mode.InviteRequired(),
		ApprovalNeeded:   mode.ApprovalRequired(),
		NewRole:          store.RoleViewer,
	}
	roles, err := s.users.ListRoles(ctx)
	if err != nil {
		return data, err
	}
	names := make(map[string]string, len(roles))
	for _, role := range roles {
		names[role.Key] = role.Name
		data.Roles = append(data.Roles, templates.RoleOption{
			Key: role.Key, Name: role.Name, Level: string(role.Level),
			IsCustom: role.IsCustom, IsAdmin: role.Level == store.LevelAdmin,
		})
	}
	all, err := s.users.List(ctx)
	if err != nil {
		return data, err
	}
	self := subject(r).UserID
	for _, u := range all {
		row := templates.UserRow{
			ID: u.ID, Username: u.Username, Status: string(u.Status),
			RoleKey: u.Role, RoleName: names[u.Role], CreatedAt: u.CreatedAt, IsSelf: u.ID == self,
		}
		if u.Email != nil {
			row.Email = *u.Email
		}
		if u.LastLoginAt != nil {
			row.LastLogin = *u.LastLoginAt
		}
		if u.Status == store.UserPending {
			data.Pending = append(data.Pending, row)
		} else {
			data.Users = append(data.Users, row)
		}
	}
	invites, err := s.registration.ListInvites(ctx)
	if err != nil {
		return data, err
	}
	for _, inv := range invites {
		data.Invites = append(data.Invites, templates.InviteRow{
			ID: inv.ID, RoleName: names[inv.Role], Note: inv.Note,
			Status: s.registration.InviteStatus(inv), CreatedAt: inv.CreatedAt, ExpiresAt: inv.ExpiresAt,
		})
	}
	return data, nil
}

// renderUsersAdmin renders the page after letting the caller add form state.
func (s *Server) renderUsersAdmin(w http.ResponseWriter, r *http.Request, status int, mutate func(*templates.UsersAdmin)) {
	data, err := s.usersAdminData(r)
	if err != nil {
		s.serverError(w, r, "load users page", err)
		return
	}
	if mutate != nil {
		mutate(&data)
	}
	s.render(w, r, status, templates.UsersAdminPage(s.pageWithFlash(w, r, "Users & roles"), data))
}

func (s *Server) handleUsersAdmin(w http.ResponseWriter, r *http.Request) {
	s.renderUsersAdmin(w, r, http.StatusOK, nil)
}

func (s *Server) handleUserCreate(w http.ResponseWriter, r *http.Request) {
	params := users.CreateParams{
		Username: r.PostFormValue("username"),
		Email:    r.PostFormValue("email"),
		Password: r.PostFormValue("password"),
		Role:     r.PostFormValue("role"),
		Status:   store.UserActive,
	}
	created, err := s.users.Create(r.Context(), params)
	var fieldErrs users.FieldErrors
	if errors.As(err, &fieldErrs) {
		s.renderUsersAdmin(w, r, http.StatusUnprocessableEntity, func(d *templates.UsersAdmin) {
			d.NewUsername, d.NewEmail, d.NewRole, d.Errors = params.Username, params.Email, params.Role, fieldErrs
		})
		return
	}
	if err != nil {
		s.serverError(w, r, "create account", err)
		return
	}
	s.log.Info("account created by admin", "user_id", created.ID, "by", subject(r).UserID)
	s.redirectWithFlash(w, r, usersAdminPath, "user-created")
}

// userIDParam reads the {id} URL parameter.
func userIDParam(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	return id, err == nil && id > 0
}

// userChange runs one of the per-account admin actions and redirects back
// with the matching message.
func (s *Server) userChange(success string, change func(r *http.Request, id int64) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := userIDParam(r)
		if !ok {
			s.renderError(w, r, http.StatusNotFound)
			return
		}
		err := change(r, id)
		var fieldErrs users.FieldErrors
		switch {
		case err == nil:
			s.redirectWithFlash(w, r, usersAdminPath, success)
		case errors.Is(err, users.ErrLastAdmin):
			s.redirectWithFlash(w, r, usersAdminPath, "last-admin")
		case errors.Is(err, users.ErrNotFound):
			s.redirectWithFlash(w, r, usersAdminPath, "not-found")
		case errors.Is(err, users.ErrInvalidTransition), errors.As(err, &fieldErrs):
			s.redirectWithFlash(w, r, usersAdminPath, "not-allowed")
		default:
			s.serverError(w, r, "change account", err)
		}
	}
}

func (s *Server) changeApprove(r *http.Request, id int64) error {
	return s.users.Approve(r.Context(), id)
}

// changeReject removes a registration that is still pending. Accounts that
// were already approved are disabled instead, never deleted here.
func (s *Server) changeReject(r *http.Request, id int64) error {
	user, err := s.users.Get(r.Context(), id)
	if err != nil {
		return err
	}
	if user.Status != store.UserPending {
		return users.ErrInvalidTransition
	}
	return s.users.Delete(r.Context(), id)
}

func (s *Server) changeDisable(r *http.Request, id int64) error {
	if err := s.users.SetStatus(r.Context(), id, store.UserDisabled); err != nil {
		return err
	}
	return s.sessions.DestroyAllForUser(r.Context(), id)
}

func (s *Server) changeEnable(r *http.Request, id int64) error {
	return s.users.SetStatus(r.Context(), id, store.UserActive)
}

func (s *Server) changeRole(r *http.Request, id int64) error {
	return s.users.SetRole(r.Context(), id, r.PostFormValue("role"))
}

func (s *Server) handleRoleUpdate(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	err := s.users.UpdateCustomRole(r.Context(), key, r.PostFormValue("name"), store.RoleLevel(r.PostFormValue("level")))
	var fieldErrs users.FieldErrors
	switch {
	case errors.As(err, &fieldErrs):
		s.renderUsersAdmin(w, r, http.StatusUnprocessableEntity, func(d *templates.UsersAdmin) {
			d.RoleErrors = map[string]map[string]string{key: fieldErrs}
		})
	case errors.Is(err, users.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
	case err != nil:
		s.serverError(w, r, "update role", err)
	default:
		s.redirectWithFlash(w, r, usersAdminPath, "role-saved")
	}
}

func (s *Server) handleInviteCreate(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.PostFormValue("days"))
	token, _, err := s.registration.CreateInvite(r.Context(), subject(r).UserID,
		r.PostFormValue("role"), time.Duration(days)*24*time.Hour, r.PostFormValue("note"))
	var fieldErrs users.FieldErrors
	if errors.As(err, &fieldErrs) {
		s.renderUsersAdmin(w, r, http.StatusUnprocessableEntity, func(d *templates.UsersAdmin) { d.InviteErrors = fieldErrs })
		return
	}
	if err != nil {
		s.serverError(w, r, "create invite", err)
		return
	}
	// The link is rendered directly instead of after a redirect: the token is
	// only known right now and is deliberately not stored anywhere.
	w.Header().Set("Cache-Control", "no-store")
	s.renderUsersAdmin(w, r, http.StatusCreated, func(d *templates.UsersAdmin) {
		d.NewInviteURL = s.cfg.BaseURL + "/invite/" + token
	})
}

func (s *Server) handleInviteRevoke(w http.ResponseWriter, r *http.Request) {
	id, ok := userIDParam(r)
	if !ok {
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	err := s.registration.RevokeInvite(r.Context(), id)
	switch {
	case errors.Is(err, registration.ErrNotFound):
		s.redirectWithFlash(w, r, usersAdminPath, "not-found")
	case err != nil:
		s.serverError(w, r, "revoke invite", err)
	default:
		s.redirectWithFlash(w, r, usersAdminPath, "invite-revoked")
	}
}
