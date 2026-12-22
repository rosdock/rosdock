package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/rosdock/rosdock/internal/metrics"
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
	})
	s.metricsTick = 150 * time.Millisecond
	return s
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

	s.metricsDown.Store(true)
	eventually(t, "values kept back in the buffer", func() bool { return a.r.buf.Pending() })
	time.Sleep(time.Second) // several rounds the server does not get
	before := s.hostRows(t, "nas.example.org")
	s.metricsDown.Store(false)
	eventually(t, "the buffer sent", func() bool { return !a.r.buf.Pending() && s.hostRows(t, "nas.example.org") >= before+5 })
	a.r.met.SetInterval(0) // no new rounds while the test looks
	time.Sleep(300 * time.Millisecond)
	eventually(t, "the last round sent", func() bool { return !a.r.buf.Pending() })

	// Every round in the buffer is on the server, and none twice (the current rounds came
	// by themselves as well).
	recs, _, err := a.r.buf.Next(1 << 30)
	if err != nil || len(recs) != 0 {
		t.Fatalf("still in the buffer: %d %v", len(recs), err)
	}
	var dup int
	table := "metrics_host_" + time.Now().UTC().Format("20060102")
	if err := s.db.Read().QueryRow(`SELECT count(*) - count(DISTINCT t) FROM ` + table).Scan(&dup); err != nil || dup != 0 {
		t.Errorf("%d values twice: %v", dup, err)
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
	if st := s.reg.Settings("pi.example.org"); st.MetricsIntervalSeconds != 0 || st.MetricsBufferHours != 0 {
		t.Errorf("the agent without a buffer gets %+v", st)
	}
}
