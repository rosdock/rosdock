package agents

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/store"
)

var t0 = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

func ctr(id, name, state, started, finished string, exit int) protocol.Container {
	return protocol.Container{ID: strings.Repeat(id, 64), Name: name, State: state, StartedAt: started, FinishedAt: finished, ExitCode: exit}
}

func kinds(ch []change) []string {
	var out []string
	for _, c := range ch {
		s := c.name + " " + c.kind + " " + c.time.Format(time.RFC3339)
		if c.exitCode != nil {
			s += " exit " + strconv.Itoa(*c.exitCode)
		}
		out = append(out, s)
	}
	return out
}

// D-174: a running container that becomes unhealthy, and healthy again without a new start,
// is a change of its history, at the time of the state.
func TestChangesOfHealth(t *testing.T) {
	run := func(health, started string) *protocol.StateObjects {
		c := ctr("a", "web", "running", started, "", 0)
		c.Health = health
		return &protocol.StateObjects{Containers: []protocol.Container{c}}
	}
	const s1, s2 = "2026-12-12T09:00:00Z", "2026-12-12T09:30:00Z"
	paused := run("unhealthy", s1)
	paused.Containers[0].State = "paused"
	for name, c := range map[string]struct {
		old, cur *protocol.StateObjects
		want     []string
	}{
		"becomes unhealthy":             {run("healthy", s1), run("unhealthy", s1), []string{"web unhealthy 2026-12-12T10:00:00Z"}},
		"healthy again":                 {run("unhealthy", s1), run("healthy", s1), []string{"web healthy 2026-12-12T10:00:00Z"}},
		"stays unhealthy":               {run("unhealthy", s1), run("unhealthy", s1), nil},
		"starting is not a change":      {run("starting", s1), run("healthy", s1), nil},
		"a new start":                   {run("unhealthy", s1), run("starting", s2), []string{"web start 2026-12-12T09:30:00Z"}},
		"unhealthy again after a start": {run("unhealthy", s1), run("unhealthy", s2), []string{"web start 2026-12-12T09:30:00Z", "web unhealthy 2026-12-12T10:00:00Z"}},
		"unhealthy at the first state":  {nil, run("unhealthy", s1), []string{"web start 2026-12-12T09:00:00Z", "web unhealthy 2026-12-12T10:00:00Z"}},
		// An older agent sends the unhealthy Docker writes on pausing; going on is no change.
		"paused, then running": {paused, run("healthy", s1), nil},
	} {
		if got := kinds(changesOf(c.old, c.cur, t0)); strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// D-78: a new StartedAt is a start, a new FinishedAt a stop with the exit code while the
// container is not running again, a missing container is gone at the time of the state.
func TestChangesOf(t *testing.T) {
	first := &protocol.StateObjects{Containers: []protocol.Container{
		ctr("a", "web", "running", "2026-12-12T09:00:00Z", "", 0),
		ctr("b", "job", "exited", "2026-12-12T08:00:00Z", "2026-12-12T08:30:00Z", 3),
		ctr("c", "db", "running", "2026-12-12T09:10:00Z", "2026-12-12T09:05:00Z", 0),
	}}
	got := kinds(changesOf(nil, first, t0))
	want := []string{"web start 2026-12-12T09:00:00Z", "job start 2026-12-12T08:00:00Z", "job stop 2026-12-12T08:30:00Z exit 3",
		"db start 2026-12-12T09:10:00Z", "db stop 2026-12-12T09:05:00Z"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("first state:\n%v\nwant\n%v", got, want)
	}
	if len(changesOf(first, first, t0)) != 0 {
		t.Fatal("an unchanged state changed the history")
	}
	// web restarted, job is gone, db stopped.
	next := &protocol.StateObjects{Containers: []protocol.Container{
		ctr("a", "web", "running", "2026-12-12T09:50:00Z", "2026-12-12T09:49:59Z", 0),
		ctr("c", "db", "exited", "2026-12-12T09:10:00Z", "2026-12-12T09:55:00Z", 1),
	}}
	got = kinds(changesOf(first, next, t0))
	want = []string{"web start 2026-12-12T09:50:00Z", "web stop 2026-12-12T09:49:59Z", "db stop 2026-12-12T09:55:00Z exit 1",
		"job gone 2026-12-12T10:00:00Z"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("next state:\n%v\nwant\n%v", got, want)
	}
}

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}

func testRegistry(t *testing.T, clk *clock) (*Registry, *store.DB) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "data"), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	key, err := protocol.NewPrivateKey(protocol.NewSeed())
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO agents (name, created, created_by, key_id, public_key, enrolled, reach_state, reach_since, last_contact)
			VALUES ('nas.example.org', ?, 'test', ?, ?, ?, 'connected', ?, ?)`, store.Time(t0), key.Public().ID().String(), key.Public().String(),
			store.Time(t0), store.Time(t0), store.Time(t0))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	r, err := New(context.Background(), Options{DB: db, Audit: audit.New(db, log), Log: log, HostName: "rosdock.example.org",
		StaleAfter: 2 * time.Minute, DeadAfter: 5 * time.Minute, HistoryRetentionDays: 7, Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}
	return r, db
}

// M-PROTO-10: revoking an agent ends its open jobs at once; a waiting reveal learns why.
func TestRevokeCancelsJobs(t *testing.T) {
	clk := &clock{now: t0}
	r, db := testRegistry(t, clk)
	ctx := context.Background()
	j, err := r.newJob(ctx, "nas.example.org", protocol.KindReveal, "rosdock-user",
		protocol.RevealParams{Container: strings.Repeat("a", 64), All: true})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := r.wait(ctx, j)
		done <- err
	}()
	if err := r.revoke(ctx, "nas.example.org", "rosdock-user", audit.ReasonUI); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		var je *JobError
		if !errors.As(err, &je) || je.Code != CodeAgentRevoked {
			t.Fatalf("wait: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting reveal was not ended by the revocation")
	}
	var status, code string
	if err := db.Read().QueryRowContext(ctx, `SELECT status, result_code FROM jobs WHERE id = ?`, j.desc.ID).Scan(&status, &code); err != nil ||
		status != jobCancelled || code != CodeAgentRevoked {
		t.Fatalf("job: %s %s %v", status, code, err)
	}
}

// With more entries than one answer holds, the newest come, and the window starts at the
// oldest of them.
func TestHistoryTruncated(t *testing.T) {
	clk := &clock{now: t0}
	r, db := testRegistry(t, clk)
	ctx := context.Background()
	if err := db.Write(ctx, func(tx *sql.Tx) error {
		for i := range maxHistoryEntries + 5 {
			if _, err := tx.Exec(`INSERT INTO container_history (agent, container_id, name, kind, time) VALUES ('nas.example.org', 'x', 'web', 'start', ?)`,
				store.Time(t0.Add(-time.Duration(i)*time.Second))); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	h, err := r.History(ctx, "nas.example.org", "web")
	if err != nil || !h.Truncated || len(h.Entries) != maxHistoryEntries || !h.Entries[len(h.Entries)-1].Time.Equal(t0) ||
		!h.From.Equal(h.Entries[0].Time) || !h.Entries[0].Time.Before(h.Entries[1].Time) {
		t.Fatalf("truncated: %v %v %d", err, h.Truncated, len(h.Entries))
	}
}

// D-78: the history keeps what the states show, inside the kept window only; the time an
// agent was not reachable is unknown; old entries go.
func TestHistory(t *testing.T) {
	clk := &clock{now: t0}
	r, _ := testRegistry(t, clk)
	ctx := context.Background()
	const agent = "nas.example.org"

	state := func(seq uint64, objs *protocol.StateObjects) {
		t.Helper()
		r.mu.Lock()
		a := r.byName[agent]
		applied, _, changes := r.applyState(a, protocol.State{Mode: protocol.StateFull, Epoch: "e", Seq: seq, Objects: objs}, clk.Now())
		r.mu.Unlock()
		if !applied {
			t.Fatal("state not applied")
		}
		r.recordHistory(ctx, agent, changes)
	}
	state(1, &protocol.StateObjects{Containers: []protocol.Container{
		ctr("a", "web", "running", "2026-12-12T09:00:00Z", "", 0),
		ctr("b", "old", "exited", "2026-11-01T08:00:00Z", "2026-11-01T09:00:00Z", 0), // before the window
		ctr("c", "ahead", "running", "2026-12-12T11:00:00Z", "", 0),                  // ahead of the server's clock
	}})
	clk.set(t0.Add(time.Minute))
	state(2, &protocol.StateObjects{Containers: []protocol.Container{
		ctr("a", "web", "exited", "2026-12-12T09:00:00Z", "2026-12-12T10:00:30Z", 137),
		ctr("b", "old", "exited", "2026-11-01T08:00:00Z", "2026-11-01T09:00:00Z", 0),
		ctr("c", "ahead", "running", "2026-12-12T11:00:00Z", "", 0),
	}})
	h, err := r.History(ctx, agent, "web")
	if err != nil || len(h.Entries) != 2 || h.Entries[0].Kind != HistoryStart || h.Entries[1].Kind != HistoryStop ||
		h.Entries[1].ExitCode == nil || *h.Entries[1].ExitCode != 137 || !h.Entries[1].Time.Equal(t0.Add(30*time.Second)) {
		t.Fatalf("history of web: %+v %v", h, err)
	}
	for _, name := range []string{"old", "ahead"} {
		if h, _ := r.History(ctx, agent, name); len(h.Entries) != 0 {
			t.Errorf("%s: %+v", name, h.Entries)
		}
	}

	// Not reachable from the last contact until it is back.
	clk.set(t0.Add(6 * time.Minute))
	r.evaluate(ctx)
	r.mu.Lock()
	r.byName[agent].lastContact = t0.Add(20 * time.Minute)
	r.mu.Unlock()
	clk.set(t0.Add(20 * time.Minute))
	r.evaluate(ctx)
	h, _ = r.History(ctx, agent, "web")
	if len(h.Unknown) != 1 || !h.Unknown[0].From.Equal(t0) || !h.Unknown[0].To.Equal(t0.Add(20*time.Minute)) {
		t.Fatalf("unknown: %+v", h.Unknown)
	}
	if _, err := r.History(ctx, "missing.example.org", "web"); err != ErrNotFound {
		t.Fatalf("unknown host: %v", err)
	}

	// Eight days later everything is past the window.
	clk.set(t0.Add(8 * 24 * time.Hour))
	r.cleanHistory(ctx)
	h, _ = r.History(ctx, agent, "web")
	if len(h.Entries) != 0 || len(h.Unknown) != 0 {
		t.Fatalf("after the window: %+v", h)
	}
}

// A write that the shutdown of the server cuts off is no error in the log; any other is.
func TestWriteFailedAtShutdown(t *testing.T) {
	r, _ := testRegistry(t, &clock{now: t0})
	var out strings.Builder
	r.log = slog.New(slog.NewTextHandler(&out, nil))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r.cleanHistory(ctx)
	r.writeFailed(ctx, "cut off")
	if out.Len() != 0 {
		t.Fatalf("log after shutdown: %s", out.String())
	}
	r.writeFailed(context.Background(), "disk full")
	if !strings.Contains(out.String(), "level=ERROR") || !strings.Contains(out.String(), "disk full") {
		t.Fatalf("log: %s", out.String())
	}
}
