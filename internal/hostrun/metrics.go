package hostrun

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/metrics"
	"github.com/rosdock/rosdock/internal/protocol"
)

// dropWarning is how often the warning about values removed from a full buffer repeats.
const dropWarning = time.Hour

// MetricsOptions for Metrics.
type MetricsOptions struct {
	Docker metrics.Docker
	Log    *slog.Logger
	// Keep takes the record of a round: the agent puts it in its buffer, the server (later)
	// in its database. dropped reports that older values the server did not have were lost.
	Keep func(r protocol.MetricsRecord) (dropped bool, err error)
	// BufferBytes is the size of the buffer, reported with the host; nil reports 0.
	BufferBytes func() int64
	// Disk is the space Docker takes, from the collector's last system/df; nil while unknown.
	Disk func() *protocol.DockerDisk
	Now  func() time.Time
	// Tests shorten the interval; zero means the interval set with SetInterval.
	Tick time.Duration
}

// Metrics measures the host at the interval of the server (prompt 6.22). It measures
// nothing while the interval is zero: a server before the metrics.
type Metrics struct {
	o MetricsOptions

	mu       sync.Mutex
	interval time.Duration
	changed  chan struct{}
}

// NewMetrics returns a Metrics; Run starts it.
func NewMetrics(o MetricsOptions) *Metrics {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.BufferBytes == nil {
		o.BufferBytes = func() int64 { return 0 }
	}
	if o.Disk == nil {
		o.Disk = func() *protocol.DockerDisk { return nil }
	}
	return &Metrics{o: o, changed: make(chan struct{}, 1)}
}

// SetInterval sets how often to measure; zero stops measuring.
func (m *Metrics) SetInterval(d time.Duration) {
	m.mu.Lock()
	same := m.interval == d
	m.interval = d
	m.mu.Unlock()
	if !same {
		notify(m.changed)
	}
}

func (m *Metrics) every() time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.interval > 0 && m.o.Tick > 0 {
		return m.o.Tick
	}
	return m.interval
}

// Run measures until ctx ends.
func (m *Metrics) Run(ctx context.Context) {
	s := metrics.NewSampler(m.o.Docker, m.o.Now)
	log := m.o.Log.With(logx.KeyArea, "metrics")
	var dockerFailing, keepFailing, checkFailing bool
	var lastDrop time.Time
	for ctx.Err() == nil {
		every := m.every()
		if every <= 0 {
			select {
			case <-ctx.Done():
				return
			case <-m.changed:
				continue
			}
		}
		round, err := s.Measure(ctx, m.o.Disk(), m.o.BufferBytes())
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			if !dockerFailing {
				log.Warn("cannot measure the containers; the time stays a gap in the charts until Docker answers", "err", err)
			}
			dockerFailing = true
		default:
			if dockerFailing {
				log.Info("the containers can be measured again")
			}
			dockerFailing = false
			log.Debug("containers measured", "containers", round.Measured, "failed", round.Failed,
				"windows", len(round.Record.Containers), "host", round.Record.Host != nil)
			if err := round.Record.Check(); !round.Empty() && err != nil {
				// A record the server would refuse must not enter the buffer, where it would
				// stand before every later one. It is a fault of rosdock; said once, not each round.
				if !checkFailing {
					log.Error("measured values that the server would refuse are left out; this is a bug in rosdock", "err", err)
				}
				checkFailing = true
			} else if !round.Empty() {
				checkFailing = false
				dropped, err := m.o.Keep(round.Record)
				switch {
				case err != nil && ctx.Err() != nil:
					// Stopped while it kept them (the server writes into its database): no fault.
					return
				case err != nil && !keepFailing:
					log.Error("cannot keep the measured values; check the free space of the data volume", "err", err)
					keepFailing = true
				case err == nil && keepFailing:
					log.Info("the measured values can be kept again")
					keepFailing = false
				}
				if dropped && m.o.Now().Sub(lastDrop) >= dropWarning {
					log.Warn("the buffer of the metrics is full or older than its hours: the oldest values the server did not get yet were removed")
					lastDrop = m.o.Now()
				}
			}
		}
		t := time.NewTimer(every)
		select {
		case <-ctx.Done():
		case <-t.C:
		case <-m.changed:
		}
		t.Stop()
	}
}

// dockerDiskOf takes the space Docker takes from the collector's disk usage.
func dockerDiskOf(u *protocol.DiskUsage) *protocol.DockerDisk {
	if u == nil {
		return nil
	}
	return &protocol.DockerDisk{Images: max(u.Images.SizeBytes, 0), Containers: max(u.Containers.SizeBytes, 0),
		Volumes: max(u.Volumes.SizeBytes, 0), BuildCache: max(u.BuildCache.SizeBytes, 0)}
}

// DockerDisk returns the space Docker takes from the last system/df the collector read; nil
// while it has read none.
func (c *Collector) DockerDisk() *protocol.DockerDisk {
	c.mu.Lock()
	defer c.mu.Unlock()
	return dockerDiskOf(c.usage)
}
