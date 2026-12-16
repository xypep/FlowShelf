package web

import (
	"net/http"
	"net/url"

	"github.com/xypep/flowshelf/internal/authz"
)

// subject returns who is acting in this request, for permission checks.
func subject(r *http.Request) authz.Subject {
	return authz.SubjectOf(identity(r))
}

// requirePermission lets a request through only if the visitor may perform
// the action. Anonymous visitors are sent to the sign-in page, members
// without the right get the 403 page.
func (s *Server) requirePermission(action authz.Action) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !s.allow(w, r, authz.Can(subject(r), action)) {
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// requireLogin lets only signed-in members through.
func (s *Server) requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.allow(w, r, subject(r).SignedIn()) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// allow writes the right refusal when permitted is false and reports whether
// the handler may continue. Handlers use it for object-level checks
// (authz.CanOn) after loading the object.
func (s *Server) allow(w http.ResponseWriter, r *http.Request, permitted bool) bool {
	if permitted {
		return true
	}
	if subject(r).SignedIn() {
		s.renderError(w, r, http.StatusForbidden)
		return false
	}
	s.redirectToLogin(w, r)
	return false
}

// redirectToLogin sends an anonymous visitor to the sign-in page and
// remembers where they wanted to go. HTMX requests get a full-page redirect
// instead of having the login form swapped into a fragment.
func (s *Server) redirectToLogin(w http.ResponseWriter, r *http.Request) {
	target := "/login"
	if r.Method == http.MethodGet {
		if next := r.URL.RequestURI(); next != "/" {
			target += "?next=" + url.QueryEscape(next)
		}
	}
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", target)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		s.renderError(w, r, http.StatusUnauthorized)
		return
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}
