package web

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/store"
)

// statsDay names the day that lies ago days back, as the statistics store it.
func statsDay(ago int) string {
	return time.Now().UTC().AddDate(0, 0, -ago).Format("2006-01-02")
}

// used books views and downloads of an entry on a day in the past. The
// days of a test keep clear of the edges of the periods, so a test that
// runs across midnight still sees them where it expects them.
func used(t *testing.T, srv *Server, entry int64, ago int, views, downloads int) {
	t.Helper()
	sqlExec(t, srv, `INSERT INTO entry_daily_stats (entry_id, day, views, downloads) VALUES (?, ?, ?, ?)`,
		entry, statsDay(ago), views, downloads)
}

// kept makes a member keep an entry as a favorite since a day in the past.
func kept(t *testing.T, srv *Server, username string, entry int64, ago int) {
	t.Helper()
	sqlExec(t, srv, `INSERT INTO favorites (user_id, entry_id, created_at) SELECT id, ?, ? FROM users WHERE username = ?`,
		entry, time.Now().UTC().AddDate(0, 0, -ago).Unix(), username)
}

// stored gives an entry a file of the given size.
func stored(t *testing.T, srv *Server, entry int64, name string, size int64) {
	t.Helper()
	hash := fmt.Sprintf("%064x", size)
	sqlExec(t, srv, `INSERT INTO blobs (hash, size, refs, created_at) VALUES (?, ?, 1, 1)`, hash, size)
	sqlExec(t, srv, `INSERT INTO entry_versions (entry_id, label, created_at)
		SELECT ?, 'v1', 1 WHERE NOT EXISTS (SELECT 1 FROM entry_versions WHERE entry_id = ?)`, entry, entry)
	sqlExec(t, srv, `INSERT INTO entry_files (entry_id, version_id, blob_hash, name, size, content_type, position, created_at)
		VALUES (?, (SELECT id FROM entry_versions WHERE entry_id = ? LIMIT 1), ?, ?, ?, 'application/zip', 0, 1)`,
		entry, entry, hash, name, size)
}

var statsTile = regexp.MustCompile(`<dt>([^<]+)</dt><dd class="num">([^<]*)</dd><dd class="stat-tile-note num">([^<]*)</dd>`)

// statsTiles reads the headline numbers: "Entries=3 (+2 in 14 days)".
func statsTiles(body string) []string {
	var tiles []string
	for _, m := range statsTile.FindAllStringSubmatch(body, -1) {
		tiles = append(tiles, m[1]+"="+m[2]+" ("+m[3]+")")
	}
	return tiles
}

func TestStatsIsForAdmins(t *testing.T) {
	for _, mode := range []config.AccessMode{config.AccessPrivate, config.AccessPublic} {
		srv := newTestServer(t, func(c *config.Config) { c.AccessMode = mode })
		cast(t, srv)
		rec := newClient(t, srv.Handler()).get("/stats")
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?next=%2Fstats" {
			t.Errorf("%s, visitor: status %d to %q, want the sign-in page", mode, rec.Code, rec.Header().Get("Location"))
		}
		for _, name := range []string{"vera", "ulli", "mona"} {
			rec := signedIn(t, srv, name).get("/stats")
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s, %s: status %d, want 403", mode, name, rec.Code)
			}
			if strings.Contains(rec.Body.String(), "stat-tile") {
				t.Errorf("%s, %s: refusal shows numbers", mode, name)
			}
		}
		if rec := adminClient(t, srv).get("/stats"); rec.Code != http.StatusOK {
			t.Errorf("%s, admin: status %d, want 200", mode, rec.Code)
		}
	}
}

func TestStatsOfAnEmptyInstance(t *testing.T) {
	srv := newTestServer(t)
	body := adminClient(t, srv).get("/stats").Body.String()
	want := []string{
		"Entries=0 (none new in 14 days)", "Views=0 (last 14 days)", "Downloads=0 (last 14 days)",
		"Favorites=0 (none new in 14 days)", "Storage=0 B (nothing stored yet)",
	}
	if got := statsTiles(body); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("tiles = %q, want %q", got, want)
	}
	for _, want := range []string{
		"<h1>Stats</h1>",
		"Nobody opened an entry in these 14 days.",
		"No entry has a file or a picture yet.",
		"Nothing was opened or downloaded in these 14 days.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	for _, not := range []string{"<svg class=\"chart-plot\"", "<table", "share-bar"} {
		if strings.Contains(body, not) {
			t.Errorf("empty page has %q", not)
		}
	}
}

