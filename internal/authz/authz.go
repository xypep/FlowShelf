// Package authz is the single place that decides who may do what.
//
// Handlers and services never compare role names themselves; they ask Can or
// CanOn. Changing a permission therefore means changing one line in the
// policy table below.
package authz

import (
	"strings"

	"github.com/xypep/flowshelf/internal/auth"
	"github.com/xypep/flowshelf/internal/store"
)

// Level is a permission tier. Higher tiers include everything lower ones may do.
type Level int

const (
	Anonymous Level = iota // not signed in
	Viewer                 // signed-in member: browse, download, take part in the community
	Uploader               // may also create and manage their own entries
	Moderator              // may also manage other people's content
	Admin                  // may also manage users, categories and the instance
)

// String returns the tier name as stored in the roles table.
func (l Level) String() string {
	switch l {
	case Viewer:
		return string(store.LevelViewer)
	case Uploader:
		return string(store.LevelUploader)
	case Moderator:
		return string(store.LevelModerator)
	case Admin:
		return string(store.LevelAdmin)
	}
	return "anonymous"
}

// LevelOf converts a stored role level. Unknown values get no rights.
func LevelOf(level store.RoleLevel) Level {
	switch level {
	case store.LevelViewer:
		return Viewer
	case store.LevelUploader:
		return Uploader
	case store.LevelModerator:
		return Moderator
	case store.LevelAdmin:
		return Admin
	}
	return Anonymous
}

// Subject is who is acting. The zero value is an anonymous visitor.
type Subject struct {
	UserID  int64
	RoleKey string
	Level   Level
}

// SubjectOf builds the Subject for a request's identity (nil = anonymous).
func SubjectOf(id *auth.Identity) Subject {
	if id == nil {
		return Subject{}
	}
	return Subject{UserID: id.User.ID, RoleKey: id.Role.Key, Level: LevelOf(id.Role.Level)}
}

// SignedIn reports whether the subject is a member.
func (s Subject) SignedIn() bool { return s.UserID != 0 && s.Level >= Viewer }

// Action names something a subject may want to do.
type Action string

// Instance administration.
const (
	ManageUsers      Action = "users.manage"      // list, approve, disable, change roles, create accounts
	ManageInvites    Action = "invites.manage"    // create and revoke invite links
	ManageRoles      Action = "roles.manage"      // rename the custom roles, set quotas
	ManageSettings   Action = "settings.manage"   // instance settings
	ManageCategories Action = "categories.manage" // category tree and per-category fields
	ManageBackups    Action = "backups.manage"    // trigger and download backups
	ExportInstance   Action = "export.instance"   // export everything as ZIP
	ImportInstance   Action = "import.instance"   // import a full-instance ZIP
	ExportCategory   Action = "export.category"   // export a whole category
	ImportCategory   Action = "import.category"   // import a category ZIP
	ViewInstanceStat Action = "stats.instance"    // instance-wide statistics
)

// Moderation and curation.
const (
	ViewAllEntries  Action = "entries.view_all"   // see private entries and drafts of others
	VerifyEntry     Action = "entries.verify"     // set or remove the verified mark
	PinEntry        Action = "entries.pin"        // pin entries on the home page
	ModerateContent Action = "moderation.queue"   // work the report queue, hide content
	DecideSuggest   Action = "suggestions.decide" // accept or reject category suggestions
)

// Actions on a specific object, where owning it matters.
const (
	DeleteComment  Action = "comments.delete"  // owner, or moderators for anyone's
	EditComment    Action = "comments.edit"    // owner only
	EditEntry      Action = "entries.edit"     // owner, or moderators for anyone's
	DeleteEntry    Action = "entries.delete"   // owner, or moderators for anyone's
	ExportEntry    Action = "export.entry"     // owner, or moderators for anyone's
	ConfigureSync  Action = "entries.sync"     // owner, or moderators for anyone's
	ViewEntryStats Action = "stats.entry"      // owner, or moderators for anyone's
	EditCollection Action = "collections.edit" // owner only
	// DeleteCollection: owner, or moderators for a collection they can
	// see (a public one). A private collection is nobody else's business.
	DeleteCollection Action = "collections.delete"
	UseUpload        Action = "uploads.use" // continue, cancel or attach an upload: owner only
)

// Contributing.
const (
	CreateEntry Action = "entries.create" // upload new entries and files
	ImportEntry Action = "import.entry"   // smart import, URL import, entry ZIP
)

// Membership.
const (
	Comment           Action = "comments.create"
	Favorite          Action = "favorites.use"
	CreateCollection  Action = "collections.create"
	ReportContent     Action = "reports.create"
	SuggestCategory   Action = "suggestions.create"
	EditOwnProfile    Action = "profile.edit"
	ViewMemberContent Action = "members.view" // content restricted to signed-in members
)

// rule says which tier may perform an action on anything (min) and which
// tier may perform it on things they own (ownMin, 0 = ownership gives no
// extra right).
type rule struct {
	min    Level
	ownMin Level
}

