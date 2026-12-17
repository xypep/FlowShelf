package web

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/web/templates"
)

// statsOf reads the figures of the download box: "Views=2,Downloads=0,Created=…".
func statsOf(page string) map[string]string {
	stats := map[string]string{}
	for _, m := range regexp.MustCompile(`<dt>([^<]+)</dt><dd class="num"[^>]*>([^<]*)</dd>`).FindAllStringSubmatch(page, -1) {
		stats[m[1]] = m[2]
	}
	return stats
}

// similarTitles lists the entries beside the description in their order.
func similarTitles(page string) string {
	var titles []string
	for _, m := range regexp.MustCompile(`<span class="similar-title">([^<]*)</span>`).FindAllStringSubmatch(page, -1) {
		titles = append(titles, m[1])
	}
	return strings.Join(titles, ",")
}

// primaryButtons lists the large buttons of the entry itself (the navbar
// has its own "New entry").
func primaryButtons(page string) []string {
	start := strings.Index(page, `<article class="entry`)
	if start < 0 {
		return nil
	}
	return regexp.MustCompile(`<a class="btn btn-primary[^>]*>`).FindAllString(page[start:], -1)
}

// entryArticle cuts the entry itself out of its page; the navbar around it
// links to pages (Favorites, Collections) the entry must not pretend to have
// buttons for.
func entryArticle(page string) string {
	start, end := strings.Index(page, `<article class="entry`), strings.Index(page, "</article>")
	if start < 0 || end < start {
		return ""
	}
	return page[start:end]
}

