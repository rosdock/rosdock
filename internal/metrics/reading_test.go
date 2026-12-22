package metrics

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
)

func loadStats(t *testing.T, path string) container.StatsResponse {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s container.StatsResponse
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// The memory fields differ between cgroup v1 and v2 (prompt 6.22): both give the memory
// without the page cache, as `docker stats` shows it.
func TestReadingOf(t *testing.T) {
	cases := []struct {
		name, path string
		want       Reading
	}{
		{
			// A real recording of cgroup v2 (Debian 13 in an LXC): usage minus inactive_file;
			// the disk is listed twice (LVM on the disk), as in `docker stats`.
			"cgroup v2", "../dockerapi/dockertest/lxc/stats-oneshot-rosdock-sample-web-1.json",
			Reading{
				Time: time.Date(2026, 12, 12, 19, 36, 18, 145335208, time.UTC), CPUNanos: 231929000,
				MemoryBytes: 2924544 - 61440, MemoryLimit: 134217728, NetRx: 1252 + 1306, NetTx: 126 + 126,
				Read: 2 * 40960, Write: 2 * 12288, PIDs: 2,
			},
		},
		{
			// cgroup v1 from Docker's API description: usage minus total_inactive_file.
			"cgroup v1", "testdata/stats-cgroup1.json",
			Reading{
				Time: time.Date(2015, 1, 8, 22, 57, 31, 547920715, time.UTC), CPUNanos: 100215355,
				MemoryBytes: 6537216, MemoryLimit: 67108864, NetRx: 5338 + 4641, NetTx: 648 + 690, PIDs: 3,
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ReadingOf(loadStats(t, c.path))
			if !got.Time.Equal(c.want.Time) {
				t.Errorf("time %v, want %v", got.Time, c.want.Time)
			}
			got.Time = c.want.Time
			if got != c.want {
				t.Errorf("got  %+v\nwant %+v", got, c.want)
			}
		})
	}
}

func TestMemoryInUse(t *testing.T) {
	cases := []struct {
		m    container.MemoryStats
		want uint64
	}{
		{container.MemoryStats{Usage: 100, Stats: map[string]uint64{"total_inactive_file": 30, "inactive_file": 10}}, 70}, // v1 wins
		{container.MemoryStats{Usage: 100, Stats: map[string]uint64{"inactive_file": 10}}, 90},
		{container.MemoryStats{Usage: 100, Stats: map[string]uint64{"inactive_file": 200}}, 100}, // never below zero
		{container.MemoryStats{Usage: 100, Stats: map[string]uint64{"total_inactive_file": 200}}, 100},
		{container.MemoryStats{Usage: 100}, 100},
	}
	for _, c := range cases {
		if got := memoryInUse(c.m); got != c.want {
			t.Errorf("memoryInUse(%+v) = %d, want %d", c.m, got, c.want)
		}
	}
}

func TestRatesOf(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	prev := Reading{Time: t0, CPUNanos: 1e9, NetRx: 1000, NetTx: 500, Read: 0, Write: 4096, MemoryBytes: 1 << 20, PIDs: 3}
	cur := Reading{Time: t0.Add(2 * time.Second), CPUNanos: 2e9, NetRx: 3000, NetTx: 500, Read: 8192, Write: 4096,
		MemoryBytes: 2 << 20, MemoryLimit: 64 << 20, PIDs: 5}

	got := RatesOf(&prev, cur)
	want := Rates{CPUMilli: 500, NetRx: 1000, NetTx: 0, ReadBs: 4096, WriteBs: 0, MemoryBytes: 2 << 20, MemoryLimit: 64 << 20,
		PIDs: 5, HaveRates: true, Time: cur.Time}
	if got != want {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}

	// The first reading, and a container that started again (a counter went down): only the
	// values of the moment.
	restarted := cur
	restarted.CPUNanos = 1
	for name, p := range map[string]*Reading{"first": nil, "restart": &prev} {
		r := cur
		if name == "restart" {
			r = restarted
		}
		got := RatesOf(p, r)
		if got.HaveRates || got.CPUMilli != 0 || got.MemoryBytes != 2<<20 || got.PIDs != 5 {
			t.Errorf("%s: %+v", name, got)
		}
	}
	// Two readings at the same moment (a recording served twice) give no rates.
	if got := RatesOf(&cur, cur); got.HaveRates {
		t.Errorf("same time: %+v", got)
	}
	// Values above 2^53 are cut to the bound of the protocol.
	huge := cur
	huge.MemoryBytes = 1 << 60
	if got := RatesOf(nil, huge); got.MemoryBytes != maxValue {
		t.Errorf("huge: %d", got.MemoryBytes)
	}
}
