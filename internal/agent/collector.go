package agent

import (
	"context"
	"errors"
	"time"

	"github.com/rosdock/rosdock/internal/hostrun"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
)

// newCollector returns the collector of the agent's host (package hostrun, the same code
// the server runs for its own host): it delivers over the connection to the server.
func (r *runner) newCollector() *hostrun.Collector {
	return hostrun.NewCollector(hostrun.Options{
		Docker: r.docker, Log: r.log, Deliver: r.deliverState,
		Retry: func(err error, wait time.Duration) time.Duration {
			var rl *RateLimited
			if errors.As(err, &rl) {
				wait = rl.RetryAfter
			}
			r.explain(err, "the state could not be delivered; the agent sends it again")
			return wait
		},
		Now: r.now, Sleep: r.sleep, Tick: r.tick, Debounce: r.debounce,
	})
}

// deliverState sends a state to the server (architecture 5.10).
func (r *runner) deliverState(ctx context.Context, s protocol.State) (bool, error) {
	var ok protocol.StateOK
	if err := r.conn.exchange(ctx, "/agent/v1/state", protocol.TypeState, s, true, requestTimeout, &ok); err != nil {
		return false, err
	}
	return ok.Resync, nil
}

// defaultBufferHours is ROSDOCK_CORE_METRICS_BUFFER_HOURS of the server by default; the agent
// uses it until it has the server's value (D-126).
const defaultBufferHours = 24

func bufferHours(st State) int {
	if st.MetricsBufferHours > 0 {
		return st.MetricsBufferHours
	}
	return defaultBufferHours
}

// newMetrics returns the measuring of the agent's host (prompt 6.22): it keeps every round
// in the buffer and hands it to the sending (sendMetrics). It starts with the settings of the agent's last run (D-126 (3)). Without a
// buffer there is none.
func (r *runner) newMetrics() *hostrun.Metrics {
	if r.buf == nil {
		return nil
	}
	m := hostrun.NewMetrics(hostrun.MetricsOptions{
		Docker: r.docker, Log: r.log, Keep: r.keep, BufferBytes: r.buf.Size,
		Disk: func() *protocol.DockerDisk { return r.col.DockerDisk() },
		Now:  r.now, Tick: r.metricsTick,
	})
	m.SetInterval(time.Duration(r.state.MetricsIntervalSeconds) * time.Second)
	return m
}

// applyMetrics takes the metrics settings of the server and keeps them for the next start.
// Settings without metrics (a server before them) stop the measuring; what the buffer holds
// stays until its hours are over.
func (r *runner) applyMetrics(s protocol.Settings) {
	if s.MetricsIntervalSeconds == r.state.MetricsIntervalSeconds && s.MetricsBufferHours == r.state.MetricsBufferHours {
		return
	}
	r.state.MetricsIntervalSeconds, r.state.MetricsBufferHours = s.MetricsIntervalSeconds, s.MetricsBufferHours
	if err := r.dd.saveState(r.state); err != nil {
		r.log.Warn("cannot keep the metrics settings for the next start", logx.KeyArea, "core", "err", err)
	}
	if r.met == nil {
		return
	}
	r.buf.SetHours(bufferHours(r.state))
	r.met.SetInterval(time.Duration(s.MetricsIntervalSeconds) * time.Second)
}
