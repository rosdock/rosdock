package hostrun

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/protocol"
)

// records takes what a Metrics keeps.
type records struct {
	mu   sync.Mutex
	got  []protocol.MetricsRecord
	fail error
}

func (r *records) keep(rec protocol.MetricsRecord) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail != nil {
		return false, r.fail
	}
	r.got = append(r.got, rec)
	return false, nil
}

func (r *records) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.got)
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second) // the slow runner (ci-langsamer-runner)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Metrics measures nothing without an interval (a server before the metrics), measures at
// the interval once it has one, and stops again when it is taken away.
func TestMetrics(t *testing.T) {
	_, c := recorded(t, dockertest.LXCFS)
	var got records
	disk := &protocol.DockerDisk{Images: 1 << 30}
	// The recorded clock never moves, so every round is a new host sample a second later.
	var mu sync.Mutex
	now := time.Unix(1_800_000_000, 0)
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		now = now.Add(time.Second)
		return now
	}
	m := NewMetrics(MetricsOptions{Docker: c, Keep: got.keep, Disk: func() *protocol.DockerDisk { return disk },
		BufferBytes: func() int64 { return 77 }, Now: clock, Tick: 5 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	time.Sleep(50 * time.Millisecond)
	if got.count() != 0 {
		t.Fatal("measured without an interval")
	}
	m.SetInterval(time.Minute) // Tick makes it 5 ms
	waitFor(t, "host values", func() bool { return got.count() >= 3 })
	got.mu.Lock()
	var h *protocol.HostSample
	for _, r := range got.got {
		if r.Host != nil { // the first round has none, it primes the rates
			h = r.Host
			break
		}
	}
	got.mu.Unlock()
	if h == nil || h.Docker == nil || *h.Docker != *disk || h.BufferBytes != 77 || h.Measured != 2 || h.CPUs != 1 {
		t.Fatalf("host %+v", h)
	}

	m.SetInterval(0)
	time.Sleep(30 * time.Millisecond)
	n := got.count()
	time.Sleep(50 * time.Millisecond)
	if got.count() != n {
		t.Error("measured after the interval was taken away")
	}
}

// A buffer that cannot keep the values does not stop the measuring.
func TestMetricsKeepFails(t *testing.T) {
	_, c := recorded(t, dockertest.LXCFS)
	got := records{fail: errors.New("disk full")}
	m := NewMetrics(MetricsOptions{Docker: c, Keep: got.keep, Tick: 5 * time.Millisecond})
	m.SetInterval(time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	time.Sleep(30 * time.Millisecond)
	got.mu.Lock()
	got.fail = nil
	got.mu.Unlock()
	waitFor(t, "values after the failure", func() bool { return got.count() > 0 })
}

func TestDockerDiskOf(t *testing.T) {
	if dockerDiskOf(nil) != nil {
		t.Error("unknown is not nil")
	}
	u := &protocol.DiskUsage{Images: protocol.UsageTotal{SizeBytes: 10}, Volumes: protocol.UsageTotal{SizeBytes: -1}, BuildCache: protocol.UsageTotal{SizeBytes: 3}}
	if got := *dockerDiskOf(u); got != (protocol.DockerDisk{Images: 10, BuildCache: 3}) {
		t.Errorf("got %+v", got)
	}
}

// A stop while the values are kept is no fault: the error it brings is not logged.
func TestMetricsKeepStopped(t *testing.T) {
	_, c := recorded(t, dockertest.LXCFS)
	var buf syncBuffer
	ctx, cancel := context.WithCancel(context.Background())
	keep := func(protocol.MetricsRecord) (bool, error) {
		cancel()
		return false, context.Canceled
	}
	m := NewMetrics(MetricsOptions{Docker: c, Keep: keep, Tick: 5 * time.Millisecond,
		Log: slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))})
	m.SetInterval(time.Minute)
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("did not stop")
	}
	if s := buf.String(); s != "" {
		t.Errorf("log: %s", s)
	}
}

// syncBuffer is a bytes.Buffer for a logger in another goroutine.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
