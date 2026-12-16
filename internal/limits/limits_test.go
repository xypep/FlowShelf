package limits

import (
	"reflect"
	"testing"
)

func TestParseBytes(t *testing.T) {
	for input, want := range map[string]int64{
		"0": 0, "17": 17, "500MB": 500 << 20, "500 mb": 500 << 20, "5 GiB": 5 << 30, "1.5 GB": 3 << 29,
		"2T": 2 << 40, " 64 KB ": 64 << 10, "10B": 10,
	} {
		got, err := ParseBytes(input)
		if err != nil || got != want {
			t.Errorf("ParseBytes(%q) = %d, %v; want %d", input, got, err, want)
		}
	}
	for _, input := range []string{"", "GB", "five", "5 XB", "-1", "1e3", "5 GB extra", "99999999 TB", "1.2.3 GB"} {
		if got, err := ParseBytes(input); err == nil {
			t.Errorf("ParseBytes(%q) = %d, want an error", input, got)
		}
	}
}

func TestFormatBytesCanBeTypedBackIn(t *testing.T) {
	for n, want := range map[int64]string{
		0: "0 B", 17: "17 B", 1023: "1023 B", 1024: "1 KB", 1536: "1.5 KB", 500 << 20: "500 MB",
		5 << 30: "5 GB", 3 << 29: "1.5 GB", 41000000: "39.1 MB", 150 << 30: "150 GB", 2 << 40: "2 TB",
	} {
		got := FormatBytes(n)
		if got != want {
			t.Errorf("FormatBytes(%d) = %q, want %q", n, got, want)
		}
		if back, err := ParseBytes(got); err != nil {
			t.Errorf("ParseBytes(FormatBytes(%d) = %q): %v", n, got, err)
		} else if n%1024 == 0 && back != n {
			t.Errorf("round trip of %d through %q gives %d", n, got, back)
		}
	}
}

func TestParseTypes(t *testing.T) {
	for input, want := range map[string]Types{
		"":                         nil,
		"  ,  ":                    nil,
		"zip":                      {"zip"},
		"zip, PNG,.pdf *.jpg":      {"zip", "png", "pdf", "jpg"},
		"tar.gz;7z\nmc-world":      {"tar.gz", "7z", "mc-world"},
		"zip zip ZIP .zip":         {"zip"},
		"schematic\tlitematic,nbt": {"schematic", "litematic", "nbt"},
	} {
		got, err := ParseTypes(input)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("ParseTypes(%q) = %v, %v; want %v", input, got, err, want)
		}
		// What is stored and shown reads back as the same list.
		if again, err := ParseTypes(got.String()); err != nil || !reflect.DeepEqual(again, got) {
			t.Errorf("ParseTypes(%q) = %v, %v; want %v", got.String(), again, err, got)
		}
	}
	for _, input := range []string{"image/png", "*", ".", "zip!", "a..b", ".tar.", "<b>", "ä", "abcdefghijklmnopq", "-zip", "zip-"} {
		if got, err := ParseTypes(input); err == nil {
			t.Errorf("ParseTypes(%q) = %v, want an error", input, got)
		}
	}
}

func TestParseTypesLimitsTheLength(t *testing.T) {
	input := ""
	for i := 0; i <= TypesMax; i++ {
		input += " t" + string(rune('a'+i%26)) + string(rune('a'+i/26))
	}
	if _, err := ParseTypes(input); err == nil {
		t.Errorf("%d endings were accepted", TypesMax+1)
	}
}

func TestTypesAllow(t *testing.T) {
	any := Types(nil)
	for _, name := range []string{"world.zip", "README", ".hidden", ""} {
		if !any.Allows(name) {
			t.Errorf("the empty list rejects %q", name)
		}
	}
	list := Types{"zip", "tar.gz", "png"}
	for name, want := range map[string]bool{
		"world.zip": true, "WORLD.ZIP": true, "photo.final.png": true, "backup.tar.gz": true,
		"backup.gz": false, "world.zip.exe": false, "zip": false, ".zip": false, "README": false,
		"worldzip": false, "world.zipx": false, "world.zip ": false, "": false,
	} {
		if got := list.Allows(name); got != want {
			t.Errorf("Allows(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestInputBytesReadsBackExactly(t *testing.T) {
	for n, want := range map[int64]string{
		500 << 20: "500 MB", 3 << 29: "1.5 GB", 5 << 30: "5 GB", 1471026298: "1471026298 B", 1: "1 B", 1025: "1025 B",
	} {
		got := InputBytes(n)
		if got != want {
			t.Errorf("InputBytes(%d) = %q, want %q", n, got, want)
		}
		if back, err := ParseBytes(got); err != nil || back != n {
			t.Errorf("ParseBytes(%q) = %d, %v; want %d", got, back, err, n)
		}
	}
}
