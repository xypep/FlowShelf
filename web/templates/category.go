package templates

import "strconv"

// Query parameters of the category page next to the field filters (see
// fields.ParseFilter) and the page number.
const (
	CategoryQueryParam    = "q"
	CategoryVerifiedParam = "verified"
	CategoryTagParam      = "tag"
	CategorySortParam     = "sort"
)

// CategoryView is the data of a public category page.
type CategoryView struct {
	ID          int64
	Name        string
	Description string
	Restricted  bool
	Crumbs      []Crumb
	// URL is the address of the page without filters.
	URL     string
	EditURL string // set for admins
	// Total counts the entries filed here and below, before filtering.
	Total int
	// Chips lead to the subcategories; the first one stands for all of
	// them. Empty for a category without relatives to show.
	Chips   []CategoryChip
	Filter  CategoryFilter
	Results CategoryResults
	// CanCreate lets the visitor file an entry in this category.
	CanCreate bool
	// CanSuggest offers to suggest a subcategory.
	CanSuggest bool
}

// CategoryChip is a subcategory (or "All") above the listing.
type CategoryChip struct {
	Name       string
	URL        string
	Count      int
	Current    bool
	Restricted bool // not visible to everyone
}

// CategoryFilter is the form that narrows the listing.
type CategoryFilter struct {
	Query         string
	Verified      bool
	VerifiedCount int
	Groups        []FilterGroup
	Tags          []FilterTag
	// Active counts the conditions in effect.
	Active int
}

// Kinds of filter groups.
const (
	FilterKindOptions = "options" // checkbox list with counts
	FilterKindYesNo   = "yesno"   // any / yes / no
	FilterKindRange   = "range"   // one or three from–to pairs
	FilterKindText    = "text"    // contains
)

// FilterGroup is the filter of one category field.
type FilterGroup struct {
	Kind  string
	Label string
	Unit  string
	// Name is the control name; ranges carry their own.
	Name    string
	Value   string // text: what was typed; yesno: "", "yes" or "no"
	Options []FilterOption
	Ranges  []FilterRange
}

// Legend is the group's heading, with its unit.
func (g FilterGroup) Legend() string {
	if g.Unit != "" {
		return g.Label + " (" + g.Unit + ")"
	}
	return g.Label
}

// FilterOption is one choice of a select or multiselect field.
type FilterOption struct {
	Value   string
	Label   string
	Count   int
	Checked bool
}

// FilterRange is a from–to pair. Axis is empty for a plain number.
type FilterRange struct {
	Axis    string
	MinName string
	MaxName string
	Min     string
	Max     string
}

// FilterTag is a tag that can be required.
type FilterTag struct {
	Name    string
	Count   int
	Checked bool
}

// SortChoice is one order of the listing.
type SortChoice struct {
	Value   string
	Label   string
	Current bool
}

// CategoryResults is what the filter leaves.
type CategoryResults struct {
	Cards []EntryCard
	Pager Pager
	// Applied names the conditions in effect, for the summary line.
	Applied []string
	Sorts   []SortChoice
}

// CountLabel is the number of results in words: "1 result", "38 results".
func (r CategoryResults) CountLabel() string {
	return pluralWord(int64(r.Pager.Total), "result", "results")
}

// PageLink is one step of the pager: a page number or a gap.
type PageLink struct {
	Page    int
	Current bool
	Gap     bool
}

// Links returns the pages to offer: the first, the last and those around
// the current one, with gaps in between. At most seven steps come out, so
// the row fits a phone.
func (p Pager) Links() []PageLink {
	if p.Pages <= 7 {
		links := make([]PageLink, 0, p.Pages)
		for page := 1; page <= p.Pages; page++ {
			links = append(links, PageLink{Page: page, Current: page == p.Page})
		}
		return links
	}
	// Five numbers in the middle slot, shifted so that they never run
	// into the first or last page.
	from, to := p.Page-1, p.Page+1
	if p.Page <= 4 {
		from, to = 2, 5
	} else if p.Page >= p.Pages-3 {
		from, to = p.Pages-4, p.Pages-1
	}
	links := []PageLink{{Page: 1, Current: p.Page == 1}}
	if from > 2 {
		links = append(links, PageLink{Gap: true})
	}
	for page := from; page <= to; page++ {
		links = append(links, PageLink{Page: page, Current: page == p.Page})
	}
	if to < p.Pages-1 {
		links = append(links, PageLink{Gap: true})
	}
	return append(links, PageLink{Page: p.Pages, Current: p.Page == p.Pages})
}

func pageLabel(page int) string { return "Page " + strconv.Itoa(page) }

// rangeLabel names one end of a range for assistive technology:
// "Height (blocks), at least".
func rangeLabel(g FilterGroup, r FilterRange, end string) string {
	label := g.Legend()
	if r.Axis != "" {
		label = g.Label + " " + r.Axis
		if g.Unit != "" {
			label += " (" + g.Unit + ")"
		}
	}
	return label + ", " + end
}
