package repohost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxAnswer bounds a JSON answer; file contents are streamed, not read
// through this limit.
const maxAnswer = 8 << 20

// maxRedirects is how often one request may be sent on.
const maxRedirects = 5

// client sends the requests of one Host.
type client struct {
	http *http.Client
	// host is the host name of the service; the token goes there only.
	host string
	// authorization is the complete header value, empty without a token.
	authorization string
	userAgent     string
	// headers go with every request to the API.
	headers map[string]string

	mu     sync.Mutex
	budget Budget
}

func newClient(base string, o Options) *client {
	u, _ := url.Parse(base)
	c := &client{http: o.Client, host: u.Hostname(), userAgent: o.UserAgent, headers: map[string]string{}}
	if c.http == nil {
		c.http = guardedClient(u.Hostname())
	}
	if c.userAgent == "" {
		c.userAgent = "FlowShelf"
	}
	return c
}

// guardedClient builds an HTTP client that connects to public addresses
// and to the host itself only. A host may send us on (GitHub serves files
// from another domain) and release notes may link anywhere; without the
// guard a crafted link could make this server fetch from the network it
// sits in. The host an admin configured may be local: a Forgejo on the LAN
// is a normal thing to have.
func guardedClient(host string) *http.Client {
	allowed := map[string]bool{strings.ToLower(host): true}
	// Behind an outgoing proxy every connection goes to the proxy, which
	// then decides what can be reached.
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		if u, err := url.Parse(os.Getenv(name)); err == nil && u.Hostname() != "" {
			allowed[strings.ToLower(u.Hostname())] = true
		}
	}
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		name, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", name)
		if err != nil {
			return nil, err
		}
		trusted := allowed[strings.ToLower(name)]
		var lastErr error = fmt.Errorf("%w: %s", ErrRefused, name)
		for _, addr := range addrs {
			if !trusted && !public(addr) {
				continue
			}
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(addr.Unmap().String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		return nil, lastErr
	}
	transport.ResponseHeaderTimeout = 30 * time.Second
	transport.MaxIdleConnsPerHost = 2
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("the host sent the request on too many times")
			}
			return nil
		},
	}
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// public reports whether an address belongs to the open internet.
func public(addr netip.Addr) bool {
	addr = addr.Unmap()
	return addr.IsValid() && !addr.IsLoopback() && !addr.IsPrivate() && !addr.IsLinkLocalUnicast() &&
		!addr.IsLinkLocalMulticast() && !addr.IsMulticast() && !addr.IsUnspecified() && !cgnat.Contains(addr)
}

// request sends a GET. The token only ever goes to the host itself; Go
// drops it again should the host send the request on to another domain.
func (c *client) request(ctx context.Context, address string, headers map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRefused, err)
	}
	if req.URL.Scheme != "https" && req.URL.Scheme != "http" {
		return nil, fmt.Errorf("%w: %s", ErrRefused, req.URL.Scheme)
	}
	req.Header.Set("User-Agent", c.userAgent)
	for name, value := range c.headers {
		req.Header.Set(name, value)
	}
	for name, value := range headers {
		if value != "" {
			req.Header.Set(name, value)
		}
	}
	if c.authorization != "" && strings.EqualFold(req.URL.Hostname(), c.host) {
		req.Header.Set("Authorization", c.authorization)
	}
	res, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, ErrRefused) {
			return nil, fmt.Errorf("%w: %s", ErrRefused, req.URL.Hostname())
		}
		// The error of the HTTP client names the address; a token is never
		// part of an address here, so it is safe to pass on.
		return nil, fmt.Errorf("ask %s: %w", req.URL.Hostname(), err)
	}
	c.noteBudget(res.Header)
	if err := statusError(res); err != nil {
		drain(res.Body)
		return nil, err
	}
	return res, nil
}