// never is used for "nobody at any tier" halves of a rule.
const never Level = Admin + 1

// policy is the complete permission table.
var policy = map[Action]rule{
	ManageUsers:      {min: Admin},
	ManageInvites:    {min: Admin},
	ManageRoles:      {min: Admin},
	ManageSettings:   {min: Admin},
	ManageCategories: {min: Admin},
	ManageBackups:    {min: Admin},
	ExportInstance:   {min: Admin},
	ImportInstance:   {min: Admin},
	ExportCategory:   {min: Admin},
	ImportCategory:   {min: Admin},
	ViewInstanceStat: {min: Admin},
	PinEntry:         {min: Admin},
	DecideSuggest:    {min: Admin},

	ViewAllEntries:  {min: Moderator},
	VerifyEntry:     {min: Moderator},
	ModerateContent: {min: Moderator},

	EditEntry:        {min: Moderator, ownMin: Uploader},
	ExportEntry:      {min: Moderator, ownMin: Uploader},
	ConfigureSync:    {min: Moderator, ownMin: Uploader},
	DeleteEntry:      {min: Moderator, ownMin: Viewer},
	ViewEntryStats:   {min: Moderator, ownMin: Viewer},
	DeleteComment:    {min: Moderator, ownMin: Viewer},
	DeleteCollection: {min: Moderator, ownMin: Viewer},
	EditComment:      {min: never, ownMin: Viewer},
	EditCollection:   {min: never, ownMin: Viewer},
	UseUpload:        {min: never, ownMin: Uploader},

	CreateEntry: {min: Uploader},
	ImportEntry: {min: Uploader},

	Comment:           {min: Viewer},
	Favorite:          {min: Viewer},
	CreateCollection:  {min: Viewer},
	ReportContent:     {min: Viewer},
	SuggestCategory:   {min: Viewer},
	EditOwnProfile:    {min: Viewer},
	ViewMemberContent: {min: Viewer},
}

// AccessMode is the instance-wide switch that decides whether visitors
// without an account may look around at all.
type AccessMode int

const (
	Private AccessMode = iota // everything is for signed-in members only
	Public                    // anonymous visitors may see public content
)

// CanBrowse reports whether the subject may open content pages at all. It
// is the outermost check; what exactly they may see is decided per object.
func CanBrowse(s Subject, mode AccessMode) bool {
	return mode == Public || s.SignedIn()
}

// EntryScope says which entries a subject may come across in listings,
// search results and suggestions. It always applies on top of the category
// rule: only categories the subject can see are considered at all.
//
// Staff get the same scope as everyone else: lists show admins and
// moderators what members see. Other people's drafts, private, unlisted
// and hidden entries reach them through the moderation queue and by link
// (CanViewEntry), never mixed into lists and counts.
type EntryScope struct {
	// OwnerID is the member whose own entries are always included,
	// 0 for anonymous visitors.
	OwnerID int64
	// Unlisted includes published entries that are reachable by link
	// only. It is for lists a member keeps for themselves (see Personal).
	Unlisted bool
}

// Personal is the scope of a list the subject made for themselves: their
// favourites, a collection of their own. It also covers unlisted entries.
// They could only put one there with its link in hand, and nobody else
// reads the list through this scope. Private entries and drafts of others
// stay out as everywhere: an entry that was taken back disappears from
// the lists it was in.
func Personal(s Subject) EntryScope {
	scope := EntryScopeOf(s)
	scope.Unlisted = s.SignedIn()
	return scope
}

// EntryScopeOf returns the scope of a subject.
func EntryScopeOf(s Subject) EntryScope {
	var scope EntryScope
	if s.SignedIn() {
		scope.OwnerID = s.UserID
	}
	return scope
}

// PublicScope covers what is meant for everybody who may see a category:
// published public entries, and nothing else – not even the subject's own
// drafts. Showcases such as the featured entries of the home page use it,
// so that a page shown to one member is the page every member gets.
func PublicScope() EntryScope { return EntryScope{} }

// ListedSQL returns a SQL condition, with its arguments, that holds for the
// entries the scope covers inside the given categories: published public
// entries and the subject's own entries – for staff too. alias is
// the name of the entries table in the surrounding query. Unlisted entries
// of others are reachable by link only and therefore never match, unless
// the scope is that of a personal list (Unlisted).
//
// This is the single place that turns the listing rule into SQL; queries
// that enumerate entries must use it instead of their own conditions.
func (sc EntryScope) ListedSQL(alias string, categoryIDs []int64) (string, []any) {
	if len(categoryIDs) == 0 {
		return "0 = 1", nil
	}
	args := make([]any, 0, len(categoryIDs)+1)
	var sql strings.Builder
	sql.WriteString(alias + ".category_id IN (")
	for i, id := range categoryIDs {
		if i > 0 {
			sql.WriteString(", ")
		}
		sql.WriteString("?")
		args = append(args, id)
	}
	sql.WriteString(")")
	forEverybody := alias + ".status = 'published' AND " + alias + ".visibility = 'public'"
	if sc.Unlisted {
		forEverybody = alias + ".status = 'published' AND " + alias + ".visibility <> 'private'"
	}
	// What a moderator has hidden is listed for its owner only; staff
	// find it in the moderation queue.
	forEverybody += " AND " + alias + ".hidden_at IS NULL"
	if sc.OwnerID != 0 {
		sql.WriteString(" AND ((" + forEverybody + ") OR " + alias + ".owner_id = ?)")
		args = append(args, sc.OwnerID)
	} else {
		sql.WriteString(" AND " + forEverybody)
	}
	return sql.String(), args
}

