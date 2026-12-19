package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/urlimport"
	"github.com/xypep/flowshelf/web/templates"
)

const buildPage = `<!doctype html><html><head>
<title>Main Bus | Blueprint Hub</title>
<meta property="og:title" content="Main Bus 40/s">
<meta property="og:description" content="A 4-lane main bus feeding green circuits.">
<meta name="author" content="Nilaus">
<meta name="keywords" content="main-bus, early-game">
<link rel="canonical" href="https://hub.example/bp/main-bus">
<link rel="license" href="https://creativecommons.org/licenses/by/4.0/">
</head><body><nav>Home Builds</nav><article><h1>Main Bus 40/s</h1>
<p>Tested on Factorio 2.0.28. Throughput: 40/s.</p><p>Space Age required: no</p></article></body></html>`

// pageServer serves test pages and lets the server under test read them.
func pageServer(t *testing.T, srv *Server) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/bp/main-bus", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(buildPage))
	})
	mux.HandleFunc("/bp/file.zip", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		w.Write([]byte("PK"))
	})
	pages := httptest.NewServer(mux)
	t.Cleanup(pages.Close)
	srv.pages = urlimport.New(urlimport.Options{Client: pages.Client()})
	return pages
}

func urlForm(category int64, address string) url.Values {
	form := smartForm(category, "")
	form.Set("page_url", address)
	form.Set("action", "fetch")
	return form
}

func TestURLImportFillsTheForm(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	b := newBlueprints(t, srv)
	pages := pageServer(t, srv)
	ulli := signedIn(t, srv, "ulli")
	before := countRows(t, srv, "SELECT count(*) FROM entries")

	rec := ulli.post(templates.URLImportPath, urlForm(b.category, pages.URL+"/bp/main-bus"))
	if rec.Code != http.StatusOK {
		t.Fatalf("read page = %d", rec.Code)
	}
	page := rec.Body.String()
	for _, want := range []string{
		`<p class="smart-outcome" role="status">Read “Main Bus 40/s”. 8 fields filled in. Check them before you save.</p>`,
		`value="Main Bus 40/s"`,
		`name="original_author" type="text" value="Nilaus"`,
		`value="https://hub.example/bp/main-bus"`,
		`name="license" type="text" value="CC BY 4.0"`,
		`name="tag" value="main-bus" checked`, `name="tag" value="early-game" checked`,
		`name="` + b.version.InputName() + `" type="text" value="2.0.28"`,
		`name="` + b.throughput.InputName() + `" type="text" inputmode="decimal" value="40"`,
		`<option value="no" selected>No</option>`,
		">A 4-lane main bus feeding green circuits.\n\nMain Bus 40/s\n\nTested on Factorio 2.0.28. Throughput: 40/s.",
		// The page's text is in the source text, ready to be selected from.
		"# Main Bus 40/s\nAuthor: Nilaus\nSource: https://hub.example/bp/main-bus",
		`name="page_url" type="url" form="entry-form" value="` + pages.URL + `/bp/main-bus"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(page, "Home Builds") {
		t.Error("menu text of the page taken")
	}
	if after := countRows(t, srv, "SELECT count(*) FROM entries"); after != before {
		t.Fatal("reading a page stored an entry")
	}
}

func TestURLImportProblems(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	b := newBlueprints(t, srv)
	ulli := signedIn(t, srv, "ulli")
	read := func(address string) string {
		t.Helper()
		form := urlForm(b.category, address)
		form.Set("title", "Kept")
		form.Set("source_text", "what was pasted")
		rec := ulli.post(templates.URLImportPath, form)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", address, rec.Code)
		}
		page := rec.Body.String()
		// The form keeps what it had.
		if !strings.Contains(page, `value="Kept"`) || !strings.Contains(page, ">what was pasted</textarea>") || strings.Contains(page, "smart-outcome") {
			t.Errorf("%s: form not kept as it was", address)
		}
		return page
	}

	// The real fetcher refuses addresses inside the network: the test
	// server on loopback is one of them.
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("the server fetched a loopback address")
	}))
	defer local.Close()
	for _, address := range []string{local.URL + "/admin", "http://169.254.169.254/latest/meta-data", "http://localhost:8080/"} {
		if page := read(address); !strings.Contains(page, "This address cannot be fetched from this server.") {
			t.Errorf("%s not refused with a message", address)
		}
	}
	if page := read("not an address"); !strings.Contains(page, `<span class="field-error" id="f-page-url-error">Enter a web address`) {
		t.Error("bad address not refused")
	}

	pages := pageServer(t, srv)
	for address, want := range map[string]string{
		pages.URL + "/bp/file.zip": "This address does not lead to a web page.",
		pages.URL + "/bp/missing":  "The page does not exist (error 404).",
	} {
		if page := read(address); !strings.Contains(page, want) {
			t.Errorf("%s: message %q missing", address, want)
		}
	}
}

func TestURLImportRights(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	b := newBlueprints(t, srv)
	pages := pageServer(t, srv)
	vera := signedIn(t, srv, "vera")
	if rec := vera.post(templates.URLImportPath, urlForm(b.category, pages.URL+"/bp/main-bus")); rec.Code != http.StatusForbidden {
		t.Errorf("viewer = %d", rec.Code)
	}
	// The smart import tab offers it.
	ulli := signedIn(t, srv, "ulli")
	page := ulli.get(templates.SmartImportPath + "?category=" + strconv.FormatInt(b.category, 10)).Body.String()
	if !strings.Contains(page, `formaction="/entries/new/url" name="action" value="fetch" formnovalidate>Read page</button>`) {
		t.Error("smart import tab lacks the web page field")
	}
}
