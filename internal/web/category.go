package web

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/fields"
	"github.com/xypep/flowshelf/internal/search"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/tags"
	"github.com/xypep/flowshelf/web/templates"
)

// Limits of the category filter.
const (
	// filterTagChoices is how many of a category's tags the filter offers.
	filterTagChoices = 14
	// maxFilterTags bounds the tags one address can require.
	maxFilterTags = 8
)

// categoryQuery is the state of a category page as its address carries it.
type categoryQuery struct {
	Text     string
	Verified bool
	Tags     []string
	Fields   fields.Filter
	Sort     entries.Sort
	Page     int
}

// parseCategoryQuery reads the state from an address. An address can be
// edited by hand, so whatever is unknown or malformed is dropped instead
// of reported.
func parseCategoryQuery(query url.Values, defs []fields.Field) categoryQuery {
	state := categoryQuery{
		Text:     search.Normalize(query.Get(templates.CategoryQueryParam)),
		Verified: query.Get(templates.CategoryVerifiedParam) == "1",
		Fields:   fields.ParseFilter(defs, query),
		Page:     1,
	}
	if page, err := strconv.Atoi(query.Get("page")); err == nil && page > 1 {
		state.Page = page
	}
	seen := map[string]bool{}
	for _, raw := range query[templates.CategoryTagParam] {
		if tag, ok := tags.Normalize(raw); ok && !seen[tag] && len(state.Tags) < maxFilterTags {
			seen[tag] = true
			state.Tags = append(state.Tags, tag)
		}
	}
	state.Sort = state.defaultSort()
	switch sort := entries.Sort(query.Get(templates.CategorySortParam)); sort {
	case entries.SortPopular, entries.SortNewest, entries.SortDownloads:
		state.Sort = sort
	}
	return state
}

// defaultSort is the order nobody has to ask for: the best hits of a
// search, otherwise the most popular entries.
func (q categoryQuery) defaultSort() entries.Sort {
	if q.Text != "" {
		return entries.SortDefault
	}
	return entries.SortPopular
}

// active counts the conditions that narrow the listing.
func (q categoryQuery) active() int {
	n := len(q.Tags) + len(q.Fields)
	if q.Text != "" {
		n++
	}
	if q.Verified {
		n++
	}
	return n
}

// url is the address of this state below base. It is canonical: defaults
// and empty values are left out, so equal states have equal addresses.
func (q categoryQuery) url(base string, page int) string {
	query := q.Fields.Query()
	if q.Text != "" {
		query.Set(templates.CategoryQueryParam, q.Text)
	}
	if q.Verified {
		query.Set(templates.CategoryVerifiedParam, "1")
	}
	for _, tag := range q.Tags {
		query.Add(templates.CategoryTagParam, tag)
	}
	if q.Sort != q.defaultSort() {
		query.Set(templates.CategorySortParam, string(q.Sort))
	}
	// The page comes last, where the pager's links put it as well.
	address := base
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	return string(templates.Pager{BaseURL: address}.URL(page))
}

// hasEmptyValue reports whether a query carries parameters without a
// value, as a plain form submission does for every field left empty.
func hasEmptyValue(query url.Values) bool {
	for _, values := range query {
		for _, value := range values {
			if value == "" {
				return true
			}
		}
	}
	return false
}

// handleCategoryPage lists a category. Which entries appear is decided by
// entries.List (authz.EntryScope) alone; the filter only narrows that.
func (s *Server) handleCategoryPage(w http.ResponseWriter, r *http.Request) {
	tree, node, ok := s.visibleCategory(w, r)
	if !ok {
		return
	}
	ctx, who := r.Context(), subject(r)
	defs, err := s.fields.Effective(ctx, node)
	if err != nil {
		s.serverError(w, r, "load category fields", err)
		return
	}
	state := parseCategoryQuery(r.URL.Query(), defs)
	filtered := r.Header.Get("HX-Target") == "results"
	// A form sent without scripts names every empty field; the address
	// people keep and share should not.
	if !filtered && hasEmptyValue(r.URL.Query()) {
		http.Redirect(w, r, state.url(node.URL(), state.Page), http.StatusSeeOther)
		return
	}

	counts, err := s.entries.CountByCategory(ctx, tree, who)
	if err != nil {
		s.serverError(w, r, "count entries", err)
		return
	}
	view := templates.CategoryView{
		ID: node.ID, Name: node.Name, Description: node.Description,
		Restricted: node.Audience.Restricted(),
		URL:        node.URL(),
		Total:      counts.Within(node),
		Chips:      categoryChips(node, counts, who),
		CanCreate:  authz.CanFileIn(who, node.Audience),
		CanSuggest: authz.Can(who, authz.SuggestCategory),
	}
	for _, ancestor := range node.Ancestors() {
		view.Crumbs = append(view.Crumbs, templates.Crumb{Name: ancestor.Name, URL: ancestor.URL()})
	}
	if authz.Can(who, authz.ManageCategories) {
		view.EditURL = categoriesAdminPath + "/" + strconv.FormatInt(node.ID, 10)
	}
	if view.Total > 0 {
		listing, err := s.entries.List(ctx, who, entries.ListOptions{
			Category: node, Query: state.Text, VerifiedOnly: state.Verified, Tags: state.Tags,
			Filter: state.Fields, Sort: state.Sort, Page: state.Page,
		})
		if err != nil {
			s.serverError(w, r, "list entries", err)
			return
		}
		facets, err := s.entries.Facets(ctx, tree, who, node, filterTagChoices)
		if err != nil {
			s.serverError(w, r, "count filter choices", err)
			return
		}
		view.Filter = categoryFilter(state, defs, facets)
		view.Results = templates.CategoryResults{
			Cards:   listingCards(listing, node),
			Pager:   pagerOf(listing, state.url(node.URL(), 1)),
			Applied: appliedLabels(state),
			Sorts:   sortChoices(state),
		}
		if filtered {
			w.Header().Set("HX-Push-Url", state.url(node.URL(), listing.Page))
		}
	}
	if state.active() > 0 || state.Sort != state.defaultSort() {
		noIndex(w) // filtered and re-sorted views repeat the plain page and may name what was searched
	}
	s.render(w, r, http.StatusOK, templates.CategoryPage(s.pageWithFlash(w, r, node.Name), view))
}

