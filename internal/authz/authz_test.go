package authz

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/auth"
	"github.com/xypep/flowshelf/internal/store"
)

// The six roles of the instance plus the anonymous visitor. The two custom
// roles are tested at both tiers an admin can give them.
var roles = []struct {
	name    string
	subject Subject
}{
	{"anonymous", Subject{}},
	{"viewer", Subject{UserID: 10, RoleKey: store.RoleViewer, Level: Viewer}},
	{"custom1 (viewer tier)", Subject{UserID: 11, RoleKey: store.RoleCustom1, Level: Viewer}},
	{"custom2 (uploader tier)", Subject{UserID: 12, RoleKey: store.RoleCustom2, Level: Uploader}},
	{"uploader", Subject{UserID: 13, RoleKey: store.RoleUploader, Level: Uploader}},
	{"moderator", Subject{UserID: 14, RoleKey: store.RoleModerator, Level: Moderator}},
	{"admin", Subject{UserID: 15, RoleKey: store.RoleAdmin, Level: Admin}},
}

// expectation lists, per action, which roles may act on *anything* (any) and
// which may act on *their own* objects (own). Order matches the roles slice:
// anonymous, viewer, custom1/viewer, custom2/uploader, uploader, moderator, admin.
type expectation struct {
	any [7]bool
	own [7]bool
}

const (
	y = true
	n = false
)

var matrix = map[Action]expectation{
	// Administration: admin only, ownership never helps.
	ManageUsers:      {any: [7]bool{n, n, n, n, n, n, y}, own: [7]bool{n, n, n, n, n, n, y}},
	ManageInvites:    {any: [7]bool{n, n, n, n, n, n, y}, own: [7]bool{n, n, n, n, n, n, y}},
	ManageRoles:      {any: [7]bool{n, n, n, n, n, n, y}, own: [7]bool{n, n, n, n, n, n, y}},
	ManageSettings:   {any: [7]bool{n, n, n, n, n, n, y}, own: [7]bool{n, n, n, n, n, n, y}},
	ManageCategories: {any: [7]bool{n, n, n, n, n, n, y}, own: [7]bool{n, n, n, n, n, n, y}},
	ManageBackups:    {any: [7]bool{n, n, n, n, n, n, y}, own: [7]bool{n, n, n, n, n, n, y}},
	ExportInstance:   {any: [7]bool{n, n, n, n, n, n, y}, own: [7]bool{n, n, n, n, n, n, y}},
	ImportInstance:   {any: [7]bool{n, n, n, n, n, n, y}, own: [7]bool{n, n, n, n, n, n, y}},
	ExportCategory:   {any: [7]bool{n, n, n, n, n, n, y}, own: [7]bool{n, n, n, n, n, n, y}},
	ImportCategory:   {any: [7]bool{n, n, n, n, n, n, y}, own: [7]bool{n, n, n, n, n, n, y}},
	ViewInstanceStat: {any: [7]bool{n, n, n, n, n, n, y}, own: [7]bool{n, n, n, n, n, n, y}},
	PinEntry:         {any: [7]bool{n, n, n, n, n, n, y}, own: [7]bool{n, n, n, n, n, n, y}},
	DecideSuggest:    {any: [7]bool{n, n, n, n, n, n, y}, own: [7]bool{n, n, n, n, n, n, y}},

	// Moderation: moderator and admin.
	ViewAllEntries:  {any: [7]bool{n, n, n, n, n, y, y}, own: [7]bool{n, n, n, n, n, y, y}},
	VerifyEntry:     {any: [7]bool{n, n, n, n, n, y, y}, own: [7]bool{n, n, n, n, n, y, y}},
	ModerateContent: {any: [7]bool{n, n, n, n, n, y, y}, own: [7]bool{n, n, n, n, n, y, y}},

	// Own content from the uploader tier, anyone's from moderator.
	EditEntry:     {any: [7]bool{n, n, n, n, n, y, y}, own: [7]bool{n, n, n, y, y, y, y}},
	ExportEntry:   {any: [7]bool{n, n, n, n, n, y, y}, own: [7]bool{n, n, n, y, y, y, y}},
	ConfigureSync: {any: [7]bool{n, n, n, n, n, y, y}, own: [7]bool{n, n, n, y, y, y, y}},

	// Own content for every member, anyone's from moderator.
	DeleteEntry:      {any: [7]bool{n, n, n, n, n, y, y}, own: [7]bool{n, y, y, y, y, y, y}},
	ViewEntryStats:   {any: [7]bool{n, n, n, n, n, y, y}, own: [7]bool{n, y, y, y, y, y, y}},
	DeleteComment:    {any: [7]bool{n, n, n, n, n, y, y}, own: [7]bool{n, y, y, y, y, y, y}},
	DeleteCollection: {any: [7]bool{n, n, n, n, n, y, y}, own: [7]bool{n, y, y, y, y, y, y}},

	// Strictly personal: only the owner, not even admins.
	EditComment:    {any: [7]bool{n, n, n, n, n, n, n}, own: [7]bool{n, y, y, y, y, y, y}},
	EditCollection: {any: [7]bool{n, n, n, n, n, n, n}, own: [7]bool{n, y, y, y, y, y, y}},
	// An upload in progress: only whoever started it, and only while they may upload.
	UseUpload: {any: [7]bool{n, n, n, n, n, n, n}, own: [7]bool{n, n, n, y, y, y, y}},

	// Contributing: uploader tier and above.
	CreateEntry: {any: [7]bool{n, n, n, y, y, y, y}, own: [7]bool{n, n, n, y, y, y, y}},
	ImportEntry: {any: [7]bool{n, n, n, y, y, y, y}, own: [7]bool{n, n, n, y, y, y, y}},

	// Membership: everyone who is signed in.
	Comment:           {any: [7]bool{n, y, y, y, y, y, y}, own: [7]bool{n, y, y, y, y, y, y}},
	Favorite:          {any: [7]bool{n, y, y, y, y, y, y}, own: [7]bool{n, y, y, y, y, y, y}},
	CreateCollection:  {any: [7]bool{n, y, y, y, y, y, y}, own: [7]bool{n, y, y, y, y, y, y}},
	ReportContent:     {any: [7]bool{n, y, y, y, y, y, y}, own: [7]bool{n, y, y, y, y, y, y}},
	SuggestCategory:   {any: [7]bool{n, y, y, y, y, y, y}, own: [7]bool{n, y, y, y, y, y, y}},
	EditOwnProfile:    {any: [7]bool{n, y, y, y, y, y, y}, own: [7]bool{n, y, y, y, y, y, y}},
	ViewMemberContent: {any: [7]bool{n, y, y, y, y, y, y}, own: [7]bool{n, y, y, y, y, y, y}},
}

