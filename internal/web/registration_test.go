package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/store"
)

func withMode(mode config.Registration) func(*config.Config) {
	return func(c *config.Config) { c.Registration = mode }
}

func signupValues(username string) url.Values {
	return url.Values{
		"username":         {username},
		"password":         {"a-very-good-password"},
		"password_confirm": {"a-very-good-password"},
	}
}

var inviteLinkPattern = regexp.MustCompile(`value="(http://localhost:8080/invite/[^"]+)"`)

// createInvite lets the signed-in admin client create an invite via the UI
// and returns the path of the invite link shown on the page.
func createInvite(t *testing.T, admin *client, role string) string {
	t.Helper()
	rec := admin.post("/settings/invites", url.Values{"role": {role}, "days": {"7"}, "note": {"test"}})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create invite = %d", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("page with a fresh invite link has Cache-Control %q, want no-store", got)
	}
	m := inviteLinkPattern.FindStringSubmatch(rec.Body.String())
	if m == nil {
		t.Fatal("invite link not shown after creation")
	}
	return strings.TrimPrefix(m[1], "http://localhost:8080")
}

func adminClient(t *testing.T, srv *Server) *client {
	t.Helper()
	c := newClient(t, srv.Handler())
	c.login(adminName, adminPassword)
	return c
}

func userByName(t *testing.T, srv *Server, name string) store.User {
	t.Helper()
	user, err := srv.users.GetByUsername(context.Background(), name)
	if err != nil {
		t.Fatalf("user %s: %v", name, err)
	}
	return user
}

func canSignIn(t *testing.T, srv *Server, name string) bool {
	t.Helper()
	c := newClient(t, srv.Handler())
	return c.post("/login", url.Values{"username": {name}, "password": {"a-very-good-password"}}).Code == http.StatusSeeOther
}

// ---- One test per registration mode -------------------------------------

func TestRegistrationModeInvite(t *testing.T) {
	srv := newTestServer(t, withMode(config.RegistrationInvite))
	admin := adminClient(t, srv)

	// Without an invite there is no way in.
	visitor := newClient(t, srv.Handler())
	if rec := visitor.get("/register"); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "Invite link needed") {
		t.Fatalf("GET /register = %d", rec.Code)
	}
	if rec := visitor.post("/register", signupValues("walkin")); rec.Code != http.StatusForbidden {
		t.Fatalf("POST /register without invite = %d, want 403", rec.Code)
	}
	if body := visitor.get("/login").Body.String(); strings.Contains(body, `href="/register"`) {
		t.Error("login page links to sign-up although an invite is required")
	}

	// With an invite the account is active immediately and signed in.
	link := createInvite(t, admin, store.RoleUploader)
	rec := visitor.get(link)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Accept invite") || !strings.Contains(rec.Body.String(), "Uploader") {
		t.Fatalf("invite page = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "has to approve") {
		t.Error("invite mode must not announce an approval step")
	}
	form := signupValues("invited")
	form.Set("invite", strings.TrimPrefix(link, "/invite/"))
	rec = visitor.post("/register", form)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("register with invite = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	user := userByName(t, srv, "invited")
	if user.Status != store.UserActive || user.Role != store.RoleUploader {
		t.Errorf("account = %s/%s, want active/uploader", user.Status, user.Role)
	}
	if body := visitor.get("/").Body.String(); !strings.Contains(body, `action="/logout"`) {
		t.Error("new account is not signed in")
	}

	// The link works once.
	second := newClient(t, srv.Handler())
	if rec := second.get(link); rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), "already used") {
		t.Errorf("used invite page = %d", rec.Code)
	}
	form.Set("username", "second")
	if rec := second.post("/register", form); rec.Code != http.StatusGone {
		t.Errorf("second registration with the same invite = %d, want 410", rec.Code)
	}
}

