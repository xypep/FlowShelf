package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/xypep/flowshelf/internal/auth"
	"github.com/xypep/flowshelf/internal/users"
	"github.com/xypep/flowshelf/web/static"
	"github.com/xypep/flowshelf/web/templates"
)

const (
	sessionCookie = "fs_session"
	csrfCookie    = "fs_csrf"
	csrfHeader    = "X-CSRF-Token"
	csrfField     = "csrf_token"
)

// isInfraPath reports whether the request is for a static asset or the health
// check. Those never need cookies, sessions or CSRF handling.
func isInfraPath(r *http.Request) bool {
	return r.URL.Path == "/healthz" || strings.HasPrefix(r.URL.Path, static.Prefix)
}

// cookie builds a cookie with the security attributes every FlowShelf cookie shares.
func (s *Server) cookie(name, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   s.cfg.Secure(),
		SameSite: http.SameSiteLaxMode,
	}
}

// csrfProtect gives every visitor a CSRF cookie, makes the matching token
// available to templates and rejects state-changing requests without it.
func (s *Server) csrfProtect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isInfraPath(r) {
			next.ServeHTTP(w, r)
			return
		}
		secret, hadCookie := "", false
		if c, err := r.Cookie(csrfCookie); err == nil && auth.ValidCSRFSecret(c.Value) {
			secret, hadCookie = c.Value, true
		}
		if !hadCookie {
			fresh, err := auth.NewCSRFSecret()
			if err != nil {
				s.serverError(w, r, "create csrf secret", err)
				return
			}
			secret = fresh
			http.SetCookie(w, s.cookie(csrfCookie, secret, 365*24*60*60))
		}
		r = r.WithContext(context.WithValue(r.Context(), csrfTokenKey, auth.CSRFToken(s.cfg.SecretKey, secret)))

		if isStateChanging(r.Method) {
			var token string
			token, r = submittedCSRFToken(r)
			if !hadCookie || !sameOrigin(r) || !auth.CheckCSRFToken(s.cfg.SecretKey, secret, token) {
				s.renderError(w, r, http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isStateChanging(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return false
	}
	return true
}

// submittedCSRFToken reads the token from the header (HTMX, fetch) or the
// form field (plain forms). A form that streams a file has it as its first
// part; the request that comes back carries the opened form along.
func submittedCSRFToken(r *http.Request) (string, *http.Request) {
	if token := r.Header.Get(csrfHeader); token != "" {
		return token, r
	}
	if isStreamedForm(r) {
		return streamedToken(r)
	}
	return r.PostFormValue(csrfField), r
}

// sameOrigin is a second line of defence: browsers send Origin on
// cross-site form posts, and it must then match the host that was addressed.
func sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site == "cross-site" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == r.Host
}

// loadSession resolves the session cookie into an identity on the request context.
func (s *Server) loadSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isInfraPath(r) {
			next.ServeHTTP(w, r)
			return
		}
		c, err := r.Cookie(sessionCookie)
		if err != nil || c.Value == "" {
			next.ServeHTTP(w, r)
			return
		}
		id, err := s.sessions.Lookup(r.Context(), c.Value)
		switch {
		case errors.Is(err, auth.ErrNoSession):
			http.SetCookie(w, s.cookie(sessionCookie, "", -1))
		case err != nil:
			s.serverError(w, r, "load session", err)
			return
		default:
			r = withIdentity(r, &id)
		}
		next.ServeHTTP(w, r)
	})
}

// signIn starts a session for the user and sets the cookie.
func (s *Server) signIn(w http.ResponseWriter, r *http.Request, userID int64) error {
	// A session that is being replaced (signing in again, possibly as someone
	// else) must not stay valid in the background.
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		if err := s.sessions.Destroy(r.Context(), c.Value); err != nil {
			return err
		}
	}
	token, err := s.sessions.Create(r.Context(), userID)
	if err != nil {
		return err
	}
	http.SetCookie(w, s.cookie(sessionCookie, token, int(s.sessions.TTL().Seconds())))
	return nil
}

// safeNext returns target if it is a local path, otherwise "/". This keeps
// the ?next= parameter from being used as an open redirect.
func safeNext(target string) string {
	if !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") || strings.ContainsAny(target, "\\\r\n") {
		return "/"
	}
	if u, err := url.Parse(target); err != nil || u.Host != "" || u.Scheme != "" {
		return "/"
	}
	return target
}

func (s *Server) handleLoginForm(w http.ResponseWriter, r *http.Request) {
	next := safeNext(r.URL.Query().Get("next"))
	if identity(r) != nil {
		http.Redirect(w, r, next, http.StatusSeeOther)
		return
	}
	form := templates.LoginForm{
		Next:         next,
		Notice:       loginNotices[r.URL.Query().Get("notice")],
		ShowRegister: selfRegistrationOpen(s.registration.Mode()),
	}
	s.render(w, r, http.StatusOK, templates.LoginPage(s.pageWithFlash(w, r, "Sign in"), form))
}

func (s *Server) handleLoginSubmit(w http.ResponseWriter, r *http.Request) {
	form := templates.LoginForm{
		Username:     strings.TrimSpace(r.PostFormValue("username")),
		Next:         safeNext(r.PostFormValue("next")),
		ShowRegister: selfRegistrationOpen(s.registration.Mode()),
	}
	if ok, retry := s.loginAllowed(r, form.Username); !ok {
		setRetryAfter(w, retry)
		form.Error = "Too many sign-in attempts. Try again in " + waitText(retry) + "."
		s.render(w, r, http.StatusTooManyRequests, templates.LoginPage(s.page(r, "Sign in"), form))
		return
	}
	user, err := s.users.Authenticate(r.Context(), form.Username, r.PostFormValue("password"))
	switch {
	case errors.Is(err, users.ErrInvalidCredentials):
		form.Error = "Wrong username or password."
	case errors.Is(err, users.ErrPending):
		form.Error = "Your account is waiting for approval by an admin."
	case errors.Is(err, users.ErrDisabled):
		form.Error = "This account has been disabled."
	case err != nil:
		s.serverError(w, r, "authenticate", err)
		return
	}
	if form.Error != "" {
		s.render(w, r, http.StatusUnauthorized, templates.LoginPage(s.page(r, "Sign in"), form))
		return
	}
	if err := s.signIn(w, r, user.ID); err != nil {
		s.serverError(w, r, "start session", err)
		return
	}
	// A member who mistyped a few times starts with a clean slate.
	s.limits.loginAccount.Reset(s.loginAccountKey(r, form.Username))
	http.Redirect(w, r, form.Next, http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := s.sessions.Destroy(r.Context(), c.Value); err != nil {
			s.serverError(w, r, "end session", err)
			return
		}
	}
	http.SetCookie(w, s.cookie(sessionCookie, "", -1))
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
