package agent

import (
	"context"
	"errors"
	"time"

	"github.com/rosdock/rosdock/internal/collect"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
)

// readTimeout bounds one read of everything from Docker; diskUsageTimeout one system/df.
const (
	readTimeout      = 2 * time.Minute
	diskUsageTimeout = 5 * time.Minute
)

// collectState is what the collector knows between two reads.
type collectState struct {
	sent      *protocol.StateObjects // the state the server has: the base of the next delta
	needFull  bool
	sizes     map[string]int64 // volume sizes from the last system/df
	usage     *protocol.DiskUsage
	readFails bool // the last read from Docker failed; logged once
	failures  int  // deliveries that failed in a row
}

type usageResult struct {
	sizes map[string]int64
	usage *protocol.DiskUsage
	err   error
}

// collectLoop reads the state from Docker and delivers it: everything at the start and when
// the server asks, changes after Docker events (at once, debounced) and at the collect
// interval (prompt 6.18). It waits for the settings of the server before the first
// delivery, so that its patterns hide values from the start.
func (r *runner) collectLoop(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-r.settingsCh:
	}
	cs := &collectState{needFull: true}
	events := r.watchEvents(ctx)
	usage := make(chan usageResult, 1)
	usageRunning := false
	var usageAt time.Time
	for ctx.Err() == nil {
		settings, _ := r.current()
		every := time.Duration(settings.CollectIntervalSeconds) * time.Second
		if r.tick > 0 {
			every = r.tick
		}
		usageEvery := time.Duration(settings.DiskUsageIntervalSeconds) * time.Second
		if !usageRunning && (usageAt.IsZero() || r.now().Sub(usageAt) >= usageEvery) {
			usageRunning, usageAt = true, r.now()
			go r.readUsage(ctx, usage)
		}
		if err := r.collectOnce(ctx, cs); err != nil && ctx.Err() == nil {
			var rl *RateLimited
			wait := min(time.Second<<min(cs.failures, 6), protocol.MaxBackoff)
			if errors.As(err, &rl) {
				wait = rl.RetryAfter
			}
			r.explain(err, "the state could not be delivered; the agent sends it again")
			if !r.sleep(ctx, wait) {
				return
			}
		}
		t := time.NewTimer(every)
		select {
		case <-ctx.Done():
		case <-t.C:
		case <-events:
			r.settle(ctx, events)
		case <-r.settingsCh:
			cs.needFull = true // new patterns: everything again, hidden by them
		case <-r.resyncCh:
			cs.needFull = true
		case u := <-usage:
			usageRunning = false
			if u.err == nil {
				cs.sizes, cs.usage = u.sizes, u.usage
			} else if ctx.Err() == nil {
				r.log.Warn("cannot read the disk usage from Docker", logx.KeyArea, "docker", "err", u.err)
			}
		}
		t.Stop()
	}
}

// settle waits until Docker has been quiet for a moment, so that a burst of events (a
// stack starting) becomes one delivery.
func (r *runner) settle(ctx context.Context, events <-chan struct{}) {
	d := r.debounce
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
func (r *runner) collectOnce(ctx context.Context, cs *collectState) error {
	_, rules := r.current()
	rctx, cancel := context.WithTimeout(ctx, readTimeout)
	o, err := collect.Read(rctx, r.docker, rules, cs.sizes)
	cancel()
	if err != nil {
		if !cs.readFails && ctx.Err() == nil {
			r.log.Warn("cannot read the state from Docker; the agent tries again", logx.KeyArea, "docker", "err", err)
		}
		cs.readFails = true
		return nil // the heartbeat reports Docker; nothing to deliver
	}
	if cs.readFails {
		r.log.Info("the state can be read from Docker again", logx.KeyArea, "docker")
		cs.readFails = false
	}
	o.DiskUsage = cs.usage
	if err := r.deliver(ctx, cs, o); err != nil {
		cs.needFull = true
		cs.failures++
		return err
	}
	cs.failures = 0
	return nil
}

// deliver sends o: a full state with a new epoch, or the change from cs.sent.
func (r *runner) deliver(ctx context.Context, cs *collectState, o *protocol.StateObjects) error {
	r.mu.Lock()
	epoch, seq := r.epoch, r.seq
	r.mu.Unlock()
	s := protocol.State{Collected: protocol.FormatTime(r.now())}
	if cs.needFull || epoch == "" {
		s.Mode, s.Epoch, s.Seq, s.Objects = protocol.StateFull, protocol.NewEpoch(), 1, o
	} else {
		up, del := protocol.Diff(cs.sent, o)
		if up == nil && del == nil {
			return nil
		}
		s.Mode, s.Epoch, s.BaseSeq, s.Seq, s.Upsert, s.Delete = protocol.StateDelta, epoch, seq, seq+1, up, del
	}
	var ok protocol.StateOK
	if err := r.conn.exchange(ctx, "/agent/v1/state", protocol.TypeState, s, true, requestTimeout, &ok); err != nil {
		return err
	}
	if ok.Resync {
		cs.needFull = true
		return nil
	}
	r.mu.Lock()
	r.epoch, r.seq = s.Epoch, s.Seq
	r.mu.Unlock()
	cs.sent, cs.needFull = o, false
	return nil
}

// readUsage reads system/df and sends the result to out.
func (r *runner) readUsage(ctx context.Context, out chan<- usageResult) {
	dctx, cancel := context.WithTimeout(ctx, diskUsageTimeout)
	defer cancel()
	d, err := r.docker.DiskUsage(dctx)
	res := usageResult{err: err}
	if err == nil {
		res.sizes, res.usage = d.VolumeSizes, collect.DiskUsageOf(d, r.now())
	}
	out <- res
}

// watchEvents follows Docker's events and signals each on the returned channel (at most
// one waiting). The stream is opened again after an error; the reopening signals as well,
// because events may have been missed in between.
func (r *runner) watchEvents(ctx context.Context) <-chan struct{} {
	out := make(chan struct{}, 1)
	go func() {
		wait := time.Second
		for ctx.Err() == nil {
			ectx, cancel := context.WithCancel(ctx)
			msgs, errs := r.docker.Events(ectx)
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
						r.log.Debug("the event stream of Docker ended; it is opened again", logx.KeyArea, "docker", "err", err)
					}
					break read
				}
			}
			cancel()
			if !r.sleep(ctx, wait) {
				return
			}
			wait = min(wait*2, protocol.MaxBackoff)
			notify(out)
		}
	}()
	return out
}
