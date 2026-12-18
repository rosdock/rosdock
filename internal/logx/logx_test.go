package logx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newTest(t *testing.T, level, format string) (*slog.Logger, *Handler, *bytes.Buffer, *clock) {
	t.Helper()
	var buf bytes.Buffer
	clk := &clock{t: time.Date(2026, 12, 11, 14, 2, 0, 0, time.UTC)}
	l, h, err := New(Options{Level: level, Format: format, Out: &buf, Now: clk.now})
	if err != nil {
		t.Fatal(err)
	}
	return l, h, &buf, clk
}

func lines(buf *bytes.Buffer) []string {
	s := strings.TrimRight(buf.String(), "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func TestOptions(t *testing.T) {
	if _, _, err := New(Options{Level: "verbose", Format: "text", Out: &bytes.Buffer{}}); err == nil {
		t.Error("unknown level accepted")
	}
	if _, _, err := New(Options{Level: "warn", Format: "yaml", Out: &bytes.Buffer{}}); err == nil {
		t.Error("unknown format accepted")
	}
	if _, _, err := New(Options{Level: "warn", Format: "text"}); err == nil {
		t.Error("missing output accepted")
	}
}

func TestLevels(t *testing.T) {
	l, _, buf, _ := newTest(t, "warn", "text")
	l.Debug("d")
	l.Info("i")
	l.Warn("w")
	l.Error("e")
	got := lines(buf)
	if len(got) != 2 || !strings.Contains(got[0], "level=warn") || !strings.Contains(got[1], "level=error") {
		t.Fatalf("lines = %q", got)
	}
}

func TestStartLineAtEveryLevel(t *testing.T) {
	l, _, buf, _ := newTest(t, "error", "text")
	Start(l, "rosdock-server started", "version", "dev")
	Start(l, "rosdock-server started", "version", "dev") // never suppressed
	got := lines(buf)
	if len(got) != 2 || !strings.Contains(got[0], "level=info") || !strings.Contains(got[0], `msg="rosdock-server started"`) {
		t.Fatalf("lines = %q", got)
	}
}

func TestTimeIsUTC(t *testing.T) {
	_, h, buf, _ := newTest(t, "debug", "json")
	berlin := time.FixedZone("CET", 3600)
	r := slog.NewRecord(time.Date(2026, 12, 11, 15, 0, 0, 0, berlin), slog.LevelWarn, "m", 0)
	r.AddAttrs(slog.Time("at", time.Date(2026, 12, 11, 16, 0, 0, 0, berlin)))
	if err := h.Handle(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m["time"] != "2026-12-11T14:00:00Z" || m["at"] != "2026-12-11T15:00:00Z" || m["level"] != "warn" {
		t.Errorf("line = %v", m)
	}
}

type creds struct {
	User string
	Pass string
}

// digestCanary stands for the multi-part credentials of a Digest header. It is joined at
// run time, so that secret scanners do not take the test line for a real credential.
var (
	digestValue  = "canary" + "-digest-11"
	digestCanary = "response=" + digestValue
)

// TestRedaction feeds secrets through every way a value can reach a line, at debug
// (M-SEC-02).
func TestRedaction(t *testing.T) {
	for _, format := range []string{"text", "json"} {
		l, h, buf, _ := newTest(t, "debug", format)
		h.AddSecrets("canary-secret-1", "canary-secret-2", "abc") // "abc" is too short to register
		la := l.With("area", "test", "prebound", "x canary-secret-1 x").WithGroup("g")
		la.Debug("message with canary-secret-1 inside",
			"plain", "canary-secret-2",
			"err", errors.New("failed: canary-secret-1"),
			"struct", creds{User: "u", Pass: "canary-secret-2"},
			"map", map[string]string{"x": "canary-secret-1"},
			"bytes", []byte("canary-secret-2"),
			slog.Group("nested", "deeper", "canary-secret-1", slog.Group("more", "v", "canary-secret-2")),
			"password", "canary-pw-3",
			"apiKey", "canary-key-4",
			"Authorization", "Bearer canary-token-5",
			"session_cookie", "canary-cookie-6",
			slog.Group("db_credentials", "user", "canary-user-7"),
			"url", "https://user:canary-pw-8@git.example.com/repo.git",
			"remote", "https://user:canary-p@ss-12@git.example.com/repo.git",
			"header", "Authorization: Basic Y2FuYXJ5LXB3LTk=",
			"note", "sent Bearer canary-token-10 to the server",
			"digest", "Authorization: Digest username=u, "+digestCanary+", nonce=n",
			"num", 4711,
		)
		out := buf.String()
		for _, c := range []string{"canary-secret-1", "canary-secret-2", "canary-pw-3", "canary-key-4",
			"canary-token-5", "canary-cookie-6", "canary-user-7", "canary-pw-8", "Y2FuYXJ5LXB3LTk", "canary-token-10",
			digestValue, "canary-p@", "ss-12"} {
			if strings.Contains(out, c) {
				t.Errorf("%s: %s found in %s", format, c, out)
			}
		}
		if !strings.Contains(out, "4711") || !strings.Contains(out, "git.example.com") {
			t.Errorf("%s: harmless values were removed: %s", format, out)
		}
	}
}

func TestRedactionOfSecretsAddedLater(t *testing.T) {
	l, h, buf, _ := newTest(t, "debug", "text")
	bound := l.With("v", "late-canary-1")
	h.AddSecrets("late-canary-1")
	bound.Debug("m")
	if strings.Contains(buf.String(), "late-canary-1") {
		t.Errorf("secret added after With was printed: %s", buf.String())
	}
}

func TestSuspiciousKey(t *testing.T) {
	for _, k := range []string{"password", "AUTH_PASSWORD", "ageKey", "client_secret", "token", "Cookie", "authorization", "credentials"} {
		if !SuspiciousKey(k) {
			t.Errorf("%s not suspicious", k)
		}
	}
	for _, k := range []string{"area", "host", "stack", "job", "port", "version", "auth_mode"} {
		if SuspiciousKey(k) {
			t.Errorf("%s suspicious", k)
		}
	}
}

// TestRepeated: 1000 identical warnings give one line, and after the window one line with
// the count (M-LOG-01).
func TestRepeated(t *testing.T) {
	l, h, buf, clk := newTest(t, "warn", "text")
	agents := l.With("area", "hub")
	for i := range 1000 {
		agents.Warn("agent signature invalid; check the agent's key", "host", fmt.Sprintf("host%d", i))
		clk.add(100 * time.Millisecond)
	}
	if got := lines(buf); len(got) != 1 {
		t.Fatalf("within the window: %d lines, want 1: %q", len(got), got)
	}
	h.Flush() // 100 s later: window not over yet
	if got := lines(buf); len(got) != 1 {
		t.Fatalf("flush within the window printed: %q", got)
	}
	clk.add(Window)
	h.Flush()
	got := lines(buf)
	if len(got) != 2 || !strings.Contains(got[1], "repeated=999") || !strings.Contains(got[1], "since=2026-12-11T14:02:00") {
		t.Fatalf("after the window: %q", got)
	}
	if !strings.Contains(got[1], "host=host999") {
		t.Errorf("summary should carry the last occurrence: %q", got[1])
	}
	// The message is free again.
	agents.Warn("agent signature invalid; check the agent's key", "host", "x")
	if got := lines(buf); len(got) != 3 {
		t.Fatalf("after flush: %q", got)
	}
}

func TestRepeatedCountOnNextLine(t *testing.T) {
	l, _, buf, clk := newTest(t, "warn", "text")
	l.Warn("w")
	l.Warn("w")
	l.Warn("w")
	clk.add(Window)
	l.Warn("w")
	got := lines(buf)
	if len(got) != 2 || !strings.Contains(got[1], "repeated=2") {
		t.Fatalf("lines = %q", got)
	}
}

func TestRepeatedKeys(t *testing.T) {
	l, h, buf, _ := newTest(t, "debug", "text")
	l.With("area", "a").Warn("same")
	l.With("area", "b").Warn("same")  // other area
	l.With("area", "a").Error("same") // other level
	l.With("area", "a").Warn("other") // other text
	l.Debug("d")
	l.Debug("d") // debug is never suppressed
	if got := lines(buf); len(got) != 6 {
		t.Fatalf("lines = %q", got)
	}
	l.With("area", "a").Warn("same")
	h.Close()
	got := lines(buf)
	if len(got) != 7 || !strings.Contains(got[6], "repeated=1") {
		t.Fatalf("close did not print the count: %q", got)
	}
}

func TestBoundedMemory(t *testing.T) {
	l, h, _, _ := newTest(t, "warn", "text")
	for i := range maxEntries * 3 {
		l.Warn(fmt.Sprintf("message %d", i))
	}
	h.c.mu.Lock()
	n := len(h.c.seen)
	h.c.mu.Unlock()
	if n > maxEntries {
		t.Fatalf("%d entries kept, limit %d", n, maxEntries)
	}
}

func TestConcurrent(t *testing.T) {
	l, h, buf, _ := newTest(t, "warn", "json")
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			for range 100 {
				l.With("area", "x").Warn("same", "i", i)
			}
		})
	}
	wg.Wait()
	h.Close()
	got := lines(buf)
	if len(got) != 2 {
		t.Fatalf("%d lines, want 2", len(got))
	}
	for _, line := range got {
		if !json.Valid([]byte(line)) {
			t.Errorf("invalid JSON: %s", line)
		}
	}
}

