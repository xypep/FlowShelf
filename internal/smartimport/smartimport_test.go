package smartimport

import (
	"reflect"
	"strings"
	"testing"
)

// factorio are the fields of a Factorio blueprint category.
var factorio = []Field{
	{Key: "f1", Label: "Game version", Kind: KindText},
	{Key: "f2", Label: "Throughput", Kind: KindNumber, Unit: "/s"},
	{Key: "f3", Label: "Space Age required", Kind: KindBool},
	{Key: "f4", Label: "Stage", Kind: KindSelect, Options: []string{"Early game", "Mid game", "Late game"}},
}

// minecraft are the fields of a Minecraft build category, labelled in
// German as an admin of a German instance would.
var minecraft = []Field{
	{Key: "f7", Label: "Spielversion", Kind: KindText},
	{Key: "f8", Label: "Größe", Kind: KindDimensions, Unit: "Blöcke"},
	{Key: "f9", Label: "Mods", Kind: KindMultiSelect, Options: []string{"Litematica", "Create", "Sodium"}},
	{Key: "f10", Label: "Überlebensmodus", Kind: KindBool},
	{Key: "f11", Label: "Fläche", Kind: KindNumber, Unit: "m²"},
}

// check compares the suggestions with want; targets missing from want
// must be empty.
func check(t *testing.T, got Result, want map[string][]string) {
	t.Helper()
	for target, values := range want {
		if !reflect.DeepEqual(got.Values[target], values) {
			t.Errorf("%s = %q, want %q", target, got.Values[target], values)
		}
	}
	for target, values := range got.Values {
		if _, ok := want[target]; !ok {
			t.Errorf("%s = %q, want nothing", target, values)
		}
	}
}

// checkMarks verifies that every mark points at text that is the value or
// contains it, and that marks are in order without overlaps.
func checkMarks(t *testing.T, text string, r Result) {
	t.Helper()
	text = Normalize(text)
	end := 0
	for _, m := range r.Marks {
		if m.Start < end || m.End <= m.Start || m.End > len(text) {
			t.Fatalf("mark %+v out of order or range", m)
		}
		end = m.End
		marked := text[m.Start:m.End]
		found := false
		for _, v := range r.Values[m.Target] {
			if strings.Contains(marked, v) || strings.Contains(v, marked) || strings.Contains(strings.ToLower(marked), strings.ToLower(v)) {
				found = true
			}
		}
		// Values that are read, not copied (yes/no, numbers, options).
		if !found && (m.Target == "f2" || m.Target == "f3" || m.Target == "f4" || m.Target == "f8" || m.Target == "f9" || m.Target == "f10" || m.Target == "f11" || m.Target == License) {
			found = true
		}
		if !found {
			t.Errorf("mark %q for %s matches none of %q", marked, m.Target, r.Values[m.Target])
		}
	}
}

func TestEnglishForumPost(t *testing.T) {
	text := "# Main Bus 40/s Green Circuits\r\n" +
		"\r\n" +
		"A 4-lane main bus feeding 40 green circuits per second from raw ore. Iron and copper come in from the left, circuits leave on the right lane.\r\n" +
		"\r\n" +
		"Tested on Factorio 2.0.28, no mods. Throughput: 40/s.\r\n" +
		"\r\n" +
		"Tags: main-bus, green-circuits, early-game\r\n" +
		"Author: Nilaus\r\n" +
		"Space Age required: no\r\n" +
		"Stage: early game\r\n" +
		"License: CC BY-SA 4.0\r\n" +
		"Showcase: https://www.youtube.com/watch?v=dQw4w9WgXcQ\r\n" +
		"https://factorioprints.com/view/-abc123\r\n"
	got := Parse(text, factorio)
	check(t, got, map[string][]string{
		Title:   {"Main Bus 40/s Green Circuits"},
		Tags:    {"main-bus", "green-circuits", "early-game"},
		Author:  {"Nilaus"},
		License: {"CC BY-SA 4.0"},
		Videos:  {"https://www.youtube.com/watch?v=dQw4w9WgXcQ"},
		Source:  {"https://factorioprints.com/view/-abc123"},
		"f1":    {"2.0.28"},
		"f2":    {"40"},
		"f3":    {"no"},
		"f4":    {"Early game"},
	})
	wantDescription := "A 4-lane main bus feeding 40 green circuits per second from raw ore. Iron and copper come in from the left, circuits leave on the right lane.\n\n" +
		"Tested on Factorio 2.0.28, no mods. Throughput: 40/s."
	if got.Description != wantDescription {
		t.Errorf("description =\n%q\nwant\n%q", got.Description, wantDescription)
	}
	checkMarks(t, text, got)
}

