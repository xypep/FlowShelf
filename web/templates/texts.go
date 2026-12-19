package templates

import (
	"fmt"
	"strconv"
)

// EntryText is a text content on the entry page: a box with the start of
// the text, a button that copies all of it and a link to download it.
type EntryText struct {
	ID   int64
	Name string
	// Blueprint marks a Factorio blueprint string.
	Blueprint bool
	// Facts describe what a blueprint holds ("Blueprint book",
	// "4 blueprints", "30 entities", "Factorio 1.1.80").
	Facts     []string
	Preview   string
	Truncated bool
	Size      int64
	// URL sends the whole text as a .txt download; the copy button reads
	// it from there.
	URL string
}

// PreviewText is the start of the text, marked where it was cut.
func (t EntryText) PreviewText() string {
	if t.Truncated {
		return t.Preview + "…"
	}
	return t.Preview
}

// CopyLabel names the main button.
func (t EntryText) CopyLabel() string {
	if t.Blueprint {
		return "Copy blueprint"
	}
	return "Copy text"
}

// BoxID names the box, for the label of its button.
func (t EntryText) BoxID() string { return "text-" + strconv.FormatInt(t.ID, 10) }

// EntryTextRoute is the route of text contents.
const EntryTextRoute = "/e/{id}/texts/{text}"

// EntryTextURL is the address of a text for downloading and copying.
func EntryTextURL(entryID, textID int64) string {
	return fmt.Sprintf("%s/texts/%d", EntryURL(entryID), textID)
}

// BlueprintFacts lists what a blueprint holds, for the page.
func BlueprintFacts(kind string, blueprints, entities int, game string, book bool) []string {
	facts := []string{kind}
	if book {
		facts = append(facts, plural(blueprints, "blueprint", "blueprints"))
	}
	if blueprints > 0 {
		facts = append(facts, plural(entities, "entity", "entities"))
	}
	if game != "" {
		facts = append(facts, "Factorio "+game)
	}
	return facts
}

// EntryTextsForm is the text contents part of the entry form.
type EntryTextsForm struct {
	// EntryID is the entry being edited; 0 for a new one.
	EntryID int64
	// Allowed says whether the chosen category takes new texts.
	Allowed bool
	// Texts are those of the current version.
	Texts []EntryFormText
	// The text being added.
	Title, Format, Body string
	Errors              map[string]string
}

// Shown reports whether the part has anything to show.
func (f EntryTextsForm) Shown() bool { return f.Allowed || len(f.Texts) > 0 }

// EntryFormText is a text of the entry in the edit form.
type EntryFormText struct {
	ID     int64
	Name   string
	Kind   string // "Factorio blueprint", "Plain text"
	Size   int64
	Remove bool
}

// TextFormats are the formats a text can have, for the select.
var TextFormats = []struct{ Value, Label string }{
	{"factorio-blueprint", "Factorio blueprint"},
	{"plain", "Plain text"},
}

// allBlueprints reports whether every text is a blueprint.
func allBlueprints(texts []EntryText) bool {
	for _, text := range texts {
		if !text.Blueprint {
			return false
		}
	}
	return len(texts) > 0
}