func TestRegistrationModeApproval(t *testing.T) {
	srv := newTestServer(t, withMode(config.RegistrationApproval))
	admin := adminClient(t, srv)
	visitor := newClient(t, srv.Handler())

	if body := visitor.get("/login").Body.String(); !strings.Contains(body, `href="/register"`) {
		t.Error("login page should link to sign-up in approval mode")
	}
	rec := visitor.get("/register")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "has to approve") {
		t.Fatalf("GET /register = %d", rec.Code)
	}
	rec = visitor.post("/register", signupValues("newcomer"))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?notice=pending" {
		t.Fatalf("register = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	if body := visitor.get("/login?notice=pending").Body.String(); !strings.Contains(body, "once an admin has approved") {
		t.Error("pending notice missing on the login page")
	}
	user := userByName(t, srv, "newcomer")
	if user.Status != store.UserPending || user.Role != store.RoleViewer {
		t.Errorf("account = %s/%s, want pending/viewer", user.Status, user.Role)
	}
	if canSignIn(t, srv, "newcomer") {
		t.Fatal("pending account can sign in")
	}

	// The admin sees the request and approves it.
	if body := admin.get("/settings/users").Body.String(); !strings.Contains(body, "Waiting for approval") || !strings.Contains(body, "newcomer") {
		t.Error("pending account not listed for the admin")
	}
	rec = admin.post("/settings/users/"+strconv.FormatInt(user.ID, 10)+"/approve", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("approve = %d", rec.Code)
	}
	if body := admin.get("/settings/users").Body.String(); !strings.Contains(body, "Account approved.") {
		t.Error("confirmation message missing after approval")
	}
	if !canSignIn(t, srv, "newcomer") {
		t.Error("approved account cannot sign in")
	}
}

func TestRegistrationModeInviteApproval(t *testing.T) {
	srv := newTestServer(t, withMode(config.RegistrationInviteApproval))
	admin := adminClient(t, srv)
	visitor := newClient(t, srv.Handler())

	if rec := visitor.get("/register"); rec.Code != http.StatusForbidden {
		t.Fatalf("GET /register without invite = %d, want 403", rec.Code)
	}
	if rec := visitor.post("/register", signupValues("walkin")); rec.Code != http.StatusForbidden {
		t.Fatalf("POST /register without invite = %d, want 403", rec.Code)
	}

	link := createInvite(t, admin, store.RoleCustom1)
	if body := visitor.get(link).Body.String(); !strings.Contains(body, "has to approve") {
		t.Error("invite page should announce the approval step")
	}
	form := signupValues("invited")
	form.Set("invite", strings.TrimPrefix(link, "/invite/"))
	rec := visitor.post("/register", form)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?notice=pending" {
		t.Fatalf("register = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	user := userByName(t, srv, "invited")
	if user.Status != store.UserPending || user.Role != store.RoleCustom1 {
		t.Errorf("account = %s/%s, want pending/custom1", user.Status, user.Role)
	}
	if canSignIn(t, srv, "invited") {
		t.Error("pending account can sign in")
	}

	// Rejecting removes the registration.
	if rec := admin.post("/settings/users/"+strconv.FormatInt(user.ID, 10)+"/reject", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("reject = %d", rec.Code)
	}
	if _, err := srv.users.Get(context.Background(), user.ID); err == nil {
		t.Error("rejected registration still exists")
	}
}

func TestRegistrationModeClosed(t *testing.T) {
	srv := newTestServer(t, withMode(config.RegistrationClosed))
	admin := adminClient(t, srv)
	visitor := newClient(t, srv.Handler())

	if rec := visitor.get("/register"); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "Registration is closed") {
		t.Fatalf("GET /register = %d", rec.Code)
	}
	if rec := visitor.post("/register", signupValues("walkin")); rec.Code != http.StatusForbidden {
		t.Fatalf("POST /register = %d, want 403", rec.Code)
	}
	// Even a valid invite does not open a closed instance.
	link := createInvite(t, admin, store.RoleViewer)
	if rec := visitor.get(link); rec.Code != http.StatusForbidden {
		t.Errorf("invite page in closed mode = %d, want 403", rec.Code)
	}
	form := signupValues("invited")
	form.Set("invite", strings.TrimPrefix(link, "/invite/"))
	if rec := visitor.post("/register", form); rec.Code != http.StatusForbidden {
		t.Errorf("register with invite in closed mode = %d, want 403", rec.Code)
	}
	if n, _ := srv.queries.CountUsers(context.Background()); n != 1 {
		t.Fatalf("closed mode created accounts: %d", n)
	}

	// The admin creates the account directly; it is active at once.
	rec := admin.post("/settings/users", url.Values{
		"username": {"direct"}, "password": {"a-very-good-password"}, "role": {store.RoleUploader},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("admin create = %d", rec.Code)
	}
	user := userByName(t, srv, "direct")
	if user.Status != store.UserActive || user.Role != store.RoleUploader {
		t.Errorf("account = %s/%s", user.Status, user.Role)
	}
	if !canSignIn(t, srv, "direct") {
		t.Error("directly created account cannot sign in")
	}
}

// ---- Details -------------------------------------------------------------

func TestRegisterValidationKeepsInvite(t *testing.T) {
	srv := newTestServer(t, withMode(config.RegistrationInvite))
	link := createInvite(t, adminClient(t, srv), store.RoleViewer)
	token := strings.TrimPrefix(link, "/invite/")
	visitor := newClient(t, srv.Handler())

	bad := signupValues("x")
	bad.Set("invite", token)
	rec := visitor.post("/register", bad)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "at least 3 characters") {
		t.Fatalf("invalid form = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `name="invite" value="`+token+`"`) {
		t.Error("the re-rendered form lost the invite token")
	}
	mismatch := signupValues("goodname")
	mismatch.Set("invite", token)
	mismatch.Set("password_confirm", "different-password-1")
	if rec := visitor.post("/register", mismatch); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "do not match") {
		t.Fatalf("password mismatch = %d", rec.Code)
	}
	good := signupValues("goodname")
	good.Set("invite", token)
	if rec := visitor.post("/register", good); rec.Code != http.StatusSeeOther {
		t.Fatalf("invite was burnt by failed attempts: %d", rec.Code)
	}
}

