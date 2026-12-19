package entries

import "strings"

// Two things make entries alike: being filed in the same category (or
// below it), and sharing tags. The category counts like one and a half
// shared tags, so two shared tags from elsewhere beat a neighbour that
// has nothing else in common.
const (
	similarCategoryWeight = "3"
	similarTagWeight      = "2"
	// sharedTags counts the tags an entry e has in common with the one
	// asked about (one placeholder: its id).
	sharedTags = `(SELECT COUNT(*) FROM entry_tags mine JOIN entry_tags theirs ON theirs.tag_id = mine.tag_id
		WHERE mine.entry_id = ? AND theirs.entry_id = e.id)`
)

// similarSQL narrows a listing over entries e to what resembles an
// entry, and orders it closest first: by likeness, then like the popular
// listing. near are the categories that count as "the same" (the entry's
// own and those below it, as far as the subject sees them). The entry
// itself and hidden entries are left out. Only fixed SQL and placeholders
// come out of it.
func similarSQL(entryID int64, near []int64) (condition string, args []any, order string, orderArgs []any) {
	inNear, nearArgs := "0", make([]any, 0, len(near))
	if len(near) > 0 {
		inNear = "e.category_id IN (?" + strings.Repeat(", ?", len(near)-1) + ")"
		for _, id := range near {
			nearArgs = append(nearArgs, id)
		}
	}
	// What a moderator hid is not put beside anything, not even for
	// those who still see it.
	condition = ` AND e.hidden_at IS NULL AND e.id <> ? AND (` + inNear + ` OR e.id IN (
		SELECT theirs.entry_id FROM entry_tags mine JOIN entry_tags theirs ON theirs.tag_id = mine.tag_id
		WHERE mine.entry_id = ?))`
	args = append(append([]any{entryID}, nearArgs...), entryID)
	order = "(" + similarTagWeight + " * " + sharedTags + " + " + similarCategoryWeight + " * (" + inNear + ")) DESC, " + SortPopular.orderSQL()
	orderArgs = append([]any{entryID}, nearArgs...)
	return condition, args, order, orderArgs
}
