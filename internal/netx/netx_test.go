package netx

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type counting struct {
	hits atomic.Int32
	h    http.HandlerFunc
}

func (c *counting) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.hits.Add(1)
	c.h(w, r)
}

func server(t *testing.T, h http.HandlerFunc) (*httptest.Server, *counting) {
	t.Helper()
	c := &counting{h: h}
	s := httptest.NewServer(c)
	t.Cleanup(s.Close)
	return s, c
}

func hostOf(s *httptest.Server) string {
	return strings.TrimPrefix(s.URL, "http://")
}

func TestPolicyValidation(t *testing.T) {
	bad := []Policy{
		{},
		{Name: "x", Schemes: []string{"http"}, Hosts: []string{"a"}},                                         // no timeout
		{Name: "x", Schemes: []string{"http"}, Timeout: time.Second},                                         // no hosts
		{Name: "x", Schemes: []string{"http"}, Hosts: []string{"Example.com"}, Timeout: time.Second},         // uppercase
		{Name: "x", Hosts: []string{"a"}, Timeout: time.Second},                                              // no schemes
		{Name: "x", Schemes: []string{"http"}, Hosts: []string{""}, Timeout: time.Second},                    // empty host
		{Name: "x", Schemes: []string{"http"}, Hosts: []string{"a"}, Timeout: time.Second, MaxRedirects: -1}, // negative
	}
	for i, p := range bad {
		if _, err := NewClient(p); err == nil {
			t.Errorf("policy %d accepted", i)
		}
	}
}

// TestDestinationChecked: requests outside the policy are refused before anything is sent
// (M-NET-03).
func TestDestinationChecked(t *testing.T) {
	allowed, _ := server(t, func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "ok") })
	other, otherHits := server(t, func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "other") })
	c, err := NewClient(Policy{Name: "test", Schemes: []string{"http"}, Hosts: []string{hostOf(allowed)}, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Get(allowed.URL + "/x")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	refused := []string{
		other.URL + "/x", // same host, other port
		strings.Replace(other.URL, "127.0.0.1", "localhost", 1), // other name
		"https://" + hostOf(allowed) + "/x",                     // other scheme
		"http://user:pw@" + hostOf(allowed) + "/x",              // credentials
		"ftp://" + hostOf(allowed) + "/x",
	}
	for _, u := range refused {
		resp, err := c.Get(u)
		if err == nil {
			_ = resp.Body.Close()
		}
		if !errors.Is(err, ErrDestination) {
			t.Errorf("%s: err = %v, want ErrDestination", u, err)
		}
	}
	if n := otherHits.hits.Load(); n != 0 {
		t.Errorf("refused destination received %d requests", n)
	}
}

func TestRedirects(t *testing.T) {
	other, otherHits := server(t, func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "other") })
	var allowed *httptest.Server
	allowed, _ = server(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/away":
			http.Redirect(w, r, other.URL+"/", http.StatusFound)
		case "/here":
			http.Redirect(w, r, "/final", http.StatusFound)
		default:
			_, _ = io.WriteString(w, "final")
		}
	})
	p := Policy{Name: "test", Schemes: []string{"http"}, Hosts: []string{hostOf(allowed)}, Timeout: 5 * time.Second, MaxRedirects: 2}
	c, err := NewClient(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(allowed.URL + "/away"); !errors.Is(err, ErrDestination) {
		t.Errorf("redirect away: %v", err)
	}
	if otherHits.hits.Load() != 0 {
		t.Error("redirect target outside the policy was contacted")
	}
	resp, err := c.Get(allowed.URL + "/here")
	if err != nil {
		t.Fatalf("redirect within the policy: %v", err)
	}
	_ = resp.Body.Close()

	p.MaxRedirects = 0
	c, _ = NewClient(p)
	if _, err := c.Get(allowed.URL + "/here"); !errors.Is(err, ErrDestination) {
		t.Errorf("redirect with MaxRedirects 0: %v", err)
	}
}

