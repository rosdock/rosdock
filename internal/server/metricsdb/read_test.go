package metricsdb

import (
	"context"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
)

// D-174, step 5: a range has at most MaxPoints steps, never shorter than asked for, also when
// it starts within a step and ends within another.
func TestBucket(t *testing.T) {
	for _, c := range []struct{ span, least, want int64 }{
		{3600, 10, 10},
		{24 * 3600, 10, 60},
		{24 * 3600, 300, 300},
		{7 * 24 * 3600, 10, 600},
		{7 * 24 * 3600, 300, 600},
		{3650 * 24 * 3600, 10, (3650*24*3600 + MaxPoints - 3) / (MaxPoints - 2)},
		{(MaxPoints - 1) * 60, 10, 120}, // 1499 steps of a minute could touch 1501
		{60, 3600, 3600},
	} {
		if got := Bucket(c.span, c.least); got != c.want {
			t.Errorf("Bucket(%d, %d) = %d, want %d", c.span, c.least, got, c.want)
		}
		// The most steps a range of span touches: the whole ones and one at each end.
		if b := Bucket(c.span, c.least); c.span/b+2 > MaxPoints {
			t.Errorf("Bucket(%d, %d) can give %d points", c.span, c.least, c.span/b+2)
		}
	}
}

// The values of a host come as mean and maximum per step, oldest first, across the tables of
// two days; a step without values is not there.
func TestHostRange(t *testing.T) {
	now := time.Date(2027, 1, 10, 0, 30, 0, 0, time.UTC)
	s, _ := openStore(t, &now)
	ctx := context.Background()
	start := now.Add(-time.Hour).Unix() // 9 January, 23:30
	var recs []protocol.MetricsRecord
	for i := range int64(60) {
		if i >= 20 && i < 30 {
			continue // ten minutes not measured
		}
		r := record(start + i*60)
		r.Host.ContainersCPUMilli = 1000 + i*10
		r.Host.NetRxBytes = i
		if i == 45 {
			r.Host.Docker = nil
		}
		recs = append(recs, r)
	}
	if _, err := s.Add(ctx, "nas.example.org", recs); err != nil {
		t.Fatal(err)
	}
	// An hour of a value a minute: steps of 10 seconds, the shortest, so a point per value, 50 of them.
	h, err := s.HostRange(ctx, "nas.example.org", start, now.Unix(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if h.Step != 10 || len(h.T) != 50 || h.T[0] != start || h.T[20] != start+30*60 {
		t.Fatalf("step %d, %d points, first %d, 21st %d", h.Step, len(h.T), h.T[0], h.T[20])
	}
	if h.ContainersCPUMilli.Avg[1] != 1010 || h.NetRxBytes.Max[59-10] != 59 || h.CPUs[0] != 4 || h.MemoryBytes[0] != 8<<30 {
		t.Errorf("values %v %v %v", h.ContainersCPUMilli.Avg[:2], h.NetRxBytes.Max, h.CPUs[:1])
	}
	if h.DockerImages[0] == nil || *h.DockerImages[0] != 1<<30 || h.DockerImages[45-10] != nil {
		t.Errorf("space of Docker %v", h.DockerImages)
	}
	// Steps of ten minutes: the mean and the most of each.
	h, err = s.HostRange(ctx, "nas.example.org", start, now.Unix(), 600)
	if err != nil {
		t.Fatal(err)
	}
	if h.Step != 600 || len(h.T) != 5 {
		t.Fatalf("step %d, %d points %v", h.Step, len(h.T), h.T)
	}
	if h.ContainersCPUMilli.Avg[0] != 1045 || h.ContainersCPUMilli.Max[0] != 1090 {
		t.Errorf("first step %d %d", h.ContainersCPUMilli.Avg[0], h.ContainersCPUMilli.Max[0])
	}
	// Another host, a host without values and a range without tables are empty, not an error.
	for _, c := range []struct {
		agent    string
		from, to int64
	}{{"other.example.org", start, now.Unix()}, {"nas.example.org", start - 3*86400, start - 2*86400}} {
		h, err := s.HostRange(ctx, c.agent, c.from, c.to, 0)
		if err != nil || len(h.T) != 0 || h.ContainersCPUMilli.Avg == nil || h.DockerImages == nil {
			t.Errorf("%s: %+v %v", c.agent, h, err)
		}
	}
}

// The values of a container are found by its name and come in steps of at least a window.
func TestContainerRange(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	s, _ := openStore(t, &now)
	ctx := context.Background()
	start := now.Add(-time.Hour).Unix()
	var recs []protocol.MetricsRecord
	for i := range int64(12) {
		r := record(start+i*300, "web")
		r.Containers[0].MemoryLimit = 1 << 30
		r.Containers[0].CPUMilli = protocol.Stat{Avg: 100 + i, Max: 200 + i}
		recs = append(recs, r)
	}
	if _, err := s.Add(ctx, "nas.example.org", recs); err != nil {
		t.Fatal(err)
	}
	c, err := s.ContainerRange(ctx, "nas.example.org", "web", start, now.Unix())
	if err != nil {
		t.Fatal(err)
	}
	if c.Step != 300 || len(c.T) != 12 || c.CPUMilli.Avg[3] != 103 || c.CPUMilli.Max[11] != 211 || c.MemoryLimit[0] != 1<<30 || c.PIDs[0] != 3 {
		t.Fatalf("%+v", c)
	}
	for _, name := range []string{"db", ""} {
		c, err := s.ContainerRange(ctx, "nas.example.org", name, start, now.Unix())
		if err != nil || len(c.T) != 0 || c.CPUMilli.Max == nil {
			t.Errorf("%q: %+v %v", name, c, err)
		}
	}
}

// Every minute of the range lies in exactly one run; a minute without a count lies in a run
// without counts, which the page turns into one point per minute (D-174).
func TestStateRange(t *testing.T) {
	now := time.Date(2027, 1, 10, 0, 10, 0, 0, time.UTC)
	s, _ := openStore(t, &now)
	ctx := context.Background()
	start := now.Add(-20 * time.Minute) // 9 January, 23:50
	a := States{Running: 3, Stopped: 1}
	b := States{Running: 2, Unhealthy: 1, Stopped: 1}
	for i := range 20 {
		var st States
		switch {
		case i < 2:
			continue // not reachable
		case i >= 8 && i < 11:
			continue
		case i >= 5 && i < 15:
			st = b
		default:
			st = a
		}
		if err := s.AddStates(ctx, start.Add(time.Duration(i)*time.Minute), map[string]States{"nas.example.org": st}); err != nil {
			t.Fatal(err)
		}
	}
	runs, err := s.StateRange(ctx, "nas.example.org", start.Unix()-30, now.Unix())
	if err != nil {
		t.Fatal(err)
	}
	type run struct {
		at   int
		mins int64
		c    *States
	}
	want := []run{{0, 2, nil}, {2, 3, &a}, {5, 3, &b}, {8, 3, nil}, {11, 4, &b}, {15, 5, &a}}
	if len(runs) != len(want) {
		t.Fatalf("%d runs: %+v", len(runs), runs)
	}
	var total int64
	for i, w := range want {
		r := runs[i]
		total += r.Minutes
		if r.T != start.Unix()+int64(w.at)*60 || r.Minutes != w.mins || (r.Counts == nil) != (w.c == nil) || (w.c != nil && *r.Counts != *w.c) {
			t.Errorf("run %d: %+v, want %+v", i, r, w)
		}
	}
	if total != 20 {
		t.Errorf("%d minutes, want 20", total)
	}
	// A host without any count is one gap over the whole range; an empty range has no runs.
	runs, err = s.StateRange(ctx, "other.example.org", start.Unix(), now.Unix())
	if err != nil || len(runs) != 1 || runs[0].Counts != nil || runs[0].Minutes != 20 {
		t.Errorf("%+v %v", runs, err)
	}
	if runs, err := s.StateRange(ctx, "nas.example.org", now.Unix(), now.Unix()); err != nil || len(runs) != 0 {
		t.Errorf("%+v %v", runs, err)
	}
}
