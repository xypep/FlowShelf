package web

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"

	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/testutil"
	"github.com/xypep/flowshelf/internal/users"
	"github.com/xypep/flowshelf/web/static"
	"github.com/xypep/flowshelf/web/templates"
)

const (
	testSecret    = "ssssssssssssssssssssssssssssssss"
	adminName     = "root"
	adminPassword = "correct-horse-battery"
)

// newFreshServer returns a Server on an empty database (first-run state).
func newFreshServer(t *testing.T, mutate ...func(*config.Config)) *Server {
	t.Helper()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.SecretKey = testSecret
	// Tests never talk to other servers; tests of the thumbnail cache
	// point it at a local stand-in.
	cfg.YouTubeThumbnails = false
	for _, fn := range mutate {
		fn(&cfg)
	}
	return New(cfg, testutil.NewDB(t), nil)
}

// newTestServer returns a Server whose first-run setup is already done: the
// admin account adminName/adminPassword exists.
func newTestServer(t *testing.T, mutate ...func(*config.Config)) *Server {
	t.Helper()
	srv := newFreshServer(t, mutate...)
	_, err := srv.users.Create(context.Background(), users.CreateParams{
		Username: adminName, Password: adminPassword, Role: store.RoleAdmin, Status: store.UserActive,
	})
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	return srv
}

// publicAccess switches the instance to access_mode "public", where pages
// can be opened without signing in. The default is "private".
func publicAccess(c *config.Config) { c.AccessMode = config.AccessPublic }

