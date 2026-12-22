package agents

import (
	"net/http"

	"github.com/rosdock/rosdock/internal/protocol"
)

// ServeMetrics is POST /agent/v1/metrics (architecture 5.11, D-174): measured records, from
// the buffer of the agent oldest first, or its current round. They are stored under the
// agent that signed them; a value stored already is passed over, and so are values outside
// the retention or from the future (D-126). A record that is not well formed refuses the
// delivery: the agent only sends checked ones, so it is a fault, and the agent passes them
// over.
func (r *Registry) ServeMetrics(w http.ResponseWriter, req *http.Request) {
	in, ok := r.receive(w, req, endpoint{maxBody: protocol.MaxMetricsRequest, maxPlain: protocol.MaxMetricsPayload,
		types: []string{protocol.TypeMetrics}})
	if !ok {
		return
	}
	var m protocol.Metrics
	if err := in.msg.DecodeBody(&m); err != nil || m.Check() != nil {
		r.sealError(w, in, nil, http.StatusBadRequest, protocol.CodeBodyInvalid, nil)
		return
	}
	if r.o.Metrics != nil {
		r.mu.Lock()
		name := in.agent.name
		r.mu.Unlock()
		if _, err := r.o.Metrics.Add(req.Context(), name, m.Records); err != nil {
			// The agent keeps them in its buffer and sends them again.
			r.writeFailed(req.Context(), "cannot store the metrics of an agent; check the data directory", "agent", name, "err", err)
			r.sealError(w, in, nil, http.StatusInternalServerError, protocol.CodeInternal, nil)
			return
		}
	}
	r.reply(w, in, http.StatusOK, protocol.TypeMetricsOK, protocol.MetricsOK{})
}
