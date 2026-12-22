package agents

import (
	"net/http"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
)

// metricsWriters bounds the deliveries of metrics stored at once: one more is refused with
// 429 at once, so that it holds no memory while it waits, and the writer goroutine of the
// database stays free for everything else (prompt 7, M-AVAIL-02). The agent sends it again.
const metricsWriters = 4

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
	select {
	case r.metricSlots <- struct{}{}:
		defer func() { <-r.metricSlots }()
	default:
		r.sealError(w, in, nil, http.StatusTooManyRequests, protocol.CodeRateLimited, map[string]string{"seconds": "2"})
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
