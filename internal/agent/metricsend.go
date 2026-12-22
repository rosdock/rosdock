package agent

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
)

// Sending the metrics (architecture 5.11, D-174). Every round goes into the buffer first.
// While the server has everything before it, the buffer sends the round at once. While the
// buffer is behind (the server was away), the current round goes at once all the same, by
// itself, so that the charts are current again; the buffer follows, oldest first, at the rate
// the server allows in poll.ok. The current round is sent once more with the buffer; the
// server stores each value once.

// sender holds what the measuring hands to the sending.
type sender struct {
	mu       sync.Mutex
	current  *protocol.MetricsRecord // to send by itself, the buffer being behind
	fresh    bool                    // a round entered a buffer that had everything sent
	backfill int                     // deliveries from the buffer per minute; 0: the default
	wake     chan struct{}
}

func newSender() *sender {
	return &sender{wake: make(chan struct{}, 1)}
}

func (s *sender) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// add takes a measured round. behind: the buffer had values the server lacks, or the
// round could not be kept; then it goes by itself.
func (s *sender) add(rec protocol.MetricsRecord, behind bool) {
	s.mu.Lock()
	if behind {
		s.current = &rec
	} else {
		s.fresh = true
	}
	s.mu.Unlock()
	s.notify()
}

func (s *sender) setBackfill(n int) {
	s.mu.Lock()
	s.backfill = n
	s.mu.Unlock()
}

// take returns the round to send by itself, if any, whether a fresh round waits in the
// buffer, and the time between deliveries from the buffer.
func (s *sender) take() (*protocol.MetricsRecord, bool, time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, fresh := s.current, s.fresh
	s.current, s.fresh = nil, false
	n := s.backfill
	if n <= 0 {
		n = protocol.DefaultMetricsBackfill
	}
	return cur, fresh, time.Minute / time.Duration(n)
}

// keep is the Keep of the measuring: into the buffer, then to the sending.
func (r *runner) keep(rec protocol.MetricsRecord) (bool, error) {
	behind := r.buf.Pending()
	dropped, err := r.buf.Append(rec)
	r.send.add(rec, behind || err != nil)
	return dropped, err
}

// sendMetrics sends until ctx ends; it runs once the agent is enrolled.
func (r *runner) sendMetrics(ctx context.Context) {
	log := r.log.With(logx.KeyArea, "metrics")
	var next time.Time // the earliest time for the next delivery from the buffer
	var failing bool
	backoff := time.Duration(0)
	fail := func(err error) {
		var rl *RateLimited
		switch {
		case errors.As(err, &rl):
			// At least what the server asks, and longer while it keeps asking.
			backoff = max(rl.RetryAfter, min(2*backoff, protocol.MaxBackoff))
		case backoff == 0:
			backoff = time.Second
		default:
			backoff = min(2*backoff, protocol.MaxBackoff)
		}
		next = r.now().Add(backoff)
		if !failing {
			log.Warn("cannot send the metrics; the buffer keeps what it can and sends it later", "err", err)
		}
		failing = true
	}
	sent := func() {
		if failing {
			// The server answers again: the buffer need not wait out the backoff.
			log.Info("the metrics reach the server again")
			next = r.now()
		}
		failing, backoff = false, 0
	}
	for ctx.Err() == nil {
		cur, fresh, every := r.send.take()
		if cur != nil {
			if err := r.postMetrics(ctx, []protocol.MetricsRecord{*cur}); err == nil {
				sent()
			} else if ctx.Err() == nil && !refused(err) {
				// The buffer has it and sends it later, unless it could not keep the round;
				// then the round is lost, as the measuring has logged already.
				fail(err)
			}
		}
		now := r.now()
		if r.buf.Pending() && (fresh && !failing || !now.Before(next)) {
			r.sendBuffered(ctx, log, sent, fail)
			if !failing {
				next = r.now().Add(every)
			}
		}
		wait := time.Duration(-1)
		if r.buf.Pending() {
			wait = max(next.Sub(r.now()), 0)
		}
		if !r.waitMetrics(ctx, wait) {
			return
		}
	}
}

// sendBuffered sends the oldest values of the buffer, about MetricsDeliveryBytes of them.
func (r *runner) sendBuffered(ctx context.Context, log interface {
	Warn(string, ...any)
	Error(string, ...any)
}, sent func(), fail func(error)) {
	recs, pos, err := r.buf.Next(protocol.MetricsDeliveryBytes)
	if err != nil {
		log.Error("cannot read the buffer of the metrics", "err", err)
		return
	}
	if len(recs) > 0 {
		err := r.postMetrics(ctx, recs)
		switch {
		case err == nil:
			sent()
		case ctx.Err() != nil:
			return
		case refused(err):
			// The server will never take these: passed over, so that they do not stand before
			// every later value. A fault of rosdock, since the buffer only holds checked records.
			log.Error("the server refused buffered metrics; they are left out", "err", err)
		default:
			fail(err)
			return
		}
	}
	if err := r.buf.Ack(pos); err != nil {
		log.Warn("cannot record how far the server has the metrics", "err", err)
	}
}

// refused reports that the server refused the records themselves, which sending again
// cannot change. Other refusals (the clock, a replay) pass, and the values are sent again.
func refused(err error) bool {
	var re *RemoteError
	return errors.As(err, &re) && re.Status == http.StatusBadRequest && re.Code == protocol.CodeMetricsInvalid
}

func (r *runner) postMetrics(ctx context.Context, recs []protocol.MetricsRecord) error {
	var ok protocol.MetricsOK
	return r.conn.exchange(ctx, "/agent/v1/metrics", protocol.TypeMetrics, protocol.Metrics{Records: recs}, true, requestTimeout, &ok)
}

// waitMetrics waits for the next round, or d if it is not negative; false when ctx ended.
func (r *runner) waitMetrics(ctx context.Context, d time.Duration) bool {
	var timer <-chan time.Time
	if d >= 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		timer = t.C
	}
	select {
	case <-ctx.Done():
		return false
	case <-r.send.wake:
	case <-timer:
	}
	return true
}
