package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/visits"
	"github.com/xypep/flowshelf/web/templates"
)

const (
	// featuredBatch is how many cards one batch of featured entries has:
	// two rows of four. The pinned entry comes on top of the first batch.
	featuredBatch = 8
	// maxFeaturedMore limits how often "Load more" adds a batch, so one
	// address can never ask for the whole archive at once.
	maxFeaturedMore = 11
	// viewerThumbs and viewerChildren are how many covers and names of
	// subcategories a row of the category viewer shows.
	viewerThumbs   = 3
	viewerChildren = 3
)

// homeState reads what the address of the home page remembers.
func homeState(r *http.Request) templates.HomeState {
	query := r.URL.Query()
	more, _ := strconv.Atoi(query.Get(templates.HomeMoreParam))
	return templates.HomeState{
		Category: query.Get(templates.HomeCategoryParam),
		Trending: query.Get(templates.HomeSortParam) == templates.SortTrending,
		More:     min(max(more, 0), maxFeaturedMore),
	}
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	who := subject(r)
	tree, err := s.categories.Tree(r.Context())
	if err != nil {
		s.serverError(w, r, "load categories", err)
		return
	}
	view := templates.HomeView{
		CanManageCategories: authz.Can(who, authz.ManageCategories),
		CanCreateEntry:      authz.Can(who, authz.CreateEntry),
	}
	if roots := categories.Visible(tree.Roots(), who); len(roots) > 0 {
		state := homeState(r)
		if err := s.fillHome(r.Context(), &view, tree, roots, who, state); err != nil {
			s.serverError(w, r, "load home page", err)
			return
		}
	}
	s.render(w, r, http.StatusOK, templates.Home(s.pageWithFlash(w, r, ""), view))
}

// fillHome loads the category viewer and the featured entries.
func (s *Server) fillHome(ctx context.Context, view *templates.HomeView, tree *categories.Tree, roots []*categories.Node, who authz.Subject, state templates.HomeState) error {
	counts, err := s.entries.CountByCategory(ctx, tree, who)
	if err != nil {
		return err
	}
	// The first category is open unless the address names another one; an
	// unknown or hidden name falls back to the first as well.
	active := roots[0]
	for _, root := range roots[1:] {
		if root.Path == state.Category {
			active = root
		}
	}
	for i, root := range roots {
		at := state
		at.Category = ""
		if i > 0 {
			at.Category = root.Path
		}
		if root == active {
			state = at
		}
		view.Roots = append(view.Roots, templates.HomeRoot{
			ID: root.ID, Name: root.Name, URL: at.URL(), Count: counts.Within(root), Current: root == active,
			Restricted: root.Audience.Restricted(),
		})
	}
	if view.Active, err = s.homeCategory(ctx, tree, who, active, counts); err != nil {
		return err
	}
	view.Featured, err = s.homeFeatured(ctx, tree, who, state)
	return err
}

// homeCategory describes the category the viewer has opened: one row per
// subcategory, or a single row for the category itself when it has none.
func (s *Server) homeCategory(ctx context.Context, tree *categories.Tree, who authz.Subject, active *categories.Node, counts entries.Counts) (*templates.HomeCategory, error) {
	category := &templates.HomeCategory{
		Name: active.Name, URL: active.URL(), DiceURL: templates.RandomURL(active.Path),
		Count: counts.Within(active), Restricted: active.Audience.Restricted(),
	}
	rows := categories.Visible(active.Children, who)
	if len(rows) == 0 {
		rows = []*categories.Node{active}
	}
	for _, node := range rows {
		sub := templates.HomeSub{Name: node.Name, URL: node.URL(), Count: counts.Within(node)}
		if node == active {
			sub.Name = "All entries"
		} else {
			// The opened category already says whether it is restricted.
			sub.Restricted = node.Audience.Restricted() && !active.Audience.Restricted()
			sub.Children = childNames(categories.Visible(node.Children, who))
		}
		if sub.Count > 0 {
			covers, err := s.entries.Covers(ctx, tree, who, node, viewerThumbs)
			if err != nil {
				return nil, err
			}
			for _, cover := range covers {
				sub.Thumbs = append(sub.Thumbs, templates.PictureOf(cover.EntryID, cover.ImageID, cover.Width, cover.Height))
			}
		}
		category.Subs = append(category.Subs, sub)
	}
	return category, nil
}

// childNames lists the first few names and says how many more there are.
func childNames(nodes []*categories.Node) []string {
	var names []string
	for i, node := range nodes {
		if i == viewerChildren {
			names = append(names, strconv.Itoa(len(nodes)-i)+" more")
			break
		}
		names = append(names, node.Name)
	}
	return names
}

