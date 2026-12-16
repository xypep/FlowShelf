package store

// Hand-written enum types used by the generated code (see overrides in sqlc.yaml).

// UserStatus is the lifecycle state of an account.
type UserStatus string

const (
	UserPending  UserStatus = "pending"  // registered, waiting for admin approval
	UserActive   UserStatus = "active"   // may sign in
	UserDisabled UserStatus = "disabled" // blocked by an admin
)

// RoleLevel is the permission tier a role grants.
type RoleLevel string

const (
	LevelViewer    RoleLevel = "viewer"
	LevelUploader  RoleLevel = "uploader"
	LevelModerator RoleLevel = "moderator"
	LevelAdmin     RoleLevel = "admin"
)

// Keys of the built-in roles.
const (
	RoleAdmin     = "admin"
	RoleModerator = "moderator"
	RoleUploader  = "uploader"
	RoleViewer    = "viewer"
	RoleCustom1   = "custom1"
	RoleCustom2   = "custom2"
)

// CategoryVisibility is a category's own access rule. The effective rule of
// a category also includes the rules of all its ancestors.
type CategoryVisibility string

const (
	CategoryInherit CategoryVisibility = "inherit" // no restriction of its own
	CategoryMembers CategoryVisibility = "members" // signed-in members only
	CategoryRoles   CategoryVisibility = "roles"   // only the listed roles
)

// FieldType is the kind of value a category field holds. It is fixed when
// the field is created.
type FieldType string

const (
	FieldText        FieldType = "text"
	FieldNumber      FieldType = "number"
	FieldSelect      FieldType = "select"      // one of the field's options
	FieldMultiSelect FieldType = "multiselect" // any number of the field's options
	FieldBool        FieldType = "bool"        // yes / no
	FieldDimensions  FieldType = "dimensions"  // width × height × depth
)

// EntryVisibility says who may see a published entry.
type EntryVisibility string

const (
	EntryPublic   EntryVisibility = "public"   // listed and findable
	EntryUnlisted EntryVisibility = "unlisted" // reachable by link only
	EntryPrivate  EntryVisibility = "private"  // owner and staff only
)

// EntryStatus tells a draft from a published entry.
type EntryStatus string

const (
	EntryDraft     EntryStatus = "draft"
	EntryPublished EntryStatus = "published"
)
