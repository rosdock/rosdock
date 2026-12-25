package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/imageupd"
)

// D-82: the answer of a failed reveal names the reason with a code the UI translates; a code
// of the agent the UI does not know becomes job.failed.
func TestRevealFailed(t *testing.T) {
	h := &Hosts{Log: quiet()}
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{agents.ErrNotFound, http.StatusNotFound, CodeHostNotFound},
		{agents.ErrUnreachable, http.StatusServiceUnavailable, CodeAgentUnreachable},
		{agents.ErrJobExpired, http.StatusGatewayTimeout, protocol.ResultExpired},
		{&agents.JobError{Status: protocol.JobFailed, Code: protocol.ResultNoContainer}, http.StatusNotFound, protocol.ResultNoContainer},
		{&agents.JobError{Status: protocol.JobFailed, Code: protocol.ResultNoValue}, http.StatusNotFound, protocol.ResultNoValue},
		{&agents.JobError{Status: protocol.JobFailed, Code: protocol.ResultDocker}, http.StatusBadGateway, protocol.ResultDocker},
		{&agents.JobError{Status: protocol.JobInterrupted, Code: protocol.ResultInterrupted}, http.StatusBadGateway, protocol.ResultInterrupted},
		{&agents.JobError{Status: protocol.JobFailed, Code: "made.up_by_agent"}, http.StatusBadGateway, codeJobFailed},
		{&agents.JobError{Status: "cancelled", Code: agents.CodeServerRestarted}, http.StatusBadGateway, agents.CodeServerRestarted},
		{fmt.Errorf("wrapped: %w", context.Canceled), http.StatusServiceUnavailable, codeInternal},
		{errors.New("database gone"), http.StatusInternalServerError, codeInternal},
	} {
		w := httptest.NewRecorder()
		h.revealFailed(w, c.err)
		var b struct {
			Error struct{ Code string } `json:"error"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &b)
		if w.Code != c.status || b.Error.Code != c.code {
			t.Errorf("%v: %d %s, want %d %s", c.err, w.Code, b.Error.Code, c.status, c.code)
		}
	}
}

// D-82: 30 reveals a minute per session, refilled over the minute.
func TestRevealLimit(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	l := newRevealLimit(func() time.Time { return now })
	a, b := [32]byte{1}, [32]byte{2}
	for i := range revealsPerMinute {
		if _, ok := l.take(a); !ok {
			t.Fatalf("reveal %d refused", i+1)
		}
	}
	wait, ok := l.take(a)
	if ok || wait != 2*time.Second {
		t.Fatalf("31st: %v %v", ok, wait)
	}
	if _, ok := l.take(b); !ok {
		t.Fatal("another session is limited too")
	}
	now = now.Add(3 * time.Second) // one and a half more
	if _, ok := l.take(a); !ok {
		t.Fatal("not refilled")
	}
	if _, ok := l.take(a); ok {
		t.Fatal("refilled too much")
	}
	// A session idle for a minute is full again and forgotten when another one arrives.
	now = now.Add(time.Minute)
	l.take([32]byte{3})
	if len(l.buckets) != 1 {
		t.Fatalf("%d buckets kept", len(l.buckets))
	}
}

// Lists read any query without panic and accept only values in their bounds.
func FuzzParseList(f *testing.F) {
	for _, s := range []string{"", "q=web&sort=-size&offset=10&limit=20&orphaned=true", "limit=501", "sort=--x", "offset=-1", "q=%ff"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		v, err := url.ParseQuery(raw)
		if err != nil {
			return
		}
		lq, ok := parseList(v, []string{"name", "size"}, "orphaned")
		if !ok {
			return
		}
		if lq.limit < 1 || lq.limit > maxLimit || lq.offset < 0 || (lq.sort != "name" && lq.sort != "size") || len(lq.q) > maxFilterValue*4 {
			t.Fatalf("%q: %+v", raw, lq)
		}
		p := sortPage([]string{"b", "a"}, lq, nil, func(s string) string { return s })
		if p.Total != 2 || len(p.Items) > lq.limit {
			t.Fatalf("%q: page %+v", raw, p)
		}
	})
}

// Prompt 9: lists take only their own parameters.
func TestParseList(t *testing.T) {
	sorts := []string{"name", "size"}
	lq, ok := parseList(url.Values{"q": {"Web"}, "sort": {"-size"}, "offset": {"10"}, "limit": {"20"}, "orphaned": {"true"}}, sorts, "orphaned")
	if !ok || lq.q != "web" || lq.sort != "size" || !lq.desc || lq.offset != 10 || lq.limit != 20 {
		t.Fatalf("%+v %v", lq, ok)
	}
	if v, set, ok := lq.flag("orphaned"); !v || !set || !ok {
		t.Fatal("flag")
	}
	lq, ok = parseList(url.Values{}, sorts)
	if !ok || lq.sort != "name" || lq.desc || lq.limit != defaultLimit {
		t.Fatalf("defaults %+v", lq)
	}
	for _, v := range []url.Values{{"sort": {"--size"}}, {"sort": {"created"}}, {"orphaned": {"true"}}, {"limit": {"x"}}, {"offset": {"1e3"}}} {
		if _, ok := parseList(v, sorts); ok {
			t.Errorf("%v accepted", v)
		}
	}
	p := sortPage([]string{"c", "a", "b"}, listQuery{sort: "name", desc: true, offset: 1, limit: 1}, nil, func(s string) string { return s })
	if p.Total != 3 || len(p.Items) != 1 || p.Items[0] != "b" {
		t.Fatalf("page %+v", p)
	}
}

// TestClip: a message is shortened without cutting a character in two (A4.2 review).
func TestClip(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{
		{"abc", 5, "abc"},
		{"abcdef", 3, "abc"},
		{"aä", 2, "a"}, // ä is two bytes
		{"ää", 3, "ä"},
		{"ää", 4, "ää"},
	} {
		if got := clip(c.in, c.n); got != c.want || !utf8.ValidString(got) {
			t.Errorf("clip(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
}

// the sort by findings puts the most errors first, then the most warnings; equal hosts
// stand by name.
func TestByFindings(t *testing.T) {
	row := func(name string, errs, warns int) HostRow {
		return HostRow{HostInfo: agents.HostInfo{Name: name}, Counts: Counts{Errors: errs, Warnings: warns}}
	}
	rows := []HostRow{row("a.example.org", 0, 0), row("b.example.org", 0, 3), row("c.example.org", 1, 0), row("d.example.org", 2, 0), row("e.example.org", 1, 5), row("f.example.org", 0, 3)}
	slices.SortFunc(rows, byFindings)
	var got []string
	for _, r := range rows {
		got = append(got, r.Name)
	}
	want := []string{"d.example.org", "e.example.org", "c.example.org", "b.example.org", "f.example.org", "a.example.org"}
	if !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
}

// D-174, step 5a: a read that took too long is no fault of the data directory: 503 with a code
// of its own, so that the page asks for a shorter range.
func TestMetricsFailed(t *testing.T) {
	h := &Hosts{Log: quiet()}
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{fmt.Errorf("read: %w", context.DeadlineExceeded), http.StatusServiceUnavailable, CodeMetricsSlow},
		{errors.New("database gone"), http.StatusInternalServerError, codeInternal},
	} {
		w := httptest.NewRecorder()
		h.metricsFailed(w, httptest.NewRequest(http.MethodGet, "/api/hosts/a/metrics", nil), c.err)
		var b struct {
			Error struct{ Code string } `json:"error"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &b)
		if w.Code != c.status || b.Error.Code != c.code {
			t.Errorf("%v: %d %s, want %d %s", c.err, w.Code, b.Error.Code, c.status, c.code)
		}
	}
}

