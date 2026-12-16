package web

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/users"
	"github.com/xypep/flowshelf/web/templates"
)

// profileCards turns a member's public entries into cards; under the
// title stands where each one is filed.
func profileCards(listing entries.Listing) []templates.EntryCard {
	cards := make([]templates.EntryCard, 0, len(listing.Items))
	for _, item := range listing.Items {
		card := templates.EntryCard{
			URL: templates.EntryURL(item.ID), Title: item.Title,
			Views: item.Views, Downloads: item.Downloads, Verified: item.Verified,
		}
		if item.Category != nil {
			card.Line = item.Category.Name
		}
		if item.Cover != nil {
			picture := templates.PictureOf(item.Cover.EntryID, item.Cover.ImageID, item.Cover.Width, item.Cover.Height)
			card.Picture = &picture
		}
		cards = append(cards, card)
	}
	return cards
}

// profileOwner finds the member a profile address names. Accounts that
// were never let in (still waiting for approval) have no profile.
func (s *Server) profileOwner(w http.ResponseWriter, r *http.Request) (users.User, bool) {
	member, err := s.users.GetByUsername(r.Context(), chi.URLParam(r, "username"))
	switch {
	case errors.Is(err, users.ErrNotFound), err == nil && member.Status == store.UserPending:
		s.renderError(w, r, http.StatusNotFound)
		return users.User{}, false
	case err != nil:
		s.serverError(w, r, "load profile", err)
		return users.User{}, false
	}
	return member, true
}

// handleProfile shows a member and what they have published for
// everybody. The page is the same for everyone who may see the same
// categories: drafts and entries that are not public stay in the library,
// even on one's own profile.
func (s *Server) handleProfile(w http.ResponseWriter, r *http.Request) {
	member, ok := s.profileOwner(w, r)
	if !ok {
		return
	}
	if name := chi.URLParam(r, "username"); name != member.Username {
		// Names ignore case; the page has one address.
		http.Redirect(w, r, templates.ProfileURL(member.Username), http.StatusMovedPermanently)
		return
	}
	who := subject(r)
	totals, err := s.entries.PublicTotals(r.Context(), who, member.ID)
	if err != nil {
		s.serverError(w, r, "profile totals", err)
		return
	}
	view := templates.ProfileView{
		Username: member.Username, JoinedAt: member.CreatedAt,
		Own:       who.SignedIn() && who.UserID == member.ID,
		CanCreate: authz.Can(who, authz.CreateEntry),
		Uploads:   totals.Entries, Views: totals.Views, Downloads: totals.Downloads, Verified: totals.Verified,
	}
	if who.SignedIn() {
		// Who holds which role is for members, not for the whole internet.
		role, err := s.queries.GetRole(r.Context(), member.Role)
		if err != nil {
			s.serverError(w, r, "profile role", err)
			return
		}
		view.RoleName = role.Name
	}
	if r.URL.Query().Get(templates.ProfileTabParam) == templates.ProfileTabCollections {
		view.Tab = templates.ProfileTabCollections
		noIndex(w)
		shared, err := s.collections.PublicOf(r.Context(), member.ID)
		if err != nil {
			s.serverError(w, r, "profile collections", err)
			return
		}
		if view.Collections, err = s.collectionRows(r.Context(), who, member.ID, shared); err != nil {
			s.serverError(w, r, "profile collections", err)
			return
		}
	} else {
		listing, err := s.entries.List(r.Context(), who, entries.ListOptions{
			OwnerID: member.ID, State: entries.StatePublic, Sort: entries.SortNewest, Page: pageParam(r),
		})
		if err != nil {
			s.serverError(w, r, "profile entries", err)
			return
		}
		view.Cards = profileCards(listing)
		view.Pager = pagerOf(listing, templates.ProfileURL(member.Username))
	}
	s.render(w, r, http.StatusOK, templates.ProfilePage(s.pageWithFlash(w, r, member.Username), view))
}