func TestInvalidInviteLinks(t *testing.T) {
	srv := newTestServer(t, withMode(config.RegistrationInvite))
	admin := adminClient(t, srv)
	visitor := newClient(t, srv.Handler())

	if rec := visitor.get("/invite/not-a-real-token"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "not valid") {
		t.Errorf("unknown invite = %d", rec.Code)
	}

	link := createInvite(t, admin, store.RoleViewer)
	invites, _ := srv.registration.ListInvites(context.Background())
	if rec := admin.post("/settings/invites/"+strconv.FormatInt(invites[0].ID, 10)+"/revoke", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("revoke = %d", rec.Code)
	}
	if rec := visitor.get(link); rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), "revoked") {
		t.Errorf("revoked invite = %d", rec.Code)
	}
	form := signupValues("late")
	form.Set("invite", strings.TrimPrefix(link, "/invite/"))
	if rec := visitor.post("/register", form); rec.Code != http.StatusGone {
		t.Errorf("register with revoked invite = %d, want 410", rec.Code)
	}
}

func TestInviteLinkIsShownOnlyOnce(t *testing.T) {
	srv := newTestServer(t, withMode(config.RegistrationInvite))
	admin := adminClient(t, srv)
	link := createInvite(t, admin, store.RoleViewer)
	token := strings.TrimPrefix(link, "/invite/")

	body := admin.get("/settings/users").Body.String()
	if strings.Contains(body, token) {
		t.Error("invite token is shown again on a later page load")
	}
	if !strings.Contains(body, "test") || !strings.Contains(body, "open") {
		t.Error("invite is not listed with its note and status")
	}
}

func TestSignedInUsersSkipRegistration(t *testing.T) {
	srv := newTestServer(t, withMode(config.RegistrationApproval))
	admin := adminClient(t, srv)
	if rec := admin.get("/register"); rec.Code != http.StatusSeeOther {
		t.Errorf("GET /register while signed in = %d, want 303", rec.Code)
	}
	if rec := admin.post("/register", signupValues("another")); rec.Code != http.StatusSeeOther {
		t.Errorf("POST /register while signed in = %d", rec.Code)
	}
	if n, _ := srv.queries.CountUsers(context.Background()); n != 1 {
		t.Error("a signed-in user created another account through /register")
	}
}

// ---- Admin area ------------------------------------------------------------

