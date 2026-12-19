package templates

import (
	"net/url"
	"strconv"
	"strings"
)

// Home page addresses and their parameters.
const (
	HomePath   = "/"
	RandomPath = "/random"
	// HomeCategoryParam names the top-level category the viewer shows,
	// HomeSortParam the order of the featured entries, HomeMoreParam how
	// many batches of them.
	HomeCategoryParam = "c"
	HomeSortParam     = "sort"
	HomeMoreParam     = "more"
	// RandomInParam names the category "Roll the dice" picks from.
	RandomInParam = "in"

	SortPopular  = "popular"
	SortTrending = "trending"
)

// HomeState is what the address of the home page remembers. The zero
// value is the plain "/".
type HomeState struct {
	// Category is the path of the top-level category shown in the
	// viewer, "" for the first one.
	Category string
	// Trending switches the featured entries from popular to trending.
	Trending bool
	// More is the number of additional batches of featured entries.
	More int
}

// URL is the address of the home page in this state. Defaults are left
// out, so the address stays short and one state has one address.
func (s HomeState) URL() string {
	query := url.Values{}
	if s.Category != "" {
		query.Set(HomeCategoryParam, s.Category)
	}
	if s.Trending {
		query.Set(HomeSortParam, SortTrending)
	}
	if s.More > 0 {
		query.Set(HomeMoreParam, strconv.Itoa(s.More))
	}
	if len(query) == 0 {
		return HomePath
	}
	return HomePath + "?" + query.Encode()
}

// RandomURL is the address that leads to a random entry of a category.
func RandomURL(categoryPath string) string {
	return RandomPath + "?" + url.Values{RandomInParam: {categoryPath}}.Encode()
}

// HomeView is the data of the landing page.
type HomeView struct {
	// Roots are the top-level categories, Active the one the viewer shows
	// (nil while there are no categories).
	Roots    []HomeRoot
	Active   *HomeCategory
	Featured HomeFeatured
	// CanManageCategories and CanCreateEntry decide which way out the
	// empty states offer.
	CanManageCategories bool
	CanCreateEntry      bool
}

// HomeRoot is a top-level category in the list of the viewer.
type HomeRoot struct {
	ID      int64
	Name    string
	URL     string
	Count   int
	Current bool
	// Restricted marks a category only some roles can see.
	Restricted bool
}

// HomeCategory is the category the viewer has opened.
type HomeCategory struct {
	Name       string
	URL        string
	DiceURL    string
	Count      int
	Restricted bool
	Subs       []HomeSub
}

// HomeSub is one row below the opened category: a subcategory, or the
// category itself when it has none.
type HomeSub struct {
	Name       string
	URL        string
	Count      int
	Restricted bool
	// Children are the names of the categories one level further down.
	Children []string
	// Thumbs are the covers of the entries changed last.
	Thumbs []Picture
}

// Summary is the line under the name: "642 entries · Schematics, Worlds".
func (s HomeSub) Summary() string {
	summary := plural(s.Count, "entry", "entries")
	if len(s.Children) > 0 {
		summary += " · " + strings.Join(s.Children, ", ")
	}
	return summary
}

// HomeFeatured is the featured section.
type HomeFeatured struct {
	Trending    bool
	PopularURL  string
	TrendingURL string
	// MoreURL shows another batch; "" when everything is on the page.
	MoreURL string
	// Hero is the pinned entry shown large, nil without a pin.
	Hero  *EntryCard
	Cards []EntryCard
}

// Empty reports that there is nothing to feature.
func (f HomeFeatured) Empty() bool { return f.Hero == nil && len(f.Cards) == 0 }

// besideHero is how many cards sit next to the pinned entry (2×2).
const besideHero = 4

// Beside are the cards next to the pinned entry.
func (f HomeFeatured) Beside() []EntryCard {
	if f.Hero == nil {
		return nil
	}
	return f.Cards[:min(besideHero, len(f.Cards))]
}

// Below are the cards of the grid under the pinned entry; without a pin,
// all of them.
func (f HomeFeatured) Below() []EntryCard {
	if f.Hero == nil {
		return f.Cards
	}
	return f.Cards[min(besideHero, len(f.Cards)):]
}

// EntryCard is an entry as a card.
type EntryCard struct {
	URL   string
	Title string
	// Line stands under the title: where the entry is filed (home) or
	// who uploaded it (category page). Trail adds where that category is
	// filed and who uploaded the entry (shown on the large card).
	Line  string
	Trail string
	// Badges mark what only the owner and staff get listed: drafts and
	// entries that are not public.
	Badges    EntryBadges
	Views     int64
	Downloads int64
	Verified  bool
	Pinned    bool
	// Picture is the cover, nil for an entry without pictures.
	Picture *Picture
}

// Sizes of card pictures for the browser's choice among the prepared
// widths: a card is a quarter of the page on wide screens, half on
// tablets, the full width on phones; the large card half the page.
const (
	cardSizes = "(min-width: 1200px) 282px, (min-width: 900px) 24vw, (min-width: 560px) 46vw, 92vw"
	heroSizes = "(min-width: 1200px) 588px, (min-width: 1100px) 48vw, 92vw"
	rowSizes  = "56px"
)
