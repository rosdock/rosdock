package hostrun

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/collect"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/redact"
)

// readTimeout bounds one read of everything from Docker; diskUsageTimeout one system/df.
const (
	readTimeout      = 2 * time.Minute
	diskUsageTimeout = 5 * time.Minute
)

// DeliverFunc hands a state to the server: over the network for an agent, in-process for
// the server's own host. resync reports that the server wants a full state next.
type DeliverFunc func(ctx context.Context, s protocol.State) (resync bool, err error)

// Options for NewCollector.
type Options struct {
	Docker  Docker
	Log     *slog.Logger
	Deliver DeliverFunc
	// Retry is called after a failed delivery with the error and the wait of the backoff. It
	// logs the error and returns the wait before the next attempt. nil logs a warning and
	// keeps the wait.
	Retry func(err error, wait time.Duration) time.Duration
	// DockerStatus, if set, is called after the first read from Docker and whenever reads
	// start failing or work again.
	DockerStatus func(ok bool)
	// Unchanged, if set, is called when a read found nothing to deliver: the state the server
	// has (epoch and seq) was still true at at. The agent sends this time with its poll
	// (StateRef.Read) instead.
	Unchanged func(epoch string, seq uint64, at time.Time)
	Now       func() time.Time
	Sleep     func(context.Context, time.Duration) bool
	// Tests shorten these; zero means the collect interval of the settings and one second.
	Tick, Debounce time.Duration
}

// Collector reads the state of a host from Docker and delivers it (prompt 6.18,
// architecture 5.10): everything at the start, when the settings change and when the
// server asks; changes after Docker events (at once, debounced) and at the collect
// interval. It delivers nothing before the first settings, so that their patterns hide
// values from the start.
type Collector struct {
	o Options

	mu       sync.Mutex
	epoch    string // of the last state the server accepted
	seq      uint64
	read     time.Time          // when that state was last read from Docker and found true
	settings *protocol.Settings // nil until the first SetSettings
	rules    *redact.Rules
	usage    *protocol.DiskUsage // the last system/df, for the metrics

	settingsCh chan struct{} // the settings changed
	resyncCh   chan struct{} // the server asks for a full state
}

// NewCollector returns a collector; Run starts it.
func NewCollector(o Options) *Collector {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Sleep == nil {
		o.Sleep = Sleep
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &Collector{o: o, settingsCh: make(chan struct{}, 1), resyncCh: make(chan struct{}, 1)}
}

// SetSettings takes the settings of the server (D-80). A change of the patterns makes the
// collector send everything again, hidden by the new rules. It reports whether the
// settings changed; settings with invalid patterns are ignored (the server checks them).
func (c *Collector) SetSettings(s protocol.Settings) bool {
	c.mu.Lock()
	if c.settings != nil && c.settings.Version == s.Version {
		c.mu.Unlock()
		return false
	}
	rules, err := redact.New(s.RedactPatterns)
	if err != nil {
		c.mu.Unlock()
		return false
	}
	c.settings, c.rules = &s, rules
	c.mu.Unlock()
	notify(c.settingsCh)
	return true
}

// Current returns the settings and their rules; nil before the first SetSettings.
func (c *Collector) Current() (*protocol.Settings, *redact.Rules) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.settings, c.rules
}

// Position returns the epoch and sequence of the last state the server accepted.
func (c *Collector) Position() (epoch string, seq uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.epoch, c.seq
}

// Ref names the state the server has and when it was last found true, for the poll.
func (c *Collector) Ref() protocol.StateRef {
	c.mu.Lock()
	defer c.mu.Unlock()
	ref := protocol.StateRef{Epoch: c.epoch, Seq: c.seq}
	if c.epoch != "" && !c.read.IsZero() {
		ref.Read = protocol.FormatTime(c.read)
	}
	return ref
}