// The download box: title, uploader, figures, one large button for the
// file of the current version, owner actions only for the owner.
func TestEntryPageDownloadBox(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	owner := signedIn(t, srv, "ulli")
	f := entryWithFile(t, owner, srv, games, "Iron farm", "public", "publish", true, "farm.txt", "version one")

	page := owner.get(entryURL(f.entry, "")).Body.String()
	for _, want := range []string{
		"<h1>Iron farm</h1>", `<span class="byline-name">ulli</span>`, ">Updated just now</time>",
		`<span class="version-name">v1</span>`, `Versions <span class="count">1</span>`,
		"farm.txt · 11 B", `id="comments"`, `Comments <span class="count" id="comment-count">0</span>`, "No comments yet.",
		`href="` + entryURL(f.entry, "edit") + `">Edit entry</a>`, `href="` + versionURL(f.entry, "/new") + `">Add version</a>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("entry page lacks %q", want)
		}
	}
	stats := statsOf(page)
	if len(stats) != 4 || stats["Views"] != "0" || stats["Downloads"] != "0" || stats["Favorites"] != "0" || stats["Created"] == "" {
		t.Errorf("figures = %v, want views, downloads, favorites and the day it was created", stats)
	}
	// One primary action: the file of the current version.
	buttons := primaryButtons(page)
	if len(buttons) != 1 || attrs(buttons[0])["href"] != fileURL(f.entry, versionsOf(t, srv, f.entry)[0].Files[0]) {
		t.Fatalf("primary buttons = %v", buttons)
	}
	if !strings.Contains(buttons[0], " download") || !strings.Contains(buttons[0], `hx-boost="false"`) || !strings.Contains(page, "Download v1") {
		t.Errorf("download button = %s", buttons[0])
	}
	// Beside it: the export in the native format, as an icon with its name.
	if export := tagWith(page, `href="`+templates.EntryExportURL(f.entry)+`"`); export["aria-label"] != "Export as ZIP" ||
		!strings.Contains(export["class"], "btn-icon") || export["hx-boost"] != "false" {
		t.Errorf("export button = %v", export)
	}
	// Nothing is offered that does not exist yet.
	for _, bad := range []string{"Synced from", "Similar entries", `id="gallery"`} {
		if strings.Contains(entryArticle(page), bad) {
			t.Errorf("entry page shows %q", bad)
		}
	}
	if !strings.Contains(page, `class="entry entry-plain"`) {
		t.Error("an entry without pictures should start with its description")
	}

	// Everyone else gets the same box without the owner actions; staff may edit.
	visitor := newClient(t, srv.Handler())
	for name, c := range map[string]*client{"visitor": visitor, "viewer": signedIn(t, srv, "vera"), "other uploader": signedIn(t, srv, "olga")} {
		rec := c.get(entryURL(f.entry, ""))
		body := rec.Body.String()
		if rec.Code != http.StatusOK || !strings.Contains(body, "<h1>Iron farm</h1>") || len(primaryButtons(body)) != 1 {
			t.Errorf("%s: %d, title or download missing", name, rec.Code)
		}
		if strings.Contains(body, "Edit entry") || strings.Contains(body, "Add version") {
			t.Errorf("%s is offered owner actions", name)
		}
		// Keeping an entry takes an account; the number of favourites is for everybody.
		article := entryArticle(body)
		keeps := strings.Contains(article, `id="favorite"`) && strings.Contains(article, "Add to collection")
		if keeps != (name != "visitor") || statsOf(body)["Favorites"] != "0" {
			t.Errorf("%s: favourite and collection buttons offered = %v, figures %v", name, keeps, statsOf(body))
		}
	}
	if body := signedIn(t, srv, "mona").get(entryURL(f.entry, "")).Body.String(); !strings.Contains(body, "Edit entry") {
		t.Error("a moderator is not offered \"Edit entry\"")
	}

	// The figures follow what happens: four visits by others and a download.
	if rec := visitor.get(fileURL(f.entry, versionsOf(t, srv, f.entry)[0].Files[0])); rec.Code != http.StatusOK {
		t.Fatalf("download = %d", rec.Code)
	}
	stats = statsOf(visitor.get(entryURL(f.entry, "")).Body.String())
	if stats["Views"] != "4" || stats["Downloads"] != "1" {
		t.Errorf("figures after visits = %v, want 4 views and 1 download", stats)
	}
}

// Several files are fetched together with the large button as one ZIP
// (7.0c) and stay listed below, each with its own download. A version with
// one file gets that file behind the button.
func TestEntryPageVersions(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")

	form := entryForm(games, "Castle", "publish")
	form.Set("visibility", "public")
	form.Set("version", "v1.0")
	form.Set("keep_versions_offered", "1")
	form.Set("keep_versions", "1")
	form["upload"] = []string{finishedUpload(t, c, "castle.schem", "walls"), finishedUpload(t, c, "readme.txt", "read me")}
	if rec := c.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	id := lastEntryID(t, srv)

	reader := signedIn(t, srv, "vera")
	page := reader.get(entryURL(id, "")).Body.String()
	first := versionsOf(t, srv, id)[0]
	zipURL := templates.VersionZipURL(id, first.ID)
	if buttons := primaryButtons(page); len(buttons) != 1 || attrs(buttons[0])["href"] != zipURL ||
		!strings.Contains(page, "Download v1.0 (ZIP)") || !strings.Contains(page, `<p class="download-note num">2 files · 12 B</p>`) {
		t.Errorf("two files: large button = %v", buttons)
	}
	rec := reader.get(zipURL)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/zip" ||
		rec.Header().Get("Content-Disposition") != `attachment; filename=castle-v1.0.zip` {
		t.Fatalf("version zip = %d %v", rec.Code, rec.Header())
	}
	if got := zipContents(t, rec.Body.Bytes()); got != "castle.schem=walls readme.txt=read me" {
		t.Errorf("version zip holds %q", got)
	}
	if stats := statsOf(reader.get(entryURL(id, "")).Body.String()); stats["Downloads"] != "1" {
		t.Errorf("figures after the zip = %v, want one download", stats)
	}
	for _, file := range versionsOf(t, srv, id)[0].Files {
		if file.Downloads != 1 {
			t.Errorf("%s counted %d downloads, want 1", file.Name, file.Downloads)
		}
	}
	if !strings.Contains(page, `<details class="disclosure version-fold version-current" open>`) {
		t.Error("the current version with several files should start unfolded")
	}
	for _, file := range versionsOf(t, srv, id)[0].Files {
		if !strings.Contains(page, `href="`+fileURL(id, file)+`"`) {
			t.Errorf("no download for %s", file.Name)
		}
	}
	if !strings.Contains(page, "2 files") || !strings.Contains(page, ", current version") {
		t.Error("the version does not say what it holds or that it is the current one")
	}

	// A second version with a single file.
	add := url.Values{"version": {"v2.0"}, "changelog": {"One file is enough."}}
	add["upload"] = []string{finishedUpload(t, c, "castle-v2.schem", "walls and towers")}
	if rec := c.post(versionURL(id, ""), add); rec.Code != http.StatusSeeOther {
		t.Fatalf("add version = %d %s", rec.Code, rec.Body.String())
	}
	page = reader.get(entryURL(id, "")).Body.String()
	versions := versionsOf(t, srv, id)
	buttons := primaryButtons(page)
	if len(buttons) != 1 || attrs(buttons[0])["href"] != fileURL(id, versions[0].Files[0]) || !strings.Contains(page, "Download v2.0") {
		t.Fatalf("primary buttons = %v", buttons)
	}
	if got := versionNames(page); got != "v2.0*,v1.0" {
		t.Errorf("versions = %q", got)
	}
	if strings.Contains(page, "<details class=\"disclosure version-fold version-current\" open>") || strings.Contains(page, `version-fold" open`) {
		t.Error("versions behind the large button or older ones should start folded")
	}
	for _, want := range []string{`Versions <span class="count">2</span>`, "One file is enough.", "castle-v2.schem · 16 B"} {
		if !strings.Contains(page, want) {
			t.Errorf("entry page lacks %q", want)
		}
	}
	// Older versions stay downloadable from their row.
	for _, file := range versions[1].Files {
		if !strings.Contains(page, `href="`+fileURL(id, file)+`"`) {
			t.Errorf("no download for %s of the older version", file.Name)
		}
	}
}

