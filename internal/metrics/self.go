package metrics

import (
	"runtime/metrics"
	"time"
)

// Self measures the process itself from Go's runtime (prompt 6.22, table "Agent"): no /proc,
// so it works the same on every platform.
type Self struct {
	samples []metrics.Sample
	busy    float64 // CPU seconds busy at the last call
	at      time.Time
}

const (
	cpuTotal  = "/cpu/classes/total:cpu-seconds"
	cpuIdle   = "/cpu/classes/idle:cpu-seconds"
	memTotal  = "/memory/classes/total:bytes"
	memFreed  = "/memory/classes/heap/released:bytes"
	selfCount = 4
)

// NewSelf returns a Self; the first Measure gives no CPU yet.
func NewSelf() *Self {
	s := &Self{samples: make([]metrics.Sample, selfCount)}
	for i, n := range []string{cpuTotal, cpuIdle, memTotal, memFreed} {
		s.samples[i].Name = n
	}
	return s
}

// Measure returns the CPU the process used since the last call, in thousandths of one CPU,
// and the memory it holds from the system (what Go mapped minus what it gave back).
func (s *Self) Measure(now time.Time) (cpuMilli, memBytes int64) {
	metrics.Read(s.samples)
	v := func(i int) float64 {
		switch s.samples[i].Value.Kind() {
		case metrics.KindFloat64:
			return s.samples[i].Value.Float64()
		case metrics.KindUint64:
			return float64(s.samples[i].Value.Uint64())
		}
		return 0
	}
	busy := v(0) - v(1)
	if !s.at.IsZero() {
		if d := now.Sub(s.at).Seconds(); d > 0 && busy >= s.busy {
			cpuMilli = int64((busy-s.busy)/d*1000 + 0.5)
		}
	}
	s.busy, s.at = busy, now
	memBytes = max(int64(v(2)-v(3)), 0)
	return cpuMilli, memBytes
}
