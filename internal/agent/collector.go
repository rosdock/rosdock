package agent

import (
	"context"
	"errors"
	"time"

	"github.com/rosdock/rosdock/internal/hostrun"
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
