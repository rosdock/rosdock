package metrics

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/rosdock/rosdock/internal/collect"
	"github.com/rosdock/rosdock/internal/dockerapi"
	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/protocol"
)

// fake is a Docker whose counters the test sets.
type fake struct {
	mu      sync.Mutex
	host    dockerapi.HostInfo
	list    []container.Summary
	stats   map[string]container.StatsResponse
	down    bool
	asked   []string
	running int // stats calls at once
	most    int
}

func (f *fake) Host(context.Context) (dockerapi.HostInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return dockerapi.HostInfo{}, errors.New("down")
	}
	return f.host, nil
}

func (f *fake) Containers(context.Context) ([]container.Summary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.list), nil
}

func (f *fake) Stats(_ context.Context, id string) (container.StatsResponse, error) {
	f.mu.Lock()
	f.asked = append(f.asked, id)
	f.running++
	f.most = max(f.most, f.running)
	s, ok := f.stats[id]
	f.mu.Unlock()
	time.Sleep(time.Millisecond)
	f.mu.Lock()
	f.running--
	f.mu.Unlock()
	if !ok {
		return s, dockerapi.ErrNotFound
	}
	return s, nil
}

func stats(at time.Time, cpu, mem, limit, rx uint64) container.StatsResponse {
	var s container.StatsResponse
	s.Read = at
	s.CPUStats.CPUUsage.TotalUsage = cpu
	s.MemoryStats.Usage = mem
	s.MemoryStats.Limit = limit
	s.Networks = map[string]container.NetworkStats{"eth0": {RxBytes: rx}}
	s.PidsStats.Current = 4
	return s
}

func TestSampler(t *testing.T) {
	base := time.Unix(1_800_000_000, 0)
	now := base
	f := &fake{
		host: dockerapi.HostInfo{CPUs: 4, MemoryBytes: 8 << 30},
		list: []container.Summary{
			{ID: "a", Names: []string{"/web"}, State: container.StateRunning},
			{ID: "b", Names: []string{"/db"}, State: container.StateRunning},
			{ID: "c", Names: []string{"/old"}, State: container.StateExited},   // not measured
			{ID: "d", Names: []string{"/gone"}, State: container.StateRunning}, // no stats: stopped in between
		},
		stats: map[string]container.StatsResponse{
			"a": stats(base, 0, 100<<20, 512<<20, 0),
			"b": stats(base, 0, 200<<20, 8<<30, 0), // the host's memory: no limit
		},
	}
	s := NewSampler(f, func() time.Time { return now })
	disk := &protocol.DockerDisk{Images: 5 << 30}

	r, err := s.Measure(context.Background(), disk, 123)
	if err != nil {
		t.Fatal(err)
	}
	if r.Record.Host != nil || len(r.Record.Containers) != 0 || r.Measured != 2 || r.Failed != 1 {
		t.Fatalf("the first round only primes the rates: %+v", r)
	}
	if slices.Contains(f.asked, "c") {
		t.Error("an exited container was measured")
	}

	// A minute later: web used half a CPU and received 6 KiB, db a quarter.
	now = base.Add(time.Minute)
	f.stats["a"] = stats(now, 30e9, 100<<20, 512<<20, 6<<10*60)
	f.stats["b"] = stats(now, 15e9, 300<<20, 8<<30, 0)
	r, err = s.Measure(context.Background(), disk, 123)
	if err != nil {
		t.Fatal(err)
	}
	h := r.Record.Host
	if h == nil {
		t.Fatal("no host values")
	}
	want := protocol.HostSample{Time: now.Unix(), CPUs: 4, MemoryBytes: 8 << 30, ContainersCPUMilli: 750,
		ContainersMemoryBytes: 400 << 20, NetRxBytes: 6 << 10, Measured: 2, Docker: disk, BufferBytes: 123}
	h.AgentCPUMilli, h.AgentMemoryBytes = 0, 0 // the test process itself
	if h.Docker == nil || *h.Docker != *disk {
		t.Errorf("docker %+v", h.Docker)
	}
	h.Docker = disk // a copy within the bounds
	if *h != want {
		t.Errorf("host\n got  %+v\n want %+v", *h, want)
	}
	if err := r.Record.Check(); err != nil {
		t.Errorf("the record does not pass the server's check: %v", err)
	}

	// After the end of the window the containers' windows come.
	now = base.Add(5 * time.Minute)
	f.stats["a"] = stats(now, 60e9, 100<<20, 512<<20, 6<<10*240)
	delete(f.stats, "b") // db stopped
	r, err = s.Measure(context.Background(), disk, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Record.Containers) != 2 {
		t.Fatalf("windows: %+v", r.Record.Containers)
	}
	db, web := r.Record.Containers[0], r.Record.Containers[1]
	if db.Name != "db" || db.MemoryLimit != 0 || db.MemoryBytes != (protocol.Stat{Avg: 250 << 20, Max: 300 << 20}) || db.CPUMilli.Max != 250 {
		t.Errorf("db %+v", db)
	}
	if web.Name != "web" || web.MemoryLimit != 512<<20 || web.Readings != 2 || web.CPUMilli.Max != 500 || web.PIDs != 4 {
		t.Errorf("web %+v", web)
	}
	if err := r.Record.Check(); err != nil {
		t.Errorf("the record does not pass the server's check: %v", err)
	}
	if f.most > parallelStats {
		t.Errorf("%d stats at once, at most %d", f.most, parallelStats)
	}

	// Docker that does not answer: an error and no values, so that the time stays a gap.
	f.down = true
	if _, err := s.Measure(context.Background(), disk, 0); err == nil {
		t.Error("no error while Docker is down")
	}
}

