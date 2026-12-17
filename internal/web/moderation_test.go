package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/reports"
)

// report files a report through the service.
func (s *shelf) report(who string, target reports.Target, reason reports.Reason, note string) {
	s.t.Helper()
	err := s.srv.reports.File(context.Background(), subjectOf(s.t, s.srv, who), target, reports.Input{Reason: string(reason), Note: note})
	if err != nil {
		s.t.Fatalf("%s reports %+v: %v", who, target, err)
	}
}

// comment posts a comment through the service and returns its number.
func (s *shelf) comment(who string, entryID int64, body string) int64 {
	s.t.Helper()
	c, err := s.srv.comments.Post(context.Background(), subjectOf(s.t, s.srv, who), entryID, body)
	if err != nil {
		s.t.Fatalf("%s comments: %v", who, err)
	}
	return c.ID
}

// reportsStored lists the reports as "kind:reason:status:resolution".
func (s *shelf) reportsStored() string {
	return s.column(`SELECT kind || ':' || reason || ':' || status || ':' || COALESCE(resolution, '-') FROM reports ORDER BY id`)
}

// caseOf cuts the case of an entry or a comment out of the queue.
func caseOf(page, anchor string) string {
	start := strings.Index(page, `<section class="panel case" id="`+anchor+`"`)
	if start < 0 {
		return ""
	}
	return page[start : start+strings.Index(page[start:], "</section>")]
}

// queueCount is the number beside "Moderation queue" in the account
// menu: -1 without the link, 0 when nothing waits.
func queueCount(page string) int {
	link := regexp.MustCompile(`(?s)<a class="menu-item" href="/moderation">(.*?)</a>`).FindStringSubmatch(page)
	if link == nil {
		return -1
	}
	m := regexp.MustCompile(`<span class="menu-count num">\s*(\d+)`).FindStringSubmatch(link[1])
	if m == nil {
		return 0
	}
	n := 0
	for _, digit := range m[1] {
		n = n*10 + int(digit-'0')
	}
	return n
}

func commentReportURL(entryID, commentID int64) string {
	return entryURL(entryID, "comments/"+num(commentID)+"/report")
}

func TestReportLinksAreForMembersAboutOthersContent(t *testing.T) {
	s := newShelf(t)
	said := s.comment("vera", s.open, "Works well.")
	entryLink, commentLink := `href="`+entryURL(s.open, "report")+`"`, `href="`+commentReportURL(s.open, said)+`"`
	for name, want := range map[string][2]bool{
		"":     {false, false}, // no account, nothing to report with
		"vera": {true, false},  // her own comment
		"olga": {true, true},
		"ulli": {false, true}, // his own entry
		"mona": {true, true},
	} {
		page := s.page(name, entryURL(s.open, ""))
		if got := [2]bool{strings.Contains(page, entryLink), strings.Contains(page, commentLink)}; got != want {
			t.Errorf("%q: report links for entry and comment = %v, want %v", name, got, want)
		}
	}
	// A draft is seen by its owner and moderators only: nothing to report.
	if page := s.page("mona", entryURL(s.sketch, "")); strings.Contains(page, entryURL(s.sketch, "report")) {
		t.Error("a draft offers to be reported")
	}
}

