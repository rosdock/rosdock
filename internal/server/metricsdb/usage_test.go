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
	// The newest value is 23 hours old: no value now, but the line keeps it.
	if nas.At != cur-23*3600+60 || !nas.Stale || nas.CPU != nil || nas.Memory != nil || nas.CPU24h[i+1] != nil {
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
	if nas.At != cur+60 || nas.Stale || *nas.CPU != 25 || *nas.Memory != 50 || *nas.CPU24h[UsagePoints-1] != 25 {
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

	// 15 minutes without a value (three intervals of 60 seconds would be less): no value now.
	now = now.Add(16 * time.Minute)
	if u, err = s.Usage(ctx); err != nil || !u["nas.example.org"].Stale || u["nas.example.org"].CPU != nil {
		t.Fatalf("16 minutes later: %+v %v", u["nas.example.org"], err)
	}

	// A new quarter hour takes the old ones away, also when nobody reads.
	now = now.Add(30 * time.Hour)
	if _, err := s.Add(ctx, "nas.example.org", []protocol.MetricsRecord{sample(now.Unix(), 2, 500, 500)}); err != nil {
		t.Fatal(err)
	}
	s.usage.mu.Lock()
	kept := len(s.usage.hosts["nas.example.org"].buckets)
	s.usage.mu.Unlock()
	if kept != 1 {
		t.Fatalf("%d quarter hours kept", kept)
	}

	// A day later nothing of it is left.
	now = now.Add(25 * time.Hour)
	if u, err = s.Usage(ctx); err != nil || len(u) != 0 {
		t.Fatalf("a day later: %v %v", u, err)
	}
}

// Writes while the summary is read from the database for the first time: every value counts
// once, as a store started afterwards reads them all from the database.
func TestUsageLoadWhileWriting(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	s, db := openStore(t, &now)
	ctx := context.Background()
	// The newest value is two minutes old: the share now is compared too.
	start := now.Unix() - 201*60
	if _, err := s.Add(ctx, "a.example.org", []protocol.MetricsRecord{{Host: &protocol.HostSample{Time: start, CPUs: 2, MemoryBytes: 100, ContainersCPUMilli: 200, ContainersMemoryBytes: 10}}}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 4)
	for g := range int64(4) {
		go func() {
			for i := range int64(50) {
				at := start + 10 + (g*50+i)*60
				// Each value twice: the second write finds it there already.
				recs := []protocol.MetricsRecord{{Host: &protocol.HostSample{Time: at, CPUs: 2, MemoryBytes: 100, ContainersCPUMilli: 100 + i, ContainersMemoryBytes: 20 + g}}}
				if _, err := s.Add(ctx, "a.example.org", recs); err != nil {
					done <- err
					return
				}
				if _, err := s.Add(ctx, "a.example.org", recs); err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}()
	}
	if _, err := s.Usage(ctx); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Usage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want, err := New(Options{DB: db, RetentionDays: 2, Now: func() time.Time { return now }}).Usage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("while writing\n%+v\nfrom the database\n%+v", got["a.example.org"], want["a.example.org"])
	}
}

// Run reads the summary at the start, so that deliveries after a restart of the server do not
// wait for each other until someone opens the host list.
func TestRunReadsUsage(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	s, _ := openStore(t, &now)
	ctx, cancel := context.WithCancel(context.Background())
	if _, err := s.Add(ctx, "a.example.org", []protocol.MetricsRecord{{Host: &protocol.HostSample{Time: now.Unix() - 60, CPUs: 2, MemoryBytes: 100, ContainersCPUMilli: 200, ContainersMemoryBytes: 10}}}); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(stopped)
	}()
	defer func() {
		cancel()
		<-stopped
	}()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		s.usage.mu.Lock()
		loaded, hosts := s.usage.loaded, len(s.usage.hosts)
		s.usage.mu.Unlock()
		if loaded {
			if hosts != 1 {
				t.Fatalf("%d hosts read", hosts)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("not read at the start")
		}
	}
}