func TestGermanForumPost(t *testing.T) {
	text := `Mittelalterliche Burg

Eine Burg mit Mauern, vier Türmen und einem Burggraben. Im Überlebensmodus gebaut, alles ohne Cheats.

**Autor:** Mia Baumeister
**Spielversion:** 1.20.1
Größe: 64 x 48 x 32
Mods: Litematica und Create
Überlebensmodus: ja
Schlagwörter: burg; mittelalter; survival
Lizenz: Alle Rechte vorbehalten
Quelle: https://www.planetminecraft.com/project/burg/.
`
	got := Parse(text, minecraft)
	check(t, got, map[string][]string{
		Title:   {"Mittelalterliche Burg"},
		Author:  {"Mia Baumeister"},
		Tags:    {"burg", "mittelalter", "survival"},
		License: {"All rights reserved"},
		Source:  {"https://www.planetminecraft.com/project/burg/"},
		"f7":    {"1.20.1"},
		"f8":    {"64", "48", "32"},
		"f9":    {"Litematica", "Create"},
		"f10":   {"yes"},
	})
	if want := "Eine Burg mit Mauern, vier Türmen und einem Burggraben. Im Überlebensmodus gebaut, alles ohne Cheats."; got.Description != want {
		t.Errorf("description = %q, want %q", got.Description, want)
	}
	checkMarks(t, text, got)
}

func TestGermanTextWithInlineValues(t *testing.T) {
	text := `Weizenfarm vollautomatisch
von Steve_Builds

Diese Farm erntet Weizen mit Dorfbewohnern. Getestet mit Spielversion: 1.21.4, Fläche 120 m², läuft auch mit Sodium.
Lizenz CC BY 4.0 – #farm #weizen
`
	got := Parse(text, minecraft)
	check(t, got, map[string][]string{
		Title:   {"Weizenfarm vollautomatisch"},
		Author:  {"Steve_Builds"},
		Tags:    {"farm", "weizen"},
		License: {"CC BY 4.0"},
		"f7":    {"1.21.4"},
		"f11":   {"120"},
	})
	if !strings.HasPrefix(got.Description, "Diese Farm erntet Weizen") || !strings.Contains(got.Description, "#farm #weizen") {
		t.Errorf("description %q lost the unrecognised text", got.Description)
	}
	checkMarks(t, text, got)
}

func TestEnglishReadme(t *testing.T) {
	text := `## Compact Iron Smelter

- **Made by**: Kos
- **Version**: 1.4
- **Throughput (/s)**: 15
- Keywords: smelting, iron

Lines of 24 furnaces. Requires Space Age: yes.

Released under the MIT License.
See https://example.org/smelter for more.
`
	got := Parse(text, factorio)
	check(t, got, map[string][]string{
		Title:   {"Compact Iron Smelter"},
		Author:  {"Kos"},
		Version: {"1.4"},
		Tags:    {"smelting", "iron"},
		License: {"MIT"},
		Source:  {"https://example.org/smelter"},
		"f2":    {"15"},
	})
	if want := "Lines of 24 furnaces. Requires Space Age: yes.\n\nReleased under the MIT License.\nSee https://example.org/smelter for more."; got.Description != want {
		t.Errorf("description = %q, want %q", got.Description, want)
	}
	checkMarks(t, text, got)
}

func TestUnknownTextGoesToTheDescription(t *testing.T) {
	cases := map[string]string{
		"one line":             "Just a short note about this build.",
		"no labels":            "Something cool I made last week.\nIt has many parts and took ages to finish, honestly more than I thought.",
		"unknown label":        "Farbe: blau\nGewicht: 3 kg",
		"german mit not a law": "Gebaut mit viel Liebe, mit Freunden und mit Geduld.",
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			got := Parse(text, nil)
			if got.Description == "" {
				t.Fatalf("description empty, want the text")
			}
			for _, word := range strings.Fields(text) {
				if !strings.Contains(got.Description+" "+got.Value(Title), word) {
					t.Errorf("%q got lost", word)
				}
			}
			if got.Value(License) != "" {
				t.Errorf("license %q found in %q", got.Value(License), text)
			}
		})
	}
	// A first line is only a title when more follows.
	if got := Parse("Just a short note", nil); got.Value(Title) != "" || got.Description != "Just a short note" {
		t.Errorf("single line: title %q, description %q", got.Value(Title), got.Description)
	}
}

