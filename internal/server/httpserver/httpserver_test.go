package httpserver

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func handler(t *testing.T) http.Handler {
	t.Helper()
	h, err := NewHandler(Routes())
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// TestHealthz: /healthz returns only "ok", and its headers carry nothing else (M-AUTH-10).
func TestHealthz(t *testing.T) {
	srv := httptest.NewServer(handler(t))
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != "ok" {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	want := map[string]string{
		"Content-Type":            "text/plain; charset=utf-8",
		"Content-Length":          "2",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "same-origin",
		"Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'",
		"Cache-Control":           "no-store",
		"Date":                    "",
	}
	var got []string
	for k := range resp.Header {
		got = append(got, k)
		w, ok := want[k]
		if !ok {
			t.Errorf("unexpected header %s: %q", k, resp.Header.Get(k))
			continue
		}
		if w != "" && resp.Header.Get(k) != w {
			t.Errorf("%s = %q, want %q", k, resp.Header.Get(k), w)
		}
	}
	slices.Sort(got)
	if len(got) != len(want) {
		t.Errorf("headers = %v", got)
	}
}

func TestEverythingElseIsNotFound(t *testing.T) {
	srv := httptest.NewServer(handler(t))
	defer srv.Close()
	cases := []struct{ method, path string }{
		{"GET", "/"}, {"GET", "/healthz/"}, {"GET", "/healthz/x"}, {"POST", "/healthz"},
		{"DELETE", "/healthz"}, {"GET", "/api/v1/agents"}, {"GET", "/../etc/passwd"}, {"GET", "/HEALTHZ"},
	}
	for _, c := range cases {
		req, _ := http.NewRequest(c.method, srv.URL+c.path, nil)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound || strings.Contains(string(body), "ok") {
			t.Errorf("%s %s: %d %q", c.method, c.path, resp.StatusCode, body)
		}
		if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s %s: headers missing", c.method, c.path)
		}
	}
}

func TestRouteWithoutClassStopsStart(t *testing.T) {
	bad := [][]Route{
		{{Method: "GET", Path: "/x", Handler: healthz}},            // no class
		{{Method: "GET", Path: "/x", Class: 99, Handler: healthz}}, // unknown class
		{{Method: "GET", Path: "/x", Class: Public}},               // no handler
		{{Method: "GET", Path: "/x", Class: Public, Handler: healthz}, {Method: "GET", Path: "/x", Class: Public, Handler: healthz}},
	}
	for i, routes := range bad {
		if _, err := NewHandler(routes); err == nil {
			t.Errorf("routes %d accepted", i)
		}
	}
}

// TestRoutesHaveClasses enumerates every route and checks its class (architecture 7).
func TestRoutesHaveClasses(t *testing.T) {
	for _, r := range Routes() {
		if r.Class != Public {
			t.Errorf("%s %s: class %d", r.Method, r.Path, r.Class)
		}
	}
	if len(Routes()) != 1 {
		t.Errorf("A1 has exactly one route, /healthz; got %d", len(Routes()))
	}
}

func serve(t *testing.T, readHeaderTimeout time.Duration) string {
	t.Helper()
	srv := New("127.0.0.1:0", handler(t), nil)
	srv.ReadHeaderTimeout = readHeaderTimeout
	srv.ReadTimeout = 2 * readHeaderTimeout
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}

// TestSlowHeadersTimeOut: a client that never finishes its headers is cut off (M-AVAIL-01).
func TestSlowHeadersTimeOut(t *testing.T) {
	addr := serve(t, 200*time.Millisecond)
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("GET /healthz HTTP/1.1\r\nHost: x\r\n")); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	start := time.Now()
	_, err = io.ReadAll(conn)
	if err != nil {
		t.Fatalf("connection not closed by the server: %v", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("closed after %v", d)
	}
}

// TestSlowBodyTimesOut: a client that announces a body and trickles it is cut off, also on
// /healthz, which never reads the body (M-AVAIL-01).
func TestSlowBodyTimesOut(t *testing.T) {
	addr := serve(t, 200*time.Millisecond)
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("GET /healthz HTTP/1.1\r\nHost: x\r\nContent-Length: 100000\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	closed := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, conn) // returns when the server closes the connection
		close(closed)
	}()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-closed:
			if d := time.Since(start); d > 3*time.Second {
				t.Errorf("closed after %v", d)
			}
			return
		case <-tick.C:
			if time.Since(start) > 5*time.Second {
				t.Fatal("connection still open after 5 s of trickling")
			}
			_, _ = conn.Write([]byte("a"))
		}
	}
}

func TestLargeHeadersRefused(t *testing.T) {
	addr := serve(t, time.Second)
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	big := strings.Repeat("a", MaxHeaderBytes+8192)
	_, _ = conn.Write([]byte("GET /healthz HTTP/1.1\r\nHost: x\r\nX-Big: " + big + "\r\n\r\n"))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
		t.Errorf("status %d, want 431", resp.StatusCode)
	}
}

func TestServerLimits(t *testing.T) {
	s := New(":8080", handler(t), nil)
	if s.ReadHeaderTimeout != ReadHeaderTimeout || s.ReadTimeout != ReadTimeout || s.MaxHeaderBytes != MaxHeaderBytes || s.IdleTimeout != IdleTimeout {
		t.Errorf("limits not set: %+v", s)
	}
}
