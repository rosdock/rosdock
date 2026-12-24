package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/rosdock/rosdock/internal/metrics"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/metricsdb"
)

// metricsServer is a server that keeps metrics; its agents measure every 150 ms (rates need
// 100 ms between two readings).
func metricsServer(t *testing.T) *server {
	t.Helper()
	s := newServerWith(t, 300*time.Millisecond, func(s *server, o *agents.Options) {
		// The agents measure every 150 ms: host values on a grid of a second, not of ten.
		s.metrics = metricsdb.New(metricsdb.Options{DB: s.db, Now: s.clock.now, HostStepSeconds: 1})
		o.Metrics, o.MetricsInterval = s.metrics, 10*time.Second
		o.MetricsRounds = 200 // a round every 150 ms, not every 5 s
	})
	s.metricsTick = 150 * time.Millisecond
	return s
}

// backfillOf is the rate of the backfill the agent got in poll.ok.
func backfillOf(a *testAgent) int {
	a.r.send.mu.Lock()
	defer a.r.send.mu.Unlock()
	return a.r.send.backfill
}

// hostRows counts the host values the server has of an agent.
func (s *server) hostRows(t *testing.T, agent string) int {
	t.Helper()
	var n int
	table := "metrics_host_" + time.Now().UTC().Format("20060102")
	err := s.db.Read().QueryRow(`SELECT count(*) FROM `+table+` m JOIN series s ON s.id = m.series WHERE s.agent = ? AND s.container = ''`, agent).Scan(&n)
	if err != nil {
		return 0 // no table yet
	}
	return n
}

// The agent tells it measures, gets the metrics settings, and its rounds reach the server's
// tables (D-174). While the server does not take them, the buffer keeps them; afterwards
// every round arrives, each once.
func TestMetricsDelivery(t *testing.T) {
	s := metricsServer(t)
	tok := s.invite(t, "nas.example.org")
	a := startAgent(t, s, tok, "")
	a.docker.setContainer(container.InspectResponse{ID: "c1", Name: "/web", State: &container.State{Status: container.StateRunning}})
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("agent:\n%s\nserver:\n%s", a.log.String(), s.log.String())
		}
	})
	eventually(t, "host values on the server", func() bool { return s.hostRows(t, "nas.example.org") >= 2 })
	eventually(t, "the rate of the backfill from the server", func() bool { return backfillOf(a) > 0 })

	s.metricsDown.Store(true)
	var kept []protocol.MetricsRecord
	eventually(t, "several rounds kept back in the buffer", func() bool {
		recs, _, err := a.r.buf.Next(1 << 30)
		kept = recs
		return err == nil && len(recs) >= 3
	})
	before := s.hostRows(t, "nas.example.org")
	s.metricsDown.Store(false)
	eventually(t, "the current rounds on the server", func() bool { return s.hostRows(t, "nas.example.org") >= before+5 })
	// Rounds come every 150 ms here: on a slow runner a delivery takes longer, and a new
	// round always stands behind it. No new rounds, then, while the test waits for the buffer.
	a.r.met.SetInterval(0)
	time.Sleep(300 * time.Millisecond)
	eventually(t, "the buffer sent", func() bool { return !a.r.buf.Pending() })

	// Every round the server did not get is on the server now, and no value twice (the
	// current rounds came by themselves as well).
	recs, _, err := a.r.buf.Next(1 << 30)
	if err != nil || len(recs) != 0 {
		t.Fatalf("still in the buffer: %d %v", len(recs), err)
	}
	table := "metrics_host_" + time.Now().UTC().Format("20060102")
	for _, r := range kept {
		if r.Host == nil {
			continue
		}
		var n int
		if err := s.db.Read().QueryRow(`SELECT count(*) FROM `+table+` WHERE t = ?`, r.Host.Time).Scan(&n); err != nil || n != 1 {
			t.Errorf("the kept round of %d: %d on the server, %v", r.Host.Time, n, err)
		}
	}
	var dup int
	if err := s.db.Read().QueryRow(`SELECT count(*) - count(DISTINCT t) FROM ` + table).Scan(&dup); err != nil || dup != 0 {
		t.Errorf("%d values twice: %v", dup, err)
	}
}

// A server that throttles (429) is no fault: the agent waits as asked, without a warning,
// and sends everything afterwards (architecture 5.11, M-AVAIL-02).
func TestMetricsThrottled(t *testing.T) {
	s := metricsServer(t)
	tok := s.invite(t, "nas.example.org")
	a := startAgent(t, s, tok, "")
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("agent:\n%s", a.log.String())
		}
	})
	eventually(t, "host values on the server", func() bool { return s.hostRows(t, "nas.example.org") >= 2 })

	s.metricsFull.Store(true)
	eventually(t, "values kept back in the buffer", func() bool { return a.r.buf.Pending() })
	time.Sleep(time.Second)
	s.metricsFull.Store(false)
	// No new rounds while the test waits for the buffer, as in TestMetricsDelivery: on a slow
	// runner a new round always stands behind the delivery.
	a.r.met.SetInterval(0)
	time.Sleep(300 * time.Millisecond)
	eventually(t, "the buffer sent", func() bool { return !a.r.buf.Pending() })
	if strings.Contains(a.log.String(), "cannot send the metrics") {
		t.Error("the agent warned about a server that throttles")
	}
}

// Only an agent that tells it measures gets the metrics settings; one that does not (an
// older one, or one without a buffer) gets the settings as before, since both sides refuse
// unknown members (D-174).
func TestMetricsSettingsOnlyForMeasuringAgents(t *testing.T) {
	s := metricsServer(t)
	if st := s.reg.Settings("pi.example.org"); st.MetricsIntervalSeconds != 0 {
		t.Errorf("an unknown agent gets %+v", st)
	}
	tok := s.invite(t, "nas.example.org")
	startAgent(t, s, tok, "")
	eventually(t, "the metrics settings for the measuring agent", func() bool {
		st := s.reg.Settings("nas.example.org")
		return st.MetricsIntervalSeconds == 10 && st.MetricsBufferHours == 24
	})

	// Without a buffer the agent does not measure and does not tell it.
	data := filepath.Join(privDir(t), "data")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, metrics.BufferDir), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	tok = s.invite(t, "pi.example.org")
	a := startAgent(t, s, tok, data)
	eventually(t, "the agent without a buffer polls", func() bool { return s.info(t, "pi.example.org").Version != "" })
	if a.r.met != nil {
		t.Fatal("measuring without a buffer")
	}
	if n := backfillOf(a); n != 0 {
		t.Errorf("the agent without a buffer gets a rate of the backfill: %d", n)
	}
	if st := s.reg.Settings("pi.example.org"); st.MetricsIntervalSeconds != 0 || st.MetricsBufferHours != 0 {
		t.Errorf("the agent without a buffer gets %+v", st)
	}
}
