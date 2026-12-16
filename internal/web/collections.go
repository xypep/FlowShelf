package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/collections"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/favorites"
	"github.com/xypep/flowshelf/internal/validation"
	"github.com/xypep/flowshelf/web/templates"
)

// collectionFullText explains why an entry did not go into a collection.
const collectionFullText = "This collection is full. Take something out first."

// ---- Entry page: favourite button and collection menu ---------------------------

// entryKeep prepares the favourite button and the collection menu of an
// entry page; nil for someone without an account.
func (s *Server) entryKeep(ctx context.Context, who authz.Subject, entryID int64) (*templates.EntryKeep, error) {
	if !authz.Can(who, authz.Favorite) {
		return nil, nil
	}
	favorite, err := s.favorites.Has(ctx, who, entryID)
	if err != nil {
		return nil, err
	}
	own, err := s.collections.Own(ctx, who)
	if err != nil {
		return nil, err
	}
	holding, err := s.collections.Holding(ctx, who, entryID)
	if err != nil {
		return nil, err
	}
	keep := &templates.EntryKeep{EntryID: entryID, Favorite: favorite, Collections: make([]templates.CollectOption, 0, len(own))}
	for _, c := range own {
		keep.Collections = append(keep.Collections, templates.CollectOption{ID: c.ID, Name: c.Name, Holds: holding[c.ID]})
	}
	return keep, nil
}

