package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/fields"
	"github.com/xypep/flowshelf/internal/smartimport"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/urlimport"
	"github.com/xypep/flowshelf/web/templates"
)

// smartState is what the smart import tab shows beside the form.
type smartState struct {
	text string
	// read is set when the text was just read for suggestions.
	read  bool
	found int
	err   string
	// pageURL is the address of a web page to read, pageErr what went
	// wrong reading it, page its title.
	pageURL string
	pageErr string
	page    string
}

// smartRequested reports whether the entry form belongs to the smart
// import tab: opened there, or sent from it (the form carries a marker,
// so a failed save shows the pasted text again).
func smartRequested(r *http.Request) bool {
	return r.URL.Path == templates.SmartImportPath || r.PostFormValue("smart") != ""
}

func (s *Server) handleSmartImportForm(w http.ResponseWriter, r *http.Request) {
	in := entries.Input{
		CategoryID: positiveID(r.URL.Query().Get("category")),
		Visibility: store.EntryPrivate,
		Form:       url.Values{},
	}
	s.renderEntryForm(w, r, http.StatusOK, formTarget{}, in, nil)
}

// handleSmartSuggest reads the pasted text and fills the fields of the
// form that are still empty. Nothing is stored: the member sees the form
// again and saves it as usual.
func (s *Server) handleSmartSuggest(w http.ResponseWriter, r *http.Request) {
	in := s.entryInput(r)
	state := &smartState{text: r.PostFormValue("source_text"), read: true}
	if len(state.text) > smartimport.MaxText {
		state.err = "The text is too long. Paste at most " + strconv.Itoa(smartimport.MaxText>>10) + " KB."
	} else {
		defs, err := s.visibleFields(r.Context(), subject(r), in.CategoryID)
		if err != nil {
			s.serverError(w, r, "load category fields", err)
			return
		}
		state.found = applySuggestions(&in, smartimport.Parse(state.text, smartFields(defs)), defs)
	}
	s.renderEntryFormWith(w, r, http.StatusOK, formTarget{}, in, refreshProblems(in), state)
}

// handleURLImport reads the web page a member names – title, description,
// author, license, text – into the pasted text and fills the empty fields
// from it like a pasted text. The source is the page's own address.
func (s *Server) handleURLImport(w http.ResponseWriter, r *http.Request) {
	in := s.entryInput(r)
	state := &smartState{text: r.PostFormValue("source_text")}
	page, err := s.pages.Fetch(r.Context(), r.PostFormValue("page_url"))
	if err != nil {
		state.pageErr = urlimport.Problem(err)
		s.renderEntryFormWith(w, r, http.StatusOK, formTarget{}, in, refreshProblems(in), state)
		return
	}
	defs, err := s.visibleFields(r.Context(), subject(r), in.CategoryID)
	if err != nil {
		s.serverError(w, r, "load category fields", err)
		return
	}
	state.text, state.read = page.SourceText(), true
	state.page = first(page.Title, page.URL)
	state.found = applySuggestions(&in, smartimport.Parse(state.text, smartFields(defs)), defs)
	s.renderEntryFormWith(w, r, http.StatusOK, formTarget{}, in, refreshProblems(in), state)
}

func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// visibleFields returns the fields of a category the subject can see; none
// for an unknown or hidden category.
func (s *Server) visibleFields(ctx context.Context, who authz.Subject, categoryID int64) ([]fields.Field, error) {
	tree, err := s.categories.Tree(ctx)
	if err != nil {
		return nil, err
	}
	return s.fieldsOf(ctx, tree, who, categoryID)
}

func (s *Server) fieldsOf(ctx context.Context, tree *categories.Tree, who authz.Subject, categoryID int64) ([]fields.Field, error) {
	node := tree.ByID(categoryID)
	if node == nil || !authz.CanSee(who, node.Audience) {
		return nil, nil
	}
	return s.fields.Effective(ctx, node)
}

// smartFields describes category fields for the parser.
func smartFields(defs []fields.Field) []smartimport.Field {
	out := make([]smartimport.Field, 0, len(defs))
	for _, d := range defs {
		f := smartimport.Field{Key: d.InputName(), Label: d.Label, Kind: string(d.Type), Unit: d.Unit}
		for _, o := range d.Options {
			f.Options = append(f.Options, o.Label)
		}
		out = append(out, f)
	}
	return out
}