func TestStatsNumbers(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	farms := addCategory(t, srv, games, "Farms", store.CategoryInherit)
	music := addCategory(t, srv, 0, "Music", store.CategoryInherit)
	iron := addEntry(t, srv, "ulli", farms, "Iron Farm", store.EntryPublic, true)
	synth := addEntry(t, srv, "olga", music, "Synthwave <Pack>", store.EntryPrivate, true)
	draft := addEntry(t, srv, "ulli", games, "Unfinished", store.EntryPrivate, false)
	// Published long ago: counts as an entry, not as a new one.
	sqlExec(t, srv, `UPDATE entries SET published_at = 1 WHERE id = ?`, iron)
	used(t, srv, iron, 2, 1200, 30)
	used(t, srv, iron, 4, 40, 2)
	used(t, srv, synth, 2, 34, 1)
	used(t, srv, synth, 10, 500, 100)
	used(t, srv, iron, 40, 9000, 900)
	kept(t, srv, "olga", iron, 2)
	kept(t, srv, "vera", iron, 4)
	kept(t, srv, "mona", iron, 40)
	kept(t, srv, "vera", synth, 10)
	stored(t, srv, iron, "farm.zip", 3<<20)
	stored(t, srv, synth, "music.zip", 1<<20)
	stored(t, srv, draft, "draft.zip", 4<<20)

	admin := adminClient(t, srv)
	body := admin.get("/stats").Body.String()
	want := []string{
		"Entries=2 (+1 in 14 days)", "Views=1,774 (last 14 days)", "Downloads=133 (last 14 days)",
		"Favorites=4 (+3 in 14 days)", "Storage=8 MB (in 3 files)",
	}
	if got := statsTiles(body); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("14 days: tiles = %q, want %q", got, want)
	}
	// One bar per day with views, each day with its value on the pointer.
	if got := strings.Count(body, `<path class="chart-bar"`); got != 3 {
		t.Errorf("chart has %d bars, want 3", got)
	}
	if got := strings.Count(body, `<g class="chart-day">`); got != 14 {
		t.Errorf("chart has %d days, want 14", got)
	}
	day := func(ago int) string { return time.Now().UTC().AddDate(0, 0, -ago).Format("Jan 2") }
	for _, want := range []string{
		`<title>` + day(2) + `: 1,234 views</title>`,
		`<title>` + day(4) + `: 40 views</title>`,
		`<title>` + day(3) + `: 0 views</title>`,
		`role="img" aria-label="Views per day from ` + day(13) + ` to ` + day(0) + `, between 0 and 1,234, most on ` + day(2) + `"`,
		// The same numbers as a table.
		`<td><time datetime="` + statsDay(2) + `">` + day(2) + `</time></td><td class="num">1,234</td><td class="num">31</td><td class="num">1</td>`,
		`<td><time datetime="` + statsDay(3) + `">` + day(3) + `</time></td><td class="num">0</td><td class="num">0</td><td class="num">0</td>`,
		// Storage by top-level category, largest first.
		`<span class="share-name">Games</span> <span class="share-size num">7 MB</span>`,
		`<span class="share-name">Music</span> <span class="share-size num">1 MB</span>`,
		`<rect class="share-fill" width="87.5%"`,
		`<rect class="share-fill" width="12.5%"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Index(body, ">Games</span>") > strings.Index(body, ">Music</span>") {
		t.Error("storage does not list the largest category first")
	}
	// Top entries: most viewed first, whatever their visibility; names are escaped.
	rows := regexp.MustCompile(`<a class="cell-title stats-entry" href="(/e/\d+)">([^<]*)</a></td><td data-label="Category">([^<]*)</td>`+
		`<td class="num" data-label="Views">([^<]*)</td><td class="num" data-label="Downloads">([^<]*)</td>`+
		`<td class="num" data-label="Favorites">([^<]*)</td>`).FindAllStringSubmatch(body, -1)
	var top []string
	for _, m := range rows {
		top = append(top, strings.Join(m[1:], " | "))
	}
	wantTop := []string{
		fmt.Sprintf("/e/%d | Iron Farm | Games / Farms | 1,240 | 32 | 2", iron),
		fmt.Sprintf("/e/%d | Synthwave &lt;Pack&gt; | Music | 534 | 101 | 1", synth),
	}
	if strings.Join(top, "\n") != strings.Join(wantTop, "\n") {
		t.Errorf("top entries = %q, want %q", top, wantTop)
	}
	// The page is drawn without inline styles: the CSP forbids them.
	if strings.Contains(body, `style="`) || strings.Contains(body, "<style") {
		t.Error("page uses inline styles")
	}

	week := admin.get("/stats?days=7").Body.String()
	want = []string{
		"Entries=2 (+1 in 7 days)", "Views=1,274 (last 7 days)", "Downloads=33 (last 7 days)",
		"Favorites=4 (+2 in 7 days)", "Storage=8 MB (in 3 files)",
	}
	if got := statsTiles(week); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("7 days: tiles = %q, want %q", got, want)
	}
	if got := strings.Count(week, `<g class="chart-day">`); got != 7 {
		t.Errorf("7 days: chart has %d days", got)
	}
	if !strings.Contains(week, `data-label="Views">34</td>`) || !strings.Contains(week, `data-label="Views">1,240</td>`) {
		t.Error("7 days: top entries do not count the week only")
	}
	quarter := admin.get("/stats?days=90").Body.String()
	if got := statsTiles(quarter); len(got) != 5 || got[1] != "Views=10,774 (last 90 days)" || got[3] != "Favorites=4 (+4 in 90 days)" {
		t.Errorf("90 days: tiles = %q", got)
	}
}

func TestStatsRanges(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	current := regexp.MustCompile(`<a class="segment" href="([^"]+)" aria-current="page">([^<]+)</a>`)
	for target, want := range map[string]string{
		"/stats":            "/stats 14 days",
		"/stats?days=7":     "/stats?days=7 7 days",
		"/stats?days=90":    "/stats?days=90 90 days",
		"/stats?days=30":    "/stats 14 days",
		"/stats?days=abc":   "/stats 14 days",
		"/stats?days=-7":    "/stats 14 days",
		"/stats?days=99999": "/stats 14 days",
	} {
		rec := admin.get(target)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status %d", target, rec.Code)
			continue
		}
		body := rec.Body.String()
		marked := current.FindAllStringSubmatch(body, -1)
		if len(marked) != 1 || marked[0][1]+" "+marked[0][2] != want {
			t.Errorf("%s: marked %q, want %q", target, marked, want)
		}
		for _, link := range []string{`href="/stats?days=7"`, `href="/stats"`, `href="/stats?days=90"`} {
			if !strings.Contains(body, `<a class="segment" `+link) {
				t.Errorf("%s: no segment with %s", target, link)
			}
		}
	}
}
