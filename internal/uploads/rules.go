package uploads

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/images"
	"github.com/xypep/flowshelf/internal/limits"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/validation"
)

// SettingTypes is the settings key of the instance-wide list of allowed
// file types (stored as limits.Types.String; missing = every type).
const SettingTypes = "upload_types"

var (
	// ErrTypeNotAllowed means the file's type is not on the list of its place.
	ErrTypeNotAllowed = errors.New("uploads: file type is not allowed")
	// ErrQuotaExceeded means the member's storage does not have room for the file.
	ErrQuotaExceeded = errors.New("uploads: not enough storage left")
)

// RuleError says which rule a file broke (Rule is ErrTooLarge,
// ErrTypeNotAllowed, ErrQuotaExceeded, ErrNotAPicture or ErrNoPictures) and
// carries the numbers needed to explain it.
type RuleError struct {
	Rule error
	// Rules are the rules of the place, for ErrTooLarge and ErrTypeNotAllowed.
	Rules limits.Rules
	// Used and Quota describe the member's storage, for ErrQuotaExceeded.
	Used, Quota int64
}

func (e *RuleError) Error() string { return e.Rule.Error() }

// Unwrap lets errors.Is find the broken rule.
func (e *RuleError) Unwrap() error { return e.Rule }

// Message explains the problem to the person uploading the file.
func (e *RuleError) Message() string {
	switch e.Rule {
	case ErrTooLarge:
		return fmt.Sprintf("Larger than the limit of %s per file.", limits.FormatBytes(e.Rules.MaxBytes))
	case ErrTypeNotAllowed:
		return fmt.Sprintf("This file type is not allowed here. Allowed: %s.", e.Rules.Types)
	case ErrQuotaExceeded:
		return fmt.Sprintf("Not enough storage left: %s of your %s are in use.", limits.FormatBytes(e.Used), limits.FormatBytes(e.Quota))
	case ErrNotAPicture:
		return fmt.Sprintf("This file is not a picture that can be shown. Use a JPEG, PNG, WebP, GIF or AVIF picture of up to %d megapixels.", images.MaxPixels/1_000_000)
	case ErrNoPictures:
		return "Pictures cannot be added on this server."
	}
	return "This file cannot be uploaded."
}

// Check reports the rule a file of this name and size breaks in a place
// with the given rules: a *RuleError, or nil when the file is fine.
func Check(rules limits.Rules, name string, size int64) error {
	if !rules.Types.Allows(name) {
		return &RuleError{Rule: ErrTypeNotAllowed, Rules: rules}
	}
	if size > rules.MaxBytes {
		return &RuleError{Rule: ErrTooLarge, Rules: rules}
	}
	return nil
}

// InstanceRules returns the rules that apply where no category says
// otherwise: the size limit of the config file and the instance's list of
// file types.
func (s *Service) InstanceRules(ctx context.Context, q *store.Queries) (limits.Rules, error) {
	rules := limits.Rules{MaxBytes: s.maxBytes}
	stored, err := q.GetSetting(ctx, SettingTypes)
	if errors.Is(err, sql.ErrNoRows) {
		return rules, nil
	}
	if err != nil {
		return rules, fmt.Errorf("load allowed file types: %w", err)
	}
	// The setting was written by SetInstanceTypes; a value that does not
	// read back (edited by hand) must not open uploads to everything.
	if rules.Types, err = limits.ParseTypes(stored); err != nil {
		return rules, fmt.Errorf("stored allowed file types %q: %w", stored, err)
	}
	return rules, nil
}

// RulesIn returns the rules for files in a category (nil = no category).
func (s *Service) RulesIn(ctx context.Context, q *store.Queries, node *categories.Node) (limits.Rules, error) {
	rules, err := s.InstanceRules(ctx, q)
	if err != nil || node == nil {
		return rules, err
	}
	return node.UploadRules(rules), nil
}

