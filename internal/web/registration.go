package web

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/registration"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/users"
	"github.com/xypep/flowshelf/web/templates"
)

// inviteProblem maps an invite error to status, heading and explanation.
func inviteProblem(err error) (int, string, string) {
	switch {
	case errors.Is(err, registration.ErrInviteExpired):
		return http.StatusGone, "Invite link expired", "This invite link is no longer valid. Ask the person who invited you for a new one."
	case errors.Is(err, registration.ErrInviteUsed):
		return http.StatusGone, "Invite link already used", "Each invite link works once. If you already created your account, sign in."
	case errors.Is(err, registration.ErrInviteRevoked):
		return http.StatusGone, "Invite link revoked", "This invite link has been withdrawn. Ask the person who invited you for a new one."
	}
	return http.StatusNotFound, "Invite link not valid", "This link does not belong to an invite. Check that you copied it completely."
}

// registrationUnavailable renders the explanation when signing up is not
// possible for this visitor. It reports whether it wrote a response.
func (s *Server) registrationUnavailable(w http.ResponseWriter, r *http.Request, hasInvite bool) bool {
	mode := s.registration.Mode()
	switch {
	case !mode.Open():
		s.render(w, r, http.StatusForbidden, templates.MessagePage(s.page(r, "Registration closed"),
			"Registration is closed", "New accounts are created by an admin of this instance.", "Sign in", "/login"))
		return true
	case mode.InviteRequired() && !hasInvite:
		s.render(w, r, http.StatusForbidden, templates.MessagePage(s.page(r, "Invite needed"),
			"Invite link needed", "You can only join with an invite link from an admin of this instance.", "Sign in", "/login"))
		return true
	}
	return false
}

func (s *Server) handleRegisterForm(w http.ResponseWriter, r *http.Request) {
	if identity(r) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if s.registrationUnavailable(w, r, false) {
		return
	}
	form := templates.RegisterForm{Approval: s.registration.Mode().ApprovalRequired()}
	s.render(w, r, http.StatusOK, templates.RegisterPage(s.page(r, "Create account"), form))
}

func (s *Server) handleInviteForm(w http.ResponseWriter, r *http.Request) {
	if identity(r) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	token := chi.URLParam(r, "token")
	if !s.registration.Mode().Open() {
		s.registrationUnavailable(w, r, true)
		return
	}
	invite, err := s.registration.CheckInvite(r.Context(), token)
	if err != nil {
		s.renderInviteProblem(w, r, err)
		return
	}
	form := templates.RegisterForm{
		InviteToken: token,
		RoleName:    s.roleName(r, invite.Role),
		Approval:    s.registration.Mode().ApprovalRequired(),
	}
	s.render(w, r, http.StatusOK, templates.RegisterPage(s.page(r, "Accept invite"), form))
}

// renderInviteProblem shows why an invite cannot be used, or a 500 page for
// unexpected errors.
func (s *Server) renderInviteProblem(w http.ResponseWriter, r *http.Request, err error) {
	if !isInviteError(err) {
		s.serverError(w, r, "check invite", err)
		return
	}
	status, heading, text := inviteProblem(err)
	s.render(w, r, status, templates.MessagePage(s.page(r, heading), heading, text, "Sign in", "/login"))
}

func isInviteError(err error) bool {
	for _, known := range []error{
		registration.ErrInviteInvalid, registration.ErrInviteExpired,
		registration.ErrInviteUsed, registration.ErrInviteRevoked,
	} {
		if errors.Is(err, known) {
			return true
		}
	}
	return false
}

// roleName returns the display name of a role key.
func (s *Server) roleName(r *http.Request, key string) string {
	role, err := s.queries.GetRole(r.Context(), key)
	if err != nil {
		return key
	}
	return role.Name
}

// honeypotField is a form field hidden from people. Whatever fills it in is
// not a person.
const honeypotField = "website"

func (s *Server) handleRegisterSubmit(w http.ResponseWriter, r *http.Request) {
	if identity(r) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	mode := s.registration.Mode()
	form := templates.RegisterForm{
		Username:    r.PostFormValue("username"),
		Email:       r.PostFormValue("email"),
		InviteToken: r.PostFormValue("invite"),
		Approval:    mode.ApprovalRequired(),
	}
	if s.registrationUnavailable(w, r, form.InviteToken != "") {
		return
	}
	if form.InviteToken != "" {
		invite, err := s.registration.CheckInvite(r.Context(), form.InviteToken)
		if err != nil {
			s.renderInviteProblem(w, r, err)
			return
		}
		form.RoleName = s.roleName(r, invite.Role)
	}
	title := "Create account"
	if form.InviteToken != "" {
		title = "Accept invite"
	}
	if r.PostFormValue(honeypotField) != "" {
		// People never see this field; a script filled it in. The answer
		// looks like an ordinary failure and no account is created.
		s.log.Info("registration rejected by honeypot")
		form.Error = "That did not work. Please try again."
		s.render(w, r, http.StatusUnprocessableEntity, templates.RegisterPage(s.page(r, title), form))
		return
	}
	password := r.PostFormValue("password")
	if password != r.PostFormValue("password_confirm") {
		form.Errors = map[string]string{"password_confirm": "The two passwords do not match."}
		s.render(w, r, http.StatusUnprocessableEntity, templates.RegisterPage(s.page(r, title), form))
		return
	}

	user, err := s.registration.Register(r.Context(), registration.Params{
		Username: form.Username, Email: form.Email, Password: password, InviteToken: form.InviteToken,
	})
	var fieldErrs users.FieldErrors
	switch {
	case errors.As(err, &fieldErrs):
		form.Errors = fieldErrs
		s.render(w, r, http.StatusUnprocessableEntity, templates.RegisterPage(s.page(r, title), form))
		return
	case isInviteError(err):
		s.renderInviteProblem(w, r, err)
		return
	case errors.Is(err, registration.ErrClosed), errors.Is(err, registration.ErrInviteRequired):
		s.registrationUnavailable(w, r, false)
		return
	case err != nil:
		s.serverError(w, r, "register account", err)
		return
	}
	s.log.Info("account registered", "user_id", user.ID, "status", string(user.Status), "mode", string(mode))
	s.finishRegistration(w, r, user)
}

// finishRegistration signs an active account in; a pending one is told to wait.
func (s *Server) finishRegistration(w http.ResponseWriter, r *http.Request, user users.User) {
	if user.Status != store.UserActive {
		http.Redirect(w, r, "/login?notice=pending", http.StatusSeeOther)
		return
	}
	if err := s.signIn(w, r, user.ID); err != nil {
		s.serverError(w, r, "start session after registration", err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// loginNotices are the neutral messages the login page can show via ?notice=.
var loginNotices = map[string]string{
	"pending": "Account created. You can sign in once an admin has approved it.",
}

// selfRegistrationOpen reports whether visitors can sign up without an invite.
func selfRegistrationOpen(mode config.Registration) bool {
	return mode.Open() && !mode.InviteRequired()
}
