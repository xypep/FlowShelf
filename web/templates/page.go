// Package templates holds the templ components that render every page.
package templates

import (
	"crypto/sha256"
	"encoding/base64"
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
const HTMXConfig = `{"includeIndicatorStyles":false,"allowEval":false,"selfRequestsOnly":true,"historyCacheSize":0}`

// Page carries what the shared layout needs to render any page.
type Page struct {
	// Title is shown in the browser tab, followed by the site name.
	Title string
	// Theme is the visitor's preference: system, light or dark.
	Theme string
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
