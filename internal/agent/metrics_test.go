package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/events"

	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/dockerapi"
	"github.com/rosdock/rosdock/internal/metrics"
	"github.com/rosdock/rosdock/internal/protocol"
)

// enrolledRunner returns a runner of an agent enrolled before, without a server: what the
// agent does on its own after a restart.
func enrolledRunner(t *testing.T, data string, docker *fakeDocker) *runner {
	t.Helper()
	if _, err := os.Stat(filepath.Join(data, StateFile)); err != nil {
		if err := os.MkdirAll(data, 0o700); err != nil {
			t.Fatal(err)
		}
		k, err := protocol.NewPrivateKey(protocol.NewSeed())
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(State{Name: "nas.example.org", ServerKey: k.Public().String(), Enrolled: time.Now().UTC()})
		if err := os.WriteFile(filepath.Join(data, StateFile), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := config.Load(config.Agent, []string{"ROSDOCK_CORE_DATA_DIR=" + data, "ROSDOCK_AGENT_SERVER_URLS=https://server.example.org"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := newRunner(cfg, slog.New(slog.DiscardHandler), docker)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.dd.Close() })
	return r
}

func metricsDocker() *fakeDocker {
	return &fakeDocker{host: dockerapi.HostInfo{CPUs: 4, MemoryBytes: 8 << 30}, events: make(chan events.Message),
		containers: map[string]container.InspectResponse{
			"c1": {ID: "c1", Name: "/web", State: &container.State{Status: container.StateRunning}},
		}}
}

// The agent measures only with the metrics settings of a server, keeps the values in its
// buffer, and keeps the settings for the next start, so that it measures before it reaches
// the server again (D-126 (3)).
func TestAgentMetrics(t *testing.T) {
	data := filepath.Join(privDir(t), "data")
	docker := metricsDocker()
	r := enrolledRunner(t, data, docker)
	r.metricsTick = 150 * time.Millisecond // rates need 100 ms between two readings
	r.met = r.newMetrics()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.met.Run(ctx); close(done) }()

	// Settings of a server before the metrics: nothing is measured.
	r.applySettings(protocol.Settings{CollectIntervalSeconds: 60, DiskUsageIntervalSeconds: 3600}.WithVersion())
	time.Sleep(50 * time.Millisecond)
	docker.mu.Lock()
	calls := docker.statsCalls
	docker.mu.Unlock()
	if calls != 0 || r.buf.Size() != 0 {
		t.Fatalf("measured without metrics settings: %d stats, %d bytes", calls, r.buf.Size())
	}

	r.applySettings(protocol.Settings{CollectIntervalSeconds: 60, DiskUsageIntervalSeconds: 3600,
		MetricsIntervalSeconds: 60, MetricsBufferHours: 48}.WithVersion())
	waitHost(t, r.buf)
	cancel()
	<-done
	st, err := r.dd.state()
	if err != nil || st.MetricsIntervalSeconds != 60 || st.MetricsBufferHours != 48 {
		t.Fatalf("kept settings %+v %v", st, err)
	}
	if files, _ := os.ReadDir(filepath.Join(data, metrics.BufferDir)); len(files) == 0 {
		t.Error("no files in the buffer")
	}

	// After a restart, before any contact with the server.
	r2 := enrolledRunner(t, data, docker)
	r2.metricsTick = 5 * time.Millisecond
	r2.met = r2.newMetrics()
	before, _, _ := r2.buf.Next(1 << 30)
	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan struct{})
	go func() { r2.met.Run(ctx2); close(done2) }()
	deadline := time.Now().Add(20 * time.Second)
	for {
		got, _, _ := r2.buf.Next(1 << 30)
		if len(got) > len(before)+2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no measuring after a restart")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel2()
	<-done2
}

// waitHost waits until the buffer holds host values.
func waitHost(t *testing.T, b *metrics.Buffer) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		rs, _, err := b.Next(1 << 30)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rs {
			if r.Host != nil {
				if r.Host.CPUs != 4 || r.Host.Measured != 1 || r.Host.NetRxBytes <= 0 {
					t.Fatalf("host %+v", r.Host)
				}
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("no host values in the buffer")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A buffer that cannot be opened is no reason to stop managing the host: the agent starts
// without metrics and does not say metrics: true (review L3).
func TestAgentWithoutBuffer(t *testing.T) {
	data := filepath.Join(privDir(t), "data")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, metrics.BufferDir), []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := enrolledRunner(t, data, metricsDocker())
	if r.buf != nil || r.met != nil {
		t.Fatal("metrics without a buffer")
	}
	r.applySettings(protocol.Settings{CollectIntervalSeconds: 60, DiskUsageIntervalSeconds: 3600,
		MetricsIntervalSeconds: 60, MetricsBufferHours: 24}.WithVersion())
}

// The wait before the backlog is below the time between deliveries, and none without one.
func TestSpread(t *testing.T) {
	for _, d := range []time.Duration{-time.Second, 0} {
		if got := spread(d); got != 0 {
			t.Errorf("spread(%v) = %v", d, got)
		}
	}
	for range 100 {
		if got := spread(10 * time.Second); got < 0 || got >= 10*time.Second {
			t.Fatalf("spread(10s) = %v", got)
		}
	}
}

// A 429 asks at least a second and at most maxRetryAfter, also with a value that would
// overflow: the header of a 429 without a message is not authenticated.
func TestRateLimitedBounds(t *testing.T) {
	for secs, want := range map[string]time.Duration{
		"": time.Second, "0": time.Second, "-5": time.Second, "7": 7 * time.Second,
		"99999999999": maxRetryAfter, "3601": maxRetryAfter,
	} {
		if got := rateLimited(secs).RetryAfter; got != want {
			t.Errorf("rateLimited(%q) = %v, want %v", secs, got, want)
		}
	}
}
