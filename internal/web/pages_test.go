package web

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/store"
)

var (
	inputTag    = regexp.MustCompile(`<input\b[^>]*>`)
	attrPattern = regexp.MustCompile(`\b([a-z-]+)="([^"]*)"`)
	primaryBtn  = regexp.MustCompile(`<button class="btn btn-primary[^"]*" type="submit">([^<]+)</button>`)
	inlineStyle = regexp.MustCompile(`\sstyle="`)
	inlineEvent = regexp.MustCompile(`\son[a-z]+="`)
)

func attrs(tag string) map[string]string {
	out := map[string]string{}
	for _, m := range attrPattern.FindAllStringSubmatch(tag, -1) {
		out[m[1]] = m[2]
	}
	return out
}

// authPage describes one of the pages a visitor sees before having a session.
type authPage struct {
	name        string
	body        string
	heading     string
	title       string
	button      string
	action      string
	hasNavLogin bool
}

func authPages(t *testing.T) []authPage {
	t.Helper()
	fresh := newFreshServer(t)
	setup := get(t, fresh.Handler(), "/setup")

	srv := newTestServer(t, withMode(config.RegistrationInviteApproval))
	link := createInvite(t, adminClient(t, srv), store.RoleUploader)
	open := newTestServer(t, withMode(config.RegistrationApproval))

	pages := []authPage{
		{"setup", setup.Body.String(), "Set up FlowShelf", "Set up · FlowShelf", "Create admin account", "/setup", false},
		{"login", get(t, srv.Handler(), "/login").Body.String(), "Sign in", "Sign in · FlowShelf", "Sign in", "/login", false},
		{"register", get(t, open.Handler(), "/register").Body.String(), "Create account", "Create account · FlowShelf", "Create account", "/register", true},
		{"invite", get(t, srv.Handler(), link).Body.String(), "Accept invite", "Accept invite · FlowShelf", "Create account", "/register", true},
	}
	for _, p := range pages {
		if p.body == "" {
			t.Fatalf("%s: empty page", p.name)
		}
	}
	return pages
}

func TestAuthPagesFollowTheDesignRules(t *testing.T) {
	for _, p := range authPages(t) {
		// One heading, a matching tab title, the narrow single-column layout.
		if n := strings.Count(p.body, "<h1"); n != 1 {
			t.Errorf("%s: %d <h1> elements, want 1", p.name, n)
		}
		if !strings.Contains(p.body, "<h1>"+p.heading+"</h1>") {
			t.Errorf("%s: heading %q missing", p.name, p.heading)
		}
		if !strings.Contains(p.body, "<title>"+p.title+"</title>") {
			t.Errorf("%s: title %q missing", p.name, p.title)
		}
		if !strings.Contains(p.body, `<div class="narrow">`) {
			t.Errorf("%s: not in the narrow layout", p.name)
		}
		if !strings.Contains(p.body, `<form class="panel form" method="post" action="`+p.action+`">`) {
			t.Errorf("%s: form does not post to %s inside a panel", p.name, p.action)
		}
		if !strings.Contains(p.body, `name="csrf_token" value="`) {
			t.Errorf("%s: form has no CSRF token", p.name)
		}

		// Exactly one primary action, labelled with what it does.
		buttons := primaryBtn.FindAllStringSubmatch(p.body, -1)
		if len(buttons) != 1 || buttons[0][1] != p.button {
			t.Errorf("%s: primary buttons = %v, want exactly %q", p.name, buttons, p.button)
		}

		// Every visible input has a visible label above it; placeholders are
		// not used as labels.
		for _, tag := range inputTag.FindAllString(p.body, -1) {
			a := attrs(tag)
			if a["type"] == "hidden" {
				continue
			}
			if a["id"] == "" || !strings.Contains(p.body, `<label for="`+a["id"]+`">`) {
				t.Errorf("%s: input %q has no label", p.name, a["name"])
			}
			if _, ok := a["placeholder"]; ok {
				t.Errorf("%s: input %q uses a placeholder", p.name, a["name"])
			}
			if a["name"] != honeypotField && a["class"] != "input" {
				t.Errorf("%s: input %q is not styled as .input", p.name, a["name"])
			}
			if a["type"] == "password" && a["autocomplete"] != "new-password" && a["autocomplete"] != "current-password" {
				t.Errorf("%s: password field %q lacks an autocomplete hint", p.name, a["name"])
			}
			if a["name"] == "username" && a["autocomplete"] != "username" {
				t.Errorf("%s: username field lacks autocomplete", p.name)
			}
		}
		if n := strings.Count(p.body, " autofocus"); n != 1 {
			t.Errorf("%s: %d autofocus fields, want 1", p.name, n)
		}

		// CSP-friendly markup.
		if inlineStyle.MatchString(p.body) {
			t.Errorf("%s: inline style attribute", p.name)
		}
		if inlineEvent.MatchString(p.body) {
			t.Errorf("%s: inline event handler", p.name)
		}

		// The navbar offers "Sign in" only where it leads somewhere new.
		navLogin := strings.Contains(p.body, `<a class="btn btn-secondary btn-sm" href="/login">Sign in</a>`)
		if navLogin != p.hasNavLogin {
			t.Errorf("%s: navbar sign-in link present = %v, want %v", p.name, navLogin, p.hasNavLogin)
		}
		if strings.Contains(p.body, `action="/logout"`) {
			t.Errorf("%s: anonymous page shows the member navigation", p.name)
		}
	}
}