func TestUnixClient(t *testing.T) {
	allowAll := func(*http.Request) error { return nil }
	if _, err := NewUnixClient("relative.sock", allowAll); err == nil {
		t.Error("relative socket accepted")
	}
	sock := filepath.Join(t.TempDir(), "d.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "http://example.com/", http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, "OK")
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })

	if _, err := NewUnixClient(sock, nil); err == nil {
		t.Error("client without check accepted")
	}
	refuse := errors.New("refused by check")
	var hits atomic.Int32
	c, err := NewUnixClient(sock, func(r *http.Request) error {
		if r.URL.Path == "/forbidden" {
			return refuse
		}
		hits.Add(1)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Whatever the host says, the request goes to the socket.
	for _, u := range []string{"http://docker/_ping", "http://example.com/_ping", "http://10.0.0.1:2375/_ping"} {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", u, err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if string(b) != "OK" {
			t.Errorf("%s: %q", u, b)
		}
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/redirect", nil)
	if _, err := c.Do(req); !errors.Is(err, ErrDestination) {
		t.Errorf("redirect followed: %v", err)
	}
	req, _ = http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/forbidden", nil)
	if _, err := c.Do(req); !errors.Is(err, refuse) {
		t.Errorf("check not applied: %v", err)
	}
	req, _ = http.NewRequestWithContext(ctx, http.MethodGet, "https://docker/_ping", nil)
	if _, err := c.Do(req); !errors.Is(err, ErrDestination) {
		t.Errorf("https accepted: %v", err)
	}
}

func TestIsPublic(t *testing.T) {
	for _, s := range []string{"1.1.1.1", "8.8.8.8", "140.82.112.3", "2606:4700:4700::1111", "2a00:1450:4001::1", "64:ff9b::808:808"} {
		if !IsPublic(netip.MustParseAddr(s)) {
			t.Errorf("%s: not public", s)
		}
	}
	for _, s := range []string{
		"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "0.0.0.0", "0.1.2.3",
		"100.64.0.1", "192.0.0.8", "192.0.2.1", "192.88.99.1", "198.18.0.1", "198.51.100.1", "203.0.113.1",
		"224.0.0.1", "239.1.1.1", "240.0.0.1", "255.255.255.255",
		"::", "::1", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "::127.0.0.1", "fe80::1", "fe80::1%eth0", "fc00::1", "fd12::1",
		"fec0::1", "ff02::1", "2001:db8::1", "2001::1", "2002:a00:1::1", "64:ff9b::a00:1", "64:ff9b::7f00:1",
		"64:ff9b:1::1", "100::1", "3fff::1", "5f00::1",
	} {
		if IsPublic(netip.MustParseAddr(s)) {
			t.Errorf("%s: public", s)
		}
	}
}

// TestPublicOnly: a destination of the policy that resolves to a loopback address is refused
// before any connection, whether named by address or by name.
func TestPublicOnly(t *testing.T) {
	s, hits := server(t, func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "ok") })
	_, port, _ := net.SplitHostPort(hostOf(s))
	for _, host := range []string{"127.0.0.1", "localhost"} {
		c, err := NewClient(Policy{Name: "registry", Schemes: []string{"http"}, Hosts: []string{host}, Timeout: 5 * time.Second, PublicOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.Get("http://" + net.JoinHostPort(host, port) + "/")
		if err == nil {
			_ = resp.Body.Close()
		}
		if !errors.Is(err, ErrDestination) {
			t.Errorf("%s: err = %v, want ErrDestination", host, err)
		}
	}
	if n := hits.hits.Load(); n != 0 {
		t.Errorf("refused destination received %d requests", n)
	}
	// The guard checks too when a proxy resolves the name.
	g := &guard{policy: Policy{Name: "registry", Schemes: []string{"http"}, Hosts: []string{"localhost"}, PublicOnly: true, Proxy: true}}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://localhost/", nil)
	if err := g.check(req); !errors.Is(err, ErrDestination) {
		t.Errorf("guard with proxy: %v", err)
	}
}

func TestWildcardHosts(t *testing.T) {
	for _, c := range []struct {
		pattern, host string
		want          bool
	}{
		{"*.quay.io", "cdn01.quay.io", true},
		{"*.quay.io", "quay.io", false},
		{"*.quay.io", "a.b.quay.io", false},
		{"*.quay.io", "evilquay.io", false},
		{"*.quay.io", "cdn01.quay.io.evil.com", false},
		{"*-docker.pkg.dev", "europe-west4-docker.pkg.dev", true},
		{"*-docker.pkg.dev", "-docker.pkg.dev", false},
		{"*-docker.pkg.dev", "x.y-docker.pkg.dev", false},
		{"*.cloudfront.net", "d2glxqk2uabbnd.cloudfront.net", true},
		{"*.cloudfront.net", "a_b.cloudfront.net", false},
		{"ghcr.io", "ghcr.io", true},
		{"ghcr.io", "x.ghcr.io", false},
	} {
		if got := MatchHost(c.pattern, c.host); got != c.want {
			t.Errorf("MatchHost(%q, %q) = %v", c.pattern, c.host, got)
		}
	}
	for _, h := range []string{"*", "*.", "*.io", "a*.b.c", "*.*.c", "x.*.c", "*a.b.c"} {
		if _, err := NewClient(Policy{Name: "x", Schemes: []string{"https"}, Hosts: []string{h}, Timeout: time.Second}); err == nil {
			t.Errorf("pattern %q accepted", h)
		}
	}
	p := Policy{Hosts: []string{"*.quay.io", "ghcr.io:443"}}
	if !p.allows("cdn01.quay.io:443", "cdn01.quay.io") || !p.allows("ghcr.io:443", "ghcr.io") || p.allows("ghcr.io:8443", "ghcr.io") {
		t.Error("allows")
	}
}

func TestRedirectHook(t *testing.T) {
	var allowed *httptest.Server
	allowed, _ = server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/here" {
			http.Redirect(w, r, "/final", http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, "final")
	})
	hookErr := errors.New("refused by hook")
	var seen string
	c, err := NewClient(Policy{Name: "test", Schemes: []string{"http"}, Hosts: []string{hostOf(allowed)}, Timeout: 5 * time.Second, MaxRedirects: 2,
		Redirect: func(req *http.Request, via []*http.Request) error {
			seen = via[0].URL.Path + ">" + req.URL.Path
			return hookErr
		}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(allowed.URL + "/here"); !errors.Is(err, hookErr) || seen != "/here>/final" {
		t.Errorf("hook: err %v, seen %q", err, seen)
	}
}