func TestErrorLog(t *testing.T) {
	_, h, buf, _ := newTest(t, "warn", "text")
	ErrorLog(h, "http").Print("http: something")
	if got := buf.String(); !strings.Contains(got, "level=warn") || !strings.Contains(got, "area=http") {
		t.Errorf("line = %q", got)
	}
}

// TestNoForgedLines: a value from outside (an agent name, a reason, the arguments of a
// program) cannot start a log line of its own, in either format. The text format quotes a
// value with a line break and writes the break as \n, the JSON format escapes it. This is
// why CodeQL's go/log-injection on calls such as log.Warn("…", "reason", reason) is a
// false positive here.
func TestNoForgedLines(t *testing.T) {
	forged := "x\ntime=2026-12-11T14:02:00Z level=error msg=\"forged\"\r\nlevel=error msg=forged2\u2028level=error msg=forged3"
	for _, format := range []string{"text", "json"} {
		t.Run(format, func(t *testing.T) {
			l, h, buf, _ := newTest(t, "debug", format)
			l.Warn("agent revoked "+forged, "agent", forged, "reason", forged)
			l.Debug("program called", "args", []string{"-a", forged}, "err", errors.New(forged))
			l.With("area", forged).WithGroup(forged).Info("grouped", forged, forged)
			ErrorLog(h, "http").Print("http: " + forged)
			got := lines(buf)
			if len(got) != 4 {
				t.Fatalf("%d lines instead of 4:\n%s", len(got), buf)
			}
			for _, line := range got {
				if strings.ContainsAny(line, "\r\u2028\u2029") {
					t.Errorf("raw line break in %q", line)
				}
				if format == "json" {
					var m map[string]any
					if err := json.Unmarshal([]byte(line), &m); err != nil {
						t.Errorf("not one JSON object: %v: %s", err, line)
					}
				}
			}
			if format == "json" {
				var m map[string]any
				_ = json.Unmarshal([]byte(got[0]), &m)
				if m["agent"] != forged || m["reason"] != forged {
					t.Errorf("value changed: %q", got[0])
				}
			}
		})
	}
}