// Visitors who have to sign in first get that as the one large button.
func TestEntryPageAsksVisitorsToSignIn(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")
	f := entryWithFile(t, c, srv, games, "Members only", "public", "publish", false, "farm.txt", "one")

	page := newClient(t, srv.Handler()).get(entryURL(f.entry, "")).Body.String()
	buttons := primaryButtons(page)
	if len(buttons) != 1 || attrs(buttons[0])["href"] != "/login?next="+url.QueryEscape(entryURL(f.entry, "")) {
		t.Fatalf("primary buttons = %v", buttons)
	}
	if !strings.Contains(page, "Sign in to download") || !strings.Contains(page, "farm.txt") || strings.Contains(page, "/files/") {
		t.Error("the visitor should see what there is, the way to sign in and no download address")
	}
	// A member downloads right away.
	if page := signedIn(t, srv, "vera").get(entryURL(f.entry, "")).Body.String(); strings.Contains(page, "Sign in to download") || !strings.Contains(page, "Download v1") {
		t.Error("a member is asked to sign in or gets no download")
	}
}

// Videos join the pictures in the strip; without pictures they stand on
// their own. Never a player, nothing fetched from YouTube.
func TestEntryPageGallery(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	fakeYouTube(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")

	// One picture and nothing else: no strip to pick from.
	single := entryWithPictures(t, c, srv, games, "One picture", "public", "publish", finishedPicture(t, c, "a.jpg", jpegPicture(t, 800, 500, 1)))
	srv.background.Wait()
	section := gallerySection(t, c.get(entryURL(single, "")).Body.String())
	if strings.Contains(section, "gallery-strip") || len(imgTag.FindAllString(section, -1)) != 1 {
		t.Error("a single picture needs no strip")
	}

	// A picture and a video: both in the strip, the video opens YouTube.
	form := entryForm(games, "Picture and video", "publish")
	form.Set("visibility", "public")
	form.Set("videos", "https://youtu.be/dQw4w9WgXcQ")
	form["image"] = []string{finishedPicture(t, c, "b.jpg", jpegPicture(t, 800, 500, 2))}
	if rec := c.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	srv.background.Wait()
	both := lastEntryID(t, srv)
	page := c.get(entryURL(both, "")).Body.String()
	section = gallerySection(t, page)
	strip := section[strings.Index(section, `<ul class="gallery-strip">`):]
	if len(thumbTag.FindAllString(strip, -1)) != 1 || !strings.Contains(strip, `<a class="video" href="https://www.youtube.com/watch?v=dQw4w9WgXcQ" target="_blank" rel="noopener noreferrer">`) {
		t.Errorf("strip = %s", strip)
	}
	if !strings.Contains(strip, "Watch video 1 on YouTube") || !strings.Contains(strip, "(opens in a new tab)") || !strings.Contains(strip, `<img src="/media/youtube/dQw4w9WgXcQ.jpg"`) {
		t.Error("the video in the strip lacks its name or its stored picture")
	}
	if strings.Contains(page, `class="entry entry-plain"`) {
		t.Error("an entry with pictures starts with them")
	}

	// Only a video: no large picture, the video on its own.
	form = entryForm(games, "Only a video", "publish")
	form.Set("visibility", "public")
	form.Set("videos", "https://youtu.be/dQw4w9WgXcQ")
	if rec := c.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create = %d", rec.Code)
	}
	srv.background.Wait()
	section = gallerySection(t, c.get(entryURL(lastEntryID(t, srv), "")).Body.String())
	if !strings.Contains(section, `<ul class="video-grid">`) || strings.Contains(section, "gallery-main") || strings.Contains(section, "gallery-strip") {
		t.Errorf("gallery of a video-only entry = %s", section)
	}
	for _, bad := range []string{"<iframe", "<video", "<embed", "youtube.com/embed", "ytimg.com", `src="https://`} {
		if strings.Contains(page, bad) || strings.Contains(section, bad) {
			t.Errorf("entry page contains %q", bad)
		}
	}
}

