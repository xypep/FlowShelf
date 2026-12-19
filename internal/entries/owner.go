package entries

import (
	"context"
	"fmt"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
)

// State narrows a listing to one of the shelves of the library: what is
// published for everybody, for those with the link, for the owner alone,
// and what is not published yet.
type State string

const (
	StateAny      State = ""
	StatePublic   State = "public"
	StateUnlisted State = "unlisted"
	StatePrivate  State = "private"
	StateDraft    State = "draft"
)

// Valid reports whether s is one of the known states.
func (s State) Valid() bool {
	switch s {
	case StateAny, StatePublic, StateUnlisted, StatePrivate, StateDraft:
		return true
	}
	return false
}

// conditionSQL narrows a query further; it never widens what the listing
// rule of authz allows. Only fixed SQL comes out of it.
func (s State) conditionSQL(alias string) string {
	switch s {
	case StatePublic, StateUnlisted, StatePrivate:
		return " AND " + alias + ".status = 'published' AND " + alias + ".visibility = '" + string(s) + "'"
	case StateDraft:
		return " AND " + alias + ".status = 'draft'"
	}
	return ""
}

// StateCounts says how many entries stand on each shelf.
type StateCounts struct {
	All, Public, Unlisted, Private, Drafts int
}

// Of returns the number that goes with a state.
func (c StateCounts) Of(s State) int {
	switch s {
	case StatePublic:
		return c.Public
	case StateUnlisted:
		return c.Unlisted
	case StatePrivate:
		return c.Private
	case StateDraft:
		return c.Drafts
	}
	return c.All
}

// CountByState counts a member's entries per shelf, among the entries the
// subject gets listed: the numbers always add up to what List returns.
func (s *Service) CountByState(ctx context.Context, subject authz.Subject, ownerID int64) (StateCounts, error) {
	tree, err := categories.LoadTree(ctx, s.q)
	if err != nil {
		return StateCounts{}, err
	}
	condition, args := authz.EntryScopeOf(subject).ListedSQL("e", idsWithin(tree, subject, nil))
	var counts StateCounts
	err = s.db.QueryRowContext(ctx, `
		SELECT COUNT(*),
		       COALESCE(SUM(e.status = 'published' AND e.visibility = 'public'), 0),
		       COALESCE(SUM(e.status = 'published' AND e.visibility = 'unlisted'), 0),
		       COALESCE(SUM(e.status = 'published' AND e.visibility = 'private'), 0),
		       COALESCE(SUM(e.status = 'draft'), 0)
		FROM entries e
		WHERE `+condition+` AND e.owner_id = ?`, append(args, ownerID)...).
		Scan(&counts.All, &counts.Public, &counts.Unlisted, &counts.Private, &counts.Drafts)
	if err != nil {
		return StateCounts{}, fmt.Errorf("count entries by state: %w", err)
	}
	return counts, nil
}

// Totals sums up what a member has published for everybody.
type Totals struct {
	Entries   int
	Views     int64
	Downloads int64
	Verified  int
}

// PublicTotals adds up a member's published public entries in the
// categories the subject may see. Drafts and entries that are not public
// stay out even for their owner, so a profile shows everyone who may see
// the same categories the same numbers.
func (s *Service) PublicTotals(ctx context.Context, subject authz.Subject, ownerID int64) (Totals, error) {
	tree, err := categories.LoadTree(ctx, s.q)
	if err != nil {
		return Totals{}, err
	}
	condition, args := authz.EntryScopeOf(subject).ListedSQL("e", idsWithin(tree, subject, nil))
	var totals Totals
	err = s.db.QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(e.views), 0), COALESCE(SUM(e.downloads), 0),
		       COALESCE(SUM(e.verified_at IS NOT NULL), 0)
		FROM entries e
		WHERE `+condition+StatePublic.conditionSQL("e")+` AND e.owner_id = ?`, append(args, ownerID)...).
		Scan(&totals.Entries, &totals.Views, &totals.Downloads, &totals.Verified)
	if err != nil {
		return Totals{}, fmt.Errorf("sum up public entries: %w", err)
	}
	return totals, nil
}
