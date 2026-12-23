package agents

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
)

// metricsWriters bounds the deliveries of metrics stored at once: one more is refused with
// 429 at once, so that it holds no memory while it waits, and the writer goroutine of the
// database stays free for everything else (prompt 7, M-AVAIL-02). The agent sends it again.
const metricsWriters = 4

// The throttling of the backfill (architecture 5.11, prompt 7, M-AVAIL-02). The agents that
// backfill share backfillBudget deliveries per minute; each may send at least one and at
// most backfillMost. The rate goes to the agents in poll.ok, and the server holds every
// agent to it, whatever the agent does: past its rate a delivery from the buffer gets 429.
// The current round always goes: a delivery of one recent record counts on a bucket of its
// own, of two per interval of measuring (Options.MetricsRounds).
const (
	backfillBudget = 120
	backfillMost   = 30
	backfillBurst  = 2
	liveBurst      = 3
	// backfillRecent: an agent counts as backfilling while its last delivery from the
	// buffer is this recent.
	backfillRecent = 2 * time.Minute
)

// backfillRate is the deliveries from the buffer per minute for each of n agents that
// backfill.
func backfillRate(n int) int {
	return min(max(backfillBudget/max(n, 1), 1), backfillMost)
}

// countBackfill counts the agents that backfill, for the rate in poll.ok.
func (r *Registry) countBackfill(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, a := range r.byName {
		if !a.backfilled.IsZero() && now.Sub(a.backfilled) < backfillRecent {
			n++
		}
	}
	r.backfilling = n
}

// metricsBackfill is the rate for poll.ok; an agent that starts to backfill counts already.
// Callers hold r.mu.
func (r *Registry) metricsBackfill() int {
	return backfillRate(r.backfilling + 1)
}

// live reports whether a delivery is the current round of the agent: one record, measured
// within two intervals and a minute.
func (r *Registry) live(m protocol.Metrics, now time.Time) bool {
	if len(m.Records) != 1 {
		return false
	}
	rec := m.Records[0]
	var t int64
	if rec.Host != nil {
		t = rec.Host.Time
	}
	for _, w := range rec.Containers {
		t = max(t, w.Start+protocol.WindowSeconds)
	}
	return t >= now.Add(-2*r.o.MetricsInterval-time.Minute).Unix()
}

// metricsBucket is the bucket of a for its current round (live) or its buffer, with its rate
// per second and its burst. Callers hold r.mu.
func (r *Registry) metricsBucket(a *agent, live bool) (*bucket, float64, float64) {
	b, rate, burst := &a.backfillBucket, float64(backfillRate(r.backfilling))/60, float64(backfillBurst)
	if live {
		b, rate, burst = &a.liveBucket, float64(r.o.MetricsRounds)/r.o.MetricsInterval.Seconds(), liveBurst
	}
	if b.updated.IsZero() {
		b.tokens = burst
	}
	return b, rate, burst
}

// startMetrics lets a delivery of a in before it takes a place to store and is unpacked:
// one delivery of an agent at a time, and only while one of its buckets has a token, so that
// an agent past its rate cannot keep the places of all busy with deliveries that are refused
// afterwards. When it refuses, it says after how long to try again; else endMetrics must follow.
func (r *Registry) startMetrics(a *agent, now time.Time) (time.Duration, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if a.sendingMetrics {
		return time.Second, false
	}
	wait := time.Duration(math.MaxInt64)
	for _, live := range []bool{true, false} {
		b, rate, burst := r.metricsBucket(a, live)
		if b.peek(now, rate, burst) {
			a.sendingMetrics = true
			return 0, true
		}
		wait = min(wait, time.Duration((1-b.tokens)/rate*float64(time.Second)))
	}
	return wait, false
}

func (r *Registry) endMetrics(a *agent) {
	r.mu.Lock()
	a.sendingMetrics = false
	r.mu.Unlock()
}

// allowMetrics applies the throttling of the backfill to a delivery of a; when it is
// refused, it says after how long a token is there.
func (r *Registry) allowMetrics(a *agent, live bool, now time.Time) (time.Duration, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, rate, burst := r.metricsBucket(a, live)
	if !b.take(now, rate, burst) {
		return time.Duration((1 - b.tokens) / rate * float64(time.Second)), false
	}
	if !live {
		a.backfilled = now
	}
	return 0, true
}

// tooMany refuses a delivery with 429 and the seconds to wait, at least one.
func (r *Registry) tooMany(w http.ResponseWriter, in *inbound, wait time.Duration) {
	secs := max(int64(math.Ceil(wait.Seconds())), 1)
	r.sealError(w, in, nil, http.StatusTooManyRequests, protocol.CodeRateLimited, map[string]string{"seconds": strconv.FormatInt(secs, 10)})
}

// ServeMetrics is POST /agent/v1/metrics (architecture 5.11, D-174): measured records, from
// the buffer of the agent oldest first, or its current round. They are stored under the
// agent that signed them; a value stored already is passed over, and so are values outside
// the retention or from the future (D-126). A record that is not well formed refuses the
// delivery with metrics.invalid: the agent only sends checked ones, so it is a fault, and
// the agent passes them over. A body that cannot be read at all (protocol.body_invalid) the
// agent sends again.
func (r *Registry) ServeMetrics(w http.ResponseWriter, req *http.Request) {
	in, ok := r.receive(w, req, endpoint{maxBody: protocol.MaxMetricsRequest, maxPlain: protocol.MaxMetricsPayload,
		types: []string{protocol.TypeMetrics}})
	if !ok {
		return
	}
	if wait, ok := r.startMetrics(in.agent, r.o.Now()); !ok {
		r.tooMany(w, in, wait)
		return
	}
	defer r.endMetrics(in.agent)
	select {
	case r.metricSlots <- struct{}{}:
		defer func() { <-r.metricSlots }()
	default:
		r.tooMany(w, in, 2*time.Second)
		return
	}
	var m protocol.Metrics
	if err := in.msg.DecodeBody(&m); err != nil {
		r.sealError(w, in, nil, http.StatusBadRequest, protocol.CodeBodyInvalid, nil)
		return
	}
	if err := m.Check(); err != nil {
		r.sealError(w, in, nil, http.StatusBadRequest, protocol.CodeMetricsInvalid, nil)
		return
	}
	now := r.o.Now()
	if wait, ok := r.allowMetrics(in.agent, r.live(m, now), now); !ok {
		r.tooMany(w, in, wait)
		return
	}
	// Without a store (only in tests: the server always has one) the values are taken and
	// not kept; agents measure only with the settings of a server that keeps them.
	if r.o.Metrics != nil {
		r.mu.Lock()
		name := in.agent.name
		r.mu.Unlock()
		n, err := r.o.Metrics.Add(req.Context(), name, m.Records)
		if err != nil {
			// The agent keeps them in its buffer and sends them again.
			r.writeFailed(req.Context(), "cannot store the metrics of an agent; check the data directory", "agent", name, "err", err)
			r.sealError(w, in, nil, http.StatusInternalServerError, protocol.CodeInternal, nil)
			return
		}
		if n.Refused > 0 {
			if times, due := r.throttle.hit("metrics.series|"+name, r.o.Now()); due {
				r.log.Warn("an agent sends more container names than a host can have; their values are left out",
					logx.KeyArea, "metrics", "agent", name, "values", n.Refused, "deliveries", times)
			}
		}
	}
	r.reply(w, in, http.StatusOK, protocol.TypeMetricsOK, protocol.MetricsOK{})
}