// Every role × every action, for someone else's object and for their own.
func TestPermissionMatrix(t *testing.T) {
	const someoneElse = 999
	for action, want := range matrix {
		for i, role := range roles {
			if got := Can(role.subject, action); got != want.any[i] {
				t.Errorf("Can(%s, %s) = %v, want %v", role.name, action, got, want.any[i])
			}
			if got := CanOn(role.subject, action, someoneElse); got != want.any[i] {
				t.Errorf("CanOn(%s, %s, someone else's) = %v, want %v", role.name, action, got, want.any[i])
			}
			if got := CanOn(role.subject, action, role.subject.UserID); got != want.own[i] {
				t.Errorf("CanOn(%s, %s, own) = %v, want %v", role.name, action, got, want.own[i])
			}
		}
	}
}

// The matrix above must cover the policy completely, and vice versa: adding
// an action without deciding its expected outcome fails this test.
func TestMatrixCoversEveryAction(t *testing.T) {
	actions := Actions()
	sort.Slice(actions, func(i, j int) bool { return actions[i] < actions[j] })
	for _, action := range actions {
		if _, ok := matrix[action]; !ok {
			t.Errorf("action %q is in the policy but not in the test matrix", action)
		}
	}
	for action := range matrix {
		if _, ok := policy[action]; !ok {
			t.Errorf("action %q is in the test matrix but not in the policy", action)
		}
	}
}

