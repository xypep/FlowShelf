package categories

import (
	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/limits"
	"github.com/xypep/flowshelf/internal/store"
)

// Node is one category inside a loaded Tree.
type Node struct {
	store.Category
	// Roles are the role keys of the category's own "roles" rule.
	Roles []string
	// Audience is the effective rule: the category's own rule combined with
	// the rules of all ancestors. The stricter rule always wins.
	Audience authz.Audience

	Parent   *Node
	Children []*Node
}

// URL returns the address of the category page.
func (n *Node) URL() string { return "/c/" + n.Path }

// Ancestors returns the chain from the top-level category down to the
// parent of n (empty for a top-level category).
func (n *Node) Ancestors() []*Node {
	var chain []*Node
	for p := n.Parent; p != nil; p = p.Parent {
		chain = append(chain, p)
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return chain
}

// Params returns the editable properties as they are stored, ready to be
// changed and passed to Update.
func (n *Node) Params() Params {
	p := Params{
		ParentID: n.ParentID, Name: n.Name, Slug: n.Slug, Description: n.Description,
		Visibility: n.Visibility, Roles: n.Roles, UploadTypes: n.UploadTypes,
		TextContents: n.TextContents,
	}
	if n.UploadMaxBytes != nil {
		p.UploadLimit = limits.InputBytes(*n.UploadMaxBytes)
	}
	return p
}

// UploadRules returns what applies to files in this category: its own size
// limit and file types where it has them, otherwise those of the nearest
// category above that has, otherwise the instance's. The two are looked up
// independently of each other.
func (n *Node) UploadRules(instance limits.Rules) limits.Rules {
	rules := instance
	limited, typed := false, false
	for cur := n; cur != nil && !(limited && typed); cur = cur.Parent {
		if !limited && cur.UploadMaxBytes != nil {
			rules.MaxBytes, limited = *cur.UploadMaxBytes, true
		}
		if !typed && cur.UploadTypes != "" {
			// Stored lists were written by ParseTypes. One that does not
			// read back (edited by hand) counts as "no list of its own".
			if types, err := limits.ParseTypes(cur.UploadTypes); err == nil && len(types) > 0 {
				rules.Types, typed = types, true
			}
		}
	}
	return rules
}

// TextsAllowed reports whether entries in this category may have text
// contents: its own setting, otherwise that of the nearest category above
// that has one. Off where nobody switched it on.
func (n *Node) TextsAllowed() bool {
	for cur := n; cur != nil; cur = cur.Parent {
		switch cur.TextContents {
		case TextsOn:
			return true
		case TextsOff:
			return false
		}
	}
	return false
}

// IsWithin reports whether n is other or lies somewhere below it.
func (n *Node) IsWithin(other *Node) bool {
	for cur := n; cur != nil; cur = cur.Parent {
		if cur == other {
			return true
		}
	}
	return false
}

// Tree is a consistent snapshot of all categories.
type Tree struct {
	roots  []*Node
	byID   map[int64]*Node
	byPath map[string]*Node
}

// buildTree links the rows. categories must be ordered parents first
// (by depth), siblings in display order.
func buildTree(categories []store.Category, roles []store.CategoryRole) *Tree {
	t := &Tree{byID: make(map[int64]*Node, len(categories)), byPath: make(map[string]*Node, len(categories))}
	rolesOf := make(map[int64][]string)
	for _, r := range roles {
		rolesOf[r.CategoryID] = append(rolesOf[r.CategoryID], r.RoleKey)
	}
	for _, c := range categories {
		n := &Node{Category: c, Roles: rolesOf[c.ID]}
		inherited := authz.Audience{}
		if c.ParentID != nil {
			parent, ok := t.byID[*c.ParentID]
			if !ok {
				continue // orphan: cannot happen with the foreign key, never show it
			}
			n.Parent = parent
			parent.Children = append(parent.Children, n)
			inherited = parent.Audience
		} else {
			t.roots = append(t.roots, n)
		}
		n.Audience = inherited.Restrict(ownAudience(c.Visibility, n.Roles))
		t.byID[c.ID] = n
		t.byPath[c.Path] = n
	}
	return t
}

// ownAudience translates a category's own setting.
func ownAudience(v store.CategoryVisibility, roles []string) authz.Audience {
	switch v {
	case store.CategoryMembers:
		return authz.Audience{MembersOnly: true}
	case store.CategoryRoles:
		set := make(map[string]bool, len(roles))
		for _, key := range roles {
			set[key] = true
		}
		return authz.Audience{MembersOnly: true, Roles: set}
	}
	return authz.Audience{}
}

// Roots returns the top-level categories in display order.
func (t *Tree) Roots() []*Node { return t.roots }

// Len returns the number of categories.
func (t *Tree) Len() int { return len(t.byID) }

// ByID returns the category or nil.
func (t *Tree) ByID(id int64) *Node { return t.byID[id] }

// ByPath returns the category with the given slug path ("games/minecraft") or nil.
func (t *Tree) ByPath(path string) *Node { return t.byPath[path] }

// Walk visits every category depth-first in display order.
func (t *Tree) Walk(visit func(*Node)) {
	var walk func(nodes []*Node)
	walk = func(nodes []*Node) {
		for _, n := range nodes {
			visit(n)
			walk(n.Children)
		}
	}
	walk(t.roots)
}

// Flat returns all categories depth-first in display order.
func (t *Tree) Flat() []*Node {
	out := make([]*Node, 0, len(t.byID))
	t.Walk(func(n *Node) { out = append(out, n) })
	return out
}

// Visible filters nodes down to those the subject may see.
func Visible(nodes []*Node, s authz.Subject) []*Node {
	out := make([]*Node, 0, len(nodes))
	for _, n := range nodes {
		if authz.CanSee(s, n.Audience) {
			out = append(out, n)
		}
	}
	return out
}

// VisibleIDs returns the IDs of all categories the subject may see, for
// filtering lists and search results.
func (t *Tree) VisibleIDs(s authz.Subject) []int64 {
	var ids []int64
	t.Walk(func(n *Node) {
		if authz.CanSee(s, n.Audience) {
			ids = append(ids, n.ID)
		}
	})
	return ids
}
