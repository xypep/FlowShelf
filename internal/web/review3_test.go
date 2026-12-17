package web

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/web/static"
)

// writingRoutes lists every route of the server that changes something,
// as "METHOD /path" with the parameters filled in.
func writingRoutes(t *testing.T, srv *Server) []string {
	t.Helper()
	routes, ok := srv.Handler().(chi.Routes)
	if !ok {
		t.Fatal("the handler does not expose its routes")
	}
	param := regexp.MustCompile(`\{[^}]+\}`)
	var found []string
	err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		// Static files are served outside sessions and tokens; that
		// handler only reads, whatever the method.
		if isStateChanging(method) && !strings.HasPrefix(route, static.Prefix) {
			found = append(found, method+" "+strings.ReplaceAll(param.ReplaceAllString(route, "1"), "*", "x"))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) < 30 {
		t.Fatalf("only %d writing routes found: the walk misses some", len(found))
	}
	return found
}

// request sends a bodyless or form request of any method.
func (c *client) request(method, target string, form url.Values, headers ...string) int {
	c.t.Helper()
	req, err := http.NewRequest(method, target, strings.NewReader(form.Encode()))
	if err != nil {
		c.t.Fatal(err)
	}
	req.RequestURI = target
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	return c.do(req).Code
}

// The token check sits in front of the whole router. This walks every
// route that exists, so a route added later cannot slip past it.
func TestEveryWritingRouteNeedsTheCSRFToken(t *testing.T) {
	srv := newTestServer(t)
	admin := signedIn(t, srv, adminName)
	admin.csrf()
	for _, route := range writingRoutes(t, srv) {
		method, target, _ := strings.Cut(route, " ")
		if code := admin.request(method, target, url.Values{}); code != http.StatusForbidden {
			t.Errorf("%s without a token = %d, want 403", route, code)
		}
		if code := admin.request(method, target, url.Values{csrfField: {"forged"}}, "X-CSRF-Token", "forged"); code != http.StatusForbidden {
			t.Errorf("%s with a forged token = %d, want 403", route, code)
		}
	}
}

// Only signing in, signing out and registering are open to visitors
// without an account. Every other writing route sends them to the sign-in
// page or refuses, also on an instance that visitors may read.
func TestWritingRoutesAreClosedToVisitors(t *testing.T) {
	open := map[string]bool{
		"POST /login": true, "POST /logout": true, "POST /register": true, "POST /setup": true,
		// Like the setup form, first run only (404 once an admin exists).
		"POST /setup/restore": true,
	}
	for _, mode := range []string{"private", "public"} {
		srv := newTestServer(t)
		if mode == "public" {
			srv = newTestServer(t, publicAccess)
		}
		// A public entry with a file, so that the addresses with "1" in
		// them name things that exist and a visitor may see.
		cast(t, srv)
		games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
		entryWithFile(t, signedIn(t, srv, "ulli"), srv, games, "Open", "public", "publish", true, "open.txt", "open")
		visitor := newClient(t, srv.Handler())
		token := visitor.csrf()
		for _, route := range writingRoutes(t, srv) {
			if open[route] {
				continue
			}
			method, target, _ := strings.Cut(route, " ")
			code := visitor.request(method, target, url.Values{csrfField: {token}}, "X-CSRF-Token", token, "Tus-Resumable", "1.0.0")
			switch code {
			case http.StatusSeeOther, http.StatusUnauthorized, http.StatusForbidden:
			default:
				t.Errorf("%s instance, visitor: %s = %d, want a redirect to the sign-in page or a refusal", mode, route, code)
			}
		}
	}
}
