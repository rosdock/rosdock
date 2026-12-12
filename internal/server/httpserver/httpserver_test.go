package httpserver

import (
	"bufio"
	"bytes"
	"encoding/json"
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
	h, err := NewHandler([]Route{{Method: "GET", Path: "/healthz", Class: Public, Handler: Healthz}}, Options{})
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

type fakeGuard struct{ seen []Class }

func (g *fakeGuard) Wrap(c Class, h http.Handler) http.Handler {
	g.seen = append(g.seen, c)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Class", c.String())
		h.ServeHTTP(w, r)
	})
}

func ok(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "done") }

func do(t *testing.T, h http.Handler, method, target, host string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, target, nil)
	if host != "" {
		r.Host = host
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestUnknownPathsAndUI(t *testing.T) {
	ui := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "shell") })
	h, err := NewHandler([]Route{{Method: "GET", Path: "/healthz", Class: Public, Handler: Healthz}}, Options{UI: ui})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		method, path string
		status       int
		body         string
	}{
		{"GET", "/", 200, "shell"},
		{"GET", "/audit", 200, "shell"},
		{"HEAD", "/settings/x", 200, ""},
		{"POST", "/", 405, "http.method_not_allowed"},
		{"GET", "/api/v1/agents", 404, `"code":"http.not_found"`},
		{"POST", "/api/anything", 404, "http.not_found"},
		{"GET", "/api", 404, "http.not_found"},
		{"GET", "/agent", 404, "http.not_found"},
		{"GET", "/agent/v1/poll", 404, "http.not_found"},
		{"POST", "/healthz", 405, ""},
		{"GET", "/healthz/x", 200, "shell"},
	} {
		w := do(t, h, c.method, c.path, "")
		if w.Code != c.status || !strings.Contains(w.Body.String(), c.body) {
			t.Errorf("%s %s: %d %q", c.method, c.path, w.Code, w.Body.String())
		}
		if strings.HasPrefix(c.path, "/api/") && w.Header().Get("Content-Type") != "application/json" {
			t.Errorf("%s %s: content type %q", c.method, c.path, w.Header().Get("Content-Type"))
		}
	}
	// Without a UI every other path is 404.
	h, _ = NewHandler(nil, Options{})
	if w := do(t, h, "GET", "/", ""); w.Code != 404 {
		t.Errorf("no UI: %d", w.Code)
	}
}

// M-AUTH-09: an invalid route table stops the start.
func TestRouteTableValidation(t *testing.T) {
	g := &fakeGuard{}
	bad := [][]Route{
		{{Method: "GET", Path: "/api/x", Handler: ok}},                                // no class
		{{Method: "GET", Path: "/api/x", Class: 99, Handler: ok}},                     // unknown class
		{{Method: "GET", Path: "/api/x", Class: Session}},                             // no handler
		{{Method: "GET", Path: "api/x", Class: Session, Handler: ok}},                 // no leading slash
		{{Method: "GET", Path: "/api/x", Class: Public, Handler: ok}},                 // public outside the list
		{{Method: "GET", Path: "/api/confirm/x", Class: Session, Handler: ok}},        // confirm path without confirm
		{{Method: "GET", Path: "/api/x", Class: Confirm, Handler: ok}},                // confirm outside the path
		{{Method: "POST", Path: "/api/confirm/x", Class: Reconfirm, Handler: ok}},     // reconfirm elsewhere
		{{Method: "POST", Path: "/api/confirm/session", Class: Confirm, Handler: ok}}, // the grant route as confirm
		{{Method: "GET", Path: "/api/x", Class: Session, Handler: ok}, {Method: "GET", Path: "/api/x", Class: Session, Handler: ok}},
	}
	for i, routes := range bad {
		if _, err := NewHandler(routes, Options{Guard: g}); err == nil {
			t.Errorf("routes %d accepted", i)
		}
	}
	if _, err := NewHandler([]Route{{Method: "GET", Path: "/api/x", Class: Session, Handler: ok}}, Options{}); err == nil {
		t.Error("session route without guard accepted")
	}
	good := []Route{
		{Method: "GET", Path: "/healthz", Class: Public, Handler: Healthz},
		{Method: "POST", Path: "/api/auth/login", Class: Public, Handler: ok},
		{Method: "GET", Path: "/api/x", Class: Session, Handler: ok},
		{Method: "POST", Path: "/api/confirm/session", Class: Reconfirm, Handler: ok},
		{Method: "POST", Path: "/api/confirm/x", Class: Confirm, Handler: ok},
	}
	h, err := NewHandler(good, Options{Guard: g})
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"/api/x": "session", "/api/confirm/x": "confirm", "/api/confirm/session": "reconfirm"} {
		method := "POST"
		if path == "/api/x" {
			method = "GET"
		}
		if w := do(t, h, method, path, ""); w.Header().Get("X-Class") != want || w.Body.String() != "done" {
			t.Errorf("%s: class %q body %q", path, w.Header().Get("X-Class"), w.Body.String())
		}
	}
	if w := do(t, h, "GET", "/healthz", ""); w.Header().Get("X-Class") != "" {
		t.Error("public route went through the guard")
	}
}