// Rules returns the rules for files in a category, read outside of a
// transaction (for pages that show them).
func (s *Service) Rules(ctx context.Context, node *categories.Node) (limits.Rules, error) {
	return s.RulesIn(ctx, s.q, node)
}

// rulesFor resolves the rules for a new upload. A category the subject
// cannot see, or one that does not exist, counts as "no category": the
// entry form checks again when the file is attached.
func (s *Service) rulesFor(ctx context.Context, q *store.Queries, subject authz.Subject, categoryID int64) (limits.Rules, error) {
	if categoryID == 0 {
		return s.InstanceRules(ctx, q)
	}
	tree, err := categories.LoadTree(ctx, q)
	if err != nil {
		return limits.Rules{}, err
	}
	node := tree.ByID(categoryID)
	if node != nil && !authz.CanSee(subject, node.Audience) {
		node = nil
	}
	return s.RulesIn(ctx, q, node)
}

// InstanceTypes returns the instance-wide list of allowed file types.
func (s *Service) InstanceTypes(ctx context.Context) (limits.Types, error) {
	rules, err := s.InstanceRules(ctx, s.q)
	return rules.Types, err
}

// SetInstanceTypes stores the instance-wide list of allowed file types as
// an admin typed it; an empty list allows every type again. A list that
// cannot be read is reported as a validation error on "upload_types".
func (s *Service) SetInstanceTypes(ctx context.Context, subject authz.Subject, input string) error {
	if !authz.Can(subject, authz.ManageSettings) {
		return ErrForbidden
	}
	types, err := limits.ParseTypes(input)
	if err != nil {
		return validation.Errors{"upload_types": fmt.Sprintf("Enter up to %d file endings of letters and digits, separated by commas, for example zip, png.", limits.TypesMax)}
	}
	if len(types) == 0 {
		if err := s.q.DeleteSetting(ctx, SettingTypes); err != nil {
			return fmt.Errorf("clear allowed file types: %w", err)
		}
		return nil
	}
	err = s.q.UpsertSetting(ctx, store.UpsertSettingParams{Key: SettingTypes, Value: types.String(), UpdatedAt: s.now().Unix()})
	if err != nil {
		return fmt.Errorf("store allowed file types: %w", err)
	}
	return nil
}

// Storage is how much of their quota a member uses.
type Storage struct {
	Used int64
	// Quota is the most the member may store; only meaningful when Limited.
	Quota   int64
	Limited bool
}

// Left is how many more bytes fit (0 when the quota is used up).
func (st Storage) Left() int64 {
	if !st.Limited || st.Used >= st.Quota {
		return 0
	}
	return st.Quota - st.Used
}

// StorageOf returns what a member stores and the quota of their role.
// Counted are the files of their entries and their uploads, finished or
// not, at full size. Deduplication saves disk space, not quota.
func StorageOf(ctx context.Context, q *store.Queries, userID int64) (Storage, error) {
	used, err := q.StorageUsedByUser(ctx, userID)
	if err != nil {
		return Storage{}, fmt.Errorf("sum storage of user: %w", err)
	}
	st := Storage{Used: used}
	quota, err := q.UserQuota(ctx, userID)
	if err != nil {
		return st, fmt.Errorf("load quota of user: %w", err)
	}
	if quota != nil {
		st.Quota, st.Limited = *quota, true
	}
	return st, nil
}

// Storage returns what the subject stores and may store.
func (s *Service) Storage(ctx context.Context, subject authz.Subject) (Storage, error) {
	return StorageOf(ctx, s.q, subject.UserID)
}

// CheckQuota reports a *RuleError with ErrQuotaExceeded when extra more
// bytes do not fit into the member's storage.
func CheckQuota(ctx context.Context, q *store.Queries, userID, extra int64) error {
	st, err := StorageOf(ctx, q, userID)
	if err != nil {
		return err
	}
	if st.Limited && st.Used+extra > st.Quota {
		return &RuleError{Rule: ErrQuotaExceeded, Used: st.Used, Quota: st.Quota}
	}
	return nil
}
