package web

import (
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/store"
)

const verifiedBadge = `<span class="badge badge-verified">`

// verified lists the entries that carry the mark, by number.
func (s *shelf) verified() string {
	return s.column(`SELECT id FROM entries WHERE verified_at IS NOT NULL ORDER BY id`)
}

// downloadBoxOf cuts the box with title, badges and buttons out of an
// entry page.
func downloadBoxOf(page string) string {
	start := strings.Index(page, `<section class="panel download-box">`)
	if start < 0 {
		return ""
	}
	return page[start : start+strings.Index(page[start:], "</section>")]
}

// factOf reads a line of the details of an entry; "" when it has none
// of that name.
func factOf(page, label string) string {
	m := regexp.MustCompile(`<dt>` + regexp.QuoteMeta(label) + `</dt><dd>([^<]*)</dd>`).FindStringSubmatch(page)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}

// rowOf cuts the row of an entry out of a list of rows.
func rowOf(page string, id int64) string {
	start := strings.Index(page, `<a class="row-link" href="`+entryURL(id, "")+`">`)
	if start < 0 {
		return ""
	}
	return page[start : start+strings.Index(page[start:], "</li>")]
}

func TestOnlyModeratorsVerify(t *testing.T) {
	s := newShelf(t)
	target := entryURL(s.open, "verify")

	// Nobody below a moderator is offered the switch, and the address
	// behind it turns them away: also the owner of the entry.
	for name, want := range map[string]int{"": http.StatusUnauthorized, "vera": http.StatusForbidden, "olga": http.StatusForbidden, "ulli": http.StatusForbidden} {
		if page := s.page(name, entryURL(s.open, "")); strings.Contains(page, target) || strings.Contains(page, "Mark as verified") {
			t.Errorf("%q is offered to verify", name)
		}
		for _, on := range []string{"1", "0"} {
			if rec := s.as(name).post(target, url.Values{"on": {on}}); rec.Code != want {
				t.Errorf("%q sets the mark to %s: status %d, want %d", name, on, rec.Code, want)
			}
		}
	}
	if got := s.verified(); got != "" {
		t.Fatalf("verified after refused attempts: %q", got)
	}

	for _, name := range []string{"mona", adminName} {
		form := tagWith(s.page(name, entryURL(s.open, "")), `class="verify-form"`)
		if form["method"] != "post" || form["action"] != target || form["hx-sync"] != "this:drop" {
			t.Errorf("%q: verify form = %v", name, form)
		}
	}

	// A draft has no switch, and the address refuses it with a reason.
	if page := s.page("mona", entryURL(s.sketch, "")); strings.Contains(page, "verify-form") {
		t.Error("a draft offers to be verified")
	}
	rec := s.as("mona").post(entryURL(s.sketch, "verify"), url.Values{"on": {"1"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != entryURL(s.sketch, "") {
		t.Fatalf("verifying a draft = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	if page := s.follow("mona", rec); !strings.Contains(page, `<p class="notice-title">Only published entries can be verified.</p>`) {
		t.Error("verifying a draft should say why it does not work")
	}
	if rec := s.as("mona").post(entryURL(9999, "verify"), url.Values{"on": {"1"}}); rec.Code != http.StatusNotFound {
		t.Errorf("verifying an entry that does not exist = %d", rec.Code)
	}
	if got := s.verified(); got != "" {
		t.Errorf("verified = %q, want none", got)
	}
}

func TestVerifiedMarkOnTheEntryPage(t *testing.T) {
	s := newShelf(t)
	target := entryURL(s.open, "verify")

	before := s.page("mona", entryURL(s.open, ""))
	if strings.Contains(downloadBoxOf(before), verifiedBadge) || factOf(before, "Verified by") != "" {
		t.Error("an entry nobody verified shows the mark")
	}
	if !strings.Contains(before, `<input type="hidden" name="on" value="1">`) || !strings.Contains(downloadBoxOf(before), "Mark as verified") {
		t.Error("an unverified entry should offer to mark it")
	}

	rec := s.as("mona").post(target, url.Values{"on": {"1"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != entryURL(s.open, "") {
		t.Fatalf("verifying = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	page := s.follow("mona", rec)
	if toastOf(page) != "Entry marked as verified." {
		t.Errorf("message = %q", toastOf(page))
	}
	box := downloadBoxOf(page)
	if !strings.Contains(box, verifiedBadge) || strings.Index(box, verifiedBadge) > strings.Index(box, "<h1>") {
		t.Error("the mark should stand above the title")
	}
	if !strings.Contains(box, "Remove verified mark") || !strings.Contains(box, `<input type="hidden" name="on" value="0">`) {
		t.Error("a verified entry should offer to take the mark away")
	}

	// Everybody sees the mark. Who set it is told with the role to
	// members only: visitors do not learn who runs the archive.
	for name, want := range map[string]string{"": "mona", "vera": "mona · Moderator", "ulli": "mona · Moderator", adminName: "mona · Moderator"} {
		body := s.page(name, entryURL(s.open, ""))
		if !strings.Contains(downloadBoxOf(body), verifiedBadge) {
			t.Errorf("%q does not see the mark", name)
		}
		if got := factOf(body, "Verified by"); got != want {
			t.Errorf("%q reads verified by %q, want %q", name, got, want)
		}
	}
	// The other entries stay as they were.
	if s.verified() != num(s.open) || strings.Contains(downloadBoxOf(s.page("vera", entryURL(s.gold, ""))), verifiedBadge) {
		t.Errorf("verified = %q, want only entry %d", s.verified(), s.open)
	}

	// Any moderator takes it away again.
	rec = s.as(adminName).post(target, url.Values{"on": {"0"}})
	page = s.follow(adminName, rec)
	if toastOf(page) != "Verified mark removed." || strings.Contains(downloadBoxOf(page), verifiedBadge) || factOf(page, "Verified by") != "" {
		t.Errorf("after removing: message %q, mark still shown = %v", toastOf(page), strings.Contains(downloadBoxOf(page), verifiedBadge))
	}
	if got := s.verified(); got != "" {
		t.Errorf("verified = %q after removing", got)
	}

	// A moderator verifies what only its owner sees otherwise; the badge
	// of the state stays beside it.
	s.as("mona").post(entryURL(s.secret, "verify"), url.Values{"on": {"1"}})
	box = downloadBoxOf(s.page("ulli", entryURL(s.secret, "")))
	if !strings.Contains(box, verifiedBadge) || !strings.Contains(box, `<span class="badge badge-dark">Private</span>`) {
		t.Error("a verified private entry should show both badges to its owner")
	}
}

func TestVerifiedMarkInListsAndSearch(t *testing.T) {
	s := newShelf(t)
	games, err := strconv.ParseInt(s.column(`SELECT id FROM categories WHERE name = 'Games'`), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	moon := addSearchable(t, s.srv, "ulli", games, "Moon Base", store.EntryPublic, true)
	sun := addSearchable(t, s.srv, "ulli", games, "Sun Base", store.EntryPublic, true)
	s.as("mona").post(entryURL(moon, "verify"), url.Values{"on": {"1"}})

	all := s.page("vera", "/search?q=moonstone")
	if !strings.Contains(rowOf(all, moon), verifiedBadge) || rowOf(all, sun) == "" || strings.Contains(rowOf(all, sun), verifiedBadge) {
		t.Errorf("search rows: verified %q, other %q", rowOf(all, moon), rowOf(all, sun))
	}
	if box := tagWith(all, `id="verified-only"`); box["type"] != "checkbox" || box["name"] != "verified" || box["value"] != "1" || strings.Contains(all, `value="1" checked`) {
		t.Errorf("verified-only box = %v", box)
	}
	if !strings.Contains(all, "2 entries for “moonstone”") {
		t.Error("the search should count both entries")
	}

	only := s.page("vera", "/search?q=moonstone&verified=1")
	if rowOf(only, moon) == "" || rowOf(only, sun) != "" || !strings.Contains(only, "1 verified entry for “moonstone”") {
		t.Errorf("verified only: verified row %v, other row %v", rowOf(only, moon) != "", rowOf(only, sun) != "")
	}
	if !strings.Contains(only, `name="verified" value="1" checked`) {
		t.Error("the box should stay ticked")
	}
	// The search field answers alone to HTMX, narrowed the same way.
	part := s.as("vera").get("/search?q=moonstone&verified=1", htmx...).Body.String()
	if rowOf(part, moon) == "" || rowOf(part, sun) != "" {
		t.Error("HTMX search ignores the box")
	}

	// Nothing verified fits: say that the box is why, and offer the way out.
	none := s.page("vera", "/search?q=sun&verified=1")
	if !strings.Contains(none, "No verified entries match “sun”") || !strings.Contains(none, "Only verified entries were searched.") {
		t.Error("an empty verified search should name the reason")
	}
	if !strings.Contains(none, `<a class="btn btn-secondary" href="/search?q=sun">Search all entries</a>`) {
		t.Error("an empty verified search should offer to search all entries")
	}

	// The owner sees the mark in their library, the category lists it.
	library := s.page("ulli", "/library")
	if strings.Count(library, verifiedBadge) != 1 {
		t.Errorf("library shows %d verified marks, want 1", strings.Count(library, verifiedBadge))
	}
	category := s.page("vera", "/c/games?verified=1")
	if !strings.Contains(category, "Moon Base") || strings.Contains(category, "Sun Base") || strings.Count(category, verifiedBadge) != 1 {
		t.Error("the category should list the verified entry alone, with its mark once")
	}
}