// With the real client against the recorded daemons: the reads go through the allowlist,
// and a container without a limit of its own gets none (also in an LXC without lxcfs,
// where Docker reports the machine's memory, D-174).
func TestSamplerRecorded(t *testing.T) {
	for _, rec := range dockertest.Recordings {
		t.Run(string(rec), func(t *testing.T) {
			d := dockertest.Start(t, rec)
			c, err := dockerapi.New("unix://" + d.Socket)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			base := time.Unix(1_800_000_000, 0)
			now := base
			s := NewSampler(c, func() time.Time { return now })
			if r, err := s.Measure(context.Background(), nil, 0); err != nil || r.Measured != 2 {
				t.Fatalf("%+v %v", r, err)
			}
			now = base.Add(5 * time.Minute)
			r, err := s.Measure(context.Background(), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			if r.Record.Host == nil || r.Record.Host.CPUs != 1 || r.Record.Host.Measured != 2 {
				t.Fatalf("host %+v", r.Record.Host)
			}
			limits := map[string]int64{}
			for _, w := range r.Record.Containers {
				limits[w.Name] = w.MemoryLimit
			}
			if limits["rosdock-sample-web-1"] != 128<<20 || limits["rosdock-sample-worker-1"] != 0 || len(limits) != 2 {
				t.Errorf("limits %v", limits)
			}
			if err := r.Record.Check(); err != nil {
				t.Error(err)
			}
			for _, req := range d.Requests() {
				if req == "GET /containers/"+d.ID("rosdock-sample-exited")+"/stats" {
					t.Error("the exited container was measured")
				}
			}
		})
	}
}

// Docker's names have no limit of length and may hold anything: the windows get the name
// the state shows, and the record passes the server's check (review M1).
func TestSamplerNames(t *testing.T) {
	base := time.Unix(1_800_000_000, 0)
	now := base
	long := strings.Repeat("n", 300)
	f := &fake{host: dockerapi.HostInfo{CPUs: 1, MemoryBytes: 1 << 30},
		list: []container.Summary{
			{ID: "a", Names: []string{"/" + long}, State: container.StateRunning},
			{ID: "b", Names: []string{"/odd\x1b[2Jname"}, State: container.StateRunning},
		},
		stats: map[string]container.StatsResponse{"a": stats(base, 0, 1, 0, 0), "b": stats(base, 0, 1, 0, 0)},
	}
	s := NewSampler(f, func() time.Time { return now })
	if _, err := s.Measure(context.Background(), nil, 0); err != nil {
		t.Fatal(err)
	}
	now = base.Add(5 * time.Minute)
	r, err := s.Measure(context.Background(), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Record.Containers) != 2 {
		t.Fatalf("windows %+v", r.Record.Containers)
	}
	for _, w := range r.Record.Containers {
		if w.Name != collect.Short(w.Name) || len(w.Name) > protocol.MaxText {
			t.Errorf("name %q", w.Name)
		}
	}
	if err := r.Record.Check(); err != nil {
		t.Error(err)
	}
}

// Whatever Docker says, the record stays within the protocol: the server takes it, and the
// values of a host do not vanish round after round (review M1, second round, 2).
func TestSamplerBounds(t *testing.T) {
	base := time.Unix(1_800_000_000, 0)
	now := base
	f := &fake{host: dockerapi.HostInfo{CPUs: 1 << 30, MemoryBytes: 1 << 62},
		list: []container.Summary{
			{ID: "a", Names: []string{"/big1"}, State: container.StateRunning},
			{ID: "b", Names: []string{"/big2"}, State: container.StateRunning},
			{ID: "c", Names: []string{"/"}, State: container.StateRunning},
		},
		stats: map[string]container.StatsResponse{
			"a": stats(base, 0, 1<<62, 0, 0), "b": stats(base, 0, 1<<62, 0, 0), "c": stats(base, 0, 1, 0, 0)},
	}
	disk := &protocol.DockerDisk{Images: 1 << 62, Volumes: -1}
	s := NewSampler(f, func() time.Time { return now })
	if _, err := s.Measure(context.Background(), disk, 1<<62); err != nil {
		t.Fatal(err)
	}
	now = base.Add(5 * time.Minute)
	r, err := s.Measure(context.Background(), disk, 1<<62)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Record.Check(); err != nil {
		t.Fatalf("%v: %+v", err, r.Record.Host)
	}
	if h := r.Record.Host; h == nil || h.ContainersMemoryBytes != maxValue || h.Measured != 2 {
		t.Errorf("host %+v", r.Record.Host)
	}
	for _, w := range r.Record.Containers {
		if w.Name == "" {
			t.Error("a window without a name")
		}
	}
}

// A container whose stats fail once keeps its last reading: the next one rates over both
// intervals (AI review of b5697ce).
func TestSamplerFailedOnce(t *testing.T) {
	base := time.Unix(1_800_000_000, 0)
	now := base
	f := &fake{host: dockerapi.HostInfo{CPUs: 1, MemoryBytes: 8 << 30},
		list:  []container.Summary{{ID: "a", Names: []string{"/a"}, State: container.StateRunning}},
		stats: map[string]container.StatsResponse{"a": stats(base, 0, 1, 0, 0)},
	}
	s := NewSampler(f, func() time.Time { return now })
	measure := func() Round {
		t.Helper()
		r, err := s.Measure(context.Background(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	measure()
	now = base.Add(time.Minute)
	delete(f.stats, "a")
	if r := measure(); r.Failed != 1 {
		t.Fatalf("failed %d", r.Failed)
	}
	now = base.Add(2 * time.Minute)
	f.stats["a"] = stats(now, 60e9, 1, 0, 0)
	if r := measure(); r.Record.Host == nil || r.Record.Host.ContainersCPUMilli != 500 {
		t.Errorf("host %+v", r.Record.Host)
	}
}