// categoryChips are the subcategories the visitor may see, led by "All".
// A category without subcategories shows its siblings instead, so moving
// sideways does not need the way up first.
func categoryChips(node *categories.Node, counts entries.Counts, who authz.Subject) []templates.CategoryChip {
	base, children := node, categories.Visible(node.Children, who)
	if len(children) == 0 && node.Parent != nil {
		base, children = node.Parent, categories.Visible(node.Parent.Children, who)
	}
	if len(children) == 0 {
		return nil
	}
	chips := make([]templates.CategoryChip, 0, len(children)+1)
	chips = append(chips, templates.CategoryChip{Name: "All", URL: base.URL(), Count: counts.Within(base), Current: base == node})
	for _, child := range children {
		chips = append(chips, templates.CategoryChip{
			Name: child.Name, URL: child.URL(), Count: counts.Within(child), Current: child == node,
			// Only worth a mark where it differs from the page around it.
			Restricted: child.Audience.Restricted() && !base.Audience.Restricted(),
		})
	}
	return chips
}

// listingCards turns a page of a category's listing into cards. Under the
// title stands who uploaded the entry, and for entries from below, where
// they are filed.
func listingCards(listing entries.Listing, node *categories.Node) []templates.EntryCard {
	cards := make([]templates.EntryCard, 0, len(listing.Items))
	for _, item := range listing.Items {
		card := templates.EntryCard{
			URL: templates.EntryURL(item.ID), Title: item.Title, Line: item.OwnerName,
			Views: item.Views, Downloads: item.Downloads, Verified: item.Verified,
			Badges: badgesOf(item),
		}
		if item.Category != nil && item.Category.ID != node.ID {
			card.Line = item.Category.Name + " · " + item.OwnerName
		}
		if item.Cover != nil {
			picture := templates.PictureOf(item.Cover.EntryID, item.Cover.ImageID, item.Cover.Width, item.Cover.Height)
			card.Picture = &picture
		}
		cards = append(cards, card)
	}
	return cards
}

// sortChoices are the orders on offer. The first one is the default and
// has no value: a form that sends it asks for whatever is the default
// then, so typing a search switches from "Most popular" to "Best match"
// without touching the control.
func sortChoices(state categoryQuery) []templates.SortChoice {
	offered := []struct {
		value entries.Sort
		label string
	}{
		{entries.SortPopular, "Most popular"},
		{entries.SortNewest, "Newest"},
		{entries.SortDownloads, "Most downloaded"},
	}
	var choices []templates.SortChoice
	if state.Text != "" {
		choices = append(choices, templates.SortChoice{Label: "Best match", Current: state.Sort == entries.SortDefault})
	}
	for _, sort := range offered {
		choice := templates.SortChoice{Value: string(sort.value), Label: sort.label, Current: state.Sort == sort.value}
		if sort.value == state.defaultSort() {
			choice.Value = ""
		}
		choices = append(choices, choice)
	}
	return choices
}