// EntryFacts is what the viewing rule has to know about one entry.
type EntryFacts struct {
	OwnerID    int64
	Visibility store.EntryVisibility
	Published  bool
	// Hidden is set while a moderator has taken the entry out of sight.
	Hidden bool
	// AnonymousDownload is the owner's switch "download without an
	// account". It only matters for CanDownloadFrom.
	AnonymousDownload bool
}

// CanViewEntry reports whether the subject may open an entry filed in a
// category with the given audience. An entry is never more visible than its
// category: whoever cannot see the category cannot see the entry, not even
// its owner. Inside a visible category the owner and staff see everything,
// everybody else sees what is published, not private and not hidden by a
// moderator. Unlisted entries can be opened by link but are left out of
// listings (see ListedSQL).
func CanViewEntry(s Subject, e EntryFacts, category Audience) bool {
	if !CanSee(s, category) {
		return false
	}
	if Can(s, ViewAllEntries) || (s.SignedIn() && s.UserID == e.OwnerID) {
		return true
	}
	return e.Published && e.Visibility != store.EntryPrivate && !e.Hidden
}

// CanDownloadFrom reports whether the subject may download the files of an
// entry. Whoever cannot open the entry cannot download from it. Members
// download from every entry they can open; a visitor without an account
// only where the owner of the entry allowed it.
func CanDownloadFrom(s Subject, e EntryFacts, category Audience) bool {
	if !CanViewEntry(s, e, category) {
		return false
	}
	return s.SignedIn() || e.AnonymousDownload
}

// CanFileIn reports whether the subject may put an entry into a category
// with the given audience: they need the right to create entries and have
// to be able to see the category themselves.
func CanFileIn(s Subject, category Audience) bool {
	return Can(s, CreateEntry) && CanSee(s, category)
}

// Audience says who may see a category and everything filed under it. The
// zero value means "no restriction".
type Audience struct {
	// MembersOnly requires a signed-in member.
	MembersOnly bool
	// Roles, when not nil, lists the role keys that may see the content.
	// An empty, non-nil set means nobody but admins.
	Roles map[string]bool
}

// Restrict combines two audiences so that the stricter rule wins: a visitor
// has to satisfy both. It is used to add a category's own rule to the rule
// inherited from its ancestors.
func (a Audience) Restrict(b Audience) Audience {
	out := Audience{MembersOnly: a.MembersOnly || b.MembersOnly}
	switch {
	case a.Roles == nil && b.Roles == nil:
	case a.Roles == nil:
		out.Roles = copyRoles(b.Roles, nil)
	case b.Roles == nil:
		out.Roles = copyRoles(a.Roles, nil)
	default:
		out.Roles = copyRoles(a.Roles, b.Roles)
	}
	return out
}

// copyRoles returns the keys of roles, limited to those also in only (if given).
func copyRoles(roles, only map[string]bool) map[string]bool {
	out := make(map[string]bool, len(roles))
	for key := range roles {
		if only == nil || only[key] {
			out[key] = true
		}
	}
	return out
}

// Restricted reports whether the audience excludes anonymous visitors.
func (a Audience) Restricted() bool {
	return a.MembersOnly || a.Roles != nil
}

// CanSee reports whether the subject belongs to the audience. Admins see
// everything, otherwise they could not manage it.
func CanSee(s Subject, a Audience) bool {
	if s.SignedIn() && s.Level >= Admin {
		return true
	}
	if a.Roles != nil {
		return s.SignedIn() && a.Roles[s.RoleKey]
	}
	if a.MembersOnly {
		return s.SignedIn()
	}
	return true
}

// Actions returns every action the policy knows, for exhaustive tests.
func Actions() []Action {
	out := make([]Action, 0, len(policy))
	for action := range policy {
		out = append(out, action)
	}
	return out
}

// Can reports whether the subject may perform the action on any object,
// regardless of who owns it. Unknown actions are always denied.
func Can(s Subject, action Action) bool {
	r, ok := policy[action]
	if !ok {
		return false
	}
	return s.Level >= r.min
}

// CanOn reports whether the subject may perform the action on an object
// owned by ownerID: either through their tier alone or because they own it.
func CanOn(s Subject, action Action, ownerID int64) bool {
	if Can(s, action) {
		return true
	}
	r, ok := policy[action]
	if !ok || r.ownMin == 0 {
		return false
	}
	return s.SignedIn() && s.UserID == ownerID && s.Level >= r.ownMin
}
