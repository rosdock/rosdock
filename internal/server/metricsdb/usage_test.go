package metricsdb

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
)

// D-174, step 5b: the host list gets the share of the CPUs and the memory that the containers
// of each host used, now and per quarter hour of the last 24 hours, from memory. A value
// delivered twice counts once, and after a start the store reads the same from the database.
func TestUsage(t *testing.T) {
	now := time.Date(2027, 1, 10, 0, 40, 0, 0, time.UTC) // 24 hours reach back into 9 January
	s, db := openStore(t, &now)
	ctx := context.Background()
	sample := func(at int64, cpus int, cpuMilli, memBytes int64) protocol.MetricsRecord {
		return protocol.MetricsRecord{Host: &protocol.HostSample{Time: at, CPUs: cpus, MemoryBytes: 1000, ContainersCPUMilli: cpuMilli, ContainersMemoryBytes: memBytes}}
	}
	cur := now.Unix() - now.Unix()%UsageStep // 00:30
	// Before the first use: the summary comes from the database.
	if _, err := s.Add(ctx, "nas.example.org", []protocol.MetricsRecord{
		sample(cur-23*3600, 4, 1000, 100), // 01:30 of the day before: 25 % CPU, 10 % memory
		sample(cur-23*3600+60, 4, 3000, 300),
		sample(cur-25*3600, 4, 4000, 900), // older than 24 hours: left out
	}); err != nil {
		t.Fatal(err)
	}
	u, err := s.Usage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	nas := u["nas.example.org"]
	if len(nas.CPU24h) != UsagePoints || len(nas.Memory24h) != UsagePoints {
		t.Fatalf("points %d %d", len(nas.CPU24h), len(nas.Memory24h))
	}
	i := UsagePoints - 1 - 23*4 // the quarter hour of 01:30 the day before
	if v := nas.CPU24h[i]; v == nil || *v != 50 {
		t.Fatalf("CPU of the quarter hour: %v", v)
	}
	if v := nas.Memory24h[i]; v == nil || *v != 20 {
		t.Fatalf("memory of the quarter hour: %v", v)
	}
	if nas.At != cur-23*3600+60 || *nas.CPU != 75 || *nas.Memory != 30 || nas.CPU24h[i+1] != nil {
		t.Fatalf("now %+v", nas)
	}

	// After it: new values come in at once, a value sent again does not count twice, and a
	// host that does not tell its CPUs has no share of them.
	if _, err := s.Add(ctx, "nas.example.org", []protocol.MetricsRecord{
		sample(cur-23*3600+60, 4, 3000, 300),
		sample(cur+60, 2, 500, 500),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(ctx, "pi.example.org", []protocol.MetricsRecord{sample(cur, 0, 0, 0)}); err != nil {
		t.Fatal(err)
	}
	u, err = s.Usage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	nas = u["nas.example.org"]
	if v := nas.CPU24h[i]; v == nil || *v != 50 {
		t.Fatalf("CPU of the quarter hour after a value sent again: %v", v)
	}
	if nas.At != cur+60 || *nas.CPU != 25 || *nas.Memory != 50 || *nas.CPU24h[UsagePoints-1] != 25 {
		t.Fatalf("now %+v", nas)
	}
	if pi := u["pi.example.org"]; pi.CPU != nil || pi.Memory == nil || *pi.Memory != 0 {
		t.Fatalf("pi %+v", pi)
	}

	// A start: the same from the database.
	again := New(Options{DB: db, RetentionDays: 2, Now: func() time.Time { return now }})
	got, err := again.Usage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, u) {
		t.Fatalf("after a start\n%+v\nwant\n%+v", got, u)
	}

	// A day later nothing of it is left.
	now = now.Add(25 * time.Hour)
	if u, err = s.Usage(ctx); err != nil || len(u) != 0 {
		t.Fatalf("a day later: %v %v", u, err)
	}
}
