// Package categories manages the category tree: a hierarchy of any depth in
// which every category has a slug path, a position among its siblings and a
// visibility rule that its subcategories and entries inherit.
package categories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/limits"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/validation"
)

// Limits for category fields.
const (
	NameMaxLen        = 80
	DescriptionMaxLen = 500
	// PathMaxLen bounds the whole slug path. Depth itself is not limited.
	PathMaxLen = 1000
)

// Errors returned by the service.
var (
	ErrNotFound    = errors.New("category not found")
	ErrCycle       = errors.New("a category cannot be moved into itself or one of its subcategories")
	ErrHasChildren = errors.New("category still has subcategories")
	ErrNotEmpty    = errors.New("category still has entries")
)

// MoveCheck can veto moving a category below a new parent (nil for the top
// level), for example because inherited settings would clash. It runs inside
// the transaction of the move; a validation.Errors result is shown in the form.
type MoveCheck func(ctx context.Context, q *store.Queries, node, newParent *Node) error

// Service manages categories.
type Service struct {
	db         *sql.DB
	q          *store.Queries
	now        func() time.Time
	moveChecks []MoveCheck
}

// OnMove registers a check that runs before a category changes its parent.
func (s *Service) OnMove(check MoveCheck) {
	s.moveChecks = append(s.moveChecks, check)
}

// NewService creates a Service.
func NewService(conn *sql.DB) *Service {
	return &Service{db: conn, q: store.New(conn), now: time.Now}
}

// Params are the editable properties of a category.
type Params struct {
	ParentID    *int64 // nil for a top-level category
	Name        string
	Slug        string // optional; derived from the name when empty
	Description string
	Visibility  store.CategoryVisibility
	Roles       []string // role keys, only used with visibility "roles"
	// UploadLimit is the largest size of one file as typed ("500 MB");
	// empty uses the parent's limit, at the top level the instance's.
	UploadLimit string
	// UploadTypes are the allowed file endings as typed ("zip, png");
	// empty uses the parent's list, at the top level the instance's.
	UploadTypes string
	// TextContents says whether entries may have text contents: "on",
	// "off", or "inherit" (also for empty) from the category above.
	TextContents string

	// uploadMaxBytes is UploadLimit after validation (nil = no own limit).
	uploadMaxBytes *int64
}

// Settings of Params.TextContents.
const (
	TextsInherit = "inherit"
	TextsOn      = "on"
	TextsOff     = "off"
)

// Tree loads a snapshot of all categories.
func (s *Service) Tree(ctx context.Context) (*Tree, error) {
	return loadTree(ctx, s.q)
}

// LoadTree loads the tree through q, so other packages can read it inside
// their own transaction.
func LoadTree(ctx context.Context, q *store.Queries) (*Tree, error) {
	return loadTree(ctx, q)
}

func loadTree(ctx context.Context, q *store.Queries) (*Tree, error) {
	rows, err := q.ListCategories(ctx)
	if err != nil {
		return nil, fmt.Errorf("list categories: %w", err)
	}
	roles, err := q.ListCategoryRoles(ctx)
	if err != nil {
		return nil, fmt.Errorf("list category roles: %w", err)
	}
	return buildTree(rows, roles), nil
}

// Create adds a category at the end of its siblings.
func (s *Service) Create(ctx context.Context, p Params) (store.Category, error) {
	var created store.Category
	err := db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		created, err = s.CreateIn(ctx, tx, p)
		return err
	})
	return created, err
}

// CreateIn is Create as a step of the caller's transaction, for a write
// that only counts together with the new category.
func (s *Service) CreateIn(ctx context.Context, tx *sql.Tx, p Params) (store.Category, error) {
	q := s.q.WithTx(tx)
	tree, err := loadTree(ctx, q)
	if err != nil {
		return store.Category{}, err
	}
	clean, parent, err := s.validate(ctx, q, tree, nil, p)
	if err != nil {
		return store.Category{}, err
	}
	position, err := nextSort(ctx, q, clean.ParentID)
	if err != nil {
		return store.Category{}, err
	}
	created, err := q.CreateCategory(ctx, store.CreateCategoryParams{
		ParentID: clean.ParentID, Slug: clean.Slug, Name: clean.Name, Description: clean.Description,
		Path: joinPath(parent, clean.Slug), Depth: depthBelow(parent), Sort: position,
		Visibility: clean.Visibility, UploadMaxBytes: clean.uploadMaxBytes, UploadTypes: clean.UploadTypes,
		TextContents: clean.TextContents,
		Now:          s.now().Unix(),
	})
	if err != nil {
		return store.Category{}, fmt.Errorf("insert category: %w", err)
	}
	return created, replaceRoles(ctx, q, created.ID, clean)
}