func TestUnknownActionIsDenied(t *testing.T) {
	admin := Subject{UserID: 1, RoleKey: store.RoleAdmin, Level: Admin}
	if Can(admin, "made.up") || CanOn(admin, "made.up", admin.UserID) {
		t.Error("an action missing from the policy must be denied, even for admins")
	}
}

// Ownership must never help an anonymous visitor, even if an object's owner
// id happens to be zero.
func TestAnonymousNeverOwnsAnything(t *testing.T) {
	for action := range policy {
		if CanOn(Subject{}, action, 0) {
			t.Errorf("anonymous visitor may %s on an object with owner 0", action)
		}
	}
}

// Rights only ever grow with the tier.
func TestHigherTiersIncludeLowerOnes(t *testing.T) {
	tiers := []Level{Anonymous, Viewer, Uploader, Moderator, Admin}
	for action := range policy {
		allowedBefore := false
		for _, tier := range tiers {
			allowed := Can(Subject{UserID: 1, Level: tier}, action)
			if allowedBefore && !allowed {
				t.Errorf("%s: allowed at a lower tier but denied at %s", action, tier)
			}
			allowedBefore = allowedBefore || allowed
		}
	}
}

func TestLevelOfAndString(t *testing.T) {
	cases := map[store.RoleLevel]Level{
		store.LevelViewer: Viewer, store.LevelUploader: Uploader,
		store.LevelModerator: Moderator, store.LevelAdmin: Admin,
		"": Anonymous, "root": Anonymous,
	}
	for stored, want := range cases {
		if got := LevelOf(stored); got != want {
			t.Errorf("LevelOf(%q) = %v, want %v", stored, got, want)
		}
	}
	for _, level := range []Level{Viewer, Uploader, Moderator, Admin} {
		if LevelOf(store.RoleLevel(level.String())) != level {
			t.Errorf("String/LevelOf do not round-trip for %d", level)
		}
	}
}

func TestSubjectOf(t *testing.T) {
	if s := SubjectOf(nil); s.SignedIn() || s.Level != Anonymous {
		t.Errorf("nil identity = %+v, want anonymous", s)
	}
	id := &auth.Identity{
		User: store.User{ID: 7, Username: "ada"},
		Role: store.Role{Key: store.RoleCustom1, Level: store.LevelUploader},
	}
	s := SubjectOf(id)
	if s.UserID != 7 || s.RoleKey != store.RoleCustom1 || s.Level != Uploader || !s.SignedIn() {
		t.Errorf("SubjectOf = %+v", s)
	}
}

