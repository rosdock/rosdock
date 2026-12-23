// Package thresholds checks the metrics of every host against the thresholds of its settings
// (prompt 6.22, D-174, step 6a). After each delivery of metrics it reads the last minutes of
// the host from the database and tells the findings when what the host stays above changed, so
// that the findings are not computed again for every delivery.
package thresholds

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/metricsdb"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// Over is a threshold that a host or one of its containers stays above.
type Over struct {
	Name      string // rosdockyml.Threshold*
	Container string // "" for the host
	Error     bool   // above the error, else above the warning
	Limit     string // the limit as written
	Minutes   int    // how long the values stayed above it; 0 for the growth of a day
}

// window is the length of a window of the container values.
const window = 300

// day is the span of the growth of the space Docker takes.
const day = 24 * 3600

// dayLeeway is how much earlier than a day before the value to compare with may lie.
const dayLeeway = 3600

// Evaluate returns what the values stay above, sorted. A threshold comes when every value of
// the last Minutes is above its limit, without a gap, up to a value that is still fresh, so
// that a short peak does not count, nor a host that stopped sending. One that prev holds
// already stays while the values since the last gap are above it and the newest is fresh: a
// gap, as after an outage when the current round comes before the buffer, does not take it
// away. before is the space Docker took a day before the newest host value that knows it, nil when
// unknown. step is the interval of the host values in seconds.
func Evaluate(t rosdockyml.Thresholds, r metricsdb.Recent, before *int64, prev []Over, now, step int64) []Over {
	d := int64(t.Minutes) * 60
	fresh := freshSince(now, step)
	held := func(name, container string, err bool) bool {
		return slices.ContainsFunc(prev, func(o Over) bool {
			return o.Name == name && o.Container == container && (o.Error || !err)
		})
	}
	var out []Over
	check := func(l rosdockyml.Limit, container string, ps []point, lastStep int64) {
		switch {
		case l.Error > 0 && lasting(ps, l.Error, d, lastStep, fresh, held(l.Name, container, true)):
			out = append(out, Over{Name: l.Name, Container: container, Error: true, Limit: l.ErrorText, Minutes: t.Minutes})
		case l.Warning > 0 && lasting(ps, l.Warning, d, lastStep, fresh, held(l.Name, container, false)):
			out = append(out, Over{Name: l.Name, Container: container, Limit: l.WarningText, Minutes: t.Minutes})
		}
	}
	for _, l := range t.Limits {
		switch l.Name {
		case rosdockyml.ThresholdHostCPU:
			check(l, "", hostPoints(r.Host, func(p metricsdb.HostPoint) *float64 { return p.CPU }), step)
		case rosdockyml.ThresholdHostMemory:
			check(l, "", hostPoints(r.Host, func(p metricsdb.HostPoint) *float64 { return p.Memory }), step)
		case rosdockyml.ThresholdDockerDisk:
			check(l, "", hostPoints(r.Host, func(p metricsdb.HostPoint) *float64 { return bytes(p.Docker) }), step)
		case rosdockyml.ThresholdContainerMemory:
			names := make([]string, 0, len(r.Containers))
			for n := range r.Containers {
				names = append(names, n)
			}
			slices.Sort(names)
			for _, n := range names {
				ps := make([]point, len(r.Containers[n]))
				for i, p := range r.Containers[n] {
					ps[i] = point{end: p.End, v: p.Memory}
				}
				check(l, n, ps, window)
			}
		case rosdockyml.ThresholdDockerGrowth:
			newest, ok := newestDocker(r.Host, fresh)
			if !ok || before == nil {
				continue
			}
			grown := float64(newest - *before)
			switch {
			case l.Error > 0 && grown > l.Error:
				out = append(out, Over{Name: l.Name, Error: true, Limit: l.ErrorText})
			case l.Warning > 0 && grown > l.Warning:
				out = append(out, Over{Name: l.Name, Limit: l.WarningText})
			}
		}
	}
	return out
}

