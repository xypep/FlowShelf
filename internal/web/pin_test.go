package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/store"
)

const pinnedBadge = `<span class="badge badge-pinned">`

// pins lists the pinned entries, latest pin first, by number.
func (s *shelf) pins() string {
	return s.column(`SELECT id FROM entries WHERE pinned_at IS NOT NULL ORDER BY pinned_at DESC, id DESC`)
}

// heroOf is the address the large card of the home page links to; ""
// when it has none.
func heroOf(page string) string {
	m := regexp.MustCompile(`<a class="card card-hero" href="([^"]*)"`).FindStringSubmatch(page)
	if m == nil {
		return ""
	}
	return m[1]
}

// switchOf finds the form of a switch by the address it posts to.
func switchOf(page, action string) map[string]string {
	return tagWith(page, `action="`+action+`"`)
}

func TestOnlyAdminsPinEntries(t *testing.T) {
	s := newShelf(t)
	target := entryURL(s.open, "pin")

	// Nobody below an admin is offered the switch, and the address behind
	// it turns them away: the owner and moderators too.
	for name, want := range map[string]int{"": http.StatusUnauthorized, "vera": http.StatusForbidden, "ulli": http.StatusForbidden, "mona": http.StatusForbidden} {
		if page := s.page(name, entryURL(s.open, "")); strings.Contains(page, target) || strings.Contains(page, "Pin to home page") {
			t.Errorf("%q is offered to pin", name)
		}
		for _, on := range []string{"1", "0"} {
			if rec := s.as(name).post(target, url.Values{"on": {on}}); rec.Code != want {
				t.Errorf("%q sets the pin to %s: status %d, want %d", name, on, rec.Code, want)
			}
		}
	}
	if got := s.pins(); got != "" {
		t.Fatalf("pinned after refused attempts: %q", got)
	}

	page := s.page(adminName, entryURL(s.open, ""))
	form, button := switchOf(page, target), tagWith(page, `id="pin-button"`)
	if form["method"] != "post" || form["class"] != "switch-form" || form["hx-sync"] != "this:drop" || button["type"] != "submit" {
		t.Errorf("pin switch: form %v, button %v", form, button)
	}
	// The other switches of staff stand beside it, each with its own address.
	if switchOf(page, entryURL(s.open, "verify")) == nil || switchOf(page, entryURL(s.open, "hide")) == nil || strings.Count(page, `class="switch-form"`) != 3 {
		t.Error("an admin should have all three switches on a public entry")
	}

	// What the home page cannot show has no switch, and the address
	// refuses it with a reason.
	for name, id := range map[string]int64{"a draft": s.sketch, "an unlisted entry": s.link, "a private entry": s.secret} {
		if page := s.page(adminName, entryURL(id, "")); strings.Contains(page, `id="pin-button"`) {
			t.Errorf("%s offers to be pinned", name)
		}
		rec := s.as(adminName).post(entryURL(id, "pin"), url.Values{"on": {"1"}})
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != entryURL(id, "") {
			t.Fatalf("pinning %s = %d → %q", name, rec.Code, rec.Header().Get("Location"))
		}
		if page := s.follow(adminName, rec); !strings.Contains(page, `<p class="notice-title">Only published, public entries can be pinned.</p>`) {
			t.Errorf("pinning %s should say why it does not work", name)
		}
	}
	if rec := s.as(adminName).post(entryURL(9999, "pin"), url.Values{"on": {"1"}}); rec.Code != http.StatusNotFound {
		t.Errorf("pinning an entry that does not exist = %d", rec.Code)
	}
	if got := s.pins(); got != "" {
		t.Errorf("pinned = %q, want none", got)
	}
}