func get(t *testing.T, h http.Handler, target string, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHomePage(t *testing.T) {
	h := newTestServer(t, publicAccess).Handler()
	rec := get(t, h, "/")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"<!doctype html>", `<html lang="en"`, `data-theme-pref="system"`,
		"<title>FlowShelf</title>", "/static/css/base.css?v=", "/static/js/htmx.min.js?v=",
		templates.ThemeScript, `class="navbar"`, `id="main"`,
	} {
		if !strings.Contains(strings.ToLower(body), strings.ToLower(want)) {
			t.Errorf("home page is missing %q", want)
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := newTestServer(t).Handler()
	rec := get(t, h, "/")

	want := map[string]string{
		"X-Content-Type-Options":       "nosniff",
		"X-Frame-Options":              "DENY",
		"Referrer-Policy":              "same-origin",
		"Cross-Origin-Opener-Policy":   "same-origin",
		"Cross-Origin-Resource-Policy": "same-origin",
	}
	for name, value := range want {
		if got := rec.Header().Get(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
	csp := rec.Header().Get("Content-Security-Policy")
	for _, directive := range []string{
		"default-src 'none'", "style-src 'self'", "img-src 'self' data:", "form-action 'self'",
		"base-uri 'none'", "frame-ancestors 'none'", "script-src 'self' " + templates.ThemeScriptHash,
	} {
		if !strings.Contains(csp, directive) {
			t.Errorf("CSP is missing %q\n got: %s", directive, csp)
		}
	}
	if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") {
		t.Errorf("CSP must not allow unsafe-inline/unsafe-eval: %s", csp)
	}
	if rec.Header().Get("Strict-Transport-Security") != "" {
		t.Error("HSTS must not be sent for a plain-http base_url")
	}
}

func TestHSTSOnlyWhenSecure(t *testing.T) {
	h := newTestServer(t, func(c *config.Config) { c.BaseURL = "https://shelf.example.org" }).Handler()
	if got := get(t, h, "/").Header().Get("Strict-Transport-Security"); got == "" {
		t.Error("HSTS header missing for https base_url")
	}
}

// The page must not reference anything outside this origin and must not carry
// inline scripts other than the hashed theme snippet, or inline styles.
func TestHomePageHasNoExternalOrInlineResources(t *testing.T) {
	h := newTestServer(t, publicAccess).Handler()
	body := get(t, h, "/").Body.String()

	if m := regexp.MustCompile(`(?i)(src|href)="(https?:)?//[^"]*"`).FindString(body); m != "" {
		t.Errorf("external resource referenced: %s", m)
	}
	if regexp.MustCompile(`(?i)\sstyle="`).MatchString(body) || strings.Contains(strings.ToLower(body), "<style") {
		t.Error("inline styles are not allowed by the CSP")
	}
	inline := regexp.MustCompile(`(?is)<script>(.*?)</script>`).FindAllStringSubmatch(body, -1)
	if len(inline) != 1 || inline[0][1] != templates.ThemeScript {
		t.Errorf("expected exactly the theme snippet as inline script, got %d inline script(s)", len(inline))
	}
	if regexp.MustCompile(`(?i)\son[a-z]+="`).MatchString(body) {
		t.Error("inline event handlers are not allowed by the CSP")
	}
}

func TestThemeCookieIsRendered(t *testing.T) {
	h := newTestServer(t, publicAccess).Handler()
	body := get(t, h, "/", "Cookie", "fs_theme=dark").Body.String()
	if !strings.Contains(body, `data-theme-pref="dark"`) || !strings.Contains(body, `data-theme="dark"`) {
		t.Error("dark theme cookie was not applied to <html>")
	}
	body = get(t, h, "/", "Cookie", "fs_theme=<script>").Body.String()
	if !strings.Contains(body, `data-theme-pref="system"`) {
		t.Error("invalid theme cookie should fall back to system")
	}
}

func TestStaticAssets(t *testing.T) {
	h := newTestServer(t).Handler()

	rec := get(t, h, static.URL("css/base.css"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/css") {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Errorf("Cache-Control = %q for versioned asset", cc)
	}
	if !strings.Contains(rec.Body.String(), "--bg:") {
		t.Error("base.css does not contain the design tokens")
	}

	// Without the version the browser has to revalidate.
	rec = get(t, h, "/static/css/base.css")
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("Cache-Control = %q for unversioned asset", cc)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("ETag missing")
	}
	if rec = get(t, h, "/static/css/base.css", "If-None-Match", etag); rec.Code != http.StatusNotModified {
		t.Errorf("conditional request status = %d, want 304", rec.Code)
	}

	js := get(t, h, static.URL("js/htmx.min.js"))
	if js.Code != http.StatusOK || !strings.Contains(js.Header().Get("Content-Type"), "javascript") {
		t.Errorf("htmx: status=%d type=%q", js.Code, js.Header().Get("Content-Type"))
	}

	for _, target := range []string{"/static/nope.css", "/static/../go.mod", "/static/css/"} {
		if rec := get(t, h, target); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", target, rec.Code)
		}
	}
}

func TestCompression(t *testing.T) {
	h := newTestServer(t, publicAccess).Handler()
	plain := get(t, h, static.URL("css/base.css")).Body.String()

	rec := get(t, h, static.URL("css/base.css"), "Accept-Encoding", "gzip")
	if enc := rec.Header().Get("Content-Encoding"); enc != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", enc)
	}
	zr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := io.ReadAll(zr); string(data) != plain {
		t.Error("gzip body does not decode to the original")
	}

	rec = get(t, h, static.URL("css/base.css"), "Accept-Encoding", "br")
	if enc := rec.Header().Get("Content-Encoding"); enc != "br" {
		t.Fatalf("Content-Encoding = %q, want br", enc)
	}
	if data, _ := io.ReadAll(brotli.NewReader(rec.Body)); string(data) != plain {
		t.Error("brotli body does not decode to the original")
	}

	rec = get(t, h, "/", "Accept-Encoding", "gzip, br")
	if enc := rec.Header().Get("Content-Encoding"); enc == "" {
		t.Error("HTML page was not compressed")
	}
}

func TestHealthz(t *testing.T) {
	srv := newTestServer(t)
	h := srv.Handler()
	rec := get(t, h, "/healthz")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "ok" {
		t.Fatalf("healthz = %d %q", rec.Code, rec.Body.String())
	}

	srv.db.Close()
	if rec := get(t, h, "/healthz"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("healthz with closed database = %d, want 503", rec.Code)
	}
}

func TestNotFoundPage(t *testing.T) {
	h := newTestServer(t, publicAccess).Handler()
	rec := get(t, h, "/definitely/not/here")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Page not found") || !strings.Contains(rec.Body.String(), `class="navbar"`) {
		t.Error("404 should be a full page in the site layout")
	}
	if rec.Header().Get("Content-Security-Policy") == "" {
		t.Error("error pages must carry the security headers too")
	}
}

func TestMethodNotAllowed(t *testing.T) {
	c := newClient(t, newTestServer(t, publicAccess).Handler())
	req := httptest.NewRequest(http.MethodDelete, "/", nil)
	req.Header.Set(csrfHeader, c.csrf()) // a valid token, so the request reaches the router
	if rec := c.do(req); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}