// Resync asks for a full state, unless one was delivered since the server saw epoch: every
// full state starts a new epoch, so it answers the request already.
func (c *Collector) Resync(epoch string) {
	c.mu.Lock()
	same := c.epoch == epoch
	c.mu.Unlock()
	if same {
		notify(c.resyncCh)
	}
}

// collectState is what the collector knows between two reads.
type collectState struct {
	sent      *protocol.StateObjects // the state the server has: the base of the next delta
	needFull  bool
	sizes     map[string]int64 // volume sizes from the last system/df
	usage     *protocol.DiskUsage
	dockerOK  bool
	readKnown bool // a read from Docker was tried
	failures  int  // deliveries that failed in a row
}

type usageResult struct {
	sizes map[string]int64
	usage *protocol.DiskUsage
	err   error
}

// Run collects until ctx ends.
func (c *Collector) Run(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-c.settingsCh:
	}
	cs := &collectState{needFull: true}
	events := c.watchEvents(ctx)
	usage := make(chan usageResult, 1)
	usageRunning := false
	var usageAt time.Time
	for ctx.Err() == nil {
		settings, _ := c.Current()
		every := time.Duration(settings.CollectIntervalSeconds) * time.Second
		if c.o.Tick > 0 {
			every = c.o.Tick
		}
		usageEvery := time.Duration(settings.DiskUsageIntervalSeconds) * time.Second
		if !usageRunning && (usageAt.IsZero() || c.o.Now().Sub(usageAt) >= usageEvery) {
			usageRunning, usageAt = true, c.o.Now()
			go c.readUsage(ctx, usage)
		}
		if err := c.collectOnce(ctx, cs); err != nil && ctx.Err() == nil {
			wait := min(time.Second<<min(cs.failures, 6), protocol.MaxBackoff)
			if c.o.Retry != nil {
				wait = c.o.Retry(err, wait)
			} else {
				c.o.Log.Warn("the state could not be delivered; rosdock sends it again", logx.KeyArea, "docker", "err", err)
			}
			if !c.o.Sleep(ctx, wait) {
				return
			}
		}
		t := time.NewTimer(every)
		select {
		case <-ctx.Done():
		case <-t.C:
		case <-events:
			c.settle(ctx, events)
		case <-c.settingsCh:
			cs.needFull = true // new patterns: everything again, hidden by them
		case <-c.resyncCh:
			cs.needFull = true
		case u := <-usage:
			usageRunning = false
			if u.err == nil {
				cs.sizes, cs.usage = u.sizes, u.usage
				c.mu.Lock()
				c.usage = u.usage
				c.mu.Unlock()
			} else if ctx.Err() == nil {
				c.o.Log.Warn("cannot read the disk usage from Docker", logx.KeyArea, "docker", "err", u.err)
			}
		}
		t.Stop()
	}
}

// settle waits until Docker has been quiet for a moment, so that a burst of events (a
// stack starting) becomes one delivery.
func (c *Collector) settle(ctx context.Context, events <-chan struct{}) {
	d := c.o.Debounce
	if d <= 0 {
		d = time.Second
	}
	deadline := time.NewTimer(5 * d)
	defer deadline.Stop()
	for {
		quiet := time.NewTimer(d)
		select {
		case <-ctx.Done():
			quiet.Stop()
			return
		case <-deadline.C:
			quiet.Stop()
			return
		case <-quiet.C:
			return
		case <-events:
			quiet.Stop()
		}
	}
}

// collectOnce reads everything and delivers it: as a full state if needed, otherwise the
// changes. A failed delivery makes the next one a full state, so that no change is lost.
func (c *Collector) collectOnce(ctx context.Context, cs *collectState) error {
	_, rules := c.Current()
	rctx, cancel := context.WithTimeout(ctx, readTimeout)
	o, err := collect.Read(rctx, c.o.Docker, rules, cs.sizes)
	cancel()
	if ctx.Err() != nil {
		return nil
	}
	c.dockerRead(cs, err)
	if err != nil {
		return nil // the status of Docker tells; nothing to deliver
	}
	o.DiskUsage = cs.usage
	if err := c.deliver(ctx, cs, o); err != nil {
		cs.needFull = true
		cs.failures++
		return err
	}
	cs.failures = 0
	return nil
}

