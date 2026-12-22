package metrics

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
)

// Windows sums the values of the containers into windows of 5 minutes, as mean and maximum
// (architecture 5.11: the agent does it before it buffers and sends). A window starts at a
// multiple of 5 minutes of Unix time, so that every round and every agent cuts the same
// windows, and a window sent twice is the same window.
type Windows struct {
	open map[string]*acc
	done []protocol.ContainerWindow
	most int // windows per Flush; the rest come with the next one
}

// acc are the sums of one open window.
type acc struct {
	start                    int64
	readings                 int
	rated                    int // readings with rates
	cpu, rx, tx, rd, wr, mem sum
	limit, pids              int64
}

type sum struct{ total, max int64 }

func (s *sum) add(v int64) {
	s.total += v
	s.max = max(s.max, v)
}

func (s sum) stat(n int) protocol.Stat {
	if n == 0 {
		return protocol.Stat{}
	}
	return protocol.Stat{Avg: (s.total + int64(n)/2) / int64(n), Max: s.max}
}

// maxOpen bounds the open windows: names that change every round (a host that starts and
// removes containers without end) would grow them past the windows a record can carry.
const maxOpen = 2 * protocol.MaxContainers

// NewWindows returns empty windows.
func NewWindows() *Windows {
	return &Windows{open: map[string]*acc{}, most: protocol.MaxContainers}
}

// WindowStart is the start of the window that t falls in, in Unix seconds.
func WindowStart(t time.Time) int64 {
	u := t.Unix()
	return u - u%protocol.WindowSeconds
}

// Add adds the values of one container at one moment. A reading of a later window closes
// the container's open window.
func (w *Windows) Add(name string, r Rates) {
	start := WindowStart(r.Time)
	if start <= 0 {
		return // a clock before 1970: no window the server takes
	}
	a := w.open[name]
	if a != nil && a.start != start {
		if start < a.start {
			return // the clock went back: keep the window that is open
		}
		w.done = append(w.done, a.window(name))
		delete(w.open, name) // closed: the bound below must not keep it open
		a = nil
	}
	if a == nil {
		if len(w.open) >= maxOpen {
			return // names that change every round: bounded, as the windows held back
		}
		a = &acc{start: start}
		w.open[name] = a
	}
	if a.readings >= protocol.WindowSeconds/protocol.MinMetricsInterval {
		return // more readings than the shortest interval allows: the clock jumped
	}
	a.readings++
	a.mem.add(r.MemoryBytes)
	a.limit, a.pids = r.MemoryLimit, max(a.pids, r.PIDs)
	if r.HaveRates {
		a.rated++
		a.cpu.add(r.CPUMilli)
		a.rx.add(r.NetRx)
		a.tx.add(r.NetTx)
		a.rd.add(r.ReadBs)
		a.wr.add(r.WriteBs)
	}
}

func (a *acc) window(name string) protocol.ContainerWindow {
	return protocol.ContainerWindow{
		Name: name, Start: a.start, Readings: a.readings,
		CPUMilli: a.cpu.stat(a.rated), MemoryBytes: a.mem.stat(a.readings), MemoryLimit: a.limit,
		NetRxBytes: a.rx.stat(a.rated), NetTxBytes: a.tx.stat(a.rated),
		ReadBytes: a.rd.stat(a.rated), WriteBytes: a.wr.stat(a.rated), PIDs: a.pids,
	}
}

// Flush returns the windows that have ended by now, sorted by start and name: those closed
// by a later reading, and open ones whose 5 minutes are over (a container that stopped). It
// returns at most as many as a record may hold (MaxContainers); the rest come with the next
// Flush, which happens on a host with many short-lived containers of changing names. It
// holds back at most four records' worth: past that, the oldest windows are lost.
func (w *Windows) Flush(now time.Time) []protocol.ContainerWindow {
	out := w.done
	w.done = nil
	for name, a := range w.open {
		if a.start+protocol.WindowSeconds <= now.Unix() {
			out = append(out, a.window(name))
			delete(w.open, name)
		}
	}
	slices.SortFunc(out, func(a, b protocol.ContainerWindow) int {
		return cmp.Or(cmp.Compare(a.Start, b.Start), strings.Compare(a.Name, b.Name))
	})
	if len(out) > w.most {
		// Bounded as well: past a few records' worth, the oldest windows go.
		rest := out[w.most:]
		w.done = slices.Clone(rest[max(len(rest)-4*w.most, 0):])
		out = out[:w.most]
	}
	return out
}
