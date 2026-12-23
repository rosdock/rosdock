package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/metricsdb"
)

// CodeMetricsRange is the answer to a range that is not a range of times.
const CodeMetricsRange = "metrics.range_invalid"

// CodeMetricsSlow is the answer when reading took longer than metricsReadTime: a shorter range
// reads fewer rows.
const CodeMetricsSlow = "metrics.read_slow"

// MetricsRange is the range of an answer of the read API, after it was fitted to the
// retention and to now.
type MetricsRange struct {
	From   int64 `json:"from"`   // Unix seconds
	To     int64 `json:"to"`     // Unix seconds, at most now
	Oldest int64 `json:"oldest"` // the oldest time kept: earlier gives nothing
	Now    int64 `json:"now"`    // the time of the server, for a page whose clock is off
}

// MaxStateSpan is the longest range with the states of the containers: they come per minute
// (D-174), so a longer range, possible with a long retention, would make an answer of millions
// of minutes. Beyond it the states are null and the page says why.
const MaxStateSpan = 31 * 24 * 3600

// MaxSpan is the longest range of an answer: a longer one is cut at its old end. The values
// lie in one table per day and SQLite puts at most 500 of them together in one query; a year
// stays well below that, whatever the retention (D-174).
const MaxSpan = 366 * 24 * 3600

// metricsReadTime bounds one read of the API: while it reads, the cleaning of old days and
// so the writing of new values wait (metricsdb holds a lock for reading).
const metricsReadTime = 20 * time.Second

// HostMetrics is the answer of GET /api/hosts/{agent}/metrics.
type HostMetrics struct {
	MetricsRange
	Host metricsdb.HostSeries `json:"host"`
	// States are null for a range longer than MaxStateSpan.
	States []metricsdb.StateRun `json:"states"`
}

// ContainerMetrics is the answer of GET /api/hosts/{agent}/containers/{container}/metrics.
type ContainerMetrics struct {
	MetricsRange
	Name      string                    `json:"name"` // the values go with the name across new containers
	Container metricsdb.ContainerSeries `json:"container"`
}

// metricsRange reads from and to (Unix seconds) of a request. Without them the range is the
// last 24 hours. A range is fitted into the retention, ends at the latest now and is at most
// MaxSpan long; ok is false when nothing of it is left, or it is no range.
func (h *Hosts) metricsRange(w http.ResponseWriter, r *http.Request) (MetricsRange, bool) {
	now := time.Now()
	if h.Now != nil {
		now = h.Now()
	}
	out := MetricsRange{Now: now.Unix(), Oldest: now.Add(-h.MetricsDB.Retention()).Unix()}
	read := func(key string, def int64) (int64, bool) {
		v := r.URL.Query().Get(key)
		if v == "" {
			return def, true
		}
		n, err := strconv.ParseInt(v, 10, 64)
		return n, err == nil
	}
	to, okTo := read("to", out.Now)
	from, okFrom := read("from", min(to, out.Now)-24*3600) // the last 24 hours up to now, also when to lies ahead
	if !okTo || !okFrom || from >= to {
		httpserver.WriteError(w, http.StatusBadRequest, CodeMetricsRange, nil)
		return out, false
	}
	out.To = min(to, out.Now)
	out.From = max(from, out.Oldest, out.To-MaxSpan)
	if out.From >= out.To {
		httpserver.WriteError(w, http.StatusBadRequest, CodeMetricsRange, nil)
		return out, false
	}
	return out, true
}

// Metrics is GET /api/hosts/{agent}/metrics?from=&to=: the values of the host, its own and
// those of its agent, and the states of its containers per minute (6.22, D-174). The page
// never asks the agent: everything comes from the server.
func (h *Hosts) Metrics(w http.ResponseWriter, r *http.Request) {
	hs, ok := h.host(w, r)
	if !ok {
		return
	}
	if h.MetricsDB == nil {
		httpserver.WriteError(w, http.StatusNotFound, CodeHostNotFound, nil)
		return
	}
	rg, ok := h.metricsRange(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), metricsReadTime)
	defer cancel()
	out := HostMetrics{MetricsRange: rg}
	var err error
	if out.Host, err = h.MetricsDB.HostRange(ctx, hs.Info.Name, rg.From, rg.To, 0); err == nil && rg.To-rg.From <= MaxStateSpan {
		out.States, err = h.MetricsDB.StateRange(ctx, hs.Info.Name, rg.From, rg.To)
	}
	if err != nil {
		h.metricsFailed(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// ContainerMetrics is GET /api/hosts/{agent}/containers/{container}/metrics?from=&to=, by ID
// or name: the values of the container's name.
func (h *Hosts) ContainerMetrics(w http.ResponseWriter, r *http.Request) {
	hs, ok := h.host(w, r)
	if !ok {
		return
	}
	c := findContainer(hs.Objects, r.PathValue("container"))
	if c == nil || h.MetricsDB == nil {
		httpserver.WriteError(w, http.StatusNotFound, protocol.ResultNoContainer, nil)
		return
	}
	rg, ok := h.metricsRange(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), metricsReadTime)
	defer cancel()
	out := ContainerMetrics{MetricsRange: rg, Name: c.Name}
	var err error
	if out.Container, err = h.MetricsDB.ContainerRange(ctx, hs.Info.Name, c.Name, rg.From, rg.To); err != nil {
		h.metricsFailed(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, out)
}

func (h *Hosts) metricsFailed(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil {
		return // the page went away
	}
	if errors.Is(err, context.DeadlineExceeded) {
		h.Log.Warn("reading the metrics took too long; a shorter range reads fewer rows", logx.KeyArea, "metrics", "limit", metricsReadTime.String())
		httpserver.WriteError(w, http.StatusServiceUnavailable, CodeMetricsSlow, nil)
		return
	}
	h.Log.Error("cannot read the metrics; check the data directory", logx.KeyArea, "metrics", "err", err)
	httpserver.WriteError(w, http.StatusInternalServerError, codeInternal, nil)
}