// Looking at the next picture is the same visit: it is not counted again
// and search engines are told it is the same page.
func TestEntryPagePicturesAreNotVisits(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")
	id := entryWithPictures(t, c, srv, games, "Castle", "public", "publish",
		finishedPicture(t, c, "a.jpg", jpegPicture(t, 800, 500, 1)), finishedPicture(t, c, "b.jpg", jpegPicture(t, 800, 500, 2)))
	srv.background.Wait()

	visitor := newClient(t, srv.Handler())
	plain := visitor.get(entryURL(id, ""))
	if plain.Code != http.StatusOK || plain.Header().Get("X-Robots-Tag") != "" {
		t.Fatalf("plain page = %d, robots %q", plain.Code, plain.Header().Get("X-Robots-Tag"))
	}
	for _, target := range []string{"?picture=2", "?picture=1", "?picture=7"} {
		rec := visitor.get(entryURL(id, "") + target)
		if rec.Code != http.StatusOK || rec.Header().Get("X-Robots-Tag") != "noindex" {
			t.Errorf("%s = %d, robots %q", target, rec.Code, rec.Header().Get("X-Robots-Tag"))
		}
	}
	if views, days := viewsOf(t, srv, id); views != 1 || days != 1 {
		t.Errorf("views = %d (%d by day), want 1: pictures are not visits", views, days)
	}
}

// Beside the description: the most popular public entries of the same
// category, never the entry itself, a draft, a hidden entry or one from
// a category the visitor may not see.
func TestEntryPageSimilarEntries(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	farms := addCategory(t, srv, games, "Farms", store.CategoryInherit)
	other := addCategory(t, srv, 0, "Music", store.CategoryInherit)

	views := map[string]int{"Iron farm": 5, "Wheat farm": 50, "Sugar farm": 40, "Kelp farm": 30, "Slime farm": 20, "Cactus farm": 10}
	ids := map[string]int64{}
	for title, n := range views {
		ids[title] = addEntry(t, srv, "ulli", farms, title, store.EntryPublic, true)
		sqlExec(t, srv, "UPDATE entries SET views = ? WHERE id = ?", n, ids[title])
	}
	for title, visibility := range map[string]store.EntryVisibility{"Private farm": store.EntryPrivate, "Unlisted farm": store.EntryUnlisted} {
		sqlExec(t, srv, "UPDATE entries SET views = 900 WHERE id = ?", addEntry(t, srv, "ulli", farms, title, visibility, true))
	}
	sqlExec(t, srv, "UPDATE entries SET views = 900 WHERE id = ?", addEntry(t, srv, "ulli", farms, "Draft farm", store.EntryPublic, false))
	sqlExec(t, srv, "UPDATE entries SET views = 900 WHERE id = ?", addEntry(t, srv, "ulli", other, "A song", store.EntryPublic, true))
	game := addEntry(t, srv, "ulli", games, "A game", store.EntryPublic, true)
	sqlExec(t, srv, "UPDATE entries SET views = 900 WHERE id = ?", game)

	// Visitor, viewer and the owner (who may see their drafts) get the same list.
	for name, c := range map[string]*client{"visitor": newClient(t, srv.Handler()), "viewer": signedIn(t, srv, "vera"), "owner": signedIn(t, srv, "ulli")} {
		page := c.get(entryURL(ids["Iron farm"], "")).Body.String()
		if got := similarTitles(page); got != "Wheat farm,Sugar farm,Kelp farm,Slime farm" {
			t.Errorf("%s: similar entries = %q", name, got)
		}
		for _, want := range []string{`id="similar-h">Similar entries</h2>`, `<a class="similar" href="` + entryURL(ids["Wheat farm"], "") + `">`, "ulli · 50 views"} {
			if !strings.Contains(page, want) {
				t.Errorf("%s: page lacks %q", name, want)
			}
		}
	}
	// From an entry of the parent category the entries below count as well.
	page := newClient(t, srv.Handler()).get(entryURL(game, "")).Body.String()
	if got := similarTitles(page); got != "Wheat farm,Sugar farm,Kelp farm,Slime farm" {
		t.Errorf("entry of the parent category: similar entries = %q", got)
	}
	// An entry alone in its category has nothing beside it.
	alone := addEntry(t, srv, "ulli", addCategory(t, srv, 0, "Tools", store.CategoryInherit), "Hammer", store.EntryPublic, true)
	if page := newClient(t, srv.Handler()).get(entryURL(alone, "")).Body.String(); strings.Contains(page, "Similar entries") || strings.Contains(page, `class="similar"`) {
		t.Error("an entry alone in its category shows similar entries")
	}
}

