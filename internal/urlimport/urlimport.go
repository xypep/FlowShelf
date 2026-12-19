// Package urlimport reads a web page a member names for the entry form:
// title, description, author, license, keywords and the main text, from
// OpenGraph and schema.org data and the HTML itself. No browser runs:
// what a page only builds with JavaScript is not seen.
//
// The address comes from a member, so the request is guarded (public
// addresses only, see netguard), bounded in time and size, and only HTML
// is read. Pictures the page names are not fetched.
package urlimport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/xypep/flowshelf/internal/netguard"
)

const (
	// MaxBytes is how much of a page is read; the head with its metadata
	// comes first, the rest of a long page is not needed.
	MaxBytes = 2 << 20
	// Timeout bounds one import: a member waits for it.
	Timeout = 20 * time.Second
	// maxText is how much of the page's own text is kept.
	maxText = 8 << 10
	// maxAddress is the longest address taken.
	maxAddress = 2000
)

var (
	// ErrAddress: not a web address.
	ErrAddress = errors.New("not a web address")
	// ErrNotHTML: the address leads to something else than a page.
	ErrNotHTML = errors.New("not an HTML page")
	// ErrUnreachable: the page could not be fetched.
	ErrUnreachable = errors.New("page not reachable")
)

// StatusError is an answer with an error status.
type StatusError struct{ Code int }

func (e StatusError) Error() string { return fmt.Sprintf("status %d", e.Code) }

// Page is what was read from a page.
type Page struct {
	// URL is the address of the page: the canonical one it names, or
	// where the request ended.
	URL         string
	Title       string
	Description string
	Author      string
	SiteName    string
	License     string
	Keywords    []string
	// Text is the readable text of the page's main part.
	Text string
}

// Options configure a Fetcher.
type Options struct {
	// Client replaces the guarded client; tests only.
	Client    *http.Client
	UserAgent string
}

// Fetcher fetches pages.
type Fetcher struct {
	client    *http.Client
	userAgent string
	// check runs for the address and every redirect.
	check func(context.Context, *url.URL) error
}

// New returns a Fetcher.
func New(o Options) *Fetcher {
	f := &Fetcher{client: o.Client, userAgent: o.UserAgent, check: netguard.CheckURL}
	if f.client == nil {
		f.client = netguard.Client()
	} else {
		// A test client talks to a local test server.
		f.check = func(context.Context, *url.URL) error { return nil }
	}
	if f.userAgent == "" {
		f.userAgent = "FlowShelf"
	}
	return f
}

// Address checks what a member typed and returns it as an address.
func Address(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxAddress {
		return nil, ErrAddress
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil, ErrAddress
	}
	u.Fragment = ""
	return u, nil
}

// Fetch reads the page at raw.
func (f *Fetcher) Fetch(ctx context.Context, raw string) (Page, error) {
	u, err := Address(raw)
	if err != nil {
		return Page{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	if err := f.check(ctx, u); err != nil {
		return Page{}, err
	}
	client := *f.client
	inner := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := f.check(req.Context(), req.URL); err != nil {
			return err
		}
		if inner != nil {
			return inner(req, via)
		}
		if len(via) >= netguard.MaxRedirects {
			return errors.New("too many redirects")
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Page{}, ErrAddress
	}
	req.Header.Set("User-Agent", f.userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9")
	res, err := client.Do(req)
	if err != nil {
		if errors.Is(err, netguard.ErrRefused) {
			return Page{}, netguard.ErrRefused
		}
		return Page{}, fmt.Errorf("%w: %s", ErrUnreachable, u.Hostname())
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 {
		return Page{}, StatusError{Code: res.StatusCode}
	}
	media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if media != "text/html" && media != "application/xhtml+xml" {
		return Page{}, ErrNotHTML
	}
	page, err := Parse(io.LimitReader(res.Body, MaxBytes), res.Request.URL)
	if err != nil {
		return Page{}, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	return page, nil
}

// Problem says what went wrong in words for the member.
func Problem(err error) string {
	var status StatusError
	switch {
	case errors.Is(err, ErrAddress):
		return "Enter a web address, such as https://example.org/page."
	case errors.Is(err, netguard.ErrRefused):
		return "This address cannot be fetched from this server. Only public web pages can be imported."
	case errors.Is(err, ErrNotHTML):
		return "This address does not lead to a web page. Download the file and upload it instead."
	case errors.As(err, &status) && (status.Code == http.StatusNotFound || status.Code == http.StatusGone):
		return "The page does not exist (error " + fmt.Sprint(status.Code) + "). Check the address."
	case errors.As(err, &status) && (status.Code == http.StatusUnauthorized || status.Code == http.StatusForbidden):
		return "The site does not let this server read the page (error " + fmt.Sprint(status.Code) + "). Copy the text and paste it instead."
	case errors.As(err, &status):
		return "The site answered with error " + fmt.Sprint(status.Code) + ". Try again later or paste the text instead."
	case errors.Is(err, context.DeadlineExceeded):
		return "The page took too long to answer. Try again later or paste the text instead."
	}
	return "The page could not be fetched. Check the address, or paste the text instead."
}

// SourceText turns the page into text for the smart import: metadata as
// labelled lines first (the parser takes the first value it finds), then
// the description and the text of the page.
func (p Page) SourceText() string {
	var b strings.Builder
	line := func(label, value string) {
		if value = strings.TrimSpace(value); value != "" {
			b.WriteString(label + ": " + oneLine(value) + "\n")
		}
	}
	if p.Title != "" {
		b.WriteString("# " + oneLine(p.Title) + "\n")
	}
	line("Author", p.Author)
	line("Source", p.URL)
	line("License", p.License)
	line("Tags", strings.Join(p.Keywords, ", "))
	for _, part := range []string{p.Description, p.Text} {
		if part = strings.TrimSpace(part); part != "" && !strings.Contains(b.String(), part) {
			b.WriteString("\n" + part + "\n")
		}
	}
	return strings.TrimSpace(b.String())
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
