package events

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// testHub serves the hub; the header X-Session picks the session, X-Dead ends it.
func testHub(t *testing.T, readTimeout time.Duration) (*Hub, *httptest.Server, *atomic.Bool) {
	t.Helper()
	dead := &atomic.Bool{}
	h := New(Options{
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version: "1.2.3", Commit: "abc",
		Session: func(r *http.Request) ([32]byte, bool) {
			v := r.Header.Get("X-Session")
			var k [32]byte
			copy(k[:], v)
			return k, v != ""
		},
		Alive: func(*http.Request) bool { return !dead.Load() },
		Snapshots: map[string]func(context.Context) (any, error){
			TopicNav: func(context.Context) (any, error) { return map[string]int{"errors": 3}, nil },
		},
	})
	h.heartbeat = 50 * time.Millisecond
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ReadTimeout = readTimeout
	srv.Start()
	t.Cleanup(srv.Close)
	return h, srv, dead
}

type client struct {
	resp *http.Response
	rd   *bufio.Reader
}

func open(t *testing.T, srv *httptest.Server, session, topics string) (*client, int) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/events?topics="+topics, nil)
	req.Header.Set("X-Session", session)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, resp.StatusCode
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return &client{resp: resp, rd: bufio.NewReader(resp.Body)}, resp.StatusCode
}

// next returns the next event, skipping comments and the retry field.
func (c *client) next(t *testing.T) (name, data string) {
	t.Helper()
	type ev struct{ name, data string }
	got := make(chan ev, 1)
	go func() {
		var e ev
		for {
			line, err := c.rd.ReadString('\n')
			if err != nil {
				got <- ev{name: "EOF"}
				return
			}
			line = strings.TrimRight(line, "\n")
			switch {
			case strings.HasPrefix(line, "event: "):
				e.name = line[len("event: "):]
			case strings.HasPrefix(line, "data: "):
				e.data = line[len("data: "):]
			case line == "" && e.name != "":
				got <- e
				return
			}
		}
	}()
	select {
	case e := <-got:
		return e.name, e.data
	case <-time.After(3 * time.Second):
		t.Fatal("no event")
		return "", ""
	}
}

func TestStream(t *testing.T) {
	h, srv, _ := testHub(t, 100*time.Millisecond)
	if _, code := open(t, srv, "a", "nav,secrets"); code != http.StatusBadRequest {
		t.Errorf("unknown topic: %d", code)
	}
	if _, code := open(t, srv, "", "nav"); code != http.StatusUnauthorized {
		t.Errorf("no session: %d", code)
	}
	c, _ := open(t, srv, "a", "nav,audit")
	if ct := c.resp.Header.Get("Content-Type"); ct != "text/event-stream" || c.resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Errorf("headers: %v", c.resp.Header)
	}
	if n, d := c.next(t); n != "version" || d != `{"commit":"abc","version":"1.2.3"}` {
		t.Errorf("first event: %s %s", n, d)
	}
	if n, d := c.next(t); n != "nav" || d != `{"errors":3}` {
		t.Errorf("snapshot: %s %s", n, d)
	}
	other, _ := open(t, srv, "b", "nav")
	other.next(t)
	other.next(t)

	// Longer than the read timeout of the server: the stream stays open.
	time.Sleep(300 * time.Millisecond)
	h.Publish(TopicAudit, "audit", map[string]string{"code": "auth.logout"})
	h.Publish(TopicNav, "nav", map[string]int{"errors": 4})
	if n, d := c.next(t); n != "audit" || d != `{"code":"auth.logout"}` {
		t.Errorf("audit: %s %s", n, d)
	}
	if n, _ := c.next(t); n != "nav" {
		t.Errorf("nav: %s", n)
	}
	// The other stream has no audit topic.
	if n, d := other.next(t); n != "nav" || d != `{"errors":4}` {
		t.Errorf("other: %s %s", n, d)
	}
}

// M-AUTH-11: logout closes the streams of the session, and only those.
func TestEndSession(t *testing.T) {
	h, srv, _ := testHub(t, time.Minute)
	a, _ := open(t, srv, "a", "audit")
	b, _ := open(t, srv, "b", "audit")
	a.next(t)
	b.next(t)
	var key [32]byte
	copy(key[:], "a")
	h.EndSession(key)
	if n, _ := a.next(t); n != "EOF" {
		t.Errorf("stream of the ended session: %s", n)
	}
	h.Publish(TopicAudit, "audit", 1)
	if n, _ := b.next(t); n != "audit" {
		t.Errorf("other session: %s", n)
	}
}

func TestExpiredSession(t *testing.T) {
	_, srv, dead := testHub(t, time.Minute)
	c, _ := open(t, srv, "a", "")
	c.next(t)
	dead.Store(true)
	if n, _ := c.next(t); n != "EOF" {
		t.Errorf("stream of an expired session: %s", n)
	}
}

func TestLimits(t *testing.T) {
	h, srv, _ := testHub(t, time.Minute)
	for range MaxPerSession {
		c, code := open(t, srv, "a", "")
		if code != http.StatusOK {
			t.Fatalf("stream refused: %d", code)
		}
		c.next(t)
	}
	if _, code := open(t, srv, "a", ""); code != http.StatusTooManyRequests {
		t.Errorf("stream over the limit: %d", code)
	}
	if c, code := open(t, srv, "b", ""); code != http.StatusOK {
		t.Errorf("other session: %d", code)
	} else {
		c.next(t)
	}

	h.Close()
	if _, code := open(t, srv, "c", ""); code != http.StatusServiceUnavailable {
		t.Errorf("after close: %d", code)
	}
}

// A stream that does not keep up is closed instead of blocking the publisher.
func TestSlowStream(t *testing.T) {
	h := New(Options{Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	s := &stream{topics: []string{TopicAudit}, ch: make(chan message, 1), done: make(chan struct{})}
	if err := h.add(s); err != nil {
		t.Fatal(err)
	}
	h.Publish(TopicAudit, "audit", 1)
	h.Publish(TopicAudit, "audit", 2)
	select {
	case <-s.done:
	default:
		t.Error("slow stream not closed")
	}
	h.remove(s)
	if len(h.streams) != 0 || len(h.perSession) != 0 {
		t.Error("stream not removed")
	}
}

func TestParseTopics(t *testing.T) {
	for raw, want := range map[string]string{"": "", "nav": "nav", "nav,audit,nav": "nav,audit"} {
		got, ok := parseTopics(raw)
		if !ok || strings.Join(got, ",") != want {
			t.Errorf("%q: %v %v", raw, got, ok)
		}
	}
	for _, raw := range []string{",", "nav,", "NAV", "secrets"} {
		if _, ok := parseTopics(raw); ok {
			t.Errorf("%q accepted", raw)
		}
	}
}

// FuzzParseTopics: only known topics, each once (prompt 10).
func FuzzParseTopics(f *testing.F) {
	for _, raw := range []string{"", "nav", "nav,audit,nav", ",", "nav,", "NAV", "nav ,audit"} {
		f.Add(raw)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		got, ok := parseTopics(raw)
		if !ok {
			if got != nil {
				t.Fatalf("%q: refused, but returned %v", raw, got)
			}
			return
		}
		for i, tp := range got {
			if !slices.Contains(topics, tp) || slices.Contains(got[:i], tp) {
				t.Fatalf("%q: %v", raw, got)
			}
		}
	})
}
