package web

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/tags"
	"github.com/xypep/flowshelf/internal/validation"
	"github.com/xypep/flowshelf/web/templates"
)

// maxTagInput bounds the text the suggestion endpoint looks at; a full tag
// list stays far below it.
const maxTagInput = (tags.MaxLen + 2) * tags.MaxPerEntry

// handleTagSuggest answers the tag input's autocomplete. It receives the
// whole input ("redstone, fa") and returns <option> elements for a
// <datalist>, each holding the input completed by one existing tag
// ("redstone, farm"), so picking one keeps what was already typed.
func (s *Server) handleTagSuggest(w http.ResponseWriter, r *http.Request) {
	input := r.URL.Query().Get("tags")
	if len(input) > maxTagInput {
		s.render(w, r, http.StatusOK, templates.TagOptions(nil))
		return
	}
	cut := strings.LastIndexAny(input, ",\n") + 1
	typed, prefix := tags.Split(input[:cut]), input[cut:]
	// Neither what is typed before the last comma nor what is set as a
	// chip is offered again.
	set := r.URL.Query()["tag"]
	if len(set) > tags.MaxPerEntry {
		set = set[:tags.MaxPerEntry]
	}
	exclude := make([]string, 0, len(typed)+len(set))
	for _, part := range append(append([]string{}, typed...), set...) {
		if tag, ok := tags.Normalize(part); ok {
			exclude = append(exclude, tag)
		}
	}
	tree, err := s.categories.Tree(r.Context())
	if err != nil {
		s.serverError(w, r, "load categories", err)
		return
	}
	who := subject(r)
	suggestions, err := s.tags.Suggest(r.Context(), tree.VisibleIDs(who), authz.EntryScopeOf(who), prefix, exclude)
	if err != nil {
		s.serverError(w, r, "suggest tags", err)
		return
	}
	lead := ""
	if len(typed) > 0 {
		lead = strings.Join(typed, ", ") + ", "
	}
	options := make([]string, len(suggestions))
	for i, suggestion := range suggestions {
		options[i] = lead + suggestion.Name
	}
	s.render(w, r, http.StatusOK, templates.TagOptions(options))
}

// tagInput reads the tag field of the entry form as one list: the chips
// that are still ticked, then what stands in the text field.
func tagInput(form url.Values) string {
	parts := make([]string, 0, len(form["tag"])+1)
	for _, part := range append(append([]string{}, form["tag"]...), form.Get("tags")) {
		if strings.TrimSpace(part) != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, ", ")
}

// tagField prepares the tag field from raw input: every part that works
// as a tag becomes a chip (once, in its stored form), the rest stays in
// the text field to be corrected.
func tagField(raw, problem string) templates.TagsFieldData {
	field := templates.TagsFieldData{Error: problem}
	seen := map[string]bool{}
	var rest []string
	for _, part := range tags.Split(raw) {
		tag, ok := tags.Normalize(part)
		switch {
		case !ok:
			rest = append(rest, part)
		case !seen[tag]:
			seen[tag] = true
			field.Chips = append(field.Chips, tag)
		}
	}
	field.Text = strings.Join(rest, ", ")
	return field
}

// tagProblem is what the entry form would say about raw tag input.
func tagProblem(raw string) string {
	var problems validation.Errors
	if _, err := tags.Parse(raw); errors.As(err, &problems) {
		return problems["tags"]
	}
	return ""
}

// handleEntryTags answers "Add tag" of the entry form: it returns the tag
// field with what was typed turned into chips. Nothing is saved.
func (s *Server) handleEntryTags(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest)
		return
	}
	raw := tagInput(r.PostForm)
	if len(raw) > maxTagInput {
		s.renderError(w, r, http.StatusRequestEntityTooLarge)
		return
	}
	s.render(w, r, http.StatusOK, templates.TagsField(tagField(raw, tagProblem(raw))))
}
