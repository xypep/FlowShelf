package netguard

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"
)

func TestPublic(t *testing.T) {
	for address, want := range map[string]bool{
		"93.184.216.34": true, "2606:4700::1111": true,
		"127.0.0.1": false, "::1": false, "10.0.0.8": false, "172.16.4.1": false, "192.168.1.10": false,
		"169.254.169.254": false, "fe80::1": false, "fc00::1": false, "100.64.0.1": false, "0.0.0.0": false,
		"::ffff:127.0.0.1": false, "224.0.0.1": false,
	} {
		if got := Public(netip.MustParseAddr(address)); got != want {
			t.Errorf("Public(%s) = %v, want %v", address, got, want)
		}
	}
}

func TestCheckURL(t *testing.T) {
	ctx := context.Background()
	for raw, allowed := range map[string]bool{
		"https://93.184.216.34/page":       true,
		"http://[2606:4700::1111]/":        true,
		"ftp://example.org/file":           false,
		"file:///etc/passwd":               false,
		"https://user:pw@93.184.216.34/":   false,
		"http://127.0.0.1:8080/admin":      false,
		"http://[::1]/":                    false,
		"http://169.254.169.254/latest":    false,
		"http://10.1.2.3/":                 false,
		"http://localhost/":                false,
		"http://LOCALHOST./":               false,
		"http://app.localhost/":            false,
		"http://printer.local/":            false,
		"http://metadata.google.internal/": false,
		"http://nas.lan/":                  false,
		"http://intranet/":                 false,
		"http:///no-host":                  false,
		"javascript:alert(1)":              false,
		"http://0x7f000001/":               false,
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		err = CheckURL(ctx, u)
		if allowed && err != nil {
			t.Errorf("%s refused: %v", raw, err)
		}
		if !allowed && !errors.Is(err, ErrRefused) {
			t.Errorf("%s = %v, want ErrRefused", raw, err)
		}
	}
}

func TestClientConnectsToPublicAddressesOnly(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("https_proxy", "")
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("http_proxy", "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("inside")) }))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)

	if _, err := Client().Get(srv.URL); !errors.Is(err, ErrRefused) {
		t.Errorf("loopback server reached: %v", err)
	}
	// A host the caller trusts may be local.
	res, err := Client(u.Hostname()).Get(srv.URL)
	if err != nil {
		t.Fatalf("trusted host refused: %v", err)
	}
	res.Body.Close()

	// Behind a proxy on loopback, its port is reachable – no other port.
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("proxy")) }))
	defer proxy.Close()
	t.Setenv("HTTPS_PROXY", proxy.URL)
	if _, err := Client().Get(srv.URL); !errors.Is(err, ErrRefused) {
		t.Errorf("other loopback port reached behind a loopback proxy: %v", err)
	}
	res, err = Client().Get(proxy.URL)
	if err != nil {
		t.Fatalf("proxy port refused: %v", err)
	}
	res.Body.Close()
	t.Setenv("HTTPS_PROXY", "")

	// Redirects are counted.
	hops := 0
	var loop *httptest.Server
	loop = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hops++
		http.Redirect(w, r, loop.URL+"/again", http.StatusFound)
	}))
	defer loop.Close()
	lu, _ := url.Parse(loop.URL)
	if _, err := Client(lu.Hostname()).Get(loop.URL); err == nil || hops != MaxRedirects {
		t.Errorf("redirect loop: err %v after %d hops, want stop after %d", err, hops, MaxRedirects)
	}
}