// freshSince is the oldest end of a value that still counts as now: three intervals, at least
// 15 minutes, as in the host list (D-174, step 5b).
func freshSince(now, step int64) int64 {
	return now - max(3*step, 900)
}

// point is a value with the time it ends at; v is nil where it is unknown.
type point struct {
	end int64
	v   *float64
}

func hostPoints(ps []metricsdb.HostPoint, v func(metricsdb.HostPoint) *float64) []point {
	out := make([]point, len(ps))
	for i, p := range ps {
		out[i] = point{end: p.T, v: v(p)}
	}
	return out
}

func bytes(v *int64) *float64 {
	if v == nil {
		return nil
	}
	return new(float64(*v))
}

// grid is the grid the server puts the times of host values on (metricsdb): the times of two
// values one interval apart may lie one grid further apart, as an agent waits its interval
// after the end of a round.
const grid = protocol.MinMetricsInterval

// lasting tells whether the values, oldest first, stay above limit for d seconds up to the
// newest, which must end at fresh or later. Each value stands for the step before its end; a
// distance of more than one and a half steps, and the grid, is a gap. With held the run since
// the last gap counts however short it is, as long as no value in it is at or below the limit;
// an unknown value is left out then, as after a restart of the agent before it knows the space
// Docker takes, so that it is a gap and not a value below.
func lasting(ps []point, limit float64, d, step, fresh int64, held bool) bool {
	if held {
		ps = slices.DeleteFunc(slices.Clone(ps), func(p point) bool { return p.v == nil })
	}
	if len(ps) == 0 || ps[len(ps)-1].end < fresh {
		return false
	}
	last := ps[len(ps)-1].end
	since, next := int64(-1), last
	below := true // the run ended at a value at or below the limit, or unknown
	for i := len(ps) - 1; i >= 0; i-- {
		p := ps[i]
		if 2*(next-p.end) > 3*step+2*grid {
			below = false // a gap
			break
		}
		if p.v == nil || *p.v <= limit {
			break
		}
		since, next = p.end, p.end
		if i == 0 {
			below = false // the start of what was read
		}
	}
	if since < 0 {
		return false
	}
	return last-since+step >= d || (held && !below)
}

// newestDocker is the newest host value that knows the space Docker takes, if that is fresh: a
// host value without it, as after a restart of the agent, does not take the growth away.
func newestDocker(ps []metricsdb.HostPoint, fresh int64) (int64, bool) {
	p, ok := newestKnownDocker(ps)
	if !ok || p.T < fresh {
		return 0, false
	}
	return *p.Docker, true
}

func newestKnownDocker(ps []metricsdb.HostPoint) (metricsdb.HostPoint, bool) {
	for i := len(ps) - 1; i >= 0; i-- {
		if ps[i].Docker != nil {
			return ps[i], true
		}
	}
	return metricsdb.HostPoint{}, false
}

// Options are what the service needs from the rest of the server.
type Options struct {
	Store *metricsdb.Store
	// Config returns the settings in effect.
	Config func() *rosdockyml.Config
	// Hosts returns the names of all hosts, the server's own included.
	Hosts func() []string
	Now   func() time.Time
	Log   *slog.Logger
	// IntervalSeconds is the interval of the host values (ROSDOCK_CORE_METRICS_INTERVAL_SECONDS).
	IntervalSeconds int
	// OnChange is called with a host whose values went above or below a threshold.
	OnChange func(agent string)
	// Tick is how often the hosts above a threshold are checked again; 0 means a minute.
	Tick time.Duration
}

// settle lets deliveries that arrive together share one check.
const settle = time.Second

// Service keeps what every host stays above.
type Service struct {
	o     Options
	mu    sync.Mutex
	cur   map[string][]Over
	dirty map[string]bool
	all   bool
	wake  chan struct{}
	ready chan struct{}
}

// New makes the service; Run checks.
func New(o Options) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.IntervalSeconds <= 0 {
		o.IntervalSeconds = 60
	}
	if o.Tick <= 0 {
		o.Tick = time.Minute
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &Service{o: o, cur: map[string][]Over{}, dirty: map[string]bool{}, all: true,
		wake: make(chan struct{}, 1), ready: make(chan struct{})}
}

