package urlimport

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/netguard"
	"github.com/xypep/flowshelf/internal/smartimport"
)

func base(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func parse(t *testing.T, page, address string) Page {
	t.Helper()
	p, err := Parse(strings.NewReader(page), base(t, address))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

const openGraphPage = `<!doctype html>
<html><head>
<title>Iron farm | Builds | Example Site</title>
<meta property="og:title" content="Iron farm 1.21">
<meta property="og:description" content="A compact iron farm with 4 villagers.">
<meta property="og:site_name" content="Example Site">
<meta property="og:url" content="https://builds.example/iron-farm">
<meta name="author" content="Mia  Baumeister">
<meta name="keywords" content="farm, iron, survival">
<link rel="license" href="https://creativecommons.org/licenses/by-sa/4.0/">
<script>var tracking = "not text";</script>
<style>body { color: red }</style>
</head><body>
<header><nav><a href="/">Home</a> <a href="/builds">Builds</a></nav></header>
<article>
  <h1>Iron farm 1.21</h1>
  <p>Built in survival.   Needs <b>4 villagers</b> and a zombie.</p>
  <ul><li>Game version: 1.21</li><li>Size: 9 x 9 x 20</li></ul>
  <form><button>Like</button></form>
  <p hidden>secret draft</p>
</article>
<footer>Copyright Example Site</footer>
</body></html>`

func TestOpenGraphPage(t *testing.T) {
	p := parse(t, openGraphPage, "https://builds.example/iron-farm?ref=feed")
	want := Page{
		URL: "https://builds.example/iron-farm", Title: "Iron farm 1.21",
		Description: "A compact iron farm with 4 villagers.", Author: "Mia Baumeister",
		SiteName: "Example Site", License: "CC BY-SA 4.0", Keywords: []string{"farm", "iron", "survival"},
		Text: "Iron farm 1.21\n\nBuilt in survival. Needs 4 villagers and a zombie.\n\nGame version: 1.21\n\nSize: 9 x 9 x 20",
	}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("page =\n%#v\nwant\n%#v", p, want)
	}
}

const linkedDataPage = `<html><head>
<title>Fallback title</title>
<meta name="description" content="meta description">
<script type="application/ld+json">
{"@context":"https://schema.org","@graph":[
  {"@type":"WebSite","name":"Blueprint Hub"},
  {"@type":"BreadcrumbList","itemListElement":[{"name":"Home"}]},
  {"@type":["CreativeWork","HowTo"],"headline":"Main bus &amp; smelting","name":"ignored",
   "description":"A 4-lane main bus.","url":"/bp/main-bus",
   "author":[{"@type":"Person","name":"Kos"},{"@type":"Person","name":"Nilaus"}],
   "license":{"@type":"CreativeWork","url":"https://creativecommons.org/publicdomain/zero/1.0/"},
   "keywords":["main bus","early game"]}
]}
</script>
<script type="application/ld+json">{ not json</script>
</head><body><main><p>Lanes: 4</p></main><p>outside main</p></body></html>`

func TestLinkedDataWins(t *testing.T) {
	p := parse(t, linkedDataPage, "https://hub.example/bp/123")
	if p.Title != "Main bus & smelting" || p.Description != "A 4-lane main bus." || p.Author != "Kos, Nilaus" ||
		p.URL != "https://hub.example/bp/main-bus" || p.License != "CC0 1.0" || p.SiteName != "Blueprint Hub" ||
		!reflect.DeepEqual(p.Keywords, []string{"main bus", "early game"}) || p.Text != "Lanes: 4" {
		t.Errorf("page = %#v", p)
	}
}

func TestPlainPage(t *testing.T) {
	p := parse(t, `<html><head><title> Meine   Burg </title></head><body>
<h1>Meine Burg</h1><div>Eine Burg aus Stein.<br>Mit vier Türmen.</div>
<script>alert(1)</script><noscript>Bitte JS</noscript></body></html>`, "http://burgen.example/burg")
	if p.Title != "Meine Burg" || p.URL != "http://burgen.example/burg" || p.Author != "" || p.Description != "" ||
		p.Text != "Meine Burg\n\nEine Burg aus Stein.\n\nMit vier Türmen." {
		t.Errorf("page = %#v", p)
	}
	// Broken markup still gives what is there; addresses of other schemes do not count.
	p = parse(t, `<title>Half<meta property="og:url" content="javascript:alert(1)"><p>text`, "https://a.example/x")
	if p.URL != "https://a.example/x" {
		t.Errorf("URL = %q", p.URL)
	}
}

func TestLongTextIsCut(t *testing.T) {
	p := parse(t, "<body><p>"+strings.Repeat("ä", maxText)+"</p></body>", "https://a.example/")
	if len(p.Text) > maxText+len("…") || !strings.HasSuffix(p.Text, "…") {
		t.Errorf("text of %d bytes", len(p.Text))
	}
}

func TestSourceTextFeedsTheSmartImport(t *testing.T) {
	p := parse(t, openGraphPage, "https://builds.example/iron-farm")
	text := p.SourceText()
	if !strings.HasPrefix(text, "# Iron farm 1.21\nAuthor: Mia Baumeister\nSource: https://builds.example/iron-farm\nLicense: CC BY-SA 4.0\nTags: farm, iron, survival\n\nA compact iron farm with 4 villagers.\n\n") {
		t.Errorf("source text =\n%s", text)
	}
	fields := []smartimport.Field{{Key: "f1", Label: "Game version", Kind: smartimport.KindText}}
	got := smartimport.Parse(text, fields)
	for target, want := range map[string]string{
		smartimport.Title: "Iron farm 1.21", smartimport.Author: "Mia Baumeister", smartimport.Source: "https://builds.example/iron-farm",
		smartimport.License: "CC BY-SA 4.0", "f1": "1.21",
	} {
		if got.Value(target) != want {
			t.Errorf("%s = %q, want %q", target, got.Value(target), want)
		}
	}
	if !strings.Contains(got.Description, "Needs 4 villagers") {
		t.Errorf("page text missing from the description: %q", got.Description)
	}
}

func TestAddress(t *testing.T) {
	for raw, want := range map[string]string{
		"https://a.example/x#top": "https://a.example/x",
		" a.example/page ":        "https://a.example/page",
		"http://a.example":        "http://a.example",
	} {
		u, err := Address(raw)
		if err != nil || u.String() != want {
			t.Errorf("Address(%q) = %v, %v; want %s", raw, u, err, want)
		}
	}
	for _, raw := range []string{"", "ftp://a.example/", "mailto:a@b.example", "https://", strings.Repeat("a", maxAddress+1)} {
		if _, err := Address(raw); !errors.Is(err, ErrAddress) {
			t.Errorf("Address(%q) = %v, want ErrAddress", raw, err)
		}
	}
}

func TestFetch(t *testing.T) {
	var agent string
	mux := http.NewServeMux()
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		agent = r.Header.Get("User-Agent")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(openGraphPage))
	})
	mux.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/page", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/inside", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://10.0.0.1/admin", http.StatusFound)
	})
	mux.HandleFunc("/file.zip", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		w.Write([]byte("PK"))
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<html><head><meta property="og:title" content="Big page"></head><body><p>`))
		chunk := []byte(strings.Repeat("x", 64<<10))
		for i := 0; i < 64; i++ { // 4 MB, more than is read
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	f := New(Options{Client: srv.Client(), UserAgent: "FlowShelf-test"})
	// Like the real guard, but the test server itself is fine.
	f.check = func(ctx context.Context, u *url.URL) error {
		if u.Hostname() == "127.0.0.1" {
			return nil
		}
		return netguard.CheckURL(ctx, u)
	}
	ctx := context.Background()

	p, err := f.Fetch(ctx, srv.URL+"/moved")
	if err != nil || p.Title != "Iron farm 1.21" || agent != "FlowShelf-test" {
		t.Fatalf("fetch after redirect = %#v, %v (agent %q)", p, err, agent)
	}
	if p, err := f.Fetch(ctx, srv.URL+"/big"); err != nil || p.Title != "Big page" || len(p.Text) > maxText+3 {
		t.Errorf("big page = %q, %d bytes text, %v", p.Title, len(p.Text), err)
	}
	for path, want := range map[string]error{
		"/inside":   netguard.ErrRefused,
		"/file.zip": ErrNotHTML,
		"/missing":  StatusError{Code: http.StatusNotFound},
	} {
		_, err := f.Fetch(ctx, srv.URL+path)
		var status StatusError
		if !errors.Is(err, want) && !(errors.As(err, &status) && status == want) {
			t.Errorf("%s = %v, want %v", path, err, want)
		}
		if Problem(err) == Problem(errors.New("other")) {
			t.Errorf("%s: no message of its own for %v", path, err)
		}
	}

	// The real fetcher does not reach the test server: it is on loopback.
	if _, err := New(Options{}).Fetch(ctx, srv.URL+"/page"); !errors.Is(err, netguard.ErrRefused) {
		t.Errorf("guarded fetch of a loopback address = %v, want ErrRefused", err)
	}
	// Its connections are guarded too, for a name that only resolves to
	// an inside address once the check before the request has passed.
	if _, err := New(Options{}).client.Get(srv.URL + "/page"); !errors.Is(err, netguard.ErrRefused) {
		t.Errorf("guarded client reached a loopback address: %v", err)
	}
	if _, err := New(Options{}).Fetch(ctx, "http://169.254.169.254/latest/meta-data"); !errors.Is(err, netguard.ErrRefused) {
		t.Errorf("guarded fetch of the metadata address = %v, want ErrRefused", err)
	}
}

func TestProblems(t *testing.T) {
	seen := map[string]bool{}
	for _, err := range []error{
		ErrAddress, netguard.ErrRefused, ErrNotHTML, StatusError{404}, StatusError{403}, StatusError{500},
		context.DeadlineExceeded, ErrUnreachable,
	} {
		msg := Problem(err)
		if msg == "" || seen[msg] {
			t.Errorf("%v: message %q empty or shared", err, msg)
		}
		seen[msg] = true
	}
}