func TestPinnedEntriesLeadTheHomePage(t *testing.T) {
	s := newShelf(t)
	if hero := heroOf(s.page("vera", "/")); hero != "" {
		t.Fatalf("large card without a pin: %q", hero)
	}

	rec := s.as(adminName).post(entryURL(s.open, "pin"), url.Values{"on": {"1"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != entryURL(s.open, "") {
		t.Fatalf("pinning = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	page := s.follow(adminName, rec)
	if toastOf(page) != "Entry pinned to the home page." {
		t.Errorf("message = %q", toastOf(page))
	}
	box := downloadBoxOf(page)
	if !strings.Contains(box, pinnedBadge) || !strings.Contains(box, "Unpin from home page") || strings.Contains(box, "Pin to home page") {
		t.Error("a pinned entry should show the badge and offer to take it down")
	}
	if form := box[strings.Index(box, `action="`+entryURL(s.open, "pin")+`"`):]; !strings.Contains(form[:strings.Index(form, "</form>")], `<input type="hidden" name="on" value="0">`) {
		t.Error("the switch of a pinned entry should take the pin down")
	}

	// Both marks stand above the title, the pin first.
	s.as("mona").post(entryURL(s.open, "verify"), url.Values{"on": {"1"}})
	for _, name := range []string{"", "vera", "ulli"} {
		box := downloadBoxOf(s.page(name, entryURL(s.open, "")))
		pin, mark, title := strings.Index(box, pinnedBadge), strings.Index(box, verifiedBadge), strings.Index(box, "<h1>")
		if pin < 0 || mark < pin || title < mark {
			t.Errorf("%q: badges at %d (pinned), %d (verified), title at %d", name, pin, mark, title)
		}
	}

	// The home page leads with it, for everybody.
	for _, name := range []string{"", "vera", "mona"} {
		if hero := heroOf(s.page(name, "/")); hero != entryURL(s.open, "") {
			t.Errorf("%q: large card links to %q", name, hero)
		}
	}
	// A later pin takes the lead; the earlier one follows as the first
	// card and keeps its badge.
	s.as(adminName).post(entryURL(s.gold, "pin"), url.Values{"on": {"1"}})
	sqlExec(t, s.srv, `UPDATE entries SET pinned_at = pinned_at + 60 WHERE id = ?`, s.gold)
	home := s.page("vera", "/")
	if heroOf(home) != entryURL(s.gold, "") || !strings.HasPrefix(cardTitles(home), "Gold Farm,Iron Farm") || strings.Count(home, pinnedBadge) != 2 {
		t.Errorf("two pins: large card %q, cards %q, %d badges", heroOf(home), cardTitles(home), strings.Count(home, pinnedBadge))
	}
	if got := s.pins(); got != num(s.gold)+","+num(s.open) {
		t.Errorf("pinned = %q", got)
	}
	// Pinning again changes nothing (a double click, a second tab).
	s.as(adminName).post(entryURL(s.open, "pin"), url.Values{"on": {"1"}})
	if got := s.pins(); got != num(s.gold)+","+num(s.open) {
		t.Errorf("pinned again: %q", got)
	}

	rec = s.as(adminName).post(entryURL(s.gold, "pin"), url.Values{"on": {"0"}})
	page = s.follow(adminName, rec)
	if toastOf(page) != "Entry unpinned from the home page." || strings.Contains(downloadBoxOf(page), pinnedBadge) || !strings.Contains(downloadBoxOf(page), "Pin to home page") {
		t.Errorf("after unpinning: message %q", toastOf(page))
	}
	if hero := heroOf(s.page("vera", "/")); hero != entryURL(s.open, "") {
		t.Errorf("after unpinning the later one: large card links to %q", hero)
	}

	// The owner hides the entry: the pin goes with it and stays away when
	// the entry is public again.
	in := entries.Input{Title: "Iron Farm", Visibility: store.EntryUnlisted, Publish: true, Form: url.Values{}}
	if err := s.srv.db.QueryRow(`SELECT category_id FROM entries WHERE id = ?`, s.open).Scan(&in.CategoryID); err != nil {
		t.Fatal(err)
	}
	if err := s.srv.entries.Update(context.Background(), subjectOf(t, s.srv, "ulli"), s.open, in); err != nil {
		t.Fatal(err)
	}
	if page := s.page(adminName, entryURL(s.open, "")); strings.Contains(downloadBoxOf(page), pinnedBadge) || strings.Contains(page, `id="pin-button"`) {
		t.Error("an unlisted entry should have neither the badge nor the switch")
	}
	// A pin that is there against the rules (an older database) can
	// still be taken down.
	sqlExec(t, s.srv, `UPDATE entries SET pinned_at = 7 WHERE id = ?`, s.open)
	if page := s.page(adminName, entryURL(s.open, "")); !strings.Contains(downloadBoxOf(page), "Unpin from home page") {
		t.Error("a pinned entry should always offer to take the pin down")
	}
	if rec := s.as(adminName).post(entryURL(s.open, "pin"), url.Values{"on": {"0"}}); rec.Code != http.StatusSeeOther || s.pins() != "" {
		t.Errorf("unpinning an unlisted entry = %d, pinned %q", rec.Code, s.pins())
	}
	in.Visibility = store.EntryPublic
	if err := s.srv.entries.Update(context.Background(), subjectOf(t, s.srv, "ulli"), s.open, in); err != nil {
		t.Fatal(err)
	}
	if hero := heroOf(s.page("vera", "/")); hero != "" || s.pins() != "" {
		t.Errorf("public again: large card %q, pinned %q", hero, s.pins())
	}
}