func TestValuesThatDoNotFitStayInTheText(t *testing.T) {
	text := "Title: Rail yard\nThroughput: lots\nSpace Age required: maybe\nStage: endgame\nSource: on the forum"
	got := Parse(text, factorio)
	check(t, got, map[string][]string{Title: {"Rail yard"}})
	for _, line := range []string{"Throughput: lots", "Space Age required: maybe", "Stage: endgame", "Source: on the forum"} {
		if !strings.Contains(got.Description, line) {
			t.Errorf("description %q lost %q", got.Description, line)
		}
	}
}

func TestFieldLabelsWinOverBuiltIns(t *testing.T) {
	fields := []Field{{Key: "f5", Label: "Version", Kind: KindText}}
	got := Parse("Bridge\nVersion: 3.2", fields)
	check(t, got, map[string][]string{Title: {"Bridge"}, "f5": {"3.2"}})
}

func TestFirstValueWins(t *testing.T) {
	got := Parse("Author: Ana\nAutor: Ben\nTags: a\nTags: b, a", nil)
	check(t, got, map[string][]string{Author: {"Ana"}, Tags: {"a", "b"}})
	if got.Description != "Autor: Ben" {
		t.Errorf("description = %q, want the second author kept", got.Description)
	}
}

func TestDescriptionLabelKeepsItsText(t *testing.T) {
	got := Parse("Lamp post\nBeschreibung: Eine Laterne aus Zäunen.\nAutor: Kim", nil)
	check(t, got, map[string][]string{Title: {"Lamp post"}, Author: {"Kim"}})
	if got.Description != "Eine Laterne aus Zäunen." {
		t.Errorf("description = %q", got.Description)
	}
}

func TestNormalizeAndLimits(t *testing.T) {
	long := strings.Repeat("ä", MaxText) // two bytes each
	if n := Normalize(long); len(n) > MaxText || !strings.HasSuffix(n, "ä") {
		t.Errorf("cut at %d bytes, ends %q", len(n), n[len(n)-2:])
	}
	if got := Normalize("a\r\nb\rc\xff"); got != "a\nb\nc" {
		t.Errorf("Normalize = %q", got)
	}
	// Marks refer to the normalised text.
	text := "Title: X\r\nAuthor: Y"
	got := Parse(text, nil)
	n := Normalize(text)
	for _, m := range got.Marks {
		if v := n[m.Start:m.End]; v != got.Value(m.Target) {
			t.Errorf("mark %s = %q, want %q", m.Target, v, got.Value(m.Target))
		}
	}
	if got := Parse("", factorio); len(got.Values) != 0 || got.Description != "" || len(got.Marks) != 0 {
		t.Errorf("empty text gave %+v", got)
	}
}

func TestYesNoAndOptions(t *testing.T) {
	for raw, want := range map[string]string{"Yes": "yes", "ja": "yes", "✓": "yes", "Nein.": "no", "no": "no", "false": "no", "vielleicht": ""} {
		if got := yesNo(raw); got != want {
			t.Errorf("yesNo(%q) = %q, want %q", raw, got, want)
		}
	}
	options := []string{"Early game", "Mid game", "Late game"}
	for raw, want := range map[string]string{"mid game": "Mid game", "Late game.": "Late game", "it is late game stuff": "Late game", "middle": ""} {
		if got := optionIn(options, raw); got != want {
			t.Errorf("optionIn(%q) = %q, want %q", raw, got, want)
		}
	}
}

// BenchmarkLongText is the worst case a form can send: the longest text
// and many fields. Run with: go test -bench . ./internal/smartimport/
func BenchmarkLongText(b *testing.B) {
	var fields []Field
	for i := 0; i < 12; i++ {
		fields = append(fields, Field{Key: "f" + string(rune('a'+i)), Label: "Field number " + string(rune('a'+i)), Kind: KindNumber, Unit: "m"})
	}
	text := Normalize(strings.Repeat("Some line of text that says nothing much here, and more words.\n", 1100))
	for b.Loop() {
		Parse(text, fields)
	}
}