// Ready is closed after the first check of every host, so that the findings wait for it after
// a start instead of dropping and making again what a host stays above.
func (s *Service) Ready() <-chan struct{} { return s.ready }

// Of returns what a host stays above.
func (s *Service) Of(agent string) []Over {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.cur[agent])
}

// Changed asks for a host to be checked again, as after a delivery of its metrics; "" for all
// hosts, as after a change of the settings. It never blocks.
func (s *Service) Changed(agent string) {
	s.mu.Lock()
	if agent == "" {
		s.all = true
	} else {
		s.dirty[agent] = true
	}
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run checks whenever something changed, and every minute the hosts above a threshold, so that
// one that stopped sending drops out, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	s.Flush(ctx)
	close(s.ready)
	tick := time.NewTicker(s.o.Tick)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.mu.Lock()
			for a := range s.cur {
				s.dirty[a] = true
			}
			s.mu.Unlock()
		case <-s.wake:
			select {
			case <-ctx.Done():
				return
			case <-time.After(settle):
			}
		}
		s.Flush(ctx)
	}
}

// Flush checks what was asked for since the last time, now.
func (s *Service) Flush(ctx context.Context) {
	s.mu.Lock()
	all, dirty := s.all, s.dirty
	s.all, s.dirty = false, map[string]bool{}
	if all {
		for a := range s.cur { // hosts that are gone lose what they stayed above
			dirty[a] = true
		}
	}
	s.mu.Unlock()
	hosts := map[string]bool{}
	for _, h := range s.o.Hosts() {
		hosts[h] = true
		if all {
			dirty[h] = true
		}
	}
	names := make([]string, 0, len(dirty))
	for a := range dirty {
		names = append(names, a)
	}
	slices.Sort(names)
	cfg := s.o.Config()
	for _, a := range names {
		if ctx.Err() != nil {
			return
		}
		var next []Over
		if hosts[a] {
			var err error
			if next, err = s.check(ctx, a, cfg.Thresholds(a)); err != nil {
				if ctx.Err() == nil {
					s.o.Log.Warn("cannot read the metrics of a host for its thresholds; trying again with its next values", logx.KeyArea, "metrics", "agent", a, "err", err)
				}
				continue
			}
		}
		s.mu.Lock()
		changed := !slices.Equal(s.cur[a], next)
		if len(next) == 0 {
			delete(s.cur, a)
		} else {
			s.cur[a] = next
		}
		s.mu.Unlock()
		if changed && s.o.OnChange != nil {
			s.o.OnChange(a)
		}
	}
}

// check reads the values of a host and evaluates them; nothing without a threshold.
func (s *Service) check(ctx context.Context, agent string, t rosdockyml.Thresholds) ([]Over, error) {
	if len(t.Limits) == 0 {
		return nil, nil
	}
	now := s.o.Now().Unix()
	step := int64(s.o.IntervalSeconds)
	// The minutes before the oldest value that still counts as now, and a step and a window
	// before them for the first value; values from a clock ahead count as well.
	from := freshSince(now, step) - int64(t.Minutes)*60 - step - window
	to := now + int64(protocol.MaxClockSkew/time.Second) + 1
	_, containers := t.Of(rosdockyml.ThresholdContainerMemory)
	r, err := s.o.Store.RecentValues(ctx, agent, from, to, len(t.Limits) > 1 || !containers, containers)
	if err != nil {
		return nil, err
	}
	var before *int64
	if _, ok := t.Of(rosdockyml.ThresholdDockerGrowth); ok {
		if p, known := newestKnownDocker(r.Host); known && p.T >= freshSince(now, step) {
			if before, err = s.o.Store.DockerBefore(ctx, agent, p.T-day-dayLeeway, p.T-day+1); err != nil {
				return nil, err
			}
		}
	}
	return Evaluate(t, r, before, s.Of(agent), now, step), nil
}