// M-AUTH-12: only the host of the UI address, except /healthz and the agent paths.
func TestHostCheck(t *testing.T) {
	ui := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "shell") })
	h, err := NewHandler([]Route{{Method: "GET", Path: "/healthz", Class: Public, Handler: Healthz}},
		Options{UIURL: "https://rosdock.example.com", UI: ui})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path, host string
		status     int
	}{
		{"/", "rosdock.example.com", 200},
		{"/", "ROSDOCK.example.com", 200},
		{"/", "rosdock.example.com:443", 200},
		{"/", "rosdock.example.com:8443", 421},
		{"/", "evil.example", 421},
		{"/", "192.168.88.1", 421},
		{"/", "", 421},
		{"/api/auth/session", "evil.example", 421},
		{"/healthz", "localhost:8080", 200},
		{"/agent/v1/poll", "rosdock.vpn2.fritz.box", 404},
		// Escaped: the mux would not route these to the agent paths; the Host counts.
		{"/agent%2Fv1%2Fpoll", "evil.example", 421},
		{"/%61gent/v1/poll", "evil.example", 421},
		{"/health%7A", "evil.example", 421},
	} {
		if w := do(t, h, "GET", c.path, c.host); w.Code != c.status {
			t.Errorf("%s with Host %q: %d, want %d", c.path, c.host, w.Code, c.status)
		}
	}
	// X-Forwarded-Host is never used, and a rebinding page gets nothing.
	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "evil.example"
	r.Header.Set("X-Forwarded-Host", "rosdock.example.com")
	r.Header.Set("Origin", "http://evil.example")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 421 || strings.Contains(w.Body.String(), "shell") {
		t.Errorf("forwarded host accepted: %d %q", w.Code, w.Body.String())
	}

	h, _ = NewHandler(nil, Options{UIURL: "http://127.0.0.1:8080", UI: ui})
	if w := do(t, h, "GET", "/", "127.0.0.1:8080"); w.Code != 200 {
		t.Errorf("loopback with port: %d", w.Code)
	}
	if w := do(t, h, "GET", "/", "localhost:8080"); w.Code != 421 {
		t.Errorf("other name for loopback: %d", w.Code)
	}
}

// M-UI-01: headers on every API answer.
func TestSecurityHeaders(t *testing.T) {
	h, _ := NewHandler(nil, Options{})
	w := do(t, h, "GET", "/api/x", "")
	want := map[string]string{
		"X-Content-Type-Options":       "nosniff",
		"Referrer-Policy":              "same-origin",
		"Content-Security-Policy":      APIPolicy,
		"Cache-Control":                "no-store",
		"X-Frame-Options":              "DENY",
		"Permissions-Policy":           PermissionsPolicy,
		"Cross-Origin-Opener-Policy":   "same-origin",
		"Cross-Origin-Resource-Policy": "same-origin",
	}
	for k, v := range want {
		if got := w.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if w.Header().Get("Strict-Transport-Security") != "" {
		t.Error("HSTS set although rosdock does no TLS")
	}
}

func TestOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://Rosdock.Example.com":     "https://rosdock.example.com",
		"https://rosdock.example.com:443": "https://rosdock.example.com",
		"https://rosdock.example.com/":    "https://rosdock.example.com",
		"http://localhost:8080":           "http://localhost:8080",
		"http://[::1]:8080":               "http://[::1]:8080",
	} {
		if got := Origin(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

func TestReadJSON(t *testing.T) {
	type body struct {
		A string `json:"a"`
	}
	cases := []struct {
		ctype, body string
		status      int
	}{
		{"application/json", `{"a":"x"}`, 0},
		{"application/json; charset=utf-8", `{"a":"x"}`, 0},
		{"text/plain", `{"a":"x"}`, 415},
		{"application/x-www-form-urlencoded", `a=x`, 415},
		{"", `{"a":"x"}`, 415},
		{"application/json", `{"a":"x","b":1}`, 400},
		{"application/json", `{"a":"x"}{"a":"y"}`, 400},
		{"application/json", `{"a":"x"} x`, 400},
		{"application/json", `[1]`, 400},
		{"application/json", `{"a":"` + strings.Repeat("x", 2000) + `"}`, 413},
	}
	for _, c := range cases {
		r := httptest.NewRequest("POST", "/", strings.NewReader(c.body))
		if c.ctype != "" {
			r.Header.Set("Content-Type", c.ctype)
		}
		w := httptest.NewRecorder()
		var v body
		okay := ReadJSON(w, r, 1024, &v)
		if (c.status == 0) != okay || (c.status != 0 && w.Code != c.status) {
			t.Errorf("%q %q: ok=%v status %d, want %d", c.ctype, c.body, okay, w.Code, c.status)
		}
	}
}

// FuzzReadJSON: a body is accepted only as one JSON object of at most the limit, with the
// JSON content type; anything else gets 400, 413 or 415 with an error code (prompt 10).
func FuzzReadJSON(f *testing.F) {
	f.Add("application/json", []byte(`{"a":"x"}`))
	f.Add("application/json; charset=utf-8", []byte(`{"a":"x"} {}`))
	f.Add("text/plain", []byte(`{}`))
	f.Add("application/json", []byte(`{"a":"x","b":true}`))
	f.Add("application/json", []byte(`{"a":"`+strings.Repeat("x", 100)+`"}`))
	f.Add("application/JSON ; x=y", []byte("{\"a\":\"\\u0000\"}  \n"))
	f.Fuzz(func(t *testing.T, ctype string, body []byte) {
		const limit = 64
		r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
		r.Header.Set("Content-Type", ctype)
		w := httptest.NewRecorder()
		var v struct {
			A string `json:"a"`
		}
		if ReadJSON(w, r, limit, &v) {
			if len(body) > limit || !json.Valid(body) || w.Body.Len() != 0 {
				t.Fatalf("%q %q: accepted", ctype, body)
			}
			return
		}
		var e struct {
			Error APIError `json:"error"`
		}
		if (w.Code != 400 && w.Code != 413 && w.Code != 415) || json.Unmarshal(w.Body.Bytes(), &e) != nil || !strings.HasPrefix(e.Error.Code, "http.") {
			t.Fatalf("%q %q: %d %s", ctype, body, w.Code, w.Body)
		}
	})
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
