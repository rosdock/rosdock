package metricsdb

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/store"
)

func openStore(t *testing.T, now *time.Time) (*Store, *store.DB) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	db, err := store.Open(context.Background(), dir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return New(Options{DB: db, RetentionDays: 2, Now: func() time.Time { return *now }}), db
}

func record(t int64, names ...string) protocol.MetricsRecord {
	r := protocol.MetricsRecord{Host: &protocol.HostSample{Time: t, CPUs: 4, MemoryBytes: 8 << 30, ContainersCPUMilli: 1500, Measured: len(names),
		Docker: &protocol.DockerDisk{Images: 1 << 30}}}
	for _, n := range names {
		r.Containers = append(r.Containers, protocol.ContainerWindow{Name: n, Start: t - t%protocol.WindowSeconds, Readings: 5,
			CPUMilli: protocol.Stat{Avg: 100, Max: 300}, MemoryBytes: protocol.Stat{Avg: 1 << 20, Max: 2 << 20}, PIDs: 3})
	}
	return r
}

func count(t *testing.T, db *store.DB, table string) int {
	t.Helper()
	var n int
	if err := db.Read().QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Values are stored once: a delivery sent again, or the current round that comes once more
// with the buffer, changes nothing (architecture 5.11).
func TestAdd(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	s, db := openStore(t, &now)
	ctx := context.Background()
	at := now.Add(-time.Minute).Unix()
	recs := []protocol.MetricsRecord{record(at, "web", "db"), record(at + 60)}
	for range 2 {
		n, err := s.Add(ctx, "nas.example.org", recs)
		if err != nil || n.Hosts != 2 || n.Containers != 2 || n.Outside != 0 {
			t.Fatalf("%+v %v", n, err)
		}
	}
	if h, c := count(t, db, "metrics_host_20270110"), count(t, db, "metrics_container_20270110"); h != 2 || c != 2 {
		t.Errorf("%d host rows, %d container rows", h, c)
	}
	var cpu, img int64
	var bc any
	if err := db.Read().QueryRow(`SELECT containers_cpu_milli, docker_images, docker_build_cache FROM metrics_host_20270110 WHERE t = ?`, at).Scan(&cpu, &img, &bc); err != nil {
		t.Fatal(err)
	}
	if cpu != 1500 || img != 1<<30 || bc != int64(0) {
		t.Errorf("cpu %d, images %d, build cache %v", cpu, img, bc)
	}
	// A host without the space of Docker yet has none, not zero.
	r := record(at + 120)
	r.Host.Docker = nil
	if _, err := s.Add(ctx, "nas.example.org", []protocol.MetricsRecord{r}); err != nil {
		t.Fatal(err)
	}
	if err := db.Read().QueryRow(`SELECT docker_images FROM metrics_host_20270110 WHERE t = ?`, at+120).Scan(&bc); err != nil || bc != nil {
		t.Errorf("docker_images %v %v", bc, err)
	}
	// Three series: the host and two containers; another agent has its own.
	if _, err := s.Add(ctx, "pi.example.org", []protocol.MetricsRecord{record(at, "web")}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, "series"); n != 5 {
		t.Errorf("%d series", n)
	}
}

// Values before the retention or from the future are passed over, the rest is stored
// (D-126): a host that was away for long does not lose its recent values.
func TestAddOutside(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	s, db := openStore(t, &now)
	recs := []protocol.MetricsRecord{
		record(now.Add(-49*time.Hour).Unix(), "old"),
		record(now.Add(10*time.Minute).Unix(), "future"),
		record(now.Unix(), "now"),
	}
	n, err := s.Add(context.Background(), "nas.example.org", recs)
	if err != nil || n.Hosts != 1 || n.Containers != 1 || n.Outside != 4 {
		t.Fatalf("%+v %v", n, err)
	}
	if c := count(t, db, "metrics_container_20270110"); c != 1 {
		t.Errorf("%d container rows", c)
	}
}

// Old days go as whole tables, with the series that have no values left; a name seen again
// gets a new series, never the number of an old one.
func TestClean(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	s, db := openStore(t, &now)
	ctx := context.Background()
	for d := range 3 {
		at := now.Add(-time.Duration(d) * 24 * time.Hour).Unix()
		name := fmt.Sprintf("c%d", d)
		if _, err := s.Add(ctx, "nas.example.org", []protocol.MetricsRecord{record(at, name)}); err != nil {
			t.Fatal(err)
		}
	}
	var oldID int64
	if err := db.Read().QueryRow(`SELECT id FROM series WHERE container = 'c2'`).Scan(&oldID); err != nil {
		t.Fatal(err)
	}
	now = now.Add(24 * time.Hour) // 2027-01-11: retention 2 days keeps the 9th, 10th and 11th
	if err := s.Clean(ctx); err != nil {
		t.Fatal(err)
	}
	var tables []string
	rows, err := db.Read().Query(`SELECT name FROM sqlite_schema WHERE name LIKE 'metrics_%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		tables = append(tables, n)
	}
	_ = rows.Close()
	want := []string{"metrics_container_20270109", "metrics_container_20270110", "metrics_host_20270109", "metrics_host_20270110"}
	if fmt.Sprint(tables) != fmt.Sprint(want) {
		t.Errorf("tables %v", tables)
	}
	var n int
	if err := db.Read().QueryRow(`SELECT count(*) FROM series WHERE container = 'c2'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("series c2: %d %v", n, err)
	}
	// The host series was seen on the 10th: it stays.
	if err := db.Read().QueryRow(`SELECT count(*) FROM series WHERE container = ''`).Scan(&n); err != nil || n != 1 {
		t.Errorf("host series: %d %v", n, err)
	}
	if _, err := s.Add(ctx, "nas.example.org", []protocol.MetricsRecord{record(now.Unix(), "c2")}); err != nil {
		t.Fatal(err)
	}
	var newID int64
	if err := db.Read().QueryRow(`SELECT id FROM series WHERE container = 'c2'`).Scan(&newID); err != nil || newID <= oldID {
		t.Errorf("new series %d after %d: %v", newID, oldID, err)
	}
}

// Many agents deliver at once while old days go: nothing is lost, no series twice.
func TestAddConcurrent(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	s, db := openStore(t, &now)
	ctx := context.Background()
	var wg sync.WaitGroup
	for a := range 8 {
		wg.Go(func() {
			agent := fmt.Sprintf("h%d.example.org", a)
			for i := range 20 {
				at := now.Add(-time.Duration(i) * time.Minute).Unix()
				if _, err := s.Add(ctx, agent, []protocol.MetricsRecord{record(at, "web", "db")}); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Go(func() {
		for range 5 {
			if err := s.Clean(ctx); err != nil {
				t.Error(err)
			}
		}
	})
	wg.Wait()
	if n := count(t, db, "series"); n != 8*3 {
		t.Errorf("%d series", n)
	}
	if n := count(t, db, "metrics_host_20270110"); n != 8*20 {
		t.Errorf("%d host rows", n)
	}
}

// An agent has at most MaxSeries container series within the retention; its host has one
// besides. Names past that are refused, those it has go on (review M1 2a, 1).
func TestAddSeriesBound(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	s, db := openStore(t, &now)
	ctx := context.Background()
	start := now.Unix() - now.Unix()%protocol.WindowSeconds
	many := func(prefix string, n int) protocol.MetricsRecord {
		r := protocol.MetricsRecord{Host: &protocol.HostSample{Time: now.Unix(), CPUs: 1}}
		for i := range n {
			r.Containers = append(r.Containers, protocol.ContainerWindow{Name: fmt.Sprintf("%s%d", prefix, i), Start: start, Readings: 1})
		}
		return r
	}
	n, err := s.Add(ctx, "nas.example.org", []protocol.MetricsRecord{many("a", MaxSeries)})
	if err != nil || n.Containers != MaxSeries || n.Refused != 0 {
		t.Fatalf("%+v %v", n, err)
	}
	// Fresh from the table after a restart: the count holds.
	s = New(Options{DB: db, RetentionDays: 2, Now: func() time.Time { return now }})
	r := many("b", 5)
	r.Containers = append(r.Containers, protocol.ContainerWindow{Name: "a7", Start: start - protocol.WindowSeconds, Readings: 1})
	n, err = s.Add(ctx, "nas.example.org", []protocol.MetricsRecord{r})
	if err != nil || n.Refused != 5 || n.Containers != 1 || n.Hosts != 1 {
		t.Fatalf("past the bound: %+v %v", n, err)
	}
	if c := count(t, db, "series"); c != MaxSeries+1 {
		t.Errorf("%d series", c)
	}
	// Another agent has its own bound.
	if n, err := s.Add(ctx, "pi.example.org", []protocol.MetricsRecord{many("b", 5)}); err != nil || n.Refused != 0 {
		t.Errorf("another agent: %+v %v", n, err)
	}
}

// Host values lie on a grid of the shortest interval: an agent that sends more often than
// that writes no more rows (review M1 2a, 1).
func TestAddHostGrid(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	s, db := openStore(t, &now)
	var recs []protocol.MetricsRecord
	for i := range 30 {
		recs = append(recs, record(now.Unix()-int64(i)))
	}
	if _, err := s.Add(context.Background(), "nas.example.org", recs); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, "metrics_host_20270110"); n != 4 { // 11:59:30 to 12:00:00
		t.Errorf("%d host rows", n)
	}
}