// homeFeatured loads the featured entries the state asks for, one more
// than shown: that one tells whether "Load more" has anything to load.
func (s *Server) homeFeatured(ctx context.Context, tree *categories.Tree, who authz.Subject, state templates.HomeState) (templates.HomeFeatured, error) {
	popular, trending := state, state
	popular.Trending, trending.Trending = false, true
	popular.More, trending.More = 0, 0
	view := templates.HomeFeatured{Trending: state.Trending, PopularURL: popular.URL(), TrendingURL: trending.URL()}

	order := entries.Popular
	if state.Trending {
		order = entries.Trending
	}
	shown := (1 + state.More) * featuredBatch
	cards, err := s.entries.Featured(ctx, tree, who, order, shown+2)
	if err != nil {
		return view, err
	}
	if len(cards) > 0 && cards[0].Pinned {
		hero := entryCard(cards[0])
		view.Hero, cards = &hero, cards[1:]
	}
	if len(cards) > shown {
		cards = cards[:shown]
		if state.More < maxFeaturedMore {
			next := state
			next.More++
			view.MoreURL = next.URL()
		}
	}
	for _, card := range cards {
		view.Cards = append(view.Cards, entryCard(card))
	}
	return view, nil
}

// entryCard turns an entry into the card templates show.
func entryCard(card entries.Card) templates.EntryCard {
	out := templates.EntryCard{
		URL: templates.EntryURL(card.ID), Title: card.Title,
		Views: card.Views, Downloads: card.Downloads, Verified: card.Verified, Pinned: card.Pinned,
	}
	trail := make([]string, 0, 3)
	if card.Category != nil {
		out.Line = card.Category.Name
		trail = append(trail, card.Category.Name)
		if card.Category.Parent != nil {
			trail = append(trail, card.Category.Parent.Name)
		}
	}
	out.Trail = strings.Join(append(trail, card.OwnerName), " · ")
	if card.Cover != nil {
		picture := templates.PictureOf(card.Cover.EntryID, card.Cover.ImageID, card.Cover.Width, card.Cover.Height)
		out.Picture = &picture
	}
	return out
}

// handleRandom is "Roll the dice": it leads to one of the entries the
// visitor finds listed in a category, a different one each time.
func (s *Server) handleRandom(w http.ResponseWriter, r *http.Request) {
	tree, err := s.categories.Tree(r.Context())
	if err != nil {
		s.serverError(w, r, "load categories", err)
		return
	}
	node := tree.ByPath(strings.Trim(r.URL.Query().Get(templates.RandomInParam), "/"))
	if node == nil || !authz.CanSee(subject(r), node.Audience) {
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	noIndex(w) // the address is a throw of the dice, not a page
	id, err := s.entries.Random(r.Context(), tree, subject(r), node)
	if errors.Is(err, entries.ErrNotFound) {
		s.redirectWithFlash(w, r, node.URL(), "nothing-to-roll")
		return
	}
	if err != nil {
		s.serverError(w, r, "pick a random entry", err)
		return
	}
	http.Redirect(w, r, templates.EntryURL(id), http.StatusSeeOther)
}

// Views are counted once per visitor and entry within viewWindow; the server
// remembers at most viewMemory such visits (a few MB), and only as salted
// hashes that are gone after a restart.
const (
	viewWindow = time.Hour
	viewMemory = 50_000
)

// countsAsView decides which visits of an entry page count as a view: the
// entry is published, the visitor is not its owner, a person is looking –
// not a program or a browser fetching the page ahead of a click – and the
// same visitor has not been counted for this entry within viewWindow.
func (s *Server) countsAsView(r *http.Request, entry entries.Entry) bool {
	who := subject(r)
	if !entry.Published() || (who.SignedIn() && who.UserID == entry.OwnerID) {
		return false
	}
	purpose := strings.ToLower(r.Header.Get("Sec-Purpose") + " " + r.Header.Get("Purpose"))
	if strings.Contains(purpose, "prefetch") || strings.Contains(purpose, "prerender") {
		return false
	}
	if visits.IsBot(r.UserAgent()) {
		return false
	}
	return s.views.First(s.viewer(r), entry.ID)
}

// viewer names who is looking, for counting views: a member by account,
// everyone else by address and browser, so two people behind one router
// are told apart as far as that is possible without a cookie.
func (s *Server) viewer(r *http.Request) string {
	if id := identity(r); id != nil {
		return "u:" + strconv.FormatInt(id.User.ID, 10)
	}
	return "a:" + s.clientIP(r) + "|" + r.UserAgent()
}
