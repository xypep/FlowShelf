package web

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/store"
)

// The admin cannot lock themselves out by accident: their own row offers
// neither the role form nor "Disable account".
func TestUsersAdminOffersNoActionsOnTheOwnAccount(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	form := url.Values{"username": {"ada"}, "password": {"a-very-good-password"}, "role": {store.RoleViewer}}
	if rec := admin.post("/settings/users", form); rec.Code != 303 {
		t.Fatalf("create account: status %d", rec.Code)
	}
	self, other := userByName(t, srv, adminName).ID, userByName(t, srv, "ada").ID

	body := admin.get("/settings/users").Body.String()
	for _, action := range []string{"role", "disable"} {
		if strings.Contains(body, fmt.Sprintf(`action="/settings/users/%d/%s"`, self, action)) {
			t.Errorf("own account offers %q", action)
		}
		if !strings.Contains(body, fmt.Sprintf(`action="/settings/users/%d/%s"`, other, action)) {
			t.Errorf("other account lacks %q", action)
		}
	}
}

// A destructive action never looks like the confirming one next to it, and
// every repeated row button names the account it acts on.
func TestPendingAccountActionsAreDistinct(t *testing.T) {
	srv := newTestServer(t, withMode(config.RegistrationApproval))
	addUser(t, srv, "newcomer", store.RoleViewer, store.UserPending)
	body := adminClient(t, srv).get("/settings/users").Body.String()
	for _, want := range []string{
		`class="btn btn-primary btn-sm" type="submit" aria-label="Approve account newcomer"`,
		`class="btn btn-ghost-danger btn-sm" type="submit" aria-label="Reject account newcomer"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("pending row lacks %s", want)
		}
	}
	if strings.Index(body, "Reject account newcomer") > strings.Index(body, "Approve account newcomer") {
		t.Error("the confirming action must come last in the row")
	}
}

// The page explains the registration mode in a sentence instead of showing
// the raw configuration value.
func TestUsersAdminExplainsRegistrationMode(t *testing.T) {
	cases := map[config.Registration]string{
		config.RegistrationInvite:         "can sign in right away",
		config.RegistrationApproval:       "Anyone can register",
		config.RegistrationInviteApproval: "wait for your approval",
		config.RegistrationClosed:         "Registration is closed",
	}
	for mode, want := range cases {
		srv := newTestServer(t, withMode(mode))
		body := adminClient(t, srv).get("/settings/users").Body.String()
		if !strings.Contains(body, want) {
			t.Errorf("mode %s: explanation %q missing", mode, want)
		}
		if strings.Contains(body, "Registration: "+string(mode)) {
			t.Errorf("mode %s: raw configuration value shown", mode)
		}
	}
}

// The create-account form is folded away until asked for, and opens by
// itself when it has errors to show.
func TestCreateAccountFormOpensOnErrors(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	if body := admin.get("/settings/users").Body.String(); !strings.Contains(body, `<details class="disclosure">`) {
		t.Error("create-account form is not folded away")
	}
	rec := admin.post("/settings/users", url.Values{"username": {"x"}, "password": {"short"}, "role": {store.RoleViewer}})
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), `<details class="disclosure" open>`) {
		t.Errorf("status %d, form with errors is not open", rec.Code)
	}
}

// The navbar marks the section, the section list marks the page.
func TestNavbarMarksTheSection(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	cases := map[string]string{
		"/":                    `href="/" aria-current="true"`,
		"/settings":            `href="/settings" aria-current="true"`,
		"/settings/users":      `href="/settings" aria-current="true"`,
		"/settings/categories": `href="/settings" aria-current="true"`,
		"/settings/storage":    `href="/settings" aria-current="true"`,
		"/settings/sync":       `href="/settings" aria-current="true"`,
		"/stats":               `href="/stats" aria-current="true"`,
	}
	for path, want := range cases {
		body := admin.get(path).Body.String()
		if !strings.Contains(body, want) || strings.Count(body, `aria-current="true"`) != 1 {
			t.Errorf("%s: section not marked exactly once", path)
		}
	}
	// A member without admin rights gets no settings item.
	if rec := admin.post("/settings/users", url.Values{"username": {"ada"}, "password": {"a-very-good-password"}, "role": {store.RoleViewer}}); rec.Code != 303 {
		t.Fatalf("create account: status %d", rec.Code)
	}
	ada := newClient(t, srv.Handler())
	ada.login("ada", "a-very-good-password")
	if body := ada.get("/").Body.String(); strings.Contains(body, `href="/settings`) || strings.Contains(body, `href="/stats"`) {
		t.Error("navbar offers Settings or Stats to a viewer")
	}
}

// Icon-only buttons must carry a label, and the tree offers an explicit way
// to the edit page.
func TestCategoryTreeActionsAreLabelled(t *testing.T) {
	srv := newTestServer(t)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	body := adminClient(t, srv).get("/settings/categories").Body.String()
	for _, want := range []string{
		`aria-label="Move Games up" title="Move up"`,
		`aria-label="Move Games down" title="Move down"`,
		`href="` + catURL(games, "") + `" aria-label="Edit Games">Edit</a>`,
		`aria-hidden="true"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("tree lacks %s", want)
		}
	}
}

// The subcategory count is written once ("2 subcategories", not "2 2 …").
func TestCategoryRowsShowTheCountOnce(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	minecraft := addCategory(t, srv, games, "Minecraft", store.CategoryInherit)
	addCategory(t, srv, minecraft, "Farms", store.CategoryInherit)
	addCategory(t, srv, minecraft, "Redstone", store.CategoryInherit)
	// The subcategories of a category page are chips since 4.3: each one is
	// linked once and carries one number, the entries filed in it.
	body := newClient(t, srv.Handler()).get("/c/games").Body.String()
	if strings.Count(body, `href="/c/games/minecraft"`) != 1 || strings.Count(body, `class="chip-count num"`) != 2 {
		t.Error("the category page does not show each subcategory with exactly one count")
	}
	if strings.Contains(body, "row-link-count") || strings.Contains(body, " subcategories<") {
		t.Error("the category page counts subcategories next to the chips that name them")
	}
	// The viewer of the home page names the subcategories instead of counting them.
	home := newClient(t, srv.Handler()).get("/").Body.String()
	if strings.Count(home, "Farms, Redstone") != 1 || strings.Contains(home, "subcategories") {
		t.Error("home does not name the subcategories exactly once")
	}
}
