package blueprint

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"errors"
	"os"
	"strings"
	"testing"
)

func testdata(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// pack encodes JSON the way the game does.
func pack(t *testing.T, json string) string {
	t.Helper()
	var buf bytes.Buffer
	w, _ := zlib.NewWriterLevel(&buf, zlib.BestCompression)
	if _, err := w.Write([]byte(json)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return "0" + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestStringsFromTheGame(t *testing.T) {
	for _, tc := range []struct {
		file string
		want Info
	}{
		{"labelled-belt-loop.txt", Info{Kind: KindBlueprint, Label: "Simple Belt Loop", Blueprints: 1, Entities: 8, GameVersion: "1.1.80"}},
		{"train-stop.txt", Info{Kind: KindBlueprint, Blueprints: 1, Entities: 18, GameVersion: "0.16.36"}},
		{"combinator.txt", Info{Kind: KindBlueprint, Blueprints: 1, Entities: 3, GameVersion: "0.16.36"}},
		{"single-entity.txt", Info{Kind: KindBlueprint, Blueprints: 1, Entities: 1, GameVersion: "0.17.79"}},
		// 4 blueprints (one in a book inside the book), 8+18+3+1 entities;
		// the deconstruction planner is not a blueprint.
		{"book.txt", Info{Kind: KindBook, Label: "Starter book", Blueprints: 4, Entities: 30, GameVersion: "1.1.80"}},
	} {
		t.Run(tc.file, func(t *testing.T) {
			pasted := testdata(t, tc.file)
			stored, info, err := Parse(pasted)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if info != tc.want {
				t.Errorf("info = %+v, want %+v", info, tc.want)
			}
			if stored != strings.TrimSpace(pasted) {
				t.Error("a valid string must be stored as it was pasted")
			}
		})
	}
}

func TestPastedWithLineBreaks(t *testing.T) {
	pasted := testdata(t, "labelled-belt-loop.txt")
	clean := strings.TrimSpace(pasted)
	wrapped := "  \n" + clean[:40] + "\r\n" + clean[40:100] + "\n\t" + clean[100:] + "\n\n"
	stored, info, err := Parse(wrapped)
	if err != nil {
		t.Fatal(err)
	}
	if stored != clean || info.Label != "Simple Belt Loop" {
		t.Errorf("stored %q, info %+v", stored, info)
	}
}

func TestFactorio2JSON(t *testing.T) {
	raw := testdata(t, "factorio-2.json")
	stored, info, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := Info{Kind: KindBlueprint, Label: "Belt loop 2.0", Blueprints: 1, Entities: 8, GameVersion: "2.0.28"}
	if info != want {
		t.Errorf("info = %+v, want %+v", info, want)
	}
	// What is stored is a string the game takes, and it reads back the same.
	if !strings.HasPrefix(stored, "0eN") {
		t.Errorf("JSON was not packed into a blueprint string: %.20q", stored)
	}
	again, info2, err := Parse(stored)
	if err != nil || again != stored || info2 != want {
		t.Errorf("packed string reads back as %+v, %v", info2, err)
	}
}

func TestPlanners(t *testing.T) {
	_, info, err := Parse(pack(t, `{"upgrade_planner":{"item":"upgrade-planner","label":"Belts up","version":562949955256320}}`))
	if err != nil {
		t.Fatal(err)
	}
	if info != (Info{Kind: KindUpgrade, Label: "Belts up", GameVersion: "2.0.28"}) {
		t.Errorf("info = %+v", info)
	}
	if KindUpgrade.Name() != "Upgrade planner" || KindBook.Name() != "Blueprint book" || KindBlueprint.Name() != "Blueprint" || KindDeconstruction.Name() != "Deconstruction planner" {
		t.Error("kind names")
	}
}

func TestBrokenStrings(t *testing.T) {
	good := strings.TrimSpace(testdata(t, "labelled-belt-loop.txt"))
	raw, _ := base64.StdEncoding.DecodeString(good[1:])
	flipped := append([]byte(nil), raw...)
	flipped[len(flipped)/2] ^= 0xff
	for _, tc := range []struct {
		name, pasted string
		want         error
	}{
		{"empty", "  \n ", ErrEmpty},
		{"not base64", "0eNqV!!not-base64", ErrNotBase64},
		{"no version byte", good[1:], ErrNotBase64},
		{"plain words", "hello world", ErrNotBase64},
		{"cut off", good[:len(good)/2+2], ErrIncomplete},
		{"cut off at a base64 boundary", "0" + base64.StdEncoding.EncodeToString(raw[:len(raw)/2]), ErrIncomplete},
		{"damaged data", "0" + base64.StdEncoding.EncodeToString(flipped), ErrNotCompressed},
		{"not zlib", "0" + base64.StdEncoding.EncodeToString([]byte("just some bytes here")), ErrNotCompressed},
		{"zlib but no JSON", pack(t, "this is not json"), ErrNotJSON},
		{"JSON of something else", pack(t, `{"name":"not a blueprint"}`), ErrNothingInside},
		{"JSON with wrong types", pack(t, `{"blueprint":{"label":5}}`), ErrNotJSON},
		{"broken JSON pasted", `{"blueprint":{"label":"x",`, ErrNotJSON},
		{"JSON list", pack(t, `[1,2,3]`), ErrNotJSON},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := Parse(tc.pasted)
			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
			var shown *Error
			if !errors.As(err, &shown) || shown.Error() == "" {
				t.Errorf("%v is not a message for people", err)
			}
		})
	}
	_, _, err := Parse("1" + good[1:])
	if err == nil || !strings.Contains(err.Error(), "format 1") {
		t.Errorf("unknown version byte: %v", err)
	}
}

func TestTooLarge(t *testing.T) {
	// The string itself.
	huge := "0" + strings.Repeat("A", MaxStringBytes)
	if _, _, err := Parse(huge); !errors.Is(err, ErrTooLarge) {
		t.Errorf("long string: %v", err)
	}
	// A small string that unpacks to more than the limit (zip bomb): a
	// valid blueprint with a label of MaxJSONBytes characters.
	var buf bytes.Buffer
	w, _ := zlib.NewWriterLevel(&buf, zlib.BestCompression)
	w.Write([]byte(`{"blueprint":{"label":"`))
	chunk := bytes.Repeat([]byte("a"), 1<<20)
	for i := 0; i <= MaxJSONBytes>>20; i++ {
		w.Write(chunk)
	}
	w.Write([]byte(`","entities":[]}}`))
	w.Close()
	bomb := "0" + base64.StdEncoding.EncodeToString(buf.Bytes())
	if len(bomb) > MaxStringBytes/10 {
		t.Fatalf("test string is %d bytes, not small", len(bomb))
	}
	if _, _, err := Parse(bomb); !errors.Is(err, ErrUnpackedTooLarge) {
		t.Errorf("zip bomb: %v", err)
	}
	// Just below the limit is fine.
	buf.Reset()
	w, _ = zlib.NewWriterLevel(&buf, zlib.BestCompression)
	head, tail := `{"blueprint":{"label":"`, `","entities":[]}}`
	w.Write([]byte(head))
	w.Write(bytes.Repeat([]byte("b"), MaxJSONBytes-len(head)-len(tail)))
	w.Write([]byte(tail))
	w.Close()
	_, info, err := Parse("0" + base64.StdEncoding.EncodeToString(buf.Bytes()))
	if err != nil {
		t.Fatalf("exactly at the limit: %v", err)
	}
	if n := len([]rune(info.Label)); n != labelMaxLen {
		t.Errorf("label shortened to %d runes, want %d", n, labelMaxLen)
	}
}

func TestLabelIsCleaned(t *testing.T) {
	_, info, err := Parse(pack(t, `{"blueprint":{"label":"  Iron\n\tsmelting \u0007 array ","entities":[{},{}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if info.Label != "Iron smelting array" || info.Entities != 2 || info.GameVersion != "" {
		t.Errorf("info = %+v", info)
	}
}
