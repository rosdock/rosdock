package agents

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/store"
)

// restart opens the registry of db anew, as a restarted server does.
func restart(t *testing.T, db *store.DB, clk *clock) *Registry {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	r, err := New(context.Background(), Options{DB: db, Audit: audit.New(db, log), Log: log, HostName: "rosdock.example.org",
		StaleAfter: 2 * time.Minute, DeadAfter: 5 * time.Minute, HistoryRetentionDays: 7, Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// gaps returns the gaps of agent, oldest first.
func gaps(t *testing.T, db *store.DB, agent string) []Gap {
	t.Helper()
	rows, err := db.Read().Query(`SELECT start, end FROM host_gaps WHERE agent = ? ORDER BY start`, agent)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []Gap
	for rows.Next() {
		var start string
		var end sql.NullString
		if err := rows.Scan(&start, &end); err != nil {
			t.Fatal(err)
		}
		out = append(out, Gap{From: parseTime(start), To: parseTime(end.String)})
	}
	return out
}

// D-126 (5): the time the server was down is unknown in the history of every host that
// was reachable; one already unreachable keeps its open gap, a revoked one gets none.
func TestDowntimeIsUnknown(t *testing.T) {
	clk := &clock{now: t0}
	r, db := testRegistry(t, clk)
	ctx := context.Background()
	key := func() *protocol.PrivateKey {
		k, err := protocol.NewPrivateKey(protocol.NewSeed())
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	if err := db.Write(ctx, func(tx *sql.Tx) error {
		for _, a := range []struct{ name, reach, revoked string }{
			{"pi.example.org", "unreachable", ""}, {"old.example.org", "connected", store.Time(t0)},
		} {
			k := key()
			var revoked any
			if a.revoked != "" {
				revoked = a.revoked
			}
			if _, err := tx.Exec(`INSERT INTO agents (name, created, created_by, key_id, public_key, enrolled, revoked, reach_state, reach_since, last_contact)
				VALUES (?, ?, 'test', ?, ?, ?, ?, ?, ?, ?)`, a.name, store.Time(t0), k.Public().ID().String(), k.Public().String(),
				store.Time(t0), revoked, a.reach, store.Time(t0), store.Time(t0)); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`INSERT INTO host_gaps (agent, start, end) VALUES ('pi.example.org', ?, NULL)`, store.Time(t0))
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// The first start knows no time before it.
	r.recordDowntime(ctx)
	if g := gaps(t, db, "nas.example.org"); len(g) != 0 {
		t.Fatalf("a gap at the first start: %v", g)
	}
	clk.set(t0.Add(time.Minute))
	r.Close() // stamps the time it stops

	// Down for an hour.
	clk.set(t0.Add(time.Hour))
	r2 := restart(t, db, clk)
	r2.recordDowntime(ctx)
	g := gaps(t, db, "nas.example.org")
	if len(g) != 1 || !g[0].From.Equal(t0.Add(time.Minute)) || !g[0].To.Equal(t0.Add(time.Hour)) {
		t.Fatalf("the downtime: %v", g)
	}
	if g := gaps(t, db, "pi.example.org"); len(g) != 1 || !g[0].To.IsZero() {
		t.Fatalf("the unreachable agent: %v", g)
	}
	if g := gaps(t, db, "old.example.org"); len(g) != 0 {
		t.Fatalf("the revoked agent: %v", g)
	}
	h, err := r2.History(ctx, "nas.example.org", "web")
	if err != nil || len(h.Unknown) != 1 || !h.Unknown[0].From.Equal(t0.Add(time.Minute)) {
		t.Fatalf("history: %+v %v", h.Unknown, err)
	}

	// Running stamps the time; a crash afterwards marks from the last stamp.
	clk.set(t0.Add(time.Hour + 10*time.Minute))
	r2.stampAlive(ctx, clk.Now())
	clk.set(t0.Add(2 * time.Hour))
	restart(t, db, clk).recordDowntime(ctx)
	if g := gaps(t, db, "nas.example.org"); len(g) != 2 || !g[1].From.Equal(t0.Add(time.Hour+10*time.Minute)) || !g[1].To.Equal(t0.Add(2*time.Hour)) {
		t.Fatalf("after a crash: %v", g)
	}

	// A clock that went back marks nothing.
	clk.set(t0.Add(30 * time.Minute))
	restart(t, db, clk).recordDowntime(ctx)
	if g := gaps(t, db, "nas.example.org"); len(g) != 2 {
		t.Fatalf("a clock that went back: %v", g)
	}

	// A stamp from a clock that was wrong (years behind) does not hide the whole history:
	// the gap begins at the oldest time kept.
	r3 := restart(t, db, clk)
	r3.stampAlive(ctx, time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC))
	clk.set(t0.Add(3 * time.Hour))
	r4 := restart(t, db, clk)
	r4.recordDowntime(ctx)
	if g := gaps(t, db, "nas.example.org"); len(g) != 3 || !g[0].From.Equal(t0.Add(3*time.Hour-r4.retention())) {
		t.Fatalf("a stamp from a wrong clock: %v", g)
	}
}

// A server stopped right after its start warns about nothing: the canceled read is no fault.
// It keeps the old stamp, so that the next start marks the downtime before it as well.
func TestDowntimeCanceled(t *testing.T) {
	clk := &clock{now: t0}
	r, db := testRegistry(t, clk)
	r.stampAlive(context.Background(), t0) // the last run

	clk.set(t0.Add(time.Hour))
	r2 := restart(t, db, clk)
	var buf bytes.Buffer
	r2.log = slog.New(slog.NewTextHandler(&buf, nil))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r2.recordDowntime(ctx)
	if buf.Len() != 0 {
		t.Errorf("log: %s", buf.String())
	}
	clk.set(t0.Add(time.Hour + time.Second))
	r2.Close()

	clk.set(t0.Add(2 * time.Hour))
	restart(t, db, clk).recordDowntime(context.Background())
	if g := gaps(t, db, "nas.example.org"); len(g) != 1 || !g[0].From.Equal(t0) || !g[0].To.Equal(t0.Add(2*time.Hour)) {
		t.Fatalf("the downtime: %v", g)
	}
}