// statusError turns the status of an answer into one of the errors of
// this package; nil for an answer with content.
func statusError(res *http.Response) error {
	switch status := res.StatusCode; {
	case status == http.StatusNotModified:
		return ErrNotModified
	case status >= 200 && status < 300:
		return nil
	case status == http.StatusTooManyRequests, status == http.StatusForbidden && limited(res.Header):
		return &RateLimitError{Until: resetTime(res.Header)}
	case status == http.StatusUnauthorized:
		return ErrUnauthorized
	case status == http.StatusForbidden:
		return ErrForbidden
	case status == http.StatusNotFound, status == http.StatusGone:
		return ErrNotFound
	default:
		return &StatusError{Status: status}
	}
}

// limited reports whether a refusal is about the rate limit.
func limited(h http.Header) bool {
	return h.Get("Retry-After") != "" || h.Get("X-RateLimit-Remaining") == "0" || h.Get("RateLimit-Remaining") == "0"
}

// resetTime reads when the host takes requests again; a minute from now
// when it does not say.
func resetTime(h http.Header) time.Time {
	if seconds, err := strconv.Atoi(h.Get("Retry-After")); err == nil && seconds >= 0 {
		return time.Now().Add(time.Duration(seconds) * time.Second)
	}
	for _, name := range []string{"X-RateLimit-Reset", "RateLimit-Reset"} {
		if epoch, err := strconv.ParseInt(h.Get(name), 10, 64); err == nil && epoch > 0 {
			return time.Unix(epoch, 0)
		}
	}
	return time.Now().Add(time.Minute)
}

// noteBudget remembers what an answer said about the rate limit.
func (c *client) noteBudget(h http.Header) {
	for _, prefix := range []string{"X-RateLimit-", "RateLimit-"} {
		remaining, err := strconv.Atoi(h.Get(prefix + "Remaining"))
		if err != nil {
			continue
		}
		budget := Budget{Known: true, Remaining: remaining}
		if epoch, err := strconv.ParseInt(h.Get(prefix+"Reset"), 10, 64); err == nil && epoch > 0 {
			budget.Reset = time.Unix(epoch, 0)
		}
		c.mu.Lock()
		c.budget = budget
		c.mu.Unlock()
		return
	}
}

// Budget reports the rate limit as of the last answer.
func (c *client) Budget() Budget {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.budget
}

// json asks for a JSON document and decodes it into out. With an ETag the
// host may answer ErrNotModified. It returns the ETag of the answer.
func (c *client) json(ctx context.Context, address, etag string, out any) (string, error) {
	res, err := c.request(ctx, address, map[string]string{"If-None-Match": etag})
	if err != nil {
		return "", err
	}
	defer drain(res.Body)
	if err := json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(out); err != nil {
		return "", fmt.Errorf("read the answer of %s: %w", c.host, err)
	}
	return res.Header.Get("ETag"), nil
}

// open asks for the content of a file.
func (c *client) open(ctx context.Context, file File) (io.ReadCloser, int64, error) {
	if file.location == "" {
		return nil, 0, fmt.Errorf("%w: the file has no address", ErrRefused)
	}
	res, err := c.request(ctx, file.location, map[string]string{"Accept": file.accept})
	if err != nil {
		return nil, 0, err
	}
	size := res.ContentLength
	if size < 0 {
		size = -1
	}
	return res.Body, size, nil
}

// decodeBody reads a JSON answer and closes it.
func decodeBody(body io.ReadCloser, out any) error {
	defer drain(body)
	if err := json.NewDecoder(io.LimitReader(body, maxAnswer)).Decode(out); err != nil {
		return fmt.Errorf("read the answer of the host: %w", err)
	}
	return nil
}

// drain empties and closes a body so the connection can be used again.
func drain(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 64<<10))
	_ = body.Close()
}

// withQuery appends query parameters, leaving out empty ones.
func withQuery(address string, pairs ...string) string {
	values := url.Values{}
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			values.Set(pairs[i], pairs[i+1])
		}
	}
	if len(values) == 0 {
		return address
	}
	return address + "?" + values.Encode()
}
