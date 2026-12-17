package entries

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/blueprint"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/store"
)

func readBlueprint(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("../blueprint/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(raw))
}

// allowTexts switches text contents for a category.
func (f *fixture) allowTexts(id int64, setting string) {
	f.t.Helper()
	p := f.node(id).Params()
	p.TextContents = setting
	if err := f.cats.Update(ctx, id, p); err != nil {
		f.t.Fatalf("switch text contents: %v", err)
	}
}

// textsOf describes the texts of each version, newest first:
// "v2[Main bus,Text] v1[Main bus]".
func textsOf(e Entry) string {
	parts := make([]string, 0, len(e.Versions))
	for _, version := range e.Versions {
		names := make([]string, 0, len(version.Texts))
		for _, text := range version.Texts {
			names = append(names, text.Name())
		}
		parts = append(parts, version.Label+"["+strings.Join(names, ",")+"]")
	}
	return strings.Join(parts, " ")
}

func TestTextContentsAreSwitchedPerCategory(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	factorio := f.category(games, "Factorio", store.CategoryInherit)
	blueprints := f.category(factorio, "Blueprints", store.CategoryInherit)
	mods := f.category(factorio, "Mods", store.CategoryInherit)

	// Off by default, everywhere.
	for _, id := range []int64{games, factorio, blueprints} {
		if f.node(id).TextsAllowed() {
			t.Errorf("category %d takes texts without being switched on", id)
		}
	}
	in := input(blueprints, "Main bus")
	in.Texts = []TextInput{{Format: FormatPlain, Body: "hello"}}
	if got := problems(t, func() error { _, err := f.svc.Create(ctx, f.ulli, in); return err }()); got["texts"] == "" {
		t.Errorf("text in a category without texts: %v", got)
	}

	// On for Factorio: its subcategories inherit, unless they say no.
	f.allowTexts(factorio, categories.TextsOn)
	f.allowTexts(mods, categories.TextsOff)
	if !f.node(blueprints).TextsAllowed() || !f.node(factorio).TextsAllowed() {
		t.Error("switching on does not reach the subcategory")
	}
	if f.node(mods).TextsAllowed() || f.node(games).TextsAllowed() {
		t.Error("texts allowed where they were switched off, or above")
	}
	id := f.create(f.ulli, in)
	if got := f.get(f.ulli, id); len(got.Texts) != 1 || got.Texts[0].Preview != "hello" || got.Texts[0].Name() != "Text" {
		t.Errorf("texts = %+v", got.Texts)
	}

	// Switched off later: the text stays, nothing new comes in.
	f.allowTexts(factorio, categories.TextsOff)
	edit := input(blueprints, "Main bus")
	edit.Texts = []TextInput{{Format: FormatPlain, Body: "second"}}
	if got := problems(t, f.svc.Update(ctx, f.ulli, id, edit)); got["texts"] == "" {
		t.Errorf("second text accepted in a switched-off category: %v", got)
	}
	if err := f.svc.Update(ctx, f.ulli, id, input(blueprints, "Main bus v2")); err != nil {
		t.Fatalf("saving without new texts: %v", err)
	}
	if got := f.get(f.ulli, id); len(got.Texts) != 1 {
		t.Errorf("existing text gone after switching off: %+v", got.Texts)
	}

	// An unknown setting is refused.
	p := f.node(games).Params()
	p.TextContents = "sometimes"
	if got := problems(t, f.cats.Update(ctx, games, p)); got["text_contents"] == "" {
		t.Errorf("unknown setting: %v", got)
	}
}

func TestBlueprintTexts(t *testing.T) {
	f := newFixture(t)
	bps := f.category(0, "Blueprints", store.CategoryInherit)
	f.allowTexts(bps, categories.TextsOn)
	book := readBlueprint(t, "book.txt")

	in := input(bps, "Starter")
	in.Texts = []TextInput{
		{Title: "  The   whole book ", Format: FormatBlueprint, Body: "\n" + book[:50] + "\n" + book[50:] + "\n"},
		{Format: FormatBlueprint, Body: readBlueprint(t, "labelled-belt-loop.txt")},
		{Format: FormatPlain, Body: "\r\n  keep  indentation\r\n\r\nend\r\n"},
		{Title: "", Format: FormatPlain, Body: "   "}, // empty: skipped
	}
	id := f.create(f.ulli, in)
	got := f.get(f.ulli, id)
	if textsOf(got) != "v1[The whole book,Simple Belt Loop,Text]" {
		t.Fatalf("texts = %s", textsOf(got))
	}
	first := got.Texts[0]
	want := blueprint.Info{Kind: blueprint.KindBook, Label: "Starter book", Blueprints: 4, Entities: 30, GameVersion: "1.1.80"}
	if !first.IsBlueprint() || first.Blueprint != want || first.Size != int64(len(book)) {
		t.Errorf("book = %+v", first)
	}
	if !first.Truncated() || len([]rune(first.Preview)) != textPreviewChars || !strings.HasPrefix(book, first.Preview) {
		t.Errorf("preview of the book: %q", first.Preview)
	}
	// The body is stored without the line breaks it was pasted with.
	body, err := f.svc.TextBody(ctx, f.ulli, id, first.ID)
	if err != nil || body.Body != book {
		t.Errorf("stored body differs from the string (%v)", err)
	}
	plain, err := f.svc.TextBody(ctx, f.ulli, id, got.Texts[2].ID)
	if err != nil || plain.Body != "  keep  indentation\n\nend" || got.Texts[2].Truncated() {
		t.Errorf("plain text = %q (%v)", plain.Body, err)
	}

	// JSON (Factorio 2.0 "Export to JSON") is stored as a string.
	raw, _ := os.ReadFile("../blueprint/testdata/factorio-2.json")
	in = input(bps, "Belt loop")
	in.Texts = []TextInput{{Format: FormatBlueprint, Body: string(raw)}}
	json := f.get(f.ulli, f.create(f.ulli, in)).Texts[0]
	if json.Blueprint.GameVersion != "2.0.28" || !strings.HasPrefix(json.Preview, "0eN") {
		t.Errorf("JSON blueprint = %+v", json)
	}
}

func TestTextsAreChecked(t *testing.T) {
	f := newFixture(t)
	bps := f.category(0, "Blueprints", store.CategoryInherit)
	f.allowTexts(bps, categories.TextsOn)
	good := readBlueprint(t, "combinator.txt")

	for _, tc := range []struct {
		name  string
		text  TextInput
		field string
		want  string
	}{
		{"broken blueprint", TextInput{Format: FormatBlueprint, Body: good[:len(good)/2+1]}, "text_body", "incomplete"},
		{"words as blueprint", TextInput{Format: FormatBlueprint, Body: "my favourite build"}, "text_body", "not a blueprint string"},
		{"too large", TextInput{Format: FormatPlain, Body: strings.Repeat("x", TextMaxBytes+1)}, "text_body", "too large"},
		{"too large blueprint", TextInput{Format: FormatBlueprint, Body: "0" + strings.Repeat("A", TextMaxBytes)}, "text_body", "too large"},
		{"title too long", TextInput{Title: strings.Repeat("t", TextTitleMaxLen+1), Format: FormatPlain, Body: "x"}, "text_title", "at most 80"},
		{"title without text", TextInput{Title: "Lonely", Format: FormatPlain}, "text_body", "Enter the text"},
		{"unknown format", TextInput{Format: "litematic", Body: "x"}, "text_format", "Choose the format"},
		{"not text", TextInput{Format: FormatPlain, Body: "a\xffb"}, "text_body", "not text"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := input(bps, "Checked")
			in.Texts = []TextInput{tc.text}
			_, err := f.svc.Create(ctx, f.ulli, in)
			if got := problems(t, err)[tc.field]; !strings.Contains(got, tc.want) {
				t.Errorf("%s = %q, want it to mention %q", tc.field, got, tc.want)
			}
		})
	}

	// At most MaxTexts per version.
	in := input(bps, "Many")
	for i := 0; i <= MaxTexts; i++ {
		in.Texts = append(in.Texts, TextInput{Format: FormatPlain, Body: "t"})
	}
	_, err := f.svc.Create(ctx, f.ulli, in)
	if got := problems(t, err)["texts"]; !strings.Contains(got, "at most 20 texts") {
		t.Errorf("texts = %q", got)
	}
	in.Texts = in.Texts[:MaxTexts]
	f.create(f.ulli, in)
}

