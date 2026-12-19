package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/auth"
)

// client is a tiny browser stand-in for handler tests: it keeps cookies
// between requests, like a real visitor would.
type client struct {
	t       *testing.T
	h       http.Handler
	cookies map[string]*http.Cookie
	// remoteAddr overrides the network address the requests come from.
	remoteAddr string
}

// testBrowser is what the test client calls itself unless a test says otherwise.
const testBrowser = "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"

func newClient(t *testing.T, h http.Handler) *client {
	t.Helper()
	return &client{t: t, h: h, cookies: map[string]*http.Cookie{}}
}

func (c *client) do(req *http.Request) *httptest.ResponseRecorder {
	c.t.Helper()
	if c.remoteAddr != "" {
		req.RemoteAddr = c.remoteAddr
	}
	// A request without a User-Agent comes from a program, not a browser.
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", testBrowser)
	}
	for _, cookie := range c.cookies {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	for _, cookie := range rec.Result().Cookies() {
		if cookie.MaxAge < 0 || cookie.Value == "" {
			delete(c.cookies, cookie.Name)
			continue
		}
		c.cookies[cookie.Name] = cookie
	}
	return rec
}

func (c *client) get(target string, headers ...string) *httptest.ResponseRecorder {
	c.t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	return c.do(req)
}

// csrf returns the token a real page would embed for this visitor. Like a
// browser, the client first has to load a page to receive the CSRF cookie.
func (c *client) csrf() string {
	c.t.Helper()
	if _, ok := c.cookies[csrfCookie]; !ok {
		c.get("/login")
	}
	cookie, ok := c.cookies[csrfCookie]
	if !ok {
		c.t.Fatal("server did not set a CSRF cookie")
	}
	return auth.CSRFToken(testSecret, cookie.Value)
}

// post submits a urlencoded form including the CSRF token, like a form
// rendered by the server would.
func (c *client) post(target string, form url.Values, headers ...string) *httptest.ResponseRecorder {
	c.t.Helper()
	withToken := url.Values{}
	for k, v := range form {
		withToken[k] = v
	}
	withToken.Set(csrfField, c.csrf())
	return c.postRaw(target, withToken, headers...)
}

// postRaw submits exactly the given form, without adding a CSRF token.
func (c *client) postRaw(target string, form url.Values, headers ...string) *httptest.ResponseRecorder {
	c.t.Helper()
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	return c.do(req)
}

// login signs the client in and fails the test if that does not work.
func (c *client) login(username, password string) {
	c.t.Helper()
	rec := c.post("/login", url.Values{"username": {username}, "password": {password}})
	if rec.Code != http.StatusSeeOther {
		c.t.Fatalf("login as %s failed: status %d", username, rec.Code)
	}
}
