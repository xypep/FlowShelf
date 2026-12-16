package templates

import "testing"

func TestSearchViewWording(t *testing.T) {
	cases := []struct {
		view                SearchView
		url, heading, empty string
	}{
		{SearchView{}, "/search", "0 entries for “”", "No entries match “”"},
		{SearchView{Query: "iron farm", Pager: Pager{Total: 1}}, "/search?q=iron+farm", "1 entry for “iron farm”", "No entries match “iron farm”"},
		{SearchView{Query: "a&b", Verified: true, Pager: Pager{Total: 1}}, "/search?q=a%26b&verified=1", "1 verified entry for “a&b”", "No verified entries match “a&b”"},
		{SearchView{Query: "iron", Verified: true, Pager: Pager{Total: 12}}, "/search?q=iron&verified=1", "12 verified entries for “iron”", "No verified entries match “iron”"},
		{SearchView{Verified: true}, "/search?verified=1", "0 verified entries for “”", "No verified entries match “”"},
	}
	for _, c := range cases {
		if got := c.view.URL(); got != c.url {
			t.Errorf("URL of %+v = %q, want %q", c.view, got, c.url)
		}
		if got := c.view.Heading(); got != c.heading {
			t.Errorf("heading of %+v = %q, want %q", c.view, got, c.heading)
		}
		if got := c.view.EmptyHeading(); got != c.empty {
			t.Errorf("empty heading of %+v = %q, want %q", c.view, got, c.empty)
		}
	}
	if SearchURL("iron farm") != "/search?q=iron+farm" || SearchURL("") != "/search" {
		t.Errorf("SearchURL = %q, %q", SearchURL("iron farm"), SearchURL(""))
	}
}
