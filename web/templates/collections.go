package templates

import (
	"strconv"
	"time"
)

// Addresses and element ids around favourites and collections.
const (
	NewCollectionPath = CollectionsPath + "/new"
	// FavoriteID is the form with the favourite button of an entry page,
	// FavoriteCountID the number of members who marked the entry.
	FavoriteID      = "favorite"
	FavoriteCountID = "favorite-count"
	// CollectMenuID is the list an entry page offers to put the entry
	// into the viewer's collections.
	CollectMenuID = "collect-menu"
	// CollectionNameMax and CollectionDescriptionMax mirror the limits of
	// package collections for the form.
	CollectionNameMax        = 80
	CollectionDescriptionMax = 500
)

// FavoriteURL is where the favourite button of an entry posts to.
func FavoriteURL(entryID int64) string { return EntryURL(entryID) + "/favorite" }

// CollectionURL is the page of a collection.
func CollectionURL(id int64) string {
	return CollectionsPath + "/" + strconv.FormatInt(id, 10)
}

// CollectionEditURL is the form that changes a collection.
func CollectionEditURL(id int64) string { return CollectionURL(id) + "/edit" }

// CollectionDeleteURL is where a collection is removed.
func CollectionDeleteURL(id int64) string { return CollectionURL(id) + "/delete" }

// CollectionEntriesURL is where entries are put into a collection and
// taken out of it.
func CollectionEntriesURL(id int64) string { return CollectionURL(id) + "/entries" }

// CollectOption is one of the viewer's collections in the menu of an
// entry page.
type CollectOption struct {
	ID   int64
	Name string
	// Holds is set when the entry is in the collection.
	Holds bool
}

// ButtonID names the button, so the keyboard focus finds it again after
// the menu was replaced.
func (o CollectOption) ButtonID() string { return "collect-" + strconv.FormatInt(o.ID, 10) }

// Hint says what a click does.
func (o CollectOption) Hint() string {
	if o.Holds {
		return "Remove from " + o.Name
	}
	return "Add to " + o.Name
}

// CollectForm is the short form of the menu that starts a collection
// with the entry in it.
type CollectForm struct {
	Name  string
	Error string
}

// EntryKeep is what a member can do to find an entry again: mark it as
// a favourite and put it into collections.
type EntryKeep struct {
	EntryID  int64
	Favorite bool
	// Collections are the viewer's own, the one changed last first.
	Collections []CollectOption
	Form        CollectForm
	// Problem says why the last change did not work ("" when it did).
	Problem string
	// Open shows the menu unfolded (a form in it has to be corrected).
	Open bool
}

// CollectionRow is a collection in a list.
type CollectionRow struct {
	ID          int64
	Name        string
	Description string
	Public      bool
	// Entries counts what the viewer gets listed in it.
	Entries int
}

// CountLabel is "1 entry" or "12 entries".
func (c CollectionRow) CountLabel() string { return entryCount(c.Entries) }

func entryCount(n int) string {
	return strconv.Itoa(n) + " " + pluralWord(int64(n), "entry", "entries")
}

// FavoritesView is the data of the favourites page.
type FavoritesView struct {
	Cards []EntryCard
	Pager Pager
}

// CollectionsView is the data of the page with the viewer's collections.
type CollectionsView struct {
	Rows []CollectionRow
}

// CollectionView is the data of the page of one collection.
type CollectionView struct {
	ID          int64
	Name        string
	Description string
	Public      bool
	OwnerName   string
	UpdatedAt   int64
	// Own is set for the owner: they see how it is shared and may change it.
	Own bool
	// CanDelete is set for a moderator looking at somebody else's
	// collection.
	CanDelete bool
	Cards     []EntryCard
	Pager     Pager
}

// Crumbs lead back to where the collection is listed: the viewer's own
// collections, or the profile of its owner.
func (v CollectionView) Crumbs() []Crumb {
	if v.Own {
		return []Crumb{{Name: "Collections", URL: CollectionsPath}}
	}
	return []Crumb{{Name: v.OwnerName, URL: ProfileTabURL(v.OwnerName, ProfileTabCollections)}}
}

// CountLabel counts what the viewer gets listed.
func (v CollectionView) CountLabel() string { return entryCount(v.Pager.Total) }

// Updated is "Updated 3 days ago".
func (v CollectionView) Updated() string {
	return "Updated " + RelativeTime(v.UpdatedAt, time.Now())
}

// CollectionForm is the form that creates or changes a collection.
type CollectionForm struct {
	// ID is 0 for a new collection.
	ID          int64
	Name        string
	Description string
	Public      bool
	Errors      map[string]string
}

// Action is where the form posts to.
func (f CollectionForm) Action() string {
	if f.ID == 0 {
		return CollectionsPath
	}
	return CollectionURL(f.ID)
}

// CollectionEntryRow is an entry in the list of the edit page.
type CollectionEntryRow struct {
	ID       int64
	Title    string
	Category string
	Picture  *Picture
}

// CollectionEditView is the data of the page that changes a collection.
type CollectionEditView struct {
	// Name is the stored name, also while the form holds another one.
	Name  string
	Form  CollectionForm
	Rows  []CollectionEntryRow
	Pager Pager
}

// onValue is the form value for a switch.
func onValue(on bool) string {
	if on {
		return "1"
	}
	return "0"
}

// favoriteHint says what a click on the favourite button does.
func favoriteHint(on bool) string {
	if on {
		return "Remove from favorites"
	}
	return "Add to favorites"
}

// collectionSection marks "Collections" in the navbar only on the
// viewer's own collections.
func collectionSection(v CollectionView) string {
	if v.Own {
		return "collections"
	}
	return ""
}
