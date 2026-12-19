// Package templates holds the templ components that render every page.
package templates

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
)

// Addresses the navbar links to.
const (
	SettingsPath = "/settings"
	ThemePath    = "/theme"
	LogoutPath   = "/logout"
)

// Theme preference values stored in the theme cookie.
const (
	ThemeSystem = "system"
	ThemeLight  = "light"
	ThemeDark   = "dark"
)

// ThemeScript runs in <head> before first paint. The server already renders
// an explicit light/dark choice; the script only resolves "system" to the
// visitor's OS preference, so there is no flash of the wrong theme.
const ThemeScript = `(function(){var d=document.documentElement,p=d.getAttribute("data-theme-pref");` +
	`if(p!=="light"&&p!=="dark"){d.setAttribute("data-theme",matchMedia("(prefers-color-scheme: dark)").matches?"dark":"light")}})();`

// ThemeScriptHash is the CSP source expression that allows exactly ThemeScript.
var ThemeScriptHash = func() string {
	sum := sha256.Sum256([]byte(ThemeScript))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}()

// HTMXConfig switches off the htmx features that would need a looser CSP
// (injected <style>, eval) and keeps requests on this origin.
//
// responseHandling makes a rejected form (422) replace the page like a
// normal answer, so its messages show up. Any other error keeps the page
// as it is and adds the message the server sends (ErrorToast) to the
// toasts, whatever the request wanted to replace.
const HTMXConfig = `{"includeIndicatorStyles":false,"allowEval":false,"selfRequestsOnly":true,"historyCacheSize":0,` +
	`"responseHandling":[{"code":"204","swap":false},{"code":"[23]..","swap":true},{"code":"422","swap":true},` +
	`{"code":"[45]..","swap":true,"error":true,"target":"#` + ToastsID + `","swapOverride":"beforeend","select":".toast","ignoreTitle":true}]}`

// Page carries what the shared layout needs to render any page.
type Page struct {
	// Title is shown in the browser tab, followed by the site name.
	Title string
	// Theme is the visitor's preference: system, light or dark.
	Theme string
	// CSRF is the token every state-changing request has to send back.
	CSRF string
	// User is the signed-in account, nil for anonymous visitors.
	User *Viewer
	// Flash is a one-time message from the previous request, if any.
	Flash *Flash
	// HideSignIn drops the navbar's sign-in link on pages where it would
	// lead nowhere new (the sign-in page itself, first-run setup).
	HideSignIn bool
	// Section is the navbar item the page belongs to: "home", "library",
	// "favorites", "collections", "stats", "search", "settings" or "".
	Section string
	// CanSearch shows the navbar's search link.
	CanSearch bool
}

// In returns a copy of the page that marks a navbar item as current.
func (p Page) In(section string) Page {
	p.Section = section
	return p
}

// WithoutSignIn returns a copy of the page whose navbar has no sign-in link.
func (p Page) WithoutSignIn() Page {
	p.HideSignIn = true
	return p
}

// NavItem is one link of the navbar.
type NavItem struct {
	Href    string
	Label   string
	Current bool
}

// NavItems lists the navbar links the viewer may follow. A page only joins
// the list once it exists; visitors without an account get the wordmark.
func (p Page) NavItems() []NavItem {
	if p.User == nil {
		return nil
	}
	items := []NavItem{{Href: "/", Label: "Home", Current: p.Section == "home"}}
	if p.User.CanCreateEntry {
		items = append(items, NavItem{Href: LibraryPath, Label: "Library", Current: p.Section == "library"})
	}
	items = append(items,
		NavItem{Href: FavoritesPath, Label: "Favorites", Current: p.Section == "favorites"},
		NavItem{Href: CollectionsPath, Label: "Collections", Current: p.Section == "collections"},
	)
	if p.User.CanViewStats {
		items = append(items, NavItem{Href: StatsPath, Label: "Stats", Current: p.Section == "stats"})
	}
	if p.User.CanManageSettings {
		items = append(items, NavItem{Href: SettingsPath, Label: "Settings", Current: p.Section == "settings"})
	}
	return items
}

// FoldsNav reports whether the navbar links move into a menu on narrow
// screens. A single link would stay where it is: the wordmark leads home
// anyway.
func (p Page) FoldsNav() bool {
	return len(p.NavItems()) > 1
}

// ThemeChoice is one segment of the theme switch.
type ThemeChoice struct {
	Value   string
	Label   string
	Current bool
}

// ThemeChoices lists the three theme settings, the stored one marked.
func (p Page) ThemeChoices() []ThemeChoice {
	pref := p.ThemePref()
	return []ThemeChoice{
		{Value: ThemeSystem, Label: "System", Current: pref == ThemeSystem},
		{Value: ThemeLight, Label: "Light", Current: pref == ThemeLight},
		{Value: ThemeDark, Label: "Dark", Current: pref == ThemeDark},
	}
}

// Flash is a one-time message shown on the next page: a confirmation as a
// toast at the bottom, a warning or an error as a notice at the top.
type Flash struct {
	Kind string // success, warning or danger
	Text string
}

// Viewer is what templates may know about the signed-in account.
type Viewer struct {
	ID       int64
	Username string
	RoleName string
	// CanManageUsers shows the links into the user administration.
	CanManageUsers bool
	// CanManageSettings shows the link to the settings.
	CanManageSettings bool
	// CanViewStats shows the link to the statistics of the instance.
	CanViewStats bool
	// CanCreateEntry shows the library and the "New entry" button.
	CanCreateEntry bool
	// CanSync offers to make an entry from a repository.
	CanSync bool
	// CanModerate shows the link to the moderation queue; OpenReports
	// is how much waits there.
	CanModerate bool
	OpenReports int
	// CanSuggest shows the link to the category suggestions;
	// OpenSuggestions is how many wait, for those who decide.
	CanSuggest      bool
	OpenSuggestions int
}

// Initial is the letter shown in the avatar.
func (v Viewer) Initial() string {
	for _, r := range v.Username {
		return strings.ToUpper(string(r))
	}
	return "?"
}

// HXHeaders is the hx-headers attribute value that makes every HTMX request
// carry the CSRF token.
func (p Page) HXHeaders() string {
	data, _ := json.Marshal(map[string]string{"X-CSRF-Token": p.CSRF})
	return string(data)
}

// ThemePref normalises the stored preference.
func (p Page) ThemePref() string {
	if p.Theme == ThemeLight || p.Theme == ThemeDark {
		return p.Theme
	}
	return ThemeSystem
}

// InitialTheme is what the server renders before the theme script runs.
func (p Page) InitialTheme() string {
	if p.Theme == ThemeDark {
		return ThemeDark
	}
	return ThemeLight
}

// FullTitle is the document title.
func (p Page) FullTitle() string {
	if p.Title == "" {
		return "FlowShelf"
	}
	return p.Title + " · FlowShelf"
}

// messageLayout avoids offering "Sign in" twice when that already is the
// message page's own action.
func messageLayout(p Page, actionHref string) Page {
	if actionHref == "/login" {
		return p.WithoutSignIn()
	}
	return p
}
