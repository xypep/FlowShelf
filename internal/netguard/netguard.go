// Package netguard keeps outgoing requests that a member or an admin
// names from reaching the network the server sits in (SSRF): connections
// go to public addresses only, plus hosts the caller trusts.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"
)

// ErrRefused is returned for an address this server does not connect to.
var ErrRefused = errors.New("address not allowed")

// MaxRedirects is how often one request may be sent on.
const MaxRedirects = 5

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// Public reports whether an address belongs to the open internet.
func Public(addr netip.Addr) bool {
	addr = addr.Unmap()
	return addr.IsValid() && !addr.IsLoopback() && !addr.IsPrivate() && !addr.IsLinkLocalUnicast() &&
		!addr.IsLinkLocalMulticast() && !addr.IsMulticast() && !addr.IsUnspecified() && !cgnat.Contains(addr)
}

// Client builds an HTTP client that connects to public addresses and to
// the trusted hosts only. Behind an outgoing proxy (HTTPS_PROXY …) every
// connection goes to the proxy, which is trusted and decides itself what
// can be reached; CheckURL adds what can be checked before that.
func Client(trusted ...string) *http.Client {
	allowed := map[string]bool{}
	for _, host := range trusted {
		allowed[strings.ToLower(host)] = true
	}
	// The proxy is trusted on its own port only: a proxy on 127.0.0.1
	// must not open every other port of the machine.
	proxies := map[string]bool{}
	for _, address := range proxyAddresses() {
		proxies[address] = true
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
		trusted := allowed[strings.ToLower(name)] || proxies[strings.ToLower(net.JoinHostPort(name, port))]
		var lastErr error = fmt.Errorf("%w: %s", ErrRefused, name)
		for _, addr := range addrs {
			if !trusted && !Public(addr) {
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
			if len(via) >= MaxRedirects {
				return errors.New("the host sent the request on too many times")
			}
			return nil
		},
	}
}

// proxyAddresses are host:port of the configured outgoing proxies.
func proxyAddresses() []string {
	var out []string
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		u, err := url.Parse(os.Getenv(name))
		if err != nil || u.Hostname() == "" {
			continue
		}
		port := u.Port()
		if port == "" {
			port = map[string]string{"https": "443", "socks5": "1080"}[u.Scheme]
			if port == "" {
				port = "80"
			}
		}
		out = append(out, strings.ToLower(net.JoinHostPort(u.Hostname(), port)))
	}
	return out
}

// CheckURL refuses an address that is plainly not on the open internet:
// another scheme than http(s), a user name or password in it, a local
// host name, an address literal or a name that resolves to a private
// address. It is a check before the request – also when a proxy makes
// the connection – and for every redirect; the dial guard of Client is
// the one that cannot be talked around.
func CheckURL(ctx context.Context, u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("%w: scheme %q", ErrRefused, u.Scheme)
	}
	if u.User != nil {
		return fmt.Errorf("%w: credentials in the address", ErrRefused)
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return fmt.Errorf("%w: no host", ErrRefused)
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".lan") || strings.HasSuffix(host, ".home.arpa") {
		return fmt.Errorf("%w: %s", ErrRefused, host)
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if !Public(addr) {
			return fmt.Errorf("%w: %s", ErrRefused, host)
		}
		return nil
	}
	if !strings.Contains(host, ".") {
		// A single label only means something inside a network.
		return fmt.Errorf("%w: %s", ErrRefused, host)
	}
	// Behind a proxy the name may not resolve here; then the proxy decides.
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil
	}
	for _, addr := range addrs {
		if !Public(addr) {
			return fmt.Errorf("%w: %s", ErrRefused, host)
		}
	}
	return nil
}