// Tags in common bring entries closer than the category alone, also from
// other categories; the page still shows four, and nothing that is not
// public.
func TestEntryPageSimilarEntriesFollowTags(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	farms := addCategory(t, srv, games, "Farms", store.CategoryInherit)
	builds := addCategory(t, srv, games, "Builds", store.CategoryInherit)
	family := addCategory(t, srv, 0, "Family", store.CategoryRoles, store.RoleCustom1)
	tagged := func(owner string, category int64, title, tags string, visibility store.EntryVisibility, views int) int64 {
		t.Helper()
		id, err := srv.entries.Create(context.Background(), subjectOf(t, srv, owner), entries.Input{
			CategoryID: category, Title: title, Tags: tags, Visibility: visibility, Publish: true, Form: url.Values{},
		})
		if err != nil {
			t.Fatalf("create %q: %v", title, err)
		}
		sqlExec(t, srv, "UPDATE entries SET views = ? WHERE id = ?", views, id)
		return id
	}
	iron := tagged("ulli", farms, "Iron farm", "iron, farm, redstone", store.EntryPublic, 1)
	tagged("ulli", farms, "Gold farm", "farm, redstone", store.EntryPublic, 1)           // category + 2 tags
	tagged("olga", builds, "Golem statue", "iron, redstone, farm", store.EntryPublic, 1) // 3 tags elsewhere
	tagged("ulli", farms, "Wheat farm", "farm", store.EntryPublic, 1)                    // category + 1 tag
	tagged("olga", builds, "Redstone door", "redstone, iron", store.EntryPublic, 1)      // 2 tags elsewhere
	tagged("ulli", farms, "Cactus farm", "", store.EntryPublic, 9000)                    // category alone
	tagged("ulli", farms, "Secret farm", "iron, farm, redstone", store.EntryPrivate, 9000)
	tagged(adminName, family, "Family farm", "iron, farm, redstone", store.EntryPublic, 9000)

	want := "Gold farm,Golem statue,Wheat farm,Redstone door"
	for name, c := range map[string]*client{"visitor": newClient(t, srv.Handler()), "viewer": signedIn(t, srv, "vera"), "owner": signedIn(t, srv, "ulli"), "moderator": signedIn(t, srv, "mona")} {
		page := c.get(entryURL(iron, "")).Body.String()
		if got := similarTitles(page); got != want {
			t.Errorf("%s: similar entries = %q, want %q", name, got, want)
		}
		if !strings.Contains(page, "olga · 1 view") {
			t.Errorf("%s: an entry from another category should stand there with its owner", name)
		}
	}
	// Who may see the restricted category gets its entry too: three tags, like the statue.
	if got := similarTitles(signedIn(t, srv, adminName).get(entryURL(iron, "")).Body.String()); got != "Gold farm,Family farm,Golem statue,Wheat farm" {
		t.Errorf("admin: similar entries = %q", got)
	}
}