// categoryFilter builds the filter form from the state, the category's
// fields and what the category holds.
func categoryFilter(state categoryQuery, defs []fields.Field, facets entries.Facets) templates.CategoryFilter {
	filter := templates.CategoryFilter{
		Query: state.Text, Verified: state.Verified, VerifiedCount: facets.Verified, Active: state.active(),
	}
	conditions := map[int64]fields.Condition{}
	for _, cond := range state.Fields {
		conditions[cond.Field.ID] = cond
	}
	for _, def := range defs {
		if group, ok := filterGroup(def, conditions[def.ID], facets); ok {
			filter.Groups = append(filter.Groups, group)
		}
	}
	// The most used tags, plus any the address requires beyond those.
	required := map[string]bool{}
	for _, tag := range state.Tags {
		required[tag] = true
	}
	for _, tag := range facets.Tags {
		filter.Tags = append(filter.Tags, templates.FilterTag{Name: tag.Name, Count: tag.Entries, Checked: required[tag.Name]})
		delete(required, tag.Name)
	}
	for _, tag := range state.Tags {
		if required[tag] {
			filter.Tags = append(filter.Tags, templates.FilterTag{Name: tag, Checked: true})
		}
	}
	return filter
}

// filterGroup is the filter of one field. A choice field only offers the
// options some entry here carries (and those already chosen); without any
// the field is left out.
func filterGroup(def fields.Field, cond fields.Condition, facets entries.Facets) (templates.FilterGroup, bool) {
	group := templates.FilterGroup{Label: def.Label, Name: def.InputName()}
	switch def.Type {
	case store.FieldSelect, store.FieldMultiSelect:
		group.Kind = templates.FilterKindOptions
		chosen := map[int64]bool{}
		for _, id := range cond.Options {
			chosen[id] = true
		}
		for _, option := range def.Options {
			if count := facets.Options[option.ID]; count > 0 || chosen[option.ID] {
				group.Options = append(group.Options, templates.FilterOption{
					Value: strconv.FormatInt(option.ID, 10), Label: option.Label, Count: count, Checked: chosen[option.ID],
				})
			}
		}
		return group, len(group.Options) > 0
	case store.FieldBool:
		group.Kind = templates.FilterKindYesNo
		if cond.Bool != nil {
			group.Value = "no"
			if *cond.Bool {
				group.Value = "yes"
			}
		}
	case store.FieldText:
		group.Kind, group.Value = templates.FilterKindText, cond.Text
	case store.FieldNumber:
		group.Kind, group.Unit = templates.FilterKindRange, def.Unit
		group.Ranges = []templates.FilterRange{filterRange("", group.Name, cond.Ranges[0])}
	case store.FieldDimensions:
		group.Kind, group.Unit = templates.FilterKindRange, def.Unit
		for i, name := range def.AxisNames() {
			group.Ranges = append(group.Ranges, filterRange(axisLabels[i], name, cond.Ranges[i]))
		}
	default:
		return group, false
	}
	return group, true
}

func filterRange(axis, name string, r fields.Range) templates.FilterRange {
	out := templates.FilterRange{Axis: axis, MinName: name + "_min", MaxName: name + "_max"}
	if r.Min != nil {
		out.Min = fields.FormatNumber(*r.Min)
	}
	if r.Max != nil {
		out.Max = fields.FormatNumber(*r.Max)
	}
	return out
}

// appliedLabels names the conditions in effect for the line above the
// results: “farm” · Verified · 1.21 · Height ≥ 20 blocks.
func appliedLabels(state categoryQuery) []string {
	var labels []string
	if state.Text != "" {
		labels = append(labels, "“"+state.Text+"”")
	}
	if state.Verified {
		labels = append(labels, "Verified")
	}
	for _, cond := range state.Fields {
		labels = append(labels, conditionLabels(cond)...)
	}
	return append(labels, state.Tags...)
}

func conditionLabels(cond fields.Condition) []string {
	def := cond.Field
	switch def.Type {
	case store.FieldSelect, store.FieldMultiSelect:
		labels := make([]string, 0, len(cond.Options))
		for _, id := range cond.Options {
			if option, ok := def.Option(id); ok {
				labels = append(labels, option.Label)
			}
		}
		return labels
	case store.FieldBool:
		if *cond.Bool {
			return []string{def.Label}
		}
		return []string{def.Label + ": no"}
	case store.FieldText:
		return []string{def.Label + ": " + cond.Text}
	case store.FieldNumber:
		return []string{rangeText(def.Label, def.Unit, cond.Ranges[0])}
	case store.FieldDimensions:
		var labels []string
		for i, r := range cond.Ranges {
			if r.Min != nil || r.Max != nil {
				labels = append(labels, rangeText(axisLabels[i], def.Unit, r))
			}
		}
		return labels
	}
	return nil
}

// rangeText words a range: "Height 10–20 blocks", "Height ≥ 10 blocks".
func rangeText(label, unit string, r fields.Range) string {
	var text string
	switch {
	case r.Min != nil && r.Max != nil:
		text = label + " " + fields.FormatNumber(*r.Min) + "–" + fields.FormatNumber(*r.Max)
	case r.Min != nil:
		text = label + " ≥ " + fields.FormatNumber(*r.Min)
	default:
		text = label + " ≤ " + fields.FormatNumber(*r.Max)
	}
	if unit != "" {
		text += " " + unit
	}
	return text
}
