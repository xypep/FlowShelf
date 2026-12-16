package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/tags"
	"github.com/xypep/flowshelf/web/templates"
)

// addTaggedEntry files an entry with tags directly in the database.
func addTaggedEntry(t *testing.T, srv *Server, category, owner int64, visibility store.EntryVisibility, status store.EntryStatus, tagList string) int64 {
	t.Helper()
	ctx := context.Background()
	entry, err := srv.queries.CreateEntry(ctx, store.CreateEntryParams{
		CategoryID: category, OwnerID: owner, Title: "Entry", Visibility: visibility, Status: status, Now: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := tags.Parse(tagList)
	if err != nil {
		t.Fatal(err)
	}
	if err := tags.Set(ctx, srv.queries, entry.ID, parsed); err != nil {
		t.Fatal(err)
	}
	return entry.ID
}

func suggest(c *client, input string) (int, string) {
	rec := c.get("/tags/suggest?tags=" + url.QueryEscape(input))
	return rec.Code, rec.Body.String()
}

func TestTagSuggestionsNeedUploadRights(t *testing.T) {
	srv := newTestServer(t)
	addUser(t, srv, "vera", store.RoleViewer, store.UserActive)
	addUser(t, srv, "ulli", store.RoleUploader, store.UserActive)

	if code, _ := suggest(newClient(t, srv.Handler()), "a"); code != http.StatusSeeOther {
		t.Errorf("anonymous = %d, want 303", code)
	}
	viewer := newClient(t, srv.Handler())
	viewer.login("vera", adminPassword)
	if code, _ := suggest(viewer, "a"); code != http.StatusForbidden {
		t.Errorf("viewer = %d, want 403", code)
	}
	uploader := newClient(t, srv.Handler())
	uploader.login("ulli", adminPassword)
	if code, body := suggest(uploader, "a"); code != http.StatusOK || body != "" {
		t.Errorf("uploader = %d %q, want 200 and no options yet", code, body)
	}
}

func TestTagSuggestionsCompleteTheLastTag(t *testing.T) {
	srv := newTestServer(t)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	owner := userByName(t, srv, adminName).ID
	addTaggedEntry(t, srv, games, owner, store.EntryPublic, store.EntryPublished, "farm, redstone")
	addTaggedEntry(t, srv, games, owner, store.EntryPublic, store.EntryPublished, "farm, factory")
	admin := adminClient(t, srv)

	cases := []struct {
		input string
		want  string
	}{
		{"f", `<option value="farm"></option><option value="factory"></option>`},
		{"FA", `<option value="farm"></option><option value="factory"></option>`},
		{"Redstone, fa", `<option value="Redstone, farm"></option><option value="Redstone, factory"></option>`},
		{"farm,  f", `<option value="farm, factory"></option>`}, // already entered tags are not offered again
		{"farm, redstone, factory, ", ``},
		{"farm, ", `<option value="farm, factory"></option><option value="farm, redstone"></option>`},
		{"zzz", ``},
		{"", `<option value="farm"></option><option value="factory"></option><option value="redstone"></option>`},
	}
	for _, c := range cases {
		code, body := suggest(admin, c.input)
		if code != http.StatusOK || body != c.want {
			t.Errorf("suggest(%q) = %d %s\nwant %s", c.input, code, body, c.want)
		}
	}
	// What was typed comes back escaped, never as markup.
	_, body := suggest(admin, `"><script>alert(1)</script>, f`)
	if strings.Contains(body, "<script>") || !strings.Contains(body, "&lt;script&gt;") {
		t.Errorf("typed text is not escaped: %s", body)
	}
	if code, body := suggest(admin, strings.Repeat("x", maxTagInput+1)); code != http.StatusOK || body != "" {
		t.Errorf("oversized input = %d %q, want 200 and nothing", code, body)
	}
}

func TestTagSuggestionsDoNotLeakHiddenTags(t *testing.T) {
	srv := newTestServer(t)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	secret := addCategory(t, srv, 0, "Secret", store.CategoryRoles, store.RoleCustom1)
	ulli := addUser(t, srv, "ulli", store.RoleUploader, store.UserActive)
	olga := addUser(t, srv, "olga", store.RoleUploader, store.UserActive)
	addUser(t, srv, "mona", store.RoleModerator, store.UserActive)
	addTaggedEntry(t, srv, games, ulli.ID, store.EntryPublic, store.EntryPublished, "x-public")
	addTaggedEntry(t, srv, games, ulli.ID, store.EntryPrivate, store.EntryPublished, "x-private")
	addTaggedEntry(t, srv, games, ulli.ID, store.EntryPublic, store.EntryDraft, "x-draft")
	addTaggedEntry(t, srv, secret, ulli.ID, store.EntryPublic, store.EntryPublished, "x-secret-category")

	cases := map[string][]string{
		"olga":    {"x-public"},                         // another uploader
		"ulli":    {"x-public", "x-private", "x-draft"}, // the owner, who cannot see the category any more
		"mona":    {"x-public", "x-private", "x-draft"}, // staff, but not let into the category
		adminName: {"x-public", "x-private", "x-draft", "x-secret-category"},
	}
	_ = olga
	all := []string{"x-public", "x-private", "x-draft", "x-secret-category"}
	for name, allowed := range cases {
		c := newClient(t, srv.Handler())
		c.login(name, adminPassword)
		_, body := suggest(c, "x-")
		for _, tag := range all {
			want := false
			for _, a := range allowed {
				want = want || a == tag
			}
			if got := strings.Contains(body, `"`+tag+`"`); got != want {
				t.Errorf("%s: tag %s offered = %v, want %v", name, tag, got, want)
			}
		}
	}
}

func TestHousekeepingRemovesUnusedTags(t *testing.T) {
	srv := newTestServer(t)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	owner := userByName(t, srv, adminName).ID
	gone := addTaggedEntry(t, srv, games, owner, store.EntryPublic, store.EntryPublished, "orphan, kept")
	addTaggedEntry(t, srv, games, owner, store.EntryPublic, store.EntryPublished, "kept")
	if _, err := srv.db.Exec(`DELETE FROM entries WHERE id = ?`, gone); err != nil {
		t.Fatal(err)
	}
	srv.housekeeping(context.Background())
	var names string
	if err := srv.db.QueryRow(`SELECT group_concat(name, ' ') FROM tags`).Scan(&names); err != nil {
		t.Fatal(err)
	}
	if names != "kept" {
		t.Errorf("tags after housekeeping = %q, want kept", names)
	}
}

func TestTagsFieldMarkup(t *testing.T) {
	var b strings.Builder
	if err := templates.TagsField(`red "stone"`, "").Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	html := b.String()
	for _, want := range []string{
		`<label for="f-tags">`, `id="f-tags"`, `name="tags"`, `value="red &#34;stone&#34;"`,
		`list="tag-suggestions"`, `<datalist id="tag-suggestions">`, `hx-get="/tags/suggest"`,
		`hx-target="#tag-suggestions"`, `aria-describedby="f-tags-hint"`, `id="f-tags-hint"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("tag field lacks %s", want)
		}
	}
	if strings.Contains(html, "style=") || strings.Contains(html, "onclick") || strings.Contains(html, "oninput") {
		t.Error("tag field uses inline styles or handlers, which the CSP forbids")
	}

	b.Reset()
	if err := templates.TagsField("a,,", "Use at most 20 tags.").Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	html = b.String()
	for _, want := range []string{`class="field has-error"`, `aria-invalid`, `aria-describedby="f-tags-hint f-tags-error"`, `<span class="field-error" id="f-tags-error">Use at most 20 tags.</span>`} {
		if !strings.Contains(html, want) {
			t.Errorf("tag field with error lacks %s", want)
		}
	}

	b.Reset()
	tags := []templates.EntryTag{{Name: "redstone", URL: "/c/games?tag=redstone"}, {Name: "<b>", URL: "/c/games?tag=%3Cb%3E"}}
	if err := templates.TagLinks(tags).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	if html := b.String(); !strings.Contains(html, `<li><a class="tag-link" href="/c/games?tag=redstone">#redstone</a></li>`) || !strings.Contains(html, "#&lt;b&gt;") || strings.Contains(html, "<b>") {
		t.Errorf("tag links = %s", html)
	}
}
