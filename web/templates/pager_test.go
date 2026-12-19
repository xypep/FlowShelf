package templates

import (
	"strconv"
	"strings"
	"testing"
)

func TestPagerLinks(t *testing.T) {
	steps := func(page, pages int) string {
		var out []string
		for _, link := range (Pager{Page: page, Pages: pages}).Links() {
			switch {
			case link.Gap:
				out = append(out, "…")
			case link.Current:
				out = append(out, "["+strconv.Itoa(link.Page)+"]")
			default:
				out = append(out, strconv.Itoa(link.Page))
			}
		}
		return strings.Join(out, " ")
	}
	for name, tc := range map[string]struct {
		page, pages int
		want        string
	}{
		"one page":            {1, 1, "[1]"},
		"few pages":           {2, 5, "1 [2] 3 4 5"},
		"seven fit":           {7, 7, "1 2 3 4 5 6 [7]"},
		"at the start":        {1, 20, "[1] 2 3 4 5 … 20"},
		"near the start":      {4, 20, "1 2 3 [4] 5 … 20"},
		"just past the start": {5, 20, "1 … 4 [5] 6 … 20"},
		"in the middle":       {10, 20, "1 … 9 [10] 11 … 20"},
		"just before the end": {16, 20, "1 … 15 [16] 17 … 20"},
		"near the end":        {17, 20, "1 … 16 [17] 18 19 20"},
		"at the end":          {20, 20, "1 … 16 17 18 19 [20]"},
		"eight pages":         {4, 8, "1 2 3 [4] 5 … 8"},
	} {
		got := steps(tc.page, tc.pages)
		if got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
		// Never more than seven steps, so the row fits a tablet.
		if n := len(strings.Fields(got)); n > 7 {
			t.Errorf("%s: %d steps", name, n)
		}
	}
}

func TestPagerURLKeepsTheQuery(t *testing.T) {
	for base, want := range map[string]string{
		"/library":            "/library?page=3",
		"/c/games?tag=farm":   "/c/games?tag=farm&page=3",
		"/search?q=iron+farm": "/search?q=iron+farm&page=3",
	} {
		pager := Pager{BaseURL: base}
		if got := string(pager.URL(3)); got != want {
			t.Errorf("page 3 of %s = %q, want %q", base, got, want)
		}
		if got := string(pager.URL(1)); got != base {
			t.Errorf("page 1 of %s = %q", base, got)
		}
	}
}
