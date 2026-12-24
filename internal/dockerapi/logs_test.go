package dockerapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
)

// logsDocker answers GET /containers/{id}/logs with body and keeps the query it got.
func logsDocker(t *testing.T, body []byte) (*Client, func() url.Values) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "docker.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var query url.Values
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.51")
		w.Header().Set("Ostype", "linux")
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			return
		}
		mu.Lock()
		query = r.URL.Query()
		mu.Unlock()
		w.Header().Set("Content-Type", "application/vnd.docker.multiplexed-stream")
		_, _ = w.Write(body)
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	c, err := New("unix://" + sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, func() url.Values {
		mu.Lock()
		defer mu.Unlock()
		return query
	}
}

// multiplexed frames out and errs as Docker does for a container without a terminal: a header
// of the stream and the size, then the bytes, in frames of at most 64 KiB.
func multiplexed(out, errs string) []byte {
	var b bytes.Buffer
	frame := func(stream stdcopy.StdType, s string) {
		for len(s) > 0 {
			part := s[:min(len(s), 64<<10)]
			hdr := [8]byte{byte(stream)}
			binary.BigEndian.PutUint32(hdr[4:], uint32(len(part)))
			b.Write(hdr[:])
			b.WriteString(part)
			s = s[len(part):]
		}
	}
	frame(stdcopy.Stdout, out)
	frame(stdcopy.Stderr, errs)
	return b.Bytes()
}

// Watching reads the log since the start of up, with timestamps, both streams in the order
// Docker wrote them (D-187).
func TestLogs(t *testing.T) {
	c, q := logsDocker(t, multiplexed(
		"2026-12-24T10:00:01.000000001Z first\n2026-12-24T10:00:03.000000001Z third\r\n",
		"2026-12-24T10:00:02.000000001Z second on stderr\n"))
	since := time.Date(2026, 12, 24, 10, 0, 0, 5, time.UTC)
	lines, cut, err := c.Logs(context.Background(), "web", since, false)
	if err != nil || cut {
		t.Fatal(err, cut)
	}
	if len(lines) != 3 || lines[0].Text != "first" || lines[1].Text != "second on stderr" || !lines[1].Stderr || lines[2].Text != "third" ||
		lines[2].At != "2026-12-24T10:00:03.000000001Z" {
		t.Errorf("lines %+v", lines)
	}
	if q().Get("since") != "1798106400.000000005" || q().Get("timestamps") != "1" || q().Get("follow") != "" || q().Get("tail") != "20000" ||
		q().Get("stdout") != "1" || q().Get("stderr") != "1" {
		t.Errorf("query %v", q())
	}
}

// A container with a terminal has one stream; a log longer than the bound is cut, and says so.
func TestLogsTTYAndCut(t *testing.T) {
	c, _ := logsDocker(t, []byte("2026-12-24T10:00:01.000000001Z on a terminal\nno timestamp\n"))
	lines, cut, err := c.Logs(context.Background(), "web", time.Now(), true)
	if err != nil || cut || len(lines) != 2 || lines[0].Text != "on a terminal" || lines[1].At != lines[0].At || lines[1].Text != "no timestamp" {
		t.Errorf("%+v %v %v", lines, cut, err)
	}
	// The end is kept, where a crash stands, from the start of a line.
	long := strings.Repeat("2026-12-24T10:00:01.000000001Z "+strings.Repeat("x", 200)+"\n", maxLogBytes/200+10) +
		"2026-12-24T10:00:02.000000001Z panic: the end\n"
	c, _ = logsDocker(t, multiplexed(long, ""))
	lines, cut, err = c.Logs(context.Background(), "web", time.Now(), false)
	if err != nil || !cut || len(lines) == 0 || lines[len(lines)-1].Text != "panic: the end" || lines[0].Text != strings.Repeat("x", 200) {
		t.Errorf("%d lines, cut %v, %v", len(lines), cut, err)
	}
	// As many lines as Docker gives at most: cut too, though short.
	c, _ = logsDocker(t, multiplexed(strings.Repeat("2026-12-24T10:00:01.000000001Z x\n", maxLogLines), ""))
	if lines, cut, err = c.Logs(context.Background(), "web", time.Now(), false); err != nil || !cut || len(lines) != maxLogLines {
		t.Errorf("%d lines, cut %v, %v", len(lines), cut, err)
	}
}

// A line longer than the bound is left out whole, also the rest of it that comes later.
func TestTailBuffer(t *testing.T) {
	b := &tailBuffer{max: 10}
	for _, w := range []string{"ab\n", "0123456789abcdef", "ghij", "klm\nok\n"} {
		_, _ = b.Write([]byte(w))
	}
	if got := string(b.bytes()); got != "ok\n" || !b.dropped {
		t.Errorf("%q, dropped %v", got, b.dropped)
	}
	b = &tailBuffer{max: 10}
	_, _ = b.Write([]byte("one\ntwo\nthree\n"))
	if got := string(b.bytes()); got != "two\nthree\n" || !b.dropped {
		t.Errorf("%q, dropped %v", got, b.dropped)
	}
}