// Update changes a category. A different ParentID moves it (with its whole
// subtree) to the end of the new parent's children; a different slug changes
// the addresses of the subtree.
func (s *Service) Update(ctx context.Context, id int64, p Params) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		tree, err := loadTree(ctx, q)
		if err != nil {
			return err
		}
		node := tree.ByID(id)
		if node == nil {
			return ErrNotFound
		}
		clean, parent, err := s.validate(ctx, q, tree, node, p)
		if err != nil {
			return err
		}
		now := s.now().Unix()
		if !sameParent(node.ParentID, clean.ParentID) {
			for _, check := range s.moveChecks {
				if err := check(ctx, q, node, parent); err != nil {
					return err
				}
			}
			position, err := nextSort(ctx, q, clean.ParentID)
			if err != nil {
				return err
			}
			if err := q.SetCategoryParent(ctx, store.SetCategoryParentParams{
				ParentID: clean.ParentID, Sort: position, UpdatedAt: now, ID: id,
			}); err != nil {
				return fmt.Errorf("move category: %w", err)
			}
		}
		if newPath := joinPath(parent, clean.Slug); newPath != node.Path {
			if err := q.RebaseCategoryPaths(ctx, store.RebaseCategoryPathsParams{
				NewPath: newPath, OldPath: node.Path, DepthDelta: depthBelow(parent) - node.Depth,
			}); err != nil {
				return fmt.Errorf("update category paths: %w", err)
			}
		}
		if err := q.UpdateCategory(ctx, store.UpdateCategoryParams{
			Slug: clean.Slug, Name: clean.Name, Description: clean.Description,
			Visibility: clean.Visibility, UploadMaxBytes: clean.uploadMaxBytes, UploadTypes: clean.UploadTypes,
			TextContents: clean.TextContents,
			UpdatedAt:    now, ID: id,
		}); err != nil {
			return fmt.Errorf("update category: %w", err)
		}
		return replaceRoles(ctx, q, id, clean)
	})
}

// Move puts the category (with its subtree) under a new parent, or at the
// top level when parentID is nil. Everything else stays as it is.
func (s *Service) Move(ctx context.Context, id int64, parentID *int64) error {
	tree, err := s.Tree(ctx)
	if err != nil {
		return err
	}
	node := tree.ByID(id)
	if node == nil {
		return ErrNotFound
	}
	p := node.Params()
	p.ParentID = parentID
	return s.Update(ctx, id, p)
}

// Shift moves the category one place up (direction < 0) or down
// (direction > 0) among its siblings. At the edge nothing happens.
func (s *Service) Shift(ctx context.Context, id int64, direction int) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		tree, err := loadTree(ctx, q)
		if err != nil {
			return err
		}
		node := tree.ByID(id)
		if node == nil {
			return ErrNotFound
		}
		siblings := tree.Roots()
		if node.Parent != nil {
			siblings = node.Parent.Children
		}
		index := 0
		for i, sibling := range siblings {
			if sibling.ID == id {
				index = i
			}
		}
		target := index + 1
		if direction < 0 {
			target = index - 1
		}
		if target < 0 || target >= len(siblings) {
			return nil
		}
		order := make([]*Node, len(siblings))
		copy(order, siblings)
		order[index], order[target] = order[target], order[index]
		// Renumber all siblings: positions stay dense and unambiguous even
		// if earlier data had gaps or ties.
		for i, sibling := range order {
			if err := q.SetCategorySort(ctx, store.SetCategorySortParams{Sort: int64(i + 1), ID: sibling.ID}); err != nil {
				return fmt.Errorf("reorder categories: %w", err)
			}
		}
		return nil
	})
}

// Delete removes an empty category. A category that still has subcategories
// or entries is kept: content is never deleted as a side effect.
func (s *Service) Delete(ctx context.Context, id int64) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.GetCategory(ctx, id); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return fmt.Errorf("load category: %w", err)
		}
		children, err := q.CountChildCategories(ctx, &id)
		if err != nil {
			return fmt.Errorf("count subcategories: %w", err)
		}
		if children > 0 {
			return ErrHasChildren
		}
		if _, err := q.DeleteCategory(ctx, id); err != nil {
			// Anything filed in the category references it; the database
			// refuses to delete a row that is still referenced.
			if db.IsForeignKeyViolation(err) {
				return ErrNotEmpty
			}
			return fmt.Errorf("delete category: %w", err)
		}
		return nil
	})
}