func TestReportingAnEntry(t *testing.T) {
	s := newShelf(t)
	target := entryURL(s.open, "report")

	page := s.page("vera", target)
	form := tagWith(page, `action="`+target+`"`)
	if form["method"] != "post" || form["hx-disabled-elt"] != ".actions .btn" {
		t.Errorf("report form = %v", form)
	}
	for _, option := range reports.ReasonsFor(reports.KindEntry) {
		if !strings.Contains(page, `<input type="radio" name="reason" value="`+string(option.Reason)+`" required>`) || !strings.Contains(page, option.Label) {
			t.Errorf("the form lacks the reason %q", option.Reason)
		}
	}
	if !strings.Contains(page, "Entry by ulli") || !strings.Contains(page, `<span class="report-about-text">Iron Farm</span>`) || !strings.Contains(page, `href="`+entryURL(s.open, "")+`">Cancel</a>`) {
		t.Error("the form should name the entry and lead back to it")
	}

	// What is missing is said beside its field; what was typed stays.
	rec := s.as("vera").post(target, url.Values{"note": {"Looks <b>odd</b>."}})
	body := rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(body, `<span class="field-error" id="reason-error">Choose what is wrong.</span>`) || !strings.Contains(body, "Looks &lt;b&gt;odd&lt;/b&gt;.</textarea>") {
		t.Errorf("without a reason = %d", rec.Code)
	}
	rec = s.as("vera").post(target, url.Values{"reason": {"other"}})
	body = rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(body, `id="f-note-error">Say in a few words what is wrong.</span>`) || !strings.Contains(body, `value="other" checked required>`) {
		t.Errorf("something else without a word = %d", rec.Code)
	}
	if got := s.reportsStored(); got != "" {
		t.Fatalf("stored after refused forms: %q", got)
	}

	rec = s.as("vera").post(target, url.Values{"reason": {"harmful"}, "note": {"The jar is not what it says."}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != entryURL(s.open, "") {
		t.Fatalf("reporting = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	if got := toastOf(s.follow("vera", rec)); got != "Report sent. The moderators will take a look." {
		t.Errorf("message = %q", got)
	}
	// Twice is once: the second attempt is told so, kindly.
	rec = s.as("vera").post(target, url.Values{"reason": {"spam"}})
	if got := toastOf(s.follow("vera", rec)); got != "You have already reported this. The moderators will take a look." {
		t.Errorf("message of the second report = %q", got)
	}
	if got := s.reportsStored(); got != "entry:harmful:open:-" {
		t.Errorf("stored = %q", got)
	}

	// Not for everybody and everything.
	for name, c := range map[string]struct {
		who    string
		entry  int64
		status int
	}{
		"a visitor":                       {"", s.open, http.StatusUnauthorized},
		"the owner":                       {"ulli", s.open, http.StatusForbidden},
		"a member, entry they cannot see": {"vera", s.secret, http.StatusNotFound},
		"a member, no such entry":         {"vera", 9999, http.StatusNotFound},
	} {
		if rec := s.as(c.who).post(entryURL(c.entry, "report"), url.Values{"reason": {"spam"}}); rec.Code != c.status {
			t.Errorf("%s reports: %d, want %d", name, rec.Code, c.status)
		}
	}
	if rec := s.as("vera").get(entryURL(s.secret, "report")); rec.Code != http.StatusNotFound {
		t.Errorf("the form for an entry one cannot see = %d", rec.Code)
	}
	if got := s.reportsStored(); got != "entry:harmful:open:-" {
		t.Errorf("stored after refused attempts = %q", got)
	}
}

func TestReportingAComment(t *testing.T) {
	s := newShelf(t)
	said := s.comment("olga", s.open, "Buy **cheap** coins at example.test, now!")
	target := commentReportURL(s.open, said)

	page := s.page("vera", target)
	if !strings.Contains(page, "<h1>Report comment</h1>") || !strings.Contains(page, "Comment by olga") || !strings.Contains(page, "Buy **cheap** coins at example.test, now!") {
		t.Error("the form should quote the comment and name its author")
	}
	// Reasons about files are not offered for a comment, and not taken.
	if strings.Count(page, `name="reason"`) != 3 || strings.Contains(page, `value="harmful"`) {
		t.Errorf("the form offers %d reasons", strings.Count(page, `name="reason"`))
	}
	if rec := s.as("vera").post(target, url.Values{"reason": {"harmful"}}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("a reason about files for a comment = %d", rec.Code)
	}
	rec := s.as("vera").post(target, url.Values{"reason": {"spam"}})
	if rec.Code != http.StatusSeeOther || !strings.HasSuffix(rec.Header().Get("Location"), "#comment-"+num(said)) {
		t.Fatalf("reporting = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	if got := s.reportsStored(); got != "comment:spam:open:-" {
		t.Errorf("stored = %q", got)
	}
	// Its author is told no; a comment under another entry is not found.
	if rec := s.as("olga").get(target); rec.Code != http.StatusForbidden {
		t.Errorf("the author opens the form = %d", rec.Code)
	}
	if rec := s.as("vera").get(commentReportURL(s.gold, said)); rec.Code != http.StatusNotFound {
		t.Errorf("the comment under another entry = %d", rec.Code)
	}
}

func TestModerationQueueIsForModerators(t *testing.T) {
	s := newShelf(t)
	s.report("vera", reports.EntryTarget(s.open), reports.ReasonSpam, "")
	for name, want := range map[string]int{"": http.StatusSeeOther, "vera": http.StatusForbidden, "olga": http.StatusForbidden, "ulli": http.StatusForbidden} {
		for _, target := range []string{"/moderation", "/moderation?show=decided"} {
			if rec := s.as(name).get(target); rec.Code != want {
				t.Errorf("%q opens %s: %d, want %d", name, target, rec.Code, want)
			}
		}
		if name != "" && queueCount(s.page(name, "/favorites")) != -1 {
			t.Errorf("%q has the queue in the menu", name)
		}
	}
	form := url.Values{"kind": {"entry"}, "entry": {num(s.open)}, "comment": {"0"}, "action": {"delete"}}
	for name, want := range map[string]int{"": http.StatusUnauthorized, "vera": http.StatusForbidden, "ulli": http.StatusForbidden} {
		if rec := s.as(name).post("/moderation/resolve", form); rec.Code != want {
			t.Errorf("%q decides: %d, want %d", name, rec.Code, want)
		}
		if rec := s.as(name).post(entryURL(s.open, "hide"), url.Values{"on": {"1"}}); rec.Code != want {
			t.Errorf("%q hides: %d, want %d", name, rec.Code, want)
		}
	}
	if got := s.reportsStored(); got != "entry:spam:open:-" || s.page("vera", entryURL(s.open, "")) == "" {
		t.Errorf("after refused attempts: %q", got)
	}
	for _, name := range []string{"mona", adminName} {
		if got := queueCount(s.page(name, "/favorites")); got != 1 {
			t.Errorf("%q: the menu counts %d, want 1", name, got)
		}
	}
}

func TestWorkingTheQueue(t *testing.T) {
	s := newShelf(t)
	said := s.comment("olga", s.open, "Buy cheap coins at example.test!")
	fine := s.comment("vera", s.gold, "Works well.")
	s.report("vera", reports.EntryTarget(s.open), reports.ReasonHarmful, "Not what it <says>.\nSecond line.")
	s.report("olga", reports.EntryTarget(s.open), reports.ReasonBroken, "")
	s.report("vera", reports.CommentTarget(s.open, said), reports.ReasonSpam, "")
	s.report("ulli", reports.CommentTarget(s.gold, fine), reports.ReasonOther, "Disagree.")
	s.report("vera", reports.EntryTarget(s.gold), reports.ReasonCopyright, "")

	queue := s.page("mona", "/moderation")
	if queueCount(queue) != 4 || !strings.Contains(queue, `aria-current="page"`) {
		t.Errorf("the menu counts %d cases, want 4", queueCount(queue))
	}
	entryCase, commentCase := caseOf(queue, "case-entry-"+num(s.open)), caseOf(queue, "case-comment-"+num(said))
	for _, want := range []string{
		`<a href="` + entryURL(s.open, "") + `">Iron Farm</a>`, `<a href="/u/ulli">ulli</a>`, "2 reports",
		"Harmful or unsafe files", "Broken, wrong or misleading", `<a href="/u/vera">vera</a>`, `<a href="/u/olga">olga</a>`,
		`<p class="case-note">Not what it &lt;says&gt;.` + "\nSecond line.</p>",
		">Hide entry</button>", ">Dismiss reports</button>", ">Delete entry</button>",
		"Remove this entry with its files and comments for good?",
	} {
		if !strings.Contains(entryCase, want) {
			t.Errorf("the case of the entry lacks %q", want)
		}
	}
	for _, want := range []string{"“Buy cheap coins at example.test!”", `<a href="/u/olga">olga</a>`, "1 report", "Spam or advertising", ">Dismiss report</button>", ">Delete comment</button>", "Remove this comment for good?"} {
		if !strings.Contains(commentCase, want) {
			t.Errorf("the case of the comment lacks %q", want)
		}
	}
	// A comment is deleted or left alone; only entries are hidden.
	if strings.Contains(commentCase, "Hide") || strings.Count(entryCase, `action="/moderation/resolve"`) != 3 || strings.Count(commentCase, `action="/moderation/resolve"`) != 2 {
		t.Error("an entry has three decisions, a comment two")
	}
	// The longest waiting case comes first.
	if strings.Index(queue, "case-entry-"+num(s.open)) > strings.Index(queue, "case-comment-"+num(said)) {
		t.Error("the queue is not in the order the reports came in")
	}

	decide := func(who, kind string, entry, comment int64, action string) string {
		t.Helper()
		rec := s.as(who).post("/moderation/resolve", url.Values{"kind": {kind}, "entry": {num(entry)}, "comment": {num(comment)}, "action": {action}})
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/moderation" {
			t.Fatalf("%s decides %s on %s %d/%d: %d → %q", who, action, kind, entry, comment, rec.Code, rec.Header().Get("Location"))
		}
		return s.follow(who, rec)
	}

	// Dismiss: the comment stays.
	page := decide("mona", "comment", s.gold, fine, "dismiss")
	if toastOf(page) != "Reports dismissed. Nothing was changed." || caseOf(page, "case-comment-"+num(fine)) != "" || queueCount(page) != 3 {
		t.Errorf("after dismissing: message %q, %d cases", toastOf(page), queueCount(page))
	}
	if !strings.Contains(s.page("vera", entryURL(s.gold, "")), "Works well.") {
		t.Error("the comment of a dismissed report is gone")
	}
	// Delete: the comment is gone for good.
	page = decide(adminName, "comment", s.open, said, "delete")
	if toastOf(page) != "Deleted. The reports are closed." || strings.Contains(s.page("vera", entryURL(s.open, "")), "cheap coins") {
		t.Errorf("after deleting the comment: message %q", toastOf(page))
	}
	// Hide: out of sight for everybody but the owner and moderators.
	page = decide("mona", "entry", s.open, 0, "hide")
	if toastOf(page) != "Entry hidden. Its reports are closed." || queueCount(page) != 1 {
		t.Errorf("after hiding: message %q, %d cases", toastOf(page), queueCount(page))
	}
	for name, want := range map[string]int{"": http.StatusNotFound, "vera": http.StatusNotFound, "olga": http.StatusNotFound, "ulli": http.StatusOK, "mona": http.StatusOK} {
		if rec := s.as(name).get(entryURL(s.open, "")); rec.Code != want {
			t.Errorf("%q opens the hidden entry: %d, want %d", name, rec.Code, want)
		}
	}
	if home := s.page("vera", "/"); strings.Contains(home, "Iron Farm") {
		t.Error("the home page still shows the hidden entry")
	}
	// Somebody else decided in the meantime: nothing happens twice.
	page = decide(adminName, "entry", s.open, 0, "delete")
	if !strings.Contains(page, `<p class="notice-title">This was already decided, or the content is gone.</p>`) || s.as("ulli").get(entryURL(s.open, "")).Code != http.StatusOK {
		t.Error("a second decision should find nothing to do and leave the entry alone")
	}
	// Delete: the entry is gone for everybody.
	page = decide(adminName, "entry", s.gold, 0, "delete")
	if rec := s.as("olga").get(entryURL(s.gold, "")); rec.Code != http.StatusNotFound || queueCount(page) != 0 {
		t.Errorf("the deleted entry = %d, %d cases left", rec.Code, queueCount(page))
	}
	if !strings.Contains(page, "<h2>Nothing to review</h2>") {
		t.Error("an empty queue should say so")
	}
	if got := s.reportsStored(); got != "entry:harmful:resolved:hidden,entry:broken:resolved:hidden,comment:spam:resolved:deleted,comment:other:resolved:dismissed,entry:copyright:resolved:deleted" {
		t.Errorf("stored = %q", got)
	}

	// The record says what happened to each. (All of this was decided
	// within the same second, so the order says nothing here; the
	// service test sets the clock for it.)
	record := s.page("mona", "/moderation?show=decided")
	var outcomes []string
	for _, m := range regexp.MustCompile(`<p class="record-title">\s*<(?:a[^>]*|span)>([^<]*)</(?:a|span)>(?s:.*?)<span class="badge[^"]*">([^<]*)</span>`).FindAllStringSubmatch(record, -1) {
		outcomes = append(outcomes, m[1]+"="+m[2])
	}
	sort.Strings(outcomes)
	want := "Buy cheap coins at example.test!=Deleted,Gold Farm=Deleted,Iron Farm=Hidden,Iron Farm=Hidden,Works well.=Dismissed"
	if got := strings.Join(outcomes, ","); got != want {
		t.Errorf("record = %q\n   want %q", got, want)
	}
	if !strings.Contains(record, `<a href="`+entryURL(s.open, "")+`">Iron Farm</a>`) || strings.Contains(record, `href="`+entryURL(s.gold, "")+`"`) {
		t.Error("the record should link what still exists, and only that")
	}

	// A decision that does not exist.
	hm := s.comment("olga", s.link, "Hm.")
	s.report("vera", reports.CommentTarget(s.link, hm), reports.ReasonSpam, "")
	for _, action := range []string{"hide", "", "applaud"} {
		rec := s.as("mona").post("/moderation/resolve", url.Values{"kind": {"comment"}, "entry": {num(s.link)}, "comment": {num(hm)}, "action": {action}})
		if rec.Code != http.StatusBadRequest {
			t.Errorf("the decision %q on a comment = %d", action, rec.Code)
		}
	}
	if !strings.Contains(s.page("vera", entryURL(s.link, "")), "Hm.") || !strings.HasSuffix(s.reportsStored(), ",comment:spam:open:-") {
		t.Error("a decision that does not exist changed something")
	}
}

func TestHidingAnEntryFromItsPage(t *testing.T) {
	s := newShelf(t)
	target := entryURL(s.open, "hide")
	s.as("mona").post(entryURL(s.open, "verify"), url.Values{"on": {"1"}})
	s.as(adminName).post(entryURL(s.open, "pin"), url.Values{"on": {"1"}})
	s.report("vera", reports.EntryTarget(s.open), reports.ReasonHarmful, "")

	page := s.page("mona", entryURL(s.open, ""))
	if form := switchOf(page, target); form["method"] != "post" || !strings.Contains(downloadBoxOf(page), "Hide entry") || strings.Contains(page, "Hidden by a moderator") {
		t.Errorf("hide switch = %v", form)
	}
	rec := s.as("mona").post(target, url.Values{"on": {"1"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != entryURL(s.open, "") {
		t.Fatalf("hiding = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	page = s.follow("mona", rec)
	if toastOf(page) != "Entry hidden. Only its owner and the moderators can see it." {
		t.Errorf("message = %q", toastOf(page))
	}
	box := downloadBoxOf(page)
	if !strings.Contains(page, `<p class="notice-title">Hidden by a moderator</p><p>Only its owner and the moderators can see this entry.</p>`) ||
		!strings.Contains(box, `<span class="badge badge-warning">Hidden</span>`) || !strings.Contains(box, "Restore entry") {
		t.Error("a hidden entry should say so and offer to restore it")
	}
	// Nothing puts a hidden entry forward: the marks are gone, their
	// switches too. The report on it is closed like in the queue.
	admin := s.page(adminName, entryURL(s.open, ""))
	if strings.Contains(downloadBoxOf(admin), verifiedBadge) || strings.Contains(downloadBoxOf(admin), pinnedBadge) || strings.Count(admin, `class="switch-form"`) != 1 {
		t.Error("a hidden entry should have lost its marks and offer the restore switch alone")
	}
	if got := s.reportsStored(); got != "entry:harmful:resolved:hidden" || queueCount(admin) != 0 {
		t.Errorf("stored = %q, %d cases", got, queueCount(admin))
	}
	if heroOf(s.page("vera", "/")) != "" {
		t.Error("the home page still leads with the hidden entry")
	}

	// The owner is told what happened and what they can still do; the
	// library marks the entry.
	own := s.page("ulli", entryURL(s.open, ""))
	if !strings.Contains(own, "Only you and the moderators can see this entry.") || strings.Contains(own, "Restore entry") || !strings.Contains(own, "Edit entry") {
		t.Error("the owner of a hidden entry should be told, keep the edit button and get no restore switch")
	}
	if library := s.page("ulli", "/library"); strings.Count(library, `<span class="badge badge-warning">Hidden</span>`) != 1 {
		t.Error("the library should mark the hidden entry")
	}
	if rec := s.as("ulli").post(target, url.Values{"on": {"0"}}); rec.Code != http.StatusForbidden {
		t.Errorf("the owner restores = %d", rec.Code)
	}
	for _, name := range []string{"", "vera"} {
		if rec := s.as(name).get(entryURL(s.open, "")); rec.Code != http.StatusNotFound {
			t.Errorf("%q opens the hidden entry = %d", name, rec.Code)
		}
	}

	rec = s.as(adminName).post(target, url.Values{"on": {"0"}})
	page = s.follow(adminName, rec)
	if toastOf(page) != "Entry restored." || strings.Contains(page, "Hidden by a moderator") || !strings.Contains(downloadBoxOf(page), "Hide entry") {
		t.Errorf("after restoring: message %q", toastOf(page))
	}
	if rec := s.as("vera").get(entryURL(s.open, "")); rec.Code != http.StatusOK {
		t.Errorf("a viewer opens the restored entry = %d", rec.Code)
	}
	// A draft has no switch; an entry that does not exist is not found.
	if page := s.page("mona", entryURL(s.sketch, "")); strings.Contains(page, "hide-button") {
		t.Error("a draft offers to be hidden")
	}
	if rec := s.as("mona").post(entryURL(9999, "hide"), url.Values{"on": {"1"}}); rec.Code != http.StatusNotFound {
		t.Errorf("hiding an entry that does not exist = %d", rec.Code)
	}
}