func TestFieldErrorsAreAnnouncedAndLinked(t *testing.T) {
	srv := newTestServer(t, withMode(config.RegistrationApproval))
	c := newClient(t, srv.Handler())
	form := signupValues("x")
	form.Set("email", "not-an-address")
	rec := c.post("/register", form)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
	body := rec.Body.String()
	for _, field := range []string{"username", "email"} {
		var input map[string]string
		for _, tag := range inputTag.FindAllString(body, -1) {
			if a := attrs(tag); a["name"] == field {
				input = a
			}
		}
		if input == nil {
			t.Fatalf("%s: input missing", field)
		}
		errorID := input["id"] + "-error"
		if !strings.Contains(input["aria-describedby"], errorID) {
			t.Errorf("%s: aria-describedby %q does not point to the error", field, input["aria-describedby"])
		}
		if !strings.Contains(body, `<span class="field-error" id="`+errorID+`">`) {
			t.Errorf("%s: error message element missing", field)
		}
		if !strings.Contains(body, `<div class="field has-error">`) {
			t.Errorf("%s: field is not marked as invalid", field)
		}
	}
	if !strings.Contains(body, `value="not-an-address"`) || !strings.Contains(body, `value="x"`) {
		t.Error("entered values were not kept")
	}
	if strings.Contains(body, "a-very-good-password") {
		t.Error("password was echoed back")
	}
}

func TestFormLevelMessagesAreAlerts(t *testing.T) {
	srv := newTestServer(t)
	c := newClient(t, srv.Handler())
	rec := c.post("/login", url.Values{"username": {adminName}, "password": {"wrong-password"}})
	body := rec.Body.String()
	if !strings.Contains(body, `<div class="notice notice-danger" role="alert">`) {
		t.Error("sign-in error is not an alert box")
	}
	if !strings.Contains(body, `name="username" type="text" value="`+adminName+`"`) {
		t.Error("username was not kept after a failed sign-in")
	}
}

func TestInviteProblemPagesOfferAWayOn(t *testing.T) {
	srv := newTestServer(t, withMode(config.RegistrationInvite))
	rec := get(t, srv.Handler(), "/invite/unknown-token")
	body := rec.Body.String()
	if strings.Count(body, "<h1") != 1 || !strings.Contains(body, `class="btn btn-primary" href="/login"`) {
		t.Error("invalid-invite page needs one heading and one action")
	}
	if strings.Contains(body, "<form class=\"panel form\"") {
		t.Error("invalid-invite page must not show the sign-up form")
	}
}
