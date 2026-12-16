package web

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/xypep/flowshelf/web/templates"
)

// themeCookieAge keeps the choice for a year; it is renewed on every change.
const themeCookieAge = 365 * 24 * 60 * 60

// handleThemeChange stores the theme preference and returns to the page the
// request came from. "system" needs no cookie: it is what a browser without
// one gets.
func (s *Server) handleThemeChange(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest)
		return
	}
	switch theme := r.PostFormValue("theme"); theme {
	case templates.ThemeLight, templates.ThemeDark:
		http.SetCookie(w, s.cookie(themeCookie, theme, themeCookieAge))
	case templates.ThemeSystem:
		http.SetCookie(w, s.cookie(themeCookie, "", -1))
	default:
		s.renderError(w, r, http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, cameFrom(r), http.StatusSeeOther)
}

// cameFrom is the address of the page a form was sent from, as a path on
// this site. Anything else – no Referer, another host – leads home, so the
// header can never send the browser to a foreign site.
func cameFrom(r *http.Request) string {
	u, err := url.Parse(r.Referer())
	if err != nil || u.Host != r.Host || !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") {
		return "/"
	}
	return (&url.URL{Path: u.Path, RawQuery: u.RawQuery}).String()
}