// applySuggestions writes suggestions into the fields of the form that
// are empty; what the member typed stays. It returns how many fields it
// filled in.
func applySuggestions(in *entries.Input, res smartimport.Result, defs []fields.Field) int {
	found := 0
	fill := func(have *string, value string) {
		if strings.TrimSpace(*have) == "" && value != "" {
			*have = value
			found++
		}
	}
	fill(&in.Title, res.Value(smartimport.Title))
	fill(&in.OriginalAuthor, res.Value(smartimport.Author))
	fill(&in.SourceURL, res.Value(smartimport.Source))
	fill(&in.License, res.Value(smartimport.License))
	fill(&in.VersionLabel, res.Value(smartimport.Version))
	fill(&in.Tags, strings.Join(res.Values[smartimport.Tags], ", "))
	fill(&in.Videos, strings.Join(res.Values[smartimport.Videos], "\n"))
	// The rest of the text is not a recognised field: it is not counted.
	if strings.TrimSpace(in.Description) == "" {
		in.Description = res.Description
	}
	if in.Form == nil {
		in.Form = url.Values{}
	}
	for _, d := range defs {
		if values := fieldValues(d, res.Values[d.InputName()]); len(values) > 0 && fieldEmpty(d, in.Form) {
			for name, v := range values {
				in.Form[name] = v
			}
			found++
		}
	}
	return found
}

// fieldValues turns suggestions for a field into form values: options by
// their ID, dimensions on their three inputs.
func fieldValues(d fields.Field, suggested []string) url.Values {
	if len(suggested) == 0 {
		return nil
	}
	name := d.InputName()
	switch d.Type {
	case store.FieldSelect, store.FieldMultiSelect:
		var ids []string
		for _, label := range suggested {
			for _, o := range d.Options {
				if o.Label == label {
					ids = append(ids, strconv.FormatInt(o.ID, 10))
				}
			}
		}
		if len(ids) == 0 {
			return nil
		}
		return url.Values{name: ids}
	case store.FieldDimensions:
		values := url.Values{}
		for i, axis := range d.AxisNames() {
			if i < len(suggested) {
				values.Set(axis, suggested[i])
			}
		}
		return values
	}
	return url.Values{name: {suggested[0]}}
}

// fieldEmpty reports whether the form holds no value for a field.
func fieldEmpty(d fields.Field, form url.Values) bool {
	names := []string{d.InputName()}
	if d.Type == store.FieldDimensions {
		axes := d.AxisNames()
		names = axes[:]
	}
	for _, name := range names {
		for _, v := range form[name] {
			if strings.TrimSpace(v) != "" {
				return false
			}
		}
	}
	return true
}

// smartPanel builds the source side of the page. The text is read again
// to mark what the suggestions came from; that is cheap and keeps the
// marks right whichever way the form came back.
func smartPanel(state smartState, defs []fields.Field, inputs []templates.EntryFieldInput) *templates.SmartPanel {
	panel := &templates.SmartPanel{
		Text: state.text, Targets: templates.SmartTargets(inputs),
		Read: state.read, Found: state.found, Error: state.err,
		PageURL: state.pageURL, PageError: state.pageErr, Page: state.page,
	}
	if state.err != "" || strings.TrimSpace(state.text) == "" {
		return panel
	}
	labels := map[string]string{
		smartimport.Title: "Title", smartimport.Tags: "Tags", smartimport.Author: "Original author",
		smartimport.Source: "Source", smartimport.License: "License", smartimport.Videos: "YouTube links",
		smartimport.Version: "Version",
	}
	for _, d := range defs {
		labels[d.InputName()] = d.Label
	}
	text := smartimport.Normalize(state.text)
	at := 0
	for _, m := range smartimport.Parse(text, smartFields(defs)).Marks {
		if m.Start > at {
			panel.Segments = append(panel.Segments, templates.SmartSegment{Text: text[at:m.Start]})
		}
		panel.Segments = append(panel.Segments, templates.SmartSegment{Text: text[m.Start:m.End], Field: labels[m.Target]})
		at = m.End
	}
	if at < len(text) {
		panel.Segments = append(panel.Segments, templates.SmartSegment{Text: text[at:]})
	}
	return panel
}