func TestCanBrowse(t *testing.T) {
	member := Subject{UserID: 7, RoleKey: store.RoleViewer, Level: Viewer}
	admin := Subject{UserID: 1, RoleKey: store.RoleAdmin, Level: Admin}
	// A subject without a tier (e.g. a role with an unknown level) is treated like a visitor.
	broken := Subject{UserID: 9}
	cases := []struct {
		name    string
		subject Subject
		mode    AccessMode
		want    bool
	}{
		{"private, anonymous", Subject{}, Private, false},
		{"private, member", member, Private, true},
		{"private, admin", admin, Private, true},
		{"private, no tier", broken, Private, false},
		{"public, anonymous", Subject{}, Public, true},
		{"public, member", member, Public, true},
		{"public, no tier", broken, Public, true},
	}
	for _, tc := range cases {
		if got := CanBrowse(tc.subject, tc.mode); got != tc.want {
			t.Errorf("%s: CanBrowse = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func roleSet(keys ...string) map[string]bool {
	out := map[string]bool{}
	for _, key := range keys {
		out[key] = true
	}
	return out
}

func TestCanSeeAudience(t *testing.T) {
	anon := Subject{}
	viewer := Subject{UserID: 1, RoleKey: store.RoleViewer, Level: Viewer}
	family := Subject{UserID: 2, RoleKey: store.RoleCustom1, Level: Viewer}
	moderator := Subject{UserID: 3, RoleKey: store.RoleModerator, Level: Moderator}
	admin := Subject{UserID: 4, RoleKey: store.RoleAdmin, Level: Admin}

	cases := []struct {
		name     string
		audience Audience
		want     map[*Subject]bool
	}{
		{"no restriction", Audience{},
			map[*Subject]bool{&anon: true, &viewer: true, &family: true, &moderator: true, &admin: true}},
		{"members", Audience{MembersOnly: true},
			map[*Subject]bool{&anon: false, &viewer: true, &family: true, &moderator: true, &admin: true}},
		{"one role", Audience{Roles: roleSet(store.RoleCustom1)},
			map[*Subject]bool{&anon: false, &viewer: false, &family: true, &moderator: false, &admin: true}},
		{"two roles", Audience{Roles: roleSet(store.RoleCustom1, store.RoleModerator)},
			map[*Subject]bool{&anon: false, &viewer: false, &family: true, &moderator: true, &admin: true}},
		{"no role left", Audience{Roles: roleSet()},
			map[*Subject]bool{&anon: false, &viewer: false, &family: false, &moderator: false, &admin: true}},
	}
	for _, tc := range cases {
		for subject, want := range tc.want {
			if got := CanSee(*subject, tc.audience); got != want {
				t.Errorf("%s: CanSee(%s) = %v, want %v", tc.name, subject.RoleKey, got, want)
			}
		}
	}
}

func TestAudienceRestrictStricterRuleWins(t *testing.T) {
	open := Audience{}
	members := Audience{MembersOnly: true}
	family := Audience{Roles: roleSet(store.RoleCustom1)}
	familyAndMods := Audience{Roles: roleSet(store.RoleCustom1, store.RoleModerator)}
	uploaders := Audience{Roles: roleSet(store.RoleUploader)}

	if got := open.Restrict(open); got.Restricted() {
		t.Error("open + open must stay open")
	}
	if got := open.Restrict(members); !got.MembersOnly || got.Roles != nil {
		t.Errorf("open + members = %+v", got)
	}
	if got := members.Restrict(open); !got.MembersOnly {
		t.Error("a child cannot loosen its parent: members + inherit must stay members")
	}
	if got := familyAndMods.Restrict(family); len(got.Roles) != 1 || !got.Roles[store.RoleCustom1] {
		t.Errorf("role lists must intersect, got %v", got.Roles)
	}
	if got := family.Restrict(members); !got.MembersOnly || !got.Roles[store.RoleCustom1] {
		t.Errorf("roles + members = %+v", got)
	}
	// Disjoint lists leave nobody (but admins).
	got := family.Restrict(uploaders)
	if got.Roles == nil || len(got.Roles) != 0 {
		t.Errorf("disjoint role lists must give an empty set, got %v", got.Roles)
	}
	if CanSee(Subject{UserID: 2, RoleKey: store.RoleCustom1, Level: Viewer}, got) {
		t.Error("nobody but admins may see a category with disjoint role rules")
	}
	// Restrict must not modify its operands.
	if len(familyAndMods.Roles) != 2 || len(family.Roles) != 1 {
		t.Error("Restrict changed its input")
	}
}

func TestEntryScopeOf(t *testing.T) {
	cases := []struct {
		subject Subject
		want    EntryScope
	}{
		{Subject{}, EntryScope{}},
		{Subject{UserID: 7, Level: Viewer}, EntryScope{OwnerID: 7}},
		{Subject{UserID: 7, Level: Uploader}, EntryScope{OwnerID: 7}},
		{Subject{UserID: 7, Level: Moderator}, EntryScope{All: true, OwnerID: 7}},
		{Subject{UserID: 7, Level: Admin}, EntryScope{All: true, OwnerID: 7}},
	}
	for _, c := range cases {
		if got := EntryScopeOf(c.subject); got != c.want {
			t.Errorf("EntryScopeOf(%+v) = %+v, want %+v", c.subject, got, c.want)
		}
	}
}

// A personal list covers what the subject may open: it adds the unlisted
// entries, and only for someone who is signed in.
func TestPersonalScope(t *testing.T) {
	cases := []struct {
		subject Subject
		want    EntryScope
	}{
		{Subject{}, EntryScope{}},
		{Subject{UserID: 7, Level: Viewer}, EntryScope{OwnerID: 7, Unlisted: true}},
		{Subject{UserID: 7, Level: Uploader}, EntryScope{OwnerID: 7, Unlisted: true}},
		{Subject{UserID: 7, Level: Moderator}, EntryScope{All: true, OwnerID: 7, Unlisted: true}},
	}
	for _, c := range cases {
		if got := Personal(c.subject); got != c.want {
			t.Errorf("Personal(%+v) = %+v, want %+v", c.subject, got, c.want)
		}
	}
	// The listing rule of a personal list is the viewing rule: what it
	// lists is exactly what CanViewEntry lets the subject open.
	viewer := Subject{UserID: 7, Level: Viewer}
	sql, _ := Personal(viewer).ListedSQL("e", []int64{1})
	for _, c := range []struct {
		facts EntryFacts
		words string
	}{
		{EntryFacts{OwnerID: 8, Published: true, Visibility: store.EntryPublic}, "public"},
		{EntryFacts{OwnerID: 8, Published: true, Visibility: store.EntryUnlisted}, "unlisted"},
		{EntryFacts{OwnerID: 8, Published: true, Visibility: store.EntryPrivate}, "private"},
		{EntryFacts{OwnerID: 8, Published: false, Visibility: store.EntryPublic}, "draft"},
		{EntryFacts{OwnerID: 8, Published: true, Visibility: store.EntryPublic, Hidden: true}, "hidden public"},
		{EntryFacts{OwnerID: 8, Published: true, Visibility: store.EntryUnlisted, Hidden: true}, "hidden unlisted"},
	} {
		listed := c.facts.Published && c.facts.Visibility != store.EntryPrivate && !c.facts.Hidden
		if CanViewEntry(viewer, c.facts, Audience{}) != listed {
			t.Errorf("%s entry of someone else: viewing rule and personal list disagree", c.words)
		}
	}
	if !strings.Contains(sql, "e.status = 'published' AND e.visibility <> 'private' AND e.hidden_at IS NULL") {
		t.Errorf("personal list SQL = %s", sql)
	}
}

func TestListedSQL(t *testing.T) {
	cases := []struct {
		name       string
		scope      EntryScope
		categories []int64
		wantSQL    string
		wantArgs   []any
	}{
		{"no category", EntryScope{All: true}, nil, "0 = 1", nil},
		{"anonymous", EntryScope{}, []int64{3, 5},
			"e.category_id IN (?, ?) AND e.status = 'published' AND e.visibility = 'public' AND e.hidden_at IS NULL", []any{int64(3), int64(5)}},
		{"member", EntryScope{OwnerID: 9}, []int64{3},
			"e.category_id IN (?) AND ((e.status = 'published' AND e.visibility = 'public' AND e.hidden_at IS NULL) OR e.owner_id = ?)", []any{int64(3), int64(9)}},
		{"staff", EntryScope{All: true, OwnerID: 9}, []int64{3}, "e.category_id IN (?)", []any{int64(3)}},
		{"personal list", EntryScope{OwnerID: 9, Unlisted: true}, []int64{3},
			"e.category_id IN (?) AND ((e.status = 'published' AND e.visibility <> 'private' AND e.hidden_at IS NULL) OR e.owner_id = ?)", []any{int64(3), int64(9)}},
		{"personal list of staff", EntryScope{All: true, OwnerID: 9, Unlisted: true}, []int64{3}, "e.category_id IN (?)", []any{int64(3)}},
	}
	for _, c := range cases {
		gotSQL, gotArgs := c.scope.ListedSQL("e", c.categories)
		if gotSQL != c.wantSQL || !reflect.DeepEqual(gotArgs, c.wantArgs) {
			t.Errorf("%s:\n got  %s %v\n want %s %v", c.name, gotSQL, gotArgs, c.wantSQL, c.wantArgs)
		}
	}
}

func TestCanViewEntry(t *testing.T) {
	anon := Subject{}
	viewer := Subject{UserID: 1, RoleKey: store.RoleViewer, Level: Viewer}
	owner := Subject{UserID: 2, RoleKey: store.RoleUploader, Level: Uploader}
	moderator := Subject{UserID: 3, RoleKey: store.RoleModerator, Level: Moderator}
	admin := Subject{UserID: 4, RoleKey: store.RoleAdmin, Level: Admin}
	everyone := []*Subject{&anon, &viewer, &owner, &moderator, &admin}

	open := Audience{}
	members := Audience{MembersOnly: true}
	family := Audience{MembersOnly: true, Roles: roleSet(store.RoleCustom1)}

	cases := []struct {
		name     string
		entry    EntryFacts
		category Audience
		mayView  []*Subject
	}{
		{"published public", EntryFacts{OwnerID: 2, Visibility: store.EntryPublic, Published: true}, open,
			[]*Subject{&anon, &viewer, &owner, &moderator, &admin}},
		{"published unlisted opens by link", EntryFacts{OwnerID: 2, Visibility: store.EntryUnlisted, Published: true}, open,
			[]*Subject{&anon, &viewer, &owner, &moderator, &admin}},
		{"published private", EntryFacts{OwnerID: 2, Visibility: store.EntryPrivate, Published: true}, open,
			[]*Subject{&owner, &moderator, &admin}},
		{"public draft", EntryFacts{OwnerID: 2, Visibility: store.EntryPublic}, open,
			[]*Subject{&owner, &moderator, &admin}},
		{"unlisted draft", EntryFacts{OwnerID: 2, Visibility: store.EntryUnlisted}, open,
			[]*Subject{&owner, &moderator, &admin}},
		// What a moderator has hidden is for its owner and staff, however
		// public it was.
		{"hidden public", EntryFacts{OwnerID: 2, Visibility: store.EntryPublic, Published: true, Hidden: true}, open,
			[]*Subject{&owner, &moderator, &admin}},
		{"hidden unlisted", EntryFacts{OwnerID: 2, Visibility: store.EntryUnlisted, Published: true, Hidden: true}, open,
			[]*Subject{&owner, &moderator, &admin}},
		{"hidden in a category for another role", EntryFacts{OwnerID: 2, Visibility: store.EntryPublic, Published: true, Hidden: true}, family,
			[]*Subject{&admin}},
		{"public in a members category", EntryFacts{OwnerID: 2, Visibility: store.EntryPublic, Published: true}, members,
			[]*Subject{&viewer, &owner, &moderator, &admin}},
		{"unlisted in a members category", EntryFacts{OwnerID: 2, Visibility: store.EntryUnlisted, Published: true}, members,
			[]*Subject{&viewer, &owner, &moderator, &admin}},
		// The category rule beats everything: neither owning the entry nor
		// being a moderator opens a category one is not let into.
		{"public in a category for another role", EntryFacts{OwnerID: 2, Visibility: store.EntryPublic, Published: true}, family,
			[]*Subject{&admin}},
		{"own draft in a category for another role", EntryFacts{OwnerID: 2, Visibility: store.EntryPrivate}, family,
			[]*Subject{&admin}},
	}
	for _, tc := range cases {
		allowed := map[*Subject]bool{}
		for _, s := range tc.mayView {
			allowed[s] = true
		}
		for _, s := range everyone {
			if got := CanViewEntry(*s, tc.entry, tc.category); got != allowed[s] {
				t.Errorf("%s: CanViewEntry(%s #%d) = %v, want %v", tc.name, s.Level, s.UserID, got, allowed[s])
			}
		}
	}
	// An anonymous subject never matches an entry by "owner 0".
	if CanViewEntry(anon, EntryFacts{OwnerID: 0, Visibility: store.EntryPrivate}, open) {
		t.Error("anonymous visitor is treated as owner of an ownerless entry")
	}
}

func TestCanDownloadFrom(t *testing.T) {
	anon := Subject{}
	viewer := Subject{UserID: 1, RoleKey: store.RoleViewer, Level: Viewer}
	owner := Subject{UserID: 2, RoleKey: store.RoleUploader, Level: Uploader}
	moderator := Subject{UserID: 3, RoleKey: store.RoleModerator, Level: Moderator}
	admin := Subject{UserID: 4, RoleKey: store.RoleAdmin, Level: Admin}
	everyone := []*Subject{&anon, &viewer, &owner, &moderator, &admin}
	names := map[*Subject]string{&anon: "anonymous", &viewer: "viewer", &owner: "owner", &moderator: "moderator", &admin: "admin"}

	open := Audience{}
	members := Audience{MembersOnly: true}
	family := Audience{MembersOnly: true, Roles: roleSet(store.RoleCustom1)}
	entry := func(visibility store.EntryVisibility, published, anonymous bool) EntryFacts {
		return EntryFacts{OwnerID: 2, Visibility: visibility, Published: published, AnonymousDownload: anonymous}
	}

	cases := []struct {
		name     string
		entry    EntryFacts
		category Audience
		may      []*Subject
	}{
		{"public, switch off: members only", entry(store.EntryPublic, true, false), open,
			[]*Subject{&viewer, &owner, &moderator, &admin}},
		{"public, switch on: everyone", entry(store.EntryPublic, true, true), open,
			[]*Subject{&anon, &viewer, &owner, &moderator, &admin}},
		{"unlisted, switch on: everyone with the link", entry(store.EntryUnlisted, true, true), open,
			[]*Subject{&anon, &viewer, &owner, &moderator, &admin}},
		{"unlisted, switch off", entry(store.EntryUnlisted, true, false), open,
			[]*Subject{&viewer, &owner, &moderator, &admin}},
		// The switch never opens what the visitor cannot see.
		{"private, switch on", entry(store.EntryPrivate, true, true), open,
			[]*Subject{&owner, &moderator, &admin}},
		{"draft, switch on", entry(store.EntryPublic, false, true), open,
			[]*Subject{&owner, &moderator, &admin}},
		{"hidden by a moderator, switch on", EntryFacts{OwnerID: 2, Visibility: store.EntryPublic, Published: true, AnonymousDownload: true, Hidden: true}, open,
			[]*Subject{&owner, &moderator, &admin}},
		{"members category, switch on", entry(store.EntryPublic, true, true), members,
			[]*Subject{&viewer, &owner, &moderator, &admin}},
		{"category for another role, switch on", entry(store.EntryPublic, true, true), family,
			[]*Subject{&admin}},
	}
	for _, tc := range cases {
		allowed := map[*Subject]bool{}
		for _, s := range tc.may {
			allowed[s] = true
		}
		for _, s := range everyone {
			if got := CanDownloadFrom(*s, tc.entry, tc.category); got != allowed[s] {
				t.Errorf("%s: %s may download = %v, want %v", tc.name, names[s], got, allowed[s])
			}
			// Downloading never reaches further than viewing.
			if CanDownloadFrom(*s, tc.entry, tc.category) && !CanViewEntry(*s, tc.entry, tc.category) {
				t.Errorf("%s: %s may download what they cannot see", tc.name, names[s])
			}
		}
	}
}

func TestCanFileIn(t *testing.T) {
	viewer := Subject{UserID: 1, RoleKey: store.RoleViewer, Level: Viewer}
	uploader := Subject{UserID: 2, RoleKey: store.RoleUploader, Level: Uploader}
	custom := Subject{UserID: 3, RoleKey: store.RoleCustom2, Level: Uploader}
	admin := Subject{UserID: 4, RoleKey: store.RoleAdmin, Level: Admin}
	onlyCustom := Audience{MembersOnly: true, Roles: roleSet(store.RoleCustom2)}

	cases := []struct {
		subject  Subject
		category Audience
		want     bool
	}{
		{Subject{}, Audience{}, false},
		{viewer, Audience{}, false},
		{uploader, Audience{}, true},
		{uploader, Audience{MembersOnly: true}, true},
		{uploader, onlyCustom, false},
		{custom, onlyCustom, true},
		{admin, onlyCustom, true},
	}
	for _, tc := range cases {
		if got := CanFileIn(tc.subject, tc.category); got != tc.want {
			t.Errorf("CanFileIn(%s/%s, %+v) = %v, want %v", tc.subject.Level, tc.subject.RoleKey, tc.category, got, tc.want)
		}
	}
}
