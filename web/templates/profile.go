package templates

import (
	"net/url"
	"time"
)

// Addresses of the pages around a member.
const (
	FavoritesPath   = "/favorites"
	CollectionsPath = "/collections"
	profilePrefix   = "/u/"
	// ProfileTabParam picks a section of a profile.
	ProfileTabParam = "tab"
	// ProfileTabCollections is the value for the collections; the
	// uploads are the profile itself and need none.
	ProfileTabCollections = "collections"
)

// ProfileURL is the address of a member's profile.
func ProfileURL(username string) string {
	return profilePrefix + url.PathEscape(username)
}

// ProfileTabURL is the address of a section of a profile.
func ProfileTabURL(username, tab string) string {
	if tab == "" {
		return ProfileURL(username)
	}
	return ProfileURL(username) + "?" + ProfileTabParam + "=" + url.QueryEscape(tab)
}

// ProfileView is the data of a member's profile.
type ProfileView struct {
	Username string
	// RoleName is empty for visitors without an account: who runs the
	// archive is nothing to tell everybody.
	RoleName string
	JoinedAt int64
	// Own is set on the viewer's own profile.
	Own bool
	// CanCreate lets the empty profile of the viewer offer the upload.
	CanCreate bool
	Uploads   int
	Views     int64
	Downloads int64
	Verified  int
	// Tab is the section shown: "" (uploads) or ProfileTabCollections.
	Tab   string
	Cards []EntryCard
	Pager Pager
	// Collections are the public collections, for their tab.
	Collections []CollectionRow
}

// Initial is the letter of the avatar.
func (v ProfileView) Initial() string { return initialOf(v.Username) }

// Joined is "Member since Oct 2026".
func (v ProfileView) Joined() string {
	return "Member since " + time.Unix(v.JoinedAt, 0).UTC().Format("Jan 2006")
}

// Stats are the numbers under the name. They count what the member has
// published for everybody, so every visitor reads the same.
func (v ProfileView) Stats() []EntryStat {
	count := func(label string, n int64) EntryStat {
		return EntryStat{Label: label, Value: FormatCount(n), Title: exactCount(n)}
	}
	return []EntryStat{
		count("Uploads", int64(v.Uploads)),
		count("Total views", v.Views),
		count("Total downloads", v.Downloads),
		count("Verified entries", int64(v.Verified)),
	}
}

// EmptyHeading and EmptyReason describe a profile without public entries.
func (v ProfileView) EmptyHeading() string {
	if v.Own {
		return "No public entries yet"
	}
	return "No public entries"
}

func (v ProfileView) EmptyReason() string {
	if v.Own {
		return "Entries you publish for everybody appear here. Drafts and private entries stay in your library."
	}
	return v.Username + " has not published anything you can see."
}

// ProfileTab is one of the underlined tabs.
type ProfileTab struct {
	Label   string
	URL     string
	Current bool
}

// Tabs lists the sections of the profile.
func (v ProfileView) Tabs() []ProfileTab {
	return []ProfileTab{
		{Label: "Uploads", URL: ProfileURL(v.Username), Current: v.Tab == ""},
		{Label: "Collections", URL: ProfileTabURL(v.Username, ProfileTabCollections), Current: v.Tab == ProfileTabCollections},
	}
}