// validate cleans the input and checks it against the tree. node is the
// category being changed, nil when creating. It returns the cleaned
// parameters and the (possibly nil) parent.
func (s *Service) validate(ctx context.Context, q *store.Queries, tree *Tree, node *Node, p Params) (Params, *Node, error) {
	errs := validation.Errors{}
	p.Name = strings.Join(strings.Fields(p.Name), " ")
	p.Description = strings.TrimSpace(p.Description)
	p.Slug = strings.ToLower(strings.TrimSpace(p.Slug))

	switch {
	case p.Name == "":
		errs.Add("name", "Enter a name.")
	case utf8.RuneCountInString(p.Name) > NameMaxLen:
		errs.Add("name", fmt.Sprintf("Use at most %d characters.", NameMaxLen))
	}
	if utf8.RuneCountInString(p.Description) > DescriptionMaxLen {
		errs.Add("description", fmt.Sprintf("Use at most %d characters.", DescriptionMaxLen))
	}
	if p.Slug == "" {
		p.Slug = Slugify(p.Name)
		if p.Slug == "" && p.Name != "" {
			errs.Add("slug", "Enter an address for this name, using letters, digits and dashes.")
		}
	} else if !ValidSlug(p.Slug) {
		errs.Add("slug", "Use lower-case letters, digits and single dashes, at most 64 characters.")
	}

	var parent *Node
	if p.ParentID != nil {
		parent = tree.ByID(*p.ParentID)
		if parent == nil {
			errs.Add("parent", "This category does not exist any more.")
		} else if node != nil && parent.IsWithin(node) {
			return p, nil, ErrCycle
		}
	}

	p.Roles = uniqueSorted(p.Roles)
	switch p.Visibility {
	case store.CategoryInherit, store.CategoryMembers:
		p.Roles = nil
	case store.CategoryRoles:
		if len(p.Roles) == 0 {
			errs.Add("roles", "Choose at least one role.")
		} else if err := s.checkRoles(ctx, q, p.Roles); err != nil {
			var fields validation.Errors
			if !errors.As(err, &fields) {
				return p, nil, err
			}
			errs.Add("roles", fields["roles"])
		}
	default:
		errs.Add("visibility", "Choose who can see this category.")
	}

	p = checkUploadRules(p, errs)

	if p.Slug != "" && errs["slug"] == "" && errs["parent"] == "" {
		path := joinPath(parent, p.Slug)
		if len(path) > PathMaxLen {
			errs.Add("slug", "The address gets too long at this depth. Use a shorter one.")
		} else if other := tree.ByPath(path); other != nil && (node == nil || other.ID != node.ID) {
			errs.Add("slug", "Another category at this level already uses this address.")
		}
	}
	return p, parent, errs.OrNil()
}

// checkUploadRules reads the size limit and the file types as typed and
// normalises them for storing.
func checkUploadRules(p Params, errs validation.Errors) Params {
	p.UploadLimit = strings.TrimSpace(p.UploadLimit)
	p.uploadMaxBytes = nil
	if p.UploadLimit != "" {
		size, err := limits.ParseBytes(p.UploadLimit)
		switch {
		case err != nil:
			errs.Add("upload_limit", "Enter a size with a unit, for example 500 MB or 2 GB.")
		case size <= 0:
			errs.Add("upload_limit", "Enter a size above zero, or leave the field empty.")
		default:
			p.uploadMaxBytes = &size
		}
	}
	types, err := limits.ParseTypes(p.UploadTypes)
	if err != nil {
		errs.Add("upload_types", fmt.Sprintf("Enter up to %d file endings of letters and digits, separated by commas, for example zip, png.", limits.TypesMax))
	} else {
		p.UploadTypes = types.String()
	}
	switch p.TextContents {
	case "":
		p.TextContents = TextsInherit
	case TextsInherit, TextsOn, TextsOff:
	default:
		errs.Add("text_contents", "Choose whether entries here can have text contents.")
	}
	return p
}

// checkRoles makes sure every key names an existing, non-admin role. Admins
// see every category anyway, listing them would only mislead.
func (s *Service) checkRoles(ctx context.Context, q *store.Queries, keys []string) error {
	roles, err := q.ListRoles(ctx)
	if err != nil {
		return fmt.Errorf("list roles: %w", err)
	}
	known := make(map[string]bool, len(roles))
	for _, role := range roles {
		known[role.Key] = role.Key != store.RoleAdmin
	}
	for _, key := range keys {
		if !known[key] {
			return validation.Errors{"roles": "Choose roles from the list."}
		}
	}
	return nil
}

func replaceRoles(ctx context.Context, q *store.Queries, id int64, p Params) error {
	if err := q.DeleteCategoryRoles(ctx, id); err != nil {
		return fmt.Errorf("clear category roles: %w", err)
	}
	for _, key := range p.Roles {
		if err := q.AddCategoryRole(ctx, store.AddCategoryRoleParams{CategoryID: id, RoleKey: key}); err != nil {
			return fmt.Errorf("add category role: %w", err)
		}
	}
	return nil
}

func nextSort(ctx context.Context, q *store.Queries, parentID *int64) (int64, error) {
	var (
		highest int64
		err     error
	)
	if parentID == nil {
		highest, err = q.MaxRootCategorySort(ctx)
	} else {
		highest, err = q.MaxChildCategorySort(ctx, parentID)
	}
	if err != nil {
		return 0, fmt.Errorf("find last position: %w", err)
	}
	return highest + 1, nil
}

func joinPath(parent *Node, slug string) string {
	if parent == nil {
		return slug
	}
	return parent.Path + "/" + slug
}

func depthBelow(parent *Node) int64 {
	if parent == nil {
		return 0
	}
	return parent.Depth + 1
}

func sameParent(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func uniqueSorted(keys []string) []string {
	seen := make(map[string]bool, len(keys))
	var out []string
	for _, key := range keys {
		key = strings.TrimSpace(key)
		if key != "" && !seen[key] {
			seen[key] = true
			out = append(out, key)
		}
	}
	sort.Strings(out)
	return out
}