func (s *Server) handleFavoriteSet(w http.ResponseWriter, r *http.Request) {
	who := subject(r)
	entryID := positiveID(chi.URLParam(r, "id"))
	on := r.PostFormValue("on") == "1"
	err := s.favorites.Set(r.Context(), who, entryID, on)
	switch {
	case errors.Is(err, favorites.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
		return
	case errors.Is(err, favorites.ErrForbidden):
		s.allow(w, r, false)
		return
	case err != nil:
		s.serverError(w, r, "set favourite", err)
		return
	}
	if !fromHTMX(r) {
		http.Redirect(w, r, templates.EntryURL(entryID), http.StatusSeeOther)
		return
	}
	// The number belongs to the entry: it is only told to someone who
	// may (still) see that.
	if _, err := s.entries.Visible(r.Context(), who, entryID); err != nil {
		if errors.Is(err, entries.ErrNotFound) {
			s.renderError(w, r, http.StatusNotFound)
			return
		}
		s.serverError(w, r, "entry of the favourite", err)
		return
	}
	total, err := s.favorites.Count(r.Context(), entryID)
	if err != nil {
		s.serverError(w, r, "count favourites", err)
		return
	}
	labelled := r.PostFormValue("labelled") == "1"
	s.render(w, r, http.StatusOK, templates.FavoriteChanged(s.page(r, ""), entryID, on, labelled, total))
}

// keptCards turns entries someone picked into cards. Under the title
// stands where each one is filed; what is not public for everybody is
// marked, because such a list can hold it.
func keptCards(listing entries.Listing) []templates.EntryCard {
	cards := profileCards(listing)
	for i, item := range listing.Items {
		cards[i].Badges = badgesOf(item.Visibility, item.Status)
	}
	return cards
}

func (s *Server) handleFavorites(w http.ResponseWriter, r *http.Request) {
	listing, err := s.entries.List(r.Context(), subject(r), entries.ListOptions{Favorites: true, Page: pageParam(r)})
	if err != nil {
		s.serverError(w, r, "list favourites", err)
		return
	}
	view := templates.FavoritesView{Cards: keptCards(listing), Pager: pagerOf(listing, templates.FavoritesPath)}
	s.render(w, r, http.StatusOK, templates.FavoritesPage(s.pageWithFlash(w, r, "Favorites"), view))
}

// ---- Collections ----------------------------------------------------------------

// collectionRows prepares collections of one member for a list, with the
// number of entries the viewer gets listed in each.
func (s *Server) collectionRows(ctx context.Context, who authz.Subject, ownerID int64, list []collections.Collection) ([]templates.CollectionRow, error) {
	ids := make([]int64, 0, len(list))
	for _, c := range list {
		ids = append(ids, c.ID)
	}
	sizes, err := s.entries.CollectionSizes(ctx, who, ownerID, ids)
	if err != nil {
		return nil, err
	}
	rows := make([]templates.CollectionRow, 0, len(list))
	for _, c := range list {
		rows = append(rows, templates.CollectionRow{
			ID: c.ID, Name: c.Name, Description: c.Description, Public: c.Public, Entries: sizes[c.ID],
		})
	}
	return rows, nil
}

func (s *Server) handleCollections(w http.ResponseWriter, r *http.Request) {
	who := subject(r)
	own, err := s.collections.Own(r.Context(), who)
	if err != nil {
		s.serverError(w, r, "list collections", err)
		return
	}
	rows, err := s.collectionRows(r.Context(), who, who.UserID, own)
	if err != nil {
		s.serverError(w, r, "count collection entries", err)
		return
	}
	s.render(w, r, http.StatusOK, templates.CollectionsPage(s.pageWithFlash(w, r, "Collections"), templates.CollectionsView{Rows: rows}))
}

// collectionFailed answers the errors every collection operation shares
// and reports whether there was one. Input that was refused is not among
// them: each form shows that in its own place.
func (s *Server) collectionFailed(w http.ResponseWriter, r *http.Request, err error) bool {
	var refused validation.Errors
	switch {
	case err == nil, errors.As(err, &refused), errors.Is(err, collections.ErrFull):
		return false
	case errors.Is(err, collections.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
	case errors.Is(err, collections.ErrForbidden):
		s.allow(w, r, false)
	default:
		s.serverError(w, r, "collection", err)
	}
	return true
}

// loadCollection resolves /collections/{id} for the visitor. A collection
// they may not see is answered exactly like one that does not exist.
func (s *Server) loadCollection(w http.ResponseWriter, r *http.Request) (collections.Collection, bool) {
	c, err := s.collections.Get(r.Context(), subject(r), positiveID(chi.URLParam(r, "id")))
	if s.collectionFailed(w, r, err) {
		return collections.Collection{}, false
	}
	return c, true
}

// ownCollection is loadCollection plus the check that the visitor may
// change it.
func (s *Server) ownCollection(w http.ResponseWriter, r *http.Request) (collections.Collection, bool) {
	c, ok := s.loadCollection(w, r)
	if !ok || !s.allow(w, r, authz.CanOn(subject(r), authz.EditCollection, c.OwnerID)) {
		return collections.Collection{}, false
	}
	return c, true
}

func (s *Server) handleCollectionPage(w http.ResponseWriter, r *http.Request) {
	c, ok := s.loadCollection(w, r)
	if !ok {
		return
	}
	who := subject(r)
	listing, err := s.entries.List(r.Context(), who, entries.ListOptions{CollectionID: c.ID, Page: pageParam(r)})
	if err != nil {
		s.serverError(w, r, "list collection", err)
		return
	}
	own := who.SignedIn() && who.UserID == c.OwnerID
	if !c.Public {
		noIndex(w)
	}
	view := templates.CollectionView{
		ID: c.ID, Name: c.Name, Description: c.Description, Public: c.Public,
		OwnerName: c.OwnerName, UpdatedAt: c.UpdatedAt,
		Own:       own,
		CanDelete: !own && authz.CanOn(who, authz.DeleteCollection, c.OwnerID),
		Cards:     keptCards(listing),
		Pager:     pagerOf(listing, templates.CollectionURL(c.ID)),
	}
	s.render(w, r, http.StatusOK, templates.CollectionPage(s.pageWithFlash(w, r, c.Name), view))
}

// collectionInput reads the form of a collection.
func collectionInput(r *http.Request) collections.Input {
	return collections.Input{
		Name:        r.PostFormValue(collections.NameField),
		Description: r.PostFormValue(collections.DescriptionField),
		Public:      r.PostFormValue("public") == "1",
	}
}

func collectionForm(id int64, in collections.Input, problems validation.Errors) templates.CollectionForm {
	return templates.CollectionForm{ID: id, Name: in.Name, Description: in.Description, Public: in.Public, Errors: problems}
}

func (s *Server) handleCollectionNew(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, authz.Can(subject(r), authz.CreateCollection)) {
		return
	}
	s.render(w, r, http.StatusOK, templates.CollectionNewPage(s.page(r, "New collection"), templates.CollectionForm{}))
}

// handleCollectionCreate starts a collection: from its own form, or from
// the menu of an entry page, which puts that entry into it right away.
func (s *Server) handleCollectionCreate(w http.ResponseWriter, r *http.Request) {
	who := subject(r)
	in := collectionInput(r)
	entryID := positiveID(r.PostFormValue("entry"))
	if entryID != 0 {
		// Checked first, so a refused entry leaves no empty collection.
		if _, err := s.entries.Visible(r.Context(), who, entryID); err != nil {
			if errors.Is(err, entries.ErrNotFound) {
				s.renderError(w, r, http.StatusNotFound)
				return
			}
			s.serverError(w, r, "entry for the collection", err)
			return
		}
	}
	id, err := s.collections.Create(r.Context(), who, in)
	if s.collectionFailed(w, r, err) {
		return
	}
	var problems validation.Errors
	if errors.As(err, &problems) {
		if entryID != 0 {
			s.renderCollectMenu(w, r, http.StatusUnprocessableEntity, entryID, func(keep *templates.EntryKeep) {
				keep.Form = templates.CollectForm{Name: in.Name, Error: problems[collections.NameField]}
			})
			return
		}
		s.render(w, r, http.StatusUnprocessableEntity, templates.CollectionNewPage(s.page(r, "New collection"), collectionForm(0, in, problems)))
		return
	}
	if entryID == 0 {
		s.redirectWithFlash(w, r, templates.CollectionURL(id), "collection-created")
		return
	}
	if s.collectionFailed(w, r, s.collections.SetEntry(r.Context(), who, id, entryID, true)) {
		return
	}
	if fromHTMX(r) {
		s.renderCollectMenu(w, r, http.StatusOK, entryID, nil)
		return
	}
	s.redirectWithFlash(w, r, templates.EntryURL(entryID), "collection-created-with-entry")
}

// renderCollectMenu shows the collection menu of an entry as it is now:
// alone for HTMX, which replaces the one on the page, otherwise as part
// of the entry page with the menu unfolded. adjust may add what went wrong.
func (s *Server) renderCollectMenu(w http.ResponseWriter, r *http.Request, status int, entryID int64, adjust func(*templates.EntryKeep)) {
	who := subject(r)
	if !fromHTMX(r) {
		entry, err := s.entries.Get(r.Context(), who, entryID)
		if err != nil {
			if errors.Is(err, entries.ErrNotFound) {
				s.renderError(w, r, http.StatusNotFound)
				return
			}
			s.serverError(w, r, "load entry", err)
			return
		}
		s.renderEntryPage(w, r, status, entry, templates.CommentForm{}, func(keep *templates.EntryKeep) {
			keep.Open = true
			if adjust != nil {
				adjust(keep)
			}
		})
		return
	}
	keep, err := s.entryKeep(r.Context(), who, entryID)
	if err != nil {
		s.serverError(w, r, "collection menu", err)
		return
	}
	if keep == nil {
		s.allow(w, r, false)
		return
	}
	if adjust != nil {
		adjust(keep)
	}
	s.render(w, r, status, templates.CollectMenu(s.page(r, ""), *keep))
}

// renderCollectionEdit shows the edit page; the entries are listed like
// on the page of the collection.
func (s *Server) renderCollectionEdit(w http.ResponseWriter, r *http.Request, status int, c collections.Collection, form templates.CollectionForm) {
	listing, err := s.entries.List(r.Context(), subject(r), entries.ListOptions{CollectionID: c.ID, Page: pageParam(r)})
	if err != nil {
		s.serverError(w, r, "list collection", err)
		return
	}
	view := templates.CollectionEditView{
		Name: c.Name, Form: form,
		Rows:  make([]templates.CollectionEntryRow, 0, len(listing.Items)),
		Pager: pagerOf(listing, templates.CollectionEditURL(c.ID)),
	}
	for _, item := range listing.Items {
		row := templates.CollectionEntryRow{ID: item.ID, Title: item.Title, Category: categoryPath(item.Category)}
		if item.Cover != nil {
			picture := templates.PictureOf(item.Cover.EntryID, item.Cover.ImageID, item.Cover.Width, item.Cover.Height)
			row.Picture = &picture
		}
		view.Rows = append(view.Rows, row)
	}
	noIndex(w)
	s.render(w, r, status, templates.CollectionEditPage(s.pageWithFlash(w, r, "Edit "+c.Name), view))
}

func (s *Server) handleCollectionEdit(w http.ResponseWriter, r *http.Request) {
	c, ok := s.ownCollection(w, r)
	if !ok {
		return
	}
	in := collections.Input{Name: c.Name, Description: c.Description, Public: c.Public}
	s.renderCollectionEdit(w, r, http.StatusOK, c, collectionForm(c.ID, in, nil))
}

func (s *Server) handleCollectionUpdate(w http.ResponseWriter, r *http.Request) {
	c, ok := s.ownCollection(w, r)
	if !ok {
		return
	}
	in := collectionInput(r)
	err := s.collections.Update(r.Context(), subject(r), c.ID, in)
	if s.collectionFailed(w, r, err) {
		return
	}
	var problems validation.Errors
	if errors.As(err, &problems) {
		s.renderCollectionEdit(w, r, http.StatusUnprocessableEntity, c, collectionForm(c.ID, in, problems))
		return
	}
	s.redirectWithFlash(w, r, templates.CollectionURL(c.ID), "collection-saved")
}

// handleCollectionDelete removes a collection: for its owner from the
// edit page, for a moderator from the page of the collection.
func (s *Server) handleCollectionDelete(w http.ResponseWriter, r *http.Request) {
	c, ok := s.loadCollection(w, r)
	who := subject(r)
	if !ok || !s.allow(w, r, authz.CanOn(who, authz.DeleteCollection, c.OwnerID)) {
		return
	}
	own := who.UserID == c.OwnerID
	if r.PostFormValue("confirm") != "yes" {
		back := templates.CollectionURL(c.ID)
		if own {
			back = templates.CollectionEditURL(c.ID)
		}
		s.redirectWithFlash(w, r, back, "collection-delete-unconfirmed")
		return
	}
	if s.collectionFailed(w, r, s.collections.Delete(r.Context(), who, c.ID)) {
		return
	}
	after := templates.ProfileTabURL(c.OwnerName, templates.ProfileTabCollections)
	if own {
		after = templates.CollectionsPath
	}
	s.redirectWithFlash(w, r, after, "collection-deleted")
}

// handleCollectionEntry puts an entry into a collection or takes it out:
// from the menu of an entry page, or (taking out) from the edit page.
func (s *Server) handleCollectionEntry(w http.ResponseWriter, r *http.Request) {
	id := positiveID(chi.URLParam(r, "id"))
	entryID := positiveID(r.PostFormValue("entry"))
	in := r.PostFormValue("in") == "1"
	fromEntry := r.PostFormValue("from") == "entry"
	err := s.collections.SetEntry(r.Context(), subject(r), id, entryID, in)
	if s.collectionFailed(w, r, err) {
		return
	}
	full := errors.Is(err, collections.ErrFull)
	switch {
	case fromEntry && fromHTMX(r):
		status := http.StatusOK
		var adjust func(*templates.EntryKeep)
		if full {
			status = http.StatusUnprocessableEntity
			adjust = func(keep *templates.EntryKeep) { keep.Problem = collectionFullText }
		}
		s.renderCollectMenu(w, r, status, entryID, adjust)
	case full:
		s.redirectWithFlash(w, r, templates.EntryURL(entryID), "collection-full")
	case fromEntry && in:
		s.redirectWithFlash(w, r, templates.EntryURL(entryID), "collection-added")
	case fromEntry:
		s.redirectWithFlash(w, r, templates.EntryURL(entryID), "collection-removed")
	default:
		s.redirectWithFlash(w, r, templates.CollectionEditURL(id)+"#entries", "collection-removed")
	}
}