// dockerRead logs and reports a change of whether Docker can be read.
func (c *Collector) dockerRead(cs *collectState, err error) {
	ok := err == nil
	if cs.readKnown && cs.dockerOK == ok {
		return
	}
	switch {
	case !ok:
		c.o.Log.Warn("cannot read the state from Docker; rosdock tries again. Check that the Docker socket is mounted and the daemon runs",
			logx.KeyArea, "docker", "err", err)
	case cs.readKnown:
		c.o.Log.Info("the state can be read from Docker again", logx.KeyArea, "docker")
	}
	cs.readKnown, cs.dockerOK = true, ok
	if c.o.DockerStatus != nil {
		c.o.DockerStatus(ok)
	}
}

// deliver sends o: a full state with a new epoch, or the change from cs.sent.
func (c *Collector) deliver(ctx context.Context, cs *collectState, o *protocol.StateObjects) error {
	c.mu.Lock()
	epoch, seq := c.epoch, c.seq
	c.mu.Unlock()
	at := c.o.Now()
	s := protocol.State{Collected: protocol.FormatTime(at)}
	if cs.needFull || epoch == "" {
		s.Mode, s.Epoch, s.Seq, s.Objects = protocol.StateFull, protocol.NewEpoch(), 1, o
	} else {
		up, del := protocol.Diff(cs.sent, o)
		if up == nil && del == nil {
			// Nothing changed: the state of the server is still true, as of now.
			c.mu.Lock()
			c.read = at
			c.mu.Unlock()
			if c.o.Unchanged != nil {
				c.o.Unchanged(epoch, seq, at)
			}
			return nil
		}
		s.Mode, s.Epoch, s.BaseSeq, s.Seq, s.Upsert, s.Delete = protocol.StateDelta, epoch, seq, seq+1, up, del
	}
	resync, err := c.o.Deliver(ctx, s)
	if err != nil {
		return err
	}
	if resync {
		cs.needFull = true
		return nil
	}
	c.mu.Lock()
	c.epoch, c.seq, c.read = s.Epoch, s.Seq, at
	c.mu.Unlock()
	cs.sent, cs.needFull = o, false
	return nil
}

// readUsage reads system/df and sends the result to out.
func (c *Collector) readUsage(ctx context.Context, out chan<- usageResult) {
	dctx, cancel := context.WithTimeout(ctx, diskUsageTimeout)
	defer cancel()
	d, err := c.o.Docker.DiskUsage(dctx)
	res := usageResult{err: err}
	if err == nil {
		res.sizes, res.usage = d.VolumeSizes, collect.DiskUsageOf(d, c.o.Now())
	}
	out <- res
}

// watchEvents follows Docker's events and signals each on the returned channel (at most
// one waiting). The stream is opened again after an error; the reopening signals as well,
// because events may have been missed in between.
func (c *Collector) watchEvents(ctx context.Context) <-chan struct{} {
	out := make(chan struct{}, 1)
	go func() {
		wait := time.Second
		for ctx.Err() == nil {
			ectx, cancel := context.WithCancel(ctx)
			msgs, errs := c.o.Docker.Events(ectx)
		read:
			for {
				select {
				case <-ctx.Done():
					cancel()
					return
				case _, ok := <-msgs:
					if !ok {
						break read
					}
					wait = time.Second
					notify(out)
				case err := <-errs:
					if ctx.Err() == nil {
						c.o.Log.Debug("the event stream of Docker ended; it is opened again", logx.KeyArea, "docker", "err", err)
					}
					break read
				}
			}
			cancel()
			if !c.o.Sleep(ctx, wait) {
				return
			}
			wait = min(wait*2, protocol.MaxBackoff)
			notify(out)
		}
	}()
	return out
}

// Sleep waits for d; it reports false if ctx ended first.
func Sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func notify(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
