package agents

import (
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
)

// The agents that backfill share the budget; each keeps at least one delivery per minute.
func TestBackfillRate(t *testing.T) {
	for n, want := range map[int]int{0: backfillMost, 1: backfillMost, 4: backfillMost, 5: 24, 60: 2, 120: 1, 1000: 1} {
		if got := backfillRate(n); got != want {
			t.Errorf("%d agents: %d, want %d", n, got, want)
		}
	}
}

// One recent record is the current round; more records, or an old one, come from the buffer.
func TestLive(t *testing.T) {
	clk := &clock{now: t0}
	r, _ := testRegistry(t, clk)
	host := func(at time.Time) protocol.MetricsRecord {
		return protocol.MetricsRecord{Host: &protocol.HostSample{Time: at.Unix()}}
	}
	window := func(end time.Time) protocol.MetricsRecord {
		return protocol.MetricsRecord{Containers: []protocol.ContainerWindow{{Name: "web", Start: end.Unix() - protocol.WindowSeconds}}}
	}
	for name, c := range map[string]struct {
		recs []protocol.MetricsRecord
		live bool
	}{
		"current round":           {[]protocol.MetricsRecord{host(t0)}, true},
		"windows only":            {[]protocol.MetricsRecord{window(t0)}, true},
		"two rounds":              {[]protocol.MetricsRecord{host(t0.Add(-time.Minute)), host(t0)}, false},
		"an old round":            {[]protocol.MetricsRecord{host(t0.Add(-time.Hour))}, false},
		"three intervals ago":     {[]protocol.MetricsRecord{host(t0.Add(-3*time.Minute - time.Second))}, false},
		"within two and a minute": {[]protocol.MetricsRecord{host(t0.Add(-3 * time.Minute))}, true},
	} {
		if got := r.live(protocol.Metrics{Records: c.recs}, t0); got != c.live {
			t.Errorf("%s: live %v", name, got)
		}
	}
}

// M-AVAIL-02: the server holds every agent to the rate of the backfill, whatever it sends;
// the current round has its own bucket and always goes at the pace of measuring.
func TestAllowMetrics(t *testing.T) {
	clk := &clock{now: t0}
	r, _ := testRegistry(t, clk)
	r.mu.Lock()
	a := r.byName["nas.example.org"]
	r.mu.Unlock()

	// From the buffer: the burst, then one every two seconds (30 per minute alone).
	for i := range backfillBurst {
		if _, ok := r.allowMetrics(a, false, t0); !ok {
			t.Fatalf("delivery %d of the burst refused", i)
		}
	}
	wait, ok := r.allowMetrics(a, false, t0)
	if ok || wait <= 0 || wait > 2*time.Second {
		t.Fatalf("past the burst: %v %v", ok, wait)
	}
	if _, ok := r.allowMetrics(a, false, t0.Add(wait)); !ok {
		t.Fatal("refused after the wait it was told")
	}
	// The current round goes all the same.
	if _, ok := r.allowMetrics(a, true, t0); !ok {
		t.Fatal("the current round was refused while the backfill was throttled")
	}

	// The agent counts as backfilling, and its rate falls with every other one.
	r.countBackfill(t0)
	r.mu.Lock()
	n, rate := r.backfilling, r.metricsBackfill()
	r.mu.Unlock()
	if n != 1 || rate != backfillRate(2) {
		t.Fatalf("backfilling %d, rate %d", n, rate)
	}
	r.countBackfill(t0.Add(wait + backfillRecent))
	r.mu.Lock()
	n = r.backfilling
	r.mu.Unlock()
	if n != 0 {
		t.Fatalf("still backfilling after %v", backfillRecent)
	}

	// Rounds faster than two per interval are refused past the burst.
	b := &agent{name: "pi.example.org"}
	refused := false
	for range liveBurst + 1 {
		if _, ok := r.allowMetrics(b, true, t0); !ok {
			refused = true
		}
	}
	if !refused {
		t.Fatal("rounds past the burst all passed")
	}
	if _, ok := r.allowMetrics(b, true, t0.Add(r.o.MetricsInterval/2)); !ok {
		t.Fatal("a round half an interval later was refused")
	}
}

// A delivery is let in before it takes a place to store only while the agent has no other
// one in and one of its buckets has a token: an agent past its rate cannot keep the places
// busy with deliveries that are refused afterwards.
func TestStartMetrics(t *testing.T) {
	clk := &clock{now: t0}
	r, _ := testRegistry(t, clk)
	a := &agent{name: "pi.example.org"}

	if _, ok := r.startMetrics(a, t0); !ok {
		t.Fatal("the first delivery refused")
	}
	if wait, ok := r.startMetrics(a, t0); ok || wait <= 0 {
		t.Fatalf("a second delivery at the same time: %v %v", ok, wait)
	}
	r.endMetrics(a)

	// Both buckets empty: refused before it is unpacked, with the wait for the first token.
	for range backfillBurst {
		r.allowMetrics(a, false, t0)
	}
	for range liveBurst {
		r.allowMetrics(a, true, t0)
	}
	wait, ok := r.startMetrics(a, t0)
	if ok || wait <= 0 || wait > 2*time.Second {
		t.Fatalf("with empty buckets: %v %v", ok, wait)
	}
	if _, ok := r.startMetrics(a, t0.Add(wait)); !ok {
		t.Fatal("refused after the wait it was told")
	}
	r.endMetrics(a)
}
