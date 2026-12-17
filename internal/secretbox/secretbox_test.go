package secretbox

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

var secret = []byte(strings.Repeat("k", 40))

func mustBox(t *testing.T, key []byte, purpose string) *Box {
	t.Helper()
	box, err := New(key, purpose)
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func TestSealAndOpen(t *testing.T) {
	box := mustBox(t, secret, "sync-token")
	for _, plain := range []string{"", "ghp_abcdefghijklmnopqrstuvwxyz0123456789", strings.Repeat("ü", 300)} {
		sealed, err := box.Seal([]byte(plain), "entry:7")
		if err != nil {
			t.Fatal(err)
		}
		if plain != "" && bytes.Contains(sealed, []byte(plain)) {
			t.Errorf("the sealed value contains the secret")
		}
		got, err := box.Open(sealed, "entry:7")
		if err != nil || string(got) != plain {
			t.Errorf("opened %q (%v), want %q", got, err, plain)
		}
	}
}

func TestSealingTwiceGivesDifferentValues(t *testing.T) {
	box := mustBox(t, secret, "sync-token")
	a, _ := box.Seal([]byte("token"), "entry:7")
	b, _ := box.Seal([]byte("token"), "entry:7")
	if bytes.Equal(a, b) {
		t.Error("the same secret sealed twice looks the same")
	}
}

func TestOnlyTheSameKeyPurposeAndContextOpen(t *testing.T) {
	box := mustBox(t, secret, "sync-token")
	sealed, _ := box.Seal([]byte("token"), "entry:7")
	damaged := append([]byte{}, sealed...)
	damaged[len(damaged)-1] ^= 1
	futureVersion := append([]byte{}, sealed...)
	futureVersion[0] = 9
	cases := map[string]struct {
		box     *Box
		sealed  []byte
		context string
	}{
		"another secret key": {mustBox(t, []byte(strings.Repeat("x", 40)), "sync-token"), sealed, "entry:7"},
		"another purpose":    {mustBox(t, secret, "backup"), sealed, "entry:7"},
		"another context":    {box, sealed, "entry:8"},
		"damaged":            {box, damaged, "entry:7"},
		"cut short":          {box, sealed[:10], "entry:7"},
		"empty":              {box, nil, "entry:7"},
		"unknown version":    {box, futureVersion, "entry:7"},
	}
	for name, tc := range cases {
		if got, err := tc.box.Open(tc.sealed, tc.context); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: opened %q (%v), want ErrUnreadable", name, got, err)
		}
	}
}

func TestNewNeedsASecret(t *testing.T) {
	if _, err := New(nil, "sync-token"); err == nil {
		t.Error("a box without a secret key was made")
	}
}
