package netx

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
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
