package web

import (
	"net/http"
	"strings"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/tags"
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
	exclude := make([]string, 0, len(typed))
	for _, part := range typed {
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