func TestTextsBelongToVersions(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	bps := f.category(0, "Blueprints", store.CategoryInherit)
	f.allowTexts(bps, categories.TextsOn)

	// A text alone makes the first version.
	in := input(bps, "Bus")
	in.Texts = []TextInput{{Title: "Early", Format: FormatBlueprint, Body: readBlueprint(t, "train-stop.txt")}}
	id := f.create(f.ulli, in)
	got := f.get(f.ulli, id)
	if textsOf(got) != "v1[Early]" || len(got.Files) != 0 {
		t.Fatalf("texts = %s", textsOf(got))
	}
	early := got.Texts[0].ID

	// A new version keeps the text it is told to keep and adds one; a
	// version may consist of texts only.
	err := f.svc.AddVersion(ctx, f.ulli, id, VersionInput{
		KeepTexts: []int64{early},
		Texts:     []TextInput{{Title: "Late", Format: FormatBlueprint, Body: readBlueprint(t, "labelled-belt-loop.txt")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got = f.get(f.ulli, id)
	if textsOf(got) != "v2[Early,Late] v1[Early]" {
		t.Errorf("texts = %s", textsOf(got))
	}
	// Old versions keep their text, reachable by its own ID.
	if body, err := f.svc.TextBody(ctx, f.ulli, id, early); err != nil || !strings.HasPrefix(body.Body, "0eN") {
		t.Errorf("text of v1: %v", err)
	}

	// A version without the texts and without files is refused.
	err = f.svc.AddVersion(ctx, f.ulli, id, VersionInput{})
	if got := problems(t, err)["files"]; got != "Add at least one file or text to the new version." {
		t.Errorf("empty version: %q", got)
	}
	// Keeping nothing but adding a file drops the texts from the new one.
	err = f.svc.AddVersion(ctx, f.ulli, id, VersionInput{Uploads: []string{up.staged(f.ulli, "bus.zip", "zip")}})
	if err != nil {
		t.Fatal(err)
	}
	got = f.get(f.ulli, id)
	if textsOf(got) != "v3[] v2[Early,Late] v1[Early]" || len(got.Texts) != 0 {
		t.Errorf("texts = %s", textsOf(got))
	}
	// IDs of texts of another version are ignored when keeping.
	err = f.svc.AddVersion(ctx, f.ulli, id, VersionInput{KeepTexts: []int64{early}, Uploads: []string{up.staged(f.ulli, "b.zip", "b")}})
	if err != nil || textsOf(f.get(f.ulli, id))[:4] != "v4[]" {
		t.Errorf("kept a text of an older version: %s (%v)", textsOf(f.get(f.ulli, id)), err)
	}

	// The entry form removes a text of the current version only.
	v2 := f.get(f.ulli, id).Versions[2]
	edit := input(bps, "Bus")
	edit.RemoveTexts = []int64{v2.Texts[0].ID}
	if err := f.svc.Update(ctx, f.ulli, id, edit); err != nil {
		t.Fatal(err)
	}
	if got := textsOf(f.get(f.ulli, id)); got != "v4[] v3[] v2[Early,Late] v1[Early]" {
		t.Errorf("removal reached an older version: %s", got)
	}
	// Deleting a version deletes its texts.
	if err := f.svc.DeleteVersion(ctx, f.ulli, id, v2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.TextBody(ctx, f.ulli, id, v2.Texts[1].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("text of a deleted version: %v", err)
	}
}

func TestEditingRemovesTexts(t *testing.T) {
	f := newFixture(t)
	bps := f.category(0, "Blueprints", store.CategoryInherit)
	f.allowTexts(bps, categories.TextsOn)
	in := input(bps, "Two")
	in.Texts = []TextInput{{Title: "A", Format: FormatPlain, Body: "a"}, {Title: "B", Format: FormatPlain, Body: "b"}}
	id := f.create(f.ulli, in)
	texts := f.get(f.ulli, id).Texts

	edit := input(bps, "Two")
	edit.RemoveTexts = []int64{texts[0].ID, 999_999}
	edit.Texts = []TextInput{{Title: "C", Format: FormatPlain, Body: "c"}}
	if err := f.svc.Update(ctx, f.ulli, id, edit); err != nil {
		t.Fatal(err)
	}
	if got := textsOf(f.get(f.ulli, id)); got != "v1[B,C]" {
		t.Errorf("texts = %s", got)
	}
	// Someone else's private entry: not even there for them.
	if err := f.svc.Update(ctx, f.olga, id, edit); !errors.Is(err, ErrNotFound) {
		t.Errorf("olga changed the texts: %v", err)
	}
}

func TestTextsFollowTheRulesOfFiles(t *testing.T) {
	f := newFixture(t)
	bps := f.category(0, "Blueprints", store.CategoryInherit)
	f.allowTexts(bps, categories.TextsOn)
	members := f.category(0, "Members", store.CategoryMembers)
	f.allowTexts(members, categories.TextsOn)
	text := []TextInput{{Format: FormatPlain, Body: "secret sauce"}}

	create := func(category int64, in Input) (int64, int64) {
		in.Texts = text
		id := f.create(f.ulli, in)
		return id, f.get(f.ulli, id).Texts[0].ID
	}
	private, privateText := create(bps, input(bps, "Private"))
	public, publicText := create(bps, published(bps, "Public", store.EntryPublic))
	shared := published(bps, "Shared", store.EntryPublic)
	shared.AnonymousDownload = boolPtr(true)
	open, openText := create(bps, shared)
	inner, innerText := create(members, published(members, "Inner", store.EntryPublic))

	for _, tc := range []struct {
		name        string
		subject     authz.Subject
		entry, text int64
		want        error
	}{
		{"owner, private", f.ulli, private, privateText, nil},
		{"moderator, private", f.mona, private, privateText, nil},
		{"other member, private", f.olga, private, privateText, ErrNotFound},
		{"visitor, private", f.anon, private, privateText, ErrNotFound},
		{"member, public", f.viewer, public, publicText, nil},
		{"visitor, public without anonymous downloads", f.anon, public, publicText, ErrSignInRequired},
		{"visitor, anonymous downloads", f.anon, open, openText, nil},
		{"visitor, members-only category", f.anon, inner, innerText, ErrNotFound},
		{"member, members-only category", f.viewer, inner, innerText, nil},
		{"text of another entry", f.ulli, public, privateText, ErrNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.svc.TextBody(ctx, tc.subject, tc.entry, tc.text)
			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestANewTextDropsTheVerifiedMark(t *testing.T) {
	f := newFixture(t)
	bps := f.category(0, "Blueprints", store.CategoryInherit)
	f.allowTexts(bps, categories.TextsOn)
	in := published(bps, "Bus", store.EntryPublic)
	in.Texts = []TextInput{{Format: FormatBlueprint, Body: readBlueprint(t, "combinator.txt")}}
	id := f.create(f.ulli, in)
	f.verify(f.mona, id, true)

	// Saving with the same text keeps the mark.
	same := published(bps, "Bus, renamed", store.EntryPublic)
	if err := f.svc.Update(ctx, f.ulli, id, same); err != nil {
		t.Fatal(err)
	}
	if !f.get(f.ulli, id).Verified() {
		t.Fatal("renaming dropped the mark")
	}
	// A blueprint the moderator has not seen drops it.
	changed := published(bps, "Bus", store.EntryPublic)
	changed.Texts = []TextInput{{Format: FormatBlueprint, Body: readBlueprint(t, "single-entity.txt")}}
	if err := f.svc.Update(ctx, f.ulli, id, changed); err != nil {
		t.Fatal(err)
	}
	if f.get(f.ulli, id).Verified() {
		t.Error("a new blueprint kept the verified mark")
	}
}
