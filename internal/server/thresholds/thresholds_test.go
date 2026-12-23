package thresholds

import (
	"context"
	"log/slog"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/metricsdb"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/store"
)

func pts(step, last int64, vs ...float64) []point {
	out := make([]point, len(vs))
	for i, v := range vs {
		out[i] = point{end: last - int64(len(vs)-1-i)*step, v: new(v)}
	}
	return out
}

// D-174, step 6a: a value counts when it stays above the limit for the minutes, without a
// gap, up to a value that is still now.
func TestLasting(t *testing.T) {
	const now, step = 100_000, 60
	fresh := freshSince(now, step)
	gap := pts(step, now, 90, 90, 90, 90, 90, 90)
	gap[2].end -= 31 // more than one and a half steps after the one before
	for _, c := range []struct {
		name string
		ps   []point
		d    int64
		want bool
	}{
		{"five values of a minute make five minutes", pts(step, now, 90, 90, 90, 90, 90), 300, true},
		{"four are too short", pts(step, now, 50, 90, 90, 90, 90), 300, false},
		{"a peak", pts(step, now, 50, 50, 50, 50, 99), 300, false},
		{"the newest below", pts(step, now, 90, 90, 90, 90, 90, 80), 300, false},
		{"at the limit is not above", pts(step, now, 85, 85, 85, 85, 85), 300, false},
		{"one step longer than the minutes", pts(step, now, 90), 30, true},
		{"too old", pts(step, fresh-1, 90, 90, 90, 90, 90), 300, false},
		{"just fresh", pts(step, fresh, 90, 90, 90, 90, 90), 300, true},
		{"a gap breaks the run", gap, 300, false},
		{"none", nil, 300, false},
		{"unknown breaks the run", append(pts(step, now-step, 90, 90, 90, 90), point{end: now}), 300, false},
	} {
		if got := lasting(c.ps, 85, c.d, step, fresh); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	// A gap a step and a half long is no gap.
	ok := pts(step, now, 90, 90, 90, 90, 90, 90)
	ok[0].end -= 30
	if !lasting(ok, 85, 360, step, fresh) {
		t.Error("a step and a half was taken for a gap")
	}
}

func host(t, cpus, mem, cpuMilli, memBytes int64, docker *int64) metricsdb.HostPoint {
	cpu, m := new(float64(cpuMilli)/float64(cpus)/10), new(float64(memBytes)*100/float64(mem))
	return metricsdb.HostPoint{T: t, CPU: cpu, Memory: m, Docker: docker}
}

func TestEvaluate(t *testing.T) {
	cfg, err := rosdockyml.FromFiles(map[string]string{"_rosdock.yml": `metrics:
  threshold_minutes: 3
  thresholds:
    host_cpu_percent: { warning: 80, error: 95 }
    containers_memory_percent_of_host: { warning: 50 }
    container_memory_percent_of_limit: { warning: 90, error: 98 }
    docker_disk_bytes: { warning: 100GB }
    docker_disk_growth_per_day_bytes: { warning: 10GB, error: 50GB }
`})
	if err != nil {
		t.Fatal(err)
	}
	const now = 1_000_020
	var r metricsdb.Recent
	disk := new(int64(150e9))
	for i := range int64(4) {
		// CPU 90 % (above the warning only), memory 40 % (below).
		r.Host = append(r.Host, host(now-180+i*60, 4, 1000, 3600, 400, disk))
	}
	r.Containers = map[string][]metricsdb.ContainerPoint{
		"db":   {{End: now - 300, Memory: new(99.0)}, {End: now, Memory: new(99.0)}},
		"web":  {{End: now, Memory: new(95.0)}},
		"free": {{End: now, Memory: nil}}, // without a limit
		"low":  {{End: now, Memory: new(10.0)}},
	}
	before := new(int64(110e9)) // 40 GB grown: a warning
	got := Evaluate(cfg.Thresholds("nas"), r, before, now, 60)
	want := []Over{
		{Name: rosdockyml.ThresholdContainerMemory, Container: "db", Error: true, Limit: "98", Minutes: 3},
		{Name: rosdockyml.ThresholdContainerMemory, Container: "web", Limit: "90", Minutes: 3},
		{Name: rosdockyml.ThresholdHostCPU, Limit: "80", Minutes: 3},
		{Name: rosdockyml.ThresholdDockerDisk, Limit: "100GB", Minutes: 3},
		{Name: rosdockyml.ThresholdDockerGrowth, Limit: "10GB"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got\n%+v\nwant\n%+v", got, want)
	}
	// Without the value of a day before, no growth; without thresholds nothing at all.
	if got := Evaluate(cfg.Thresholds("nas"), r, nil, now, 60); len(got) != 4 {
		t.Errorf("without the day before: %+v", got)
	}
	if got := Evaluate(rosdockyml.Empty().Thresholds("nas"), r, before, now, 60); len(got) != 0 {
		t.Errorf("without thresholds: %+v", got)
	}
	// A host that stopped sending: nothing, the growth neither.
	if got := Evaluate(cfg.Thresholds("nas"), r, before, now+3600, 60); len(got) != 0 {
		t.Errorf("an hour later: %+v", got)
	}
}

type changes struct {
	mu   sync.Mutex
	list []string
}

func (c *changes) add(a string) {
	c.mu.Lock()
	c.list = append(c.list, a)
	c.mu.Unlock()
}

func (c *changes) take() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.list
	c.list = nil
	return out
}

// The service reads the values from the database and tells only of changes.
func TestService(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "data"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	clock := func() time.Time { return now }
	ms := metricsdb.New(metricsdb.Options{DB: db, RetentionDays: 2, Now: clock})
	cfg, err := rosdockyml.FromFiles(map[string]string{"nas/_rosdock.yml": `metrics:
  thresholds:
    host_cpu_percent: { warning: 80 }
    container_memory_percent_of_limit: { error: 90 }
    docker_disk_growth_per_day_bytes: { warning: 1GB }
`})
	if err != nil {
		t.Fatal(err)
	}
	var seen changes
	s := New(Options{Store: ms, Config: func() *rosdockyml.Config { return cfg }, Hosts: func() []string { return []string{"nas", "pi"} },
		Now: clock, Log: slog.New(slog.DiscardHandler), OnChange: seen.add})
	ctx := context.Background()
	add := func(agent string, at int64, cpuMilli, images int64, window bool) {
		t.Helper()
		rec := protocol.MetricsRecord{Host: &protocol.HostSample{Time: at, CPUs: 2, MemoryBytes: 1000, ContainersCPUMilli: cpuMilli,
			Docker: &protocol.DockerDisk{Images: images}}}
		if window {
			rec.Containers = []protocol.ContainerWindow{{Name: "db", Start: at - at%protocol.WindowSeconds - protocol.WindowSeconds, Readings: 5,
				MemoryBytes: protocol.Stat{Avg: 95, Max: 99}, MemoryLimit: 100}}
		}
		if _, err := ms.Add(ctx, agent, []protocol.MetricsRecord{rec}); err != nil {
			t.Fatal(err)
		}
	}
	// A day before: 1 GB less.
	add("nas", now.Unix()-24*3600-60, 100, 2e9, false)
	for i := range int64(6) {
		add("nas", now.Unix()-300+i*60, 1700, 3.5e9, i == 5) // 85 % of the CPUs
		add("pi", now.Unix()-300+i*60, 1900, 1e9, true)      // no thresholds
	}
	s.Changed("")
	s.Flush(ctx)
	want := []Over{
		{Name: rosdockyml.ThresholdContainerMemory, Container: "db", Error: true, Limit: "90", Minutes: 5},
		{Name: rosdockyml.ThresholdHostCPU, Limit: "80", Minutes: 5},
		{Name: rosdockyml.ThresholdDockerGrowth, Limit: "1GB"},
	}
	if got := s.Of("nas"); !reflect.DeepEqual(got, want) {
		t.Errorf("nas\n%+v\nwant\n%+v", got, want)
	}
	if got := s.Of("pi"); len(got) != 0 {
		t.Errorf("pi without thresholds: %+v", got)
	}
	if got := seen.take(); !reflect.DeepEqual(got, []string{"nas"}) {
		t.Errorf("changes %v", got)
	}
	// The same again: no change to tell.
	s.Changed("nas")
	s.Flush(ctx)
	if got := seen.take(); len(got) != 0 {
		t.Errorf("told again: %v", got)
	}
	// Twenty minutes without values: the host drops out.
	now = now.Add(20 * time.Minute)
	s.Changed("nas")
	s.Flush(ctx)
	if got := s.Of("nas"); len(got) != 0 {
		t.Errorf("a host without values: %+v", got)
	}
	if got := seen.take(); !reflect.DeepEqual(got, []string{"nas"}) {
		t.Errorf("changes %v", got)
	}
}

// Run checks every host at the start, then says it is ready, and stops with ctx.
func TestRunReady(t *testing.T) {
	cfg := rosdockyml.Empty()
	checked := make(chan struct{})
	s := New(Options{Config: func() *rosdockyml.Config { return cfg }, Hosts: func() []string { close(checked); return nil },
		Log: slog.New(slog.DiscardHandler)})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(done)
	}()
	select {
	case <-s.Ready():
	case <-time.After(30 * time.Second):
		t.Fatal("not ready")
	}
	select {
	case <-checked:
	default:
		t.Error("ready before the hosts were checked")
	}
	cancel()
	<-done
}