func TestUserAdminRequiresAdmin(t *testing.T) {
	srv := newTestServer(t)
	target := addUser(t, srv, "target", store.RoleViewer, store.UserActive)
	addUser(t, srv, "mona", store.RoleModerator, store.UserActive)
	id := strconv.FormatInt(target.ID, 10)

	posts := []string{
		"/settings/users", "/settings/users/" + id + "/approve", "/settings/users/" + id + "/reject",
		"/settings/users/" + id + "/disable", "/settings/users/" + id + "/enable", "/settings/users/" + id + "/role",
		"/settings/invites", "/settings/invites/1/revoke", "/settings/roles/custom1",
	}

	anon := newClient(t, srv.Handler())
	if rec := anon.get("/settings/users"); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("anonymous GET = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	for _, path := range posts {
		if rec := anon.post(path, url.Values{"role": {store.RoleAdmin}}); rec.Code != http.StatusUnauthorized {
			t.Errorf("anonymous POST %s = %d, want 401", path, rec.Code)
		}
	}

	mod := newClient(t, srv.Handler())
	mod.login("mona", adminPassword)
	if rec := mod.get("/settings/users"); rec.Code != http.StatusForbidden {
		t.Errorf("moderator GET = %d, want 403", rec.Code)
	}
	for _, path := range posts {
		if rec := mod.post(path, url.Values{"role": {store.RoleAdmin}}); rec.Code != http.StatusForbidden {
			t.Errorf("moderator POST %s = %d, want 403", path, rec.Code)
		}
	}
	if after := userByName(t, srv, "target"); after.Role != store.RoleViewer || after.Status != store.UserActive {
		t.Errorf("target was changed by unauthorised requests: %+v", after)
	}
}

func TestAdminDisablesAndEnablesAccount(t *testing.T) {
	srv := newTestServer(t)
	user := addUser(t, srv, "ada", store.RoleViewer, store.UserActive)
	admin := adminClient(t, srv)
	ada := newClient(t, srv.Handler())
	ada.login("ada", adminPassword)
	id := strconv.FormatInt(user.ID, 10)

	if rec := admin.post("/settings/users/"+id+"/disable", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("disable = %d", rec.Code)
	}
	if n, _ := srv.queries.CountUserSessions(context.Background(), user.ID); n != 0 {
		t.Errorf("sessions of the disabled account were kept (%d)", n)
	}
	if body := ada.get("/").Body.String(); strings.Contains(body, `action="/logout"`) {
		t.Error("disabled user is still signed in")
	}
	if rec := admin.post("/settings/users/"+id+"/enable", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("enable = %d", rec.Code)
	}
	if got := userByName(t, srv, "ada"); got.Status != store.UserActive {
		t.Errorf("status = %s", got.Status)
	}
}