// An image shows the update state of its containers that needs most action, with the
// higher tag of that container; containers without a state count for nothing.
func TestImageStates(t *testing.T) {
	cs := []protocol.Container{
		{ID: "c1", ImageID: "sha256:a"},
		{ID: "c2", ImageID: "sha256:a"},
		{ID: "c3", ImageID: "sha256:a"},
		{ID: "c4", ImageID: "sha256:b"},
		{ID: "c5", ImageID: "sha256:c"},
	}
	st := map[string]imageupd.Status{
		"c1": {State: imageupd.StateOK},
		"c2": {State: imageupd.StateNewer, Newer: "1.30"},
		"c3": {State: imageupd.StatePinned},
		"c4": {State: imageupd.StateOK},
	}
	state, newer := imageStates(cs, st)
	if state["sha256:a"] != imageupd.StateNewer || newer["sha256:a"] != "1.30" {
		t.Errorf("a: %q %q, want the higher tag", state["sha256:a"], newer["sha256:a"])
	}
	if state["sha256:b"] != imageupd.StateOK || newer["sha256:b"] != "" {
		t.Errorf("b: %q %q", state["sha256:b"], newer["sha256:b"])
	}
	if _, ok := state["sha256:c"]; ok {
		t.Errorf("c has no state, got %q", state["sha256:c"])
	}
	// The first of two equal states keeps its tag.
	state, newer = imageStates(cs[:2], map[string]imageupd.Status{"c1": {State: imageupd.StateNewer, Newer: "1.30"}, "c2": {State: imageupd.StateNewer, Newer: "1.31"}})
	if state["sha256:a"] != imageupd.StateNewer || newer["sha256:a"] != "1.30" {
		t.Errorf("equal: %q %q", state["sha256:a"], newer["sha256:a"])
	}
}