// Tags lead to the entries of the category that carry them; details show
// the fields without the day of creation, which is a figure of the box.
func TestEntryPageDetailsAndTags(t *testing.T) {
	a := newMinecraftArchive(t)
	c := signedIn(t, a.srv, "vera")
	page := c.get(entryURL(a.ironFarm, "")).Body.String()
	var tags []string
	for _, link := range regexp.MustCompile(`<a class="tag-link" href="([^"]*)">#([^<]*)</a>`).FindAllStringSubmatch(page, -1) {
		tags = append(tags, link[2])
		if want := "/c/games/minecraft/farms?tag=" + url.QueryEscape(link[2]); link[1] != want {
			t.Errorf("tag %q leads to %q, want %q", link[2], link[1], want)
		}
		// The listing behind the tag holds the entry.
		if listing := c.get(link[1]).Body.String(); !strings.Contains(listing, `href="`+entryURL(a.ironFarm, "")+`"`) {
			t.Errorf("the listing of tag %q lacks the entry", link[2])
		}
	}
	if got := strings.Join(tags, ","); got != "farm,iron" && got != "iron,farm" {
		t.Errorf("tags = %q, want iron and farm", got)
	}
	for _, want := range []string{
		`<dl class="facts">`, "<dt>Version</dt><dd>1.21</dd>", "<dt>Mods</dt><dd>Fabric, Forge</dd>",
		"<dt>Tileable</dt><dd>Yes</dd>", "<dt>Height</dt><dd>24</dd>", "<dt>Notes</dt><dd>needs villagers</dd>",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("details lack %q", want)
		}
	}
	if strings.Contains(page, "<dt>Created</dt><dd>") {
		t.Error("the details repeat the day of creation, which is a figure of the box")
	}
	// An entry without fields and tags has no empty "Details".
	if page := c.get(entryURL(a.tower, "")).Body.String(); strings.Contains(page, `id="details-h"`) {
		t.Error("an entry without details shows an empty section")
	}
}

// The entry page loads nothing from elsewhere and needs no script: every
// HTMX request repeats the address of a plain link.
func TestEntryPageLoadsNothingForeign(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	fakeYouTube(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")
	form := entryForm(games, "Castle", "publish")
	form.Set("visibility", "public")
	form.Set("description", "A **castle**.\n\n![x](https://example.com/x.png)")
	form.Set("tags", "castle, medieval")
	form.Set("videos", "https://youtu.be/dQw4w9WgXcQ")
	form["image"] = []string{finishedPicture(t, c, "a.jpg", jpegPicture(t, 800, 500, 1)), finishedPicture(t, c, "b.jpg", jpegPicture(t, 800, 500, 2))}
	form["upload"] = []string{finishedUpload(t, c, "castle.schem", "walls")}
	if rec := c.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	srv.background.Wait()
	id := lastEntryID(t, srv)
	addEntry(t, srv, "olga", games, "Tower", store.EntryPublic, true)

	foreign := regexp.MustCompile(`(?i)<(img|source|script|link|iframe|video|audio|embed|object)\b[^>]*(src|href|srcset)="(https?:)?//[^"]*"`)
	for name, client := range map[string]*client{"visitor": newClient(t, srv.Handler()), "owner": c, "admin": adminClient(t, srv)} {
		for _, target := range []string{entryURL(id, ""), entryURL(id, "") + "?picture=2"} {
			rec := client.get(target)
			body := rec.Body.String()
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s = %d", name, target, rec.Code)
			}
			if m := foreign.FindString(body); m != "" {
				t.Errorf("%s %s: loads from elsewhere: %s", name, target, m)
			}
			if inlineStyle.MatchString(body) || inlineEvent.MatchString(body) {
				t.Errorf("%s %s: inline style or event handler", name, target)
			}
			plain := map[string]bool{}
			for _, m := range regexp.MustCompile(`href="([^"#]*)#gallery"`).FindAllStringSubmatch(body, -1) {
				plain[m[1]] = true
			}
			asked := regexp.MustCompile(`hx-get="([^"]*)"`).FindAllStringSubmatch(body, -1)
			if len(asked) != 2 {
				t.Errorf("%s %s: %d HTMX requests, want one for each picture", name, target, len(asked))
			}
			for _, m := range asked {
				if !plain[m[1]] {
					t.Errorf("%s %s: HTMX asks for %q, which no plain link has", name, target, m[1])
				}
			}
			if !strings.Contains(body, "Similar entries") || !strings.Contains(body, fmt.Sprintf(`href="/c/games?tag=%s"`, "castle")) {
				t.Errorf("%s %s: similar entries or tag link missing", name, target)
			}
		}
	}
}

// zipContents lists the members of a ZIP as "name=content", in order.
func zipContents(t *testing.T, data []byte) string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("not a zip: %v", err)
	}
	var parts []string
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, _ := io.ReadAll(rc)
		rc.Close()
		parts = append(parts, f.Name+"="+string(content))
	}
	return strings.Join(parts, " ")
}