func TestAdminChangesRole(t *testing.T) {
	srv := newTestServer(t)
	user := addUser(t, srv, "ada", store.RoleViewer, store.UserActive)
	admin := adminClient(t, srv)
	id := strconv.FormatInt(user.ID, 10)

	if rec := admin.post("/settings/users/"+id+"/role", url.Values{"role": {store.RoleModerator}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("role change = %d", rec.Code)
	}
	if got := userByName(t, srv, "ada"); got.Role != store.RoleModerator {
		t.Errorf("role = %s", got.Role)
	}
	admin.post("/settings/users/"+id+"/role", url.Values{"role": {"wizard"}})
	if body := admin.get("/settings/users").Body.String(); !strings.Contains(body, "not possible") {
		t.Error("unknown role should produce an error message")
	}
	if got := userByName(t, srv, "ada"); got.Role != store.RoleModerator {
		t.Errorf("role changed to something invalid: %s", got.Role)
	}
}

func TestLastAdminCannotLockTheInstance(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	root := userByName(t, srv, adminName)
	id := strconv.FormatInt(root.ID, 10)

	admin.post("/settings/users/"+id+"/disable", nil)
	if body := admin.get("/settings/users").Body.String(); !strings.Contains(body, "last active admin") {
		t.Error("no explanation shown when disabling the last admin")
	}
	admin.post("/settings/users/"+id+"/role", url.Values{"role": {store.RoleViewer}})
	if got := userByName(t, srv, adminName); got.Status != store.UserActive || got.Role != store.RoleAdmin {
		t.Errorf("last admin was changed: %s/%s", got.Status, got.Role)
	}
}

func TestRejectOnlyWorksForPendingAccounts(t *testing.T) {
	srv := newTestServer(t)
	user := addUser(t, srv, "ada", store.RoleViewer, store.UserActive)
	admin := adminClient(t, srv)
	admin.post("/settings/users/"+strconv.FormatInt(user.ID, 10)+"/reject", nil)
	if _, err := srv.users.Get(context.Background(), user.ID); err != nil {
		t.Error("an active account was deleted through reject")
	}
	if rec := admin.post("/settings/users/999/approve", nil); rec.Code != http.StatusSeeOther {
		t.Errorf("unknown user = %d", rec.Code)
	}
	if rec := admin.post("/settings/users/abc/approve", nil); rec.Code != http.StatusNotFound {
		t.Errorf("non-numeric id = %d, want 404", rec.Code)
	}
}

func TestAdminCreateAccountValidation(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	rec := admin.post("/settings/users", url.Values{
		"username": {adminName}, "email": {"keep@example.org"}, "password": {"short"}, "role": {store.RoleViewer},
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "at least 10 characters") {
		t.Error("password error missing")
	}
	if !strings.Contains(body, `value="keep@example.org"`) {
		t.Error("entered e-mail was not kept")
	}
	if strings.Contains(body, `value="short"`) {
		t.Error("password echoed back")
	}
}

func TestCustomRoleRename(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	rec := admin.post("/settings/roles/custom1", url.Values{"name": {"Family"}, "level": {"uploader"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("rename = %d", rec.Code)
	}
	role, _ := srv.queries.GetRole(context.Background(), store.RoleCustom1)
	if role.Name != "Family" || role.Level != store.LevelUploader {
		t.Errorf("role = %+v", role)
	}
	if rec := admin.post("/settings/roles/custom2", url.Values{"name": {"Family"}, "level": {"viewer"}}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("duplicate name = %d, want 422", rec.Code)
	}
	if rec := admin.post("/settings/roles/custom2", url.Values{"name": {"Bosses"}, "level": {"admin"}}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("admin level for custom role = %d, want 422", rec.Code)
	}
	if rec := admin.post("/settings/roles/viewer", url.Values{"name": {"Guests"}, "level": {"viewer"}}); rec.Code != http.StatusNotFound {
		t.Errorf("renaming a built-in role = %d, want 404", rec.Code)
	}
}

func TestInviteCannotGrantAdmin(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	rec := admin.post("/settings/invites", url.Values{"role": {store.RoleAdmin}, "days": {"7"}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("admin invite = %d, want 422", rec.Code)
	}
	if invites, _ := srv.registration.ListInvites(context.Background()); len(invites) != 0 {
		t.Error("an admin invite was stored")
	}
}

func TestHousekeepingRemovesStaleInvites(t *testing.T) {
	srv := newTestServer(t, withMode(config.RegistrationInvite))
	admin := adminClient(t, srv)
	createInvite(t, admin, store.RoleViewer)
	fresh := createInvite(t, admin, store.RoleViewer)
	invites, _ := srv.registration.ListInvites(context.Background())
	if len(invites) != 2 {
		t.Fatalf("invites = %d, want 2", len(invites))
	}
	// Close one invite and let more than the retention period pass for it.
	old := invites[len(invites)-1]
	if _, err := srv.db.Exec(`UPDATE invites SET revoked_at = 1, expires_at = 2 WHERE id = ?`, old.ID); err != nil {
		t.Fatal(err)
	}
	srv.housekeeping(context.Background())

	left, _ := srv.registration.ListInvites(context.Background())
	if len(left) != 1 || left[0].ID == old.ID {
		t.Fatalf("stale invite was not removed: %+v", left)
	}
	if rec := newClient(t, srv.Handler()).get(fresh); rec.Code != http.StatusOK {
		t.Errorf("open invite stopped working after housekeeping: %d", rec.Code)
	}
}
