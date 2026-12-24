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
	gap[2].end -= 41 // more than one and a half steps and the grid after the one before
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
		if got := lasting(c.ps, 85, c.d, step, fresh, false); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	// A distance of a step and a half and the grid is no gap.
	ok := pts(step, now, 90, 90, 90, 90, 90, 90)
	ok[0].end -= 40
	if !lasting(ok, 85, 360, step, fresh, false) {
		t.Error("a step and a half and the grid was taken for a gap")
	}

	// At the shortest interval the times lie on the grid of the server: an agent that waits
	// its 10 seconds after a round of half a second has values 10 and 20 seconds apart.
	var grid []point
	for i := range int64(12) {
		at := now - 120 + i*21/2
		grid = append(grid, point{end: at - at%10, v: new(90.0)})
	}
	if !lasting(grid, 85, 60, 10, freshSince(now, 10), false) {
		t.Error("the grid of the server was taken for gaps")
	}
	if lasting(pts(30, now, 90, 90, 90), 85, 60, 10, freshSince(now, 10), false) {
		t.Error("values three intervals apart make a run")
	}

	// What was above already stays above after a gap, and at the start of what was read; not
	// after a value at or below the limit.
	for _, c := range []struct {
		name string
		ps   []point
		want bool
	}{
		{"after a gap", gap, true},
		{"at the start of what was read", pts(step, now, 90, 90), true},
		{"after a value below", pts(step, now, 50, 90, 90), false},
		{"the newest below", pts(step, now, 90, 90, 50), false},
		{"too old", pts(step, fresh-1, 90, 90), false},
		{"unknown since a restart", append(pts(step, now-120, 90, 90), point{end: now - 60}, point{end: now}), true},
		{"only unknown", []point{{end: now}}, false},
	} {
		if got := lasting(c.ps, 85, 3600, step, fresh, true); got != c.want {
			t.Errorf("held %s: %v", c.name, got)
		}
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
	got := Evaluate(cfg.Thresholds("nas"), r, before, nil, now, 60)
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
	if got := Evaluate(cfg.Thresholds("nas"), r, nil, nil, now, 60); len(got) != 4 {
		t.Errorf("without the day before: %+v", got)
	}
	if got := Evaluate(rosdockyml.Empty().Thresholds("nas"), r, before, nil, now, 60); len(got) != 0 {
		t.Errorf("without thresholds: %+v", got)
	}
	// A host that stopped sending: nothing, the growth neither.
	if got := Evaluate(cfg.Thresholds("nas"), r, before, nil, now+3600, 60); len(got) != 0 {
		t.Errorf("an hour later: %+v", got)
	}

	// Two values after an outage: too short for a new finding, but a warning held before stays,
	// and an error held before falls to a warning where the values are only above that.
	short := metricsdb.Recent{Host: []metricsdb.HostPoint{host(now-60, 4, 1000, 3600, 400, nil), host(now, 4, 1000, 3600, 400, nil)}}
	if got := Evaluate(cfg.Thresholds("nas"), short, nil, nil, now, 60); len(got) != 0 {
		t.Errorf("after an outage: %+v", got)
	}
	held := []Over{{Name: rosdockyml.ThresholdHostCPU, Error: true, Limit: "95", Minutes: 3}}
	if got := Evaluate(cfg.Thresholds("nas"), short, nil, held, now, 60); !reflect.DeepEqual(got, []Over{{Name: rosdockyml.ThresholdHostCPU, Limit: "80", Minutes: 3}}) {
		t.Errorf("held: %+v", got)
	}
	// The newest values do not know the space of Docker yet, as after a restart of the agent: the
	// growth goes by the newest that does.
	restart := metricsdb.Recent{Host: []metricsdb.HostPoint{host(now-60, 4, 1000, 0, 0, disk), host(now, 4, 1000, 0, 0, nil)}}
	if got := Evaluate(cfg.Thresholds("nas"), restart, before, nil, now, 60); !reflect.DeepEqual(got, []Over{{Name: rosdockyml.ThresholdDockerGrowth, Limit: "10GB"}}) {
		t.Errorf("after a restart: %+v", got)
	}
	// A held warning does not make an error.
	hot := metricsdb.Recent{Host: []metricsdb.HostPoint{host(now-60, 4, 1000, 3900, 400, nil), host(now, 4, 1000, 3900, 400, nil)}}
	if got := Evaluate(cfg.Thresholds("nas"), hot, nil, []Over{{Name: rosdockyml.ThresholdHostCPU, Limit: "80", Minutes: 3}}, now, 60); !reflect.DeepEqual(got, []Over{{Name: rosdockyml.ThresholdHostCPU, Limit: "80", Minutes: 3}}) {
		t.Errorf("held warning: %+v", got)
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

// testStore is a database of metrics in a folder of the test, on the given clock.
func testStore(t *testing.T, clock func() time.Time) *metricsdb.Store {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "data"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return metricsdb.New(metricsdb.Options{DB: db, RetentionDays: 2, Now: clock})
}

func addHost(t *testing.T, ms *metricsdb.Store, agent string, at, cpuMilli int64, docker *protocol.DockerDisk) {
	t.Helper()
	rec := protocol.MetricsRecord{Host: &protocol.HostSample{Time: at, CPUs: 2, MemoryBytes: 1000, ContainersCPUMilli: cpuMilli, Docker: docker}}
	if _, err := ms.Add(context.Background(), agent, []protocol.MetricsRecord{rec}); err != nil {
		t.Fatal(err)
	}
}

func config(t *testing.T, file string) *rosdockyml.Config {
	t.Helper()
	cfg, err := rosdockyml.FromFiles(map[string]string{"nas/_rosdock.yml": file})
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// At the shortest interval the values lie on the grid of the server, 10 and 20 seconds apart;
// with threshold_minutes 60 a host stays above until its newest value is no longer fresh, not
// only while the minutes fit into the end of what was read; a host that is gone loses what it
// stayed above.
func TestServiceStore(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	ms := testStore(t, func() time.Time { return now })
	ctx := context.Background()
	cfg := config(t, "metrics:\n  threshold_minutes: 1\n  thresholds:\n    host_cpu_percent: { warning: 80 }\n")
	hosts := []string{"nas"}
	var seen changes
	s := New(Options{Store: ms, Config: func() *rosdockyml.Config { return cfg }, Hosts: func() []string { return hosts },
		Now: func() time.Time { return now }, IntervalSeconds: 10, OnChange: seen.add})
	for i := range int64(12) {
		addHost(t, ms, "nas", now.Unix()-120+i*21/2, 1700, nil) // a round of half a second
	}
	s.Changed("")
	s.Flush(ctx)
	if got := s.Of("nas"); len(got) != 1 {
		t.Fatalf("on the grid of the server: %+v", got)
	}
	// Two minutes without values, then one above: the finding stays, nothing to tell.
	seen.take()
	now = now.Add(2 * time.Minute)
	addHost(t, ms, "nas", now.Unix(), 1700, nil)
	s.Changed("nas")
	s.Flush(ctx)
	if got := s.Of("nas"); len(got) != 1 {
		t.Fatalf("after a gap: %+v", got)
	}
	if got := seen.take(); len(got) != 0 {
		t.Errorf("told after a gap: %v", got)
	}

	// An hour long, up to 14 minutes ago.
	cfg = config(t, "metrics:\n  threshold_minutes: 60\n  thresholds:\n    host_cpu_percent: { warning: 80 }\n")
	now = now.Add(time.Hour)
	for at := now.Unix() - 74*60; at <= now.Unix()-14*60; at += 60 {
		addHost(t, ms, "nas", at, 1700, nil)
	}
	s = New(Options{Store: ms, Config: func() *rosdockyml.Config { return cfg }, Hosts: func() []string { return hosts },
		Now: func() time.Time { return now }, IntervalSeconds: 60, OnChange: seen.add})
	s.Flush(ctx)
	if got := s.Of("nas"); len(got) != 1 || got[0].Minutes != 60 {
		t.Fatalf("an hour up to 14 minutes ago: %+v", got)
	}
	seen.take()
	hosts = nil
	s.Changed("")
	s.Flush(ctx)
	if got := s.Of("nas"); len(got) != 0 {
		t.Errorf("a host that is gone: %+v", got)
	}
	if got := seen.take(); !reflect.DeepEqual(got, []string{"nas"}) {
		t.Errorf("changes %v", got)
	}
}

// A host without a threshold is not read: the service works without a database for it.
func TestNotRead(t *testing.T) {
	cfg := rosdockyml.Empty()
	s := New(Options{Config: func() *rosdockyml.Config { return cfg }, Hosts: func() []string { return []string{"nas"} }})
	s.Flush(context.Background())
	if got := s.Of("nas"); len(got) != 0 {
		t.Errorf("%+v", got)
	}
}

// The reads of the thresholds: the newest known space of Docker, and the windows of the
// containers by their end.
func TestRecentValues(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	ms := testStore(t, func() time.Time { return now })
	ctx := context.Background()
	at := now.Unix() - 3600
	addHost(t, ms, "nas", at, 100, &protocol.DockerDisk{Images: 1e9})
	addHost(t, ms, "nas", at+60, 100, &protocol.DockerDisk{Images: 5e9, Volumes: 1e9})
	addHost(t, ms, "nas", at+120, 100, nil) // unknown
	addHost(t, ms, "pi", at+90, 100, &protocol.DockerDisk{Images: 9e9})
	got, err := ms.DockerBefore(ctx, "nas", at, at+600)
	if err != nil || got == nil || *got != 6e9 {
		t.Errorf("the newest known: %v %v", got, err)
	}
	if got, err := ms.DockerBefore(ctx, "nas", at+120, at+600); err != nil || got != nil {
		t.Errorf("only unknown: %v %v", got, err)
	}

	start := now.Unix() - now.Unix()%protocol.WindowSeconds - 2*protocol.WindowSeconds
	for _, s := range []int64{start, start + protocol.WindowSeconds} {
		rec := protocol.MetricsRecord{Containers: []protocol.ContainerWindow{{Name: "db", Start: s, Readings: 5,
			MemoryBytes: protocol.Stat{Avg: 50, Max: 60}, MemoryLimit: 200}}}
		if _, err := ms.Add(ctx, "nas", []protocol.MetricsRecord{rec}); err != nil {
			t.Fatal(err)
		}
	}
	r, err := ms.RecentValues(ctx, "nas", start+protocol.WindowSeconds, now.Unix()+1, false, true)
	if err != nil {
		t.Fatal(err)
	}
	want := []metricsdb.ContainerPoint{{End: start + protocol.WindowSeconds, Memory: new(25.0)}, {End: start + 2*protocol.WindowSeconds, Memory: new(25.0)}}
	if !reflect.DeepEqual(r.Containers["db"], want) || len(r.Host) != 0 {
		t.Errorf("windows by their end, without the host: %+v %+v", r.Containers, r.Host)
	}
	if r, _ := ms.RecentValues(ctx, "nas", start+protocol.WindowSeconds+1, now.Unix()+1, false, true); len(r.Containers["db"]) != 1 {
		t.Errorf("a window that ended before: %+v", r.Containers)
	}
}

// Every Tick the hosts above a threshold are checked again: one that stopped sending drops out
// without a delivery.
func TestRunTick(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	ms := testStore(t, clock)
	for i := range int64(6) {
		addHost(t, ms, "nas", now.Unix()-300+i*60, 1700, nil)
	}
	cfg := config(t, "metrics:\n  thresholds:\n    host_cpu_percent: { warning: 80 }\n")
	changed := make(chan string, 10)
	s := New(Options{Store: ms, Config: func() *rosdockyml.Config { return cfg }, Hosts: func() []string { return []string{"nas"} },
		Now: clock, Tick: 10 * time.Millisecond, OnChange: func(a string) { changed <- a }})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()
	wait := func(what string) {
		t.Helper()
		select {
		case <-changed:
		case <-time.After(30 * time.Second):
			t.Fatal(what)
		}
	}
	wait("no threshold at the start")
	if len(s.Of("nas")) != 1 {
		t.Fatalf("%+v", s.Of("nas"))
	}
	mu.Lock()
	now = now.Add(20 * time.Minute)
	mu.Unlock()
	wait("the tick did not check again")
	if got := s.Of("nas"); len(got) != 0 {
		t.Errorf("%+v", got)
	}
}

// After a restart the newest host values do not know the space of Docker yet: the growth
// compares the newest value that knows it with a day before that value, not before the newest.
func TestGrowthAfterRestart(t *testing.T) {
	// The known value 10 minutes old, just fresh (15 minutes at an interval of 60 seconds) and
	// just no longer fresh.
	for _, c := range []struct {
		age  int64
		want []Over
	}{
		{600, []Over{{Name: rosdockyml.ThresholdDockerGrowth, Limit: "1GB"}}},
		{900, []Over{{Name: rosdockyml.ThresholdDockerGrowth, Limit: "1GB"}}},
		{910, nil},
	} {
		now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
		ms := testStore(t, func() time.Time { return now })
		known := now.Unix() - c.age
		// Within the hour before a day before the known value, but more than an hour before a
		// day before the newest.
		addHost(t, ms, "nas", known-24*3600-3570, 100, &protocol.DockerDisk{Images: 2e9})
		addHost(t, ms, "nas", known, 100, &protocol.DockerDisk{Images: 3.5e9})
		addHost(t, ms, "nas", now.Unix(), 100, nil)
		cfg := config(t, "metrics:\n  thresholds:\n    docker_disk_growth_per_day_bytes: { warning: 1GB }\n")
		s := New(Options{Store: ms, Config: func() *rosdockyml.Config { return cfg }, Hosts: func() []string { return []string{"nas"} },
			Now: func() time.Time { return now }})
		s.Flush(context.Background())
		if got := s.Of("nas"); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%d seconds old: %+v", c.age, got)
		}
	}
}
