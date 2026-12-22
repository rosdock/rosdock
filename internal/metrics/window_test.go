package metrics

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
)

func rate(t time.Time, cpu, mem int64, rated bool) Rates {
	return Rates{Time: t, CPUMilli: cpu, MemoryBytes: mem, NetRx: cpu * 10, MemoryLimit: 1 << 30, PIDs: mem / 100, HaveRates: rated}
}

func TestWindows(t *testing.T) {
	base := time.Unix(1_800_000_000, 0) // a multiple of 300
	if WindowStart(base.Add(299*time.Second)) != base.Unix() || WindowStart(base.Add(300*time.Second)) != base.Unix()+300 {
		t.Fatal("WindowStart")
	}
	w := NewWindows()
	// web: a reading without rates (the first), then two with them.
	w.Add("web", rate(base.Add(10*time.Second), 0, 100, false))
	w.Add("web", rate(base.Add(70*time.Second), 100, 300, true))
	w.Add("web", rate(base.Add(130*time.Second), 300, 200, true))
	w.Add("db", rate(base.Add(10*time.Second), 50, 1000, true))
	if got := w.Flush(base.Add(200 * time.Second)); len(got) != 0 {
		t.Fatalf("flushed before the end of the window: %+v", got)
	}
	// A reading of the next window closes web's window at once.
	w.Add("web", rate(base.Add(310*time.Second), 900, 900, true))
	got := w.Flush(base.Add(301 * time.Second))
	want := []protocol.ContainerWindow{
		{Name: "db", Start: base.Unix(), Readings: 1, CPUMilli: protocol.Stat{Avg: 50, Max: 50}, MemoryBytes: protocol.Stat{Avg: 1000, Max: 1000},
			MemoryLimit: 1 << 30, NetRxBytes: protocol.Stat{Avg: 500, Max: 500}, PIDs: 10},
		{Name: "web", Start: base.Unix(), Readings: 3, CPUMilli: protocol.Stat{Avg: 200, Max: 300}, MemoryBytes: protocol.Stat{Avg: 200, Max: 300},
			MemoryLimit: 1 << 30, NetRxBytes: protocol.Stat{Avg: 2000, Max: 3000}, PIDs: 3},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("window %d:\n got  %+v\n want %+v", i, got[i], want[i])
		}
		r := protocol.MetricsRecord{Containers: []protocol.ContainerWindow{got[i]}}
		if err := r.Check(); err != nil {
			t.Errorf("window %d does not pass the server's check: %v", i, err)
		}
	}
	// web's next window is open until its 5 minutes are over.
	if got := w.Flush(base.Add(599 * time.Second)); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
	got = w.Flush(base.Add(600 * time.Second))
	if len(got) != 1 || got[0].Name != "web" || got[0].Start != base.Unix()+300 || got[0].Readings != 1 {
		t.Fatalf("got %+v", got)
	}
}

// A clock that goes back keeps the open window; one that jumps cannot overfill it.
func TestWindowsClock(t *testing.T) {
	base := time.Unix(1_800_000_000, 0)
	w := NewWindows()
	w.Add("web", rate(base.Add(400*time.Second), 1, 1, true))
	w.Add("web", rate(base.Add(10*time.Second), 1, 1, true)) // back into the window before
	for range 100 {
		w.Add("web", rate(base.Add(450*time.Second), 1, 1, true))
	}
	got := w.Flush(base.Add(time.Hour))
	if len(got) != 1 || got[0].Start != base.Unix()+300 || got[0].Readings != protocol.WindowSeconds/protocol.MinMetricsInterval {
		t.Fatalf("got %+v", got)
	}
	if err := (&protocol.MetricsRecord{Containers: got}).Check(); err != nil {
		t.Error(err)
	}
}

// A record holds at most MaxContainers windows; the rest come with the next one (review M1).
func TestWindowsMost(t *testing.T) {
	base := time.Unix(1_800_000_000, 0)
	w := NewWindows()
	w.most = 2
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		w.Add(n, rate(base, 1, 1, true))
	}
	var names []string
	for _, want := range []int{2, 2, 1, 0} {
		got := w.Flush(base.Add(time.Hour))
		if len(got) != want {
			t.Fatalf("flush gave %d windows, want %d", len(got), want)
		}
		for _, x := range got {
			names = append(names, x.Name)
		}
	}
	if strings.Join(names, "") != "abcde" {
		t.Errorf("names %v", names)
	}
}

// The windows held back for the next records are bounded too: past four records' worth the
// oldest go.
func TestWindowsHeldBack(t *testing.T) {
	base := time.Unix(1_800_000_000, 0)
	w := NewWindows()
	w.most = 2
	for i := range 30 {
		w.Add(string(rune('a'+i)), rate(base, 1, 1, true))
	}
	if got := w.Flush(base.Add(time.Hour)); len(got) != 2 {
		t.Fatalf("got %d", len(got))
	}
	if len(w.done) != 8 {
		t.Errorf("%d windows held back, want 8", len(w.done))
	}
}

// Names that change every round do not grow the open windows without bound (review M1,
// second round, 6).
func TestWindowsOpenBound(t *testing.T) {
	w := NewWindows()
	at := time.Unix(1_800_000_000, 0)
	for i := range maxOpen + 20 {
		w.Add(fmt.Sprintf("c%d", i), rate(at, 1, 1, false))
	}
	if len(w.open) != maxOpen {
		t.Errorf("%d open windows", len(w.open))
	}
	// A full map does not keep a closed window open: it is flushed once, not again and again.
	w.Add("c0", rate(at.Add(5*time.Minute), 1, 1, false))
	w.Add("c0", rate(at.Add(10*time.Minute), 1, 1, false))
	seen := 0
	for _, win := range w.Flush(at.Add(15 * time.Minute)) {
		if win.Name == "c0" && win.Start == WindowStart(at) {
			seen++
		}
	}
	if seen != 1 {
		t.Errorf("the first window of c0 flushed %d times", seen)
	}

	w = NewWindows()
	w.Add("early", rate(time.Unix(100, 0), 1, 1, false))
	if len(w.open) != 0 {
		t.Error("a window before 1970+5 minutes")
	}
}
