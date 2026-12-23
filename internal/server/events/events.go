// Package events sends live updates to the UI as server-sent events (architecture 7.5): one
// stream per browser tab, only the topics of the visible page, only changes, never secrets.
package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/server/httpserver"
)

// The topics. Every stream also gets the event "version" when it opens, so that a tab
// notices an update of the server (prompt 9).
const (
	TopicNav    = "nav"    // numbers of the navigation: errors of the last 24 hours (6.14), unreachable agents (6.23)
	TopicAudit  = "audit"  // new audit entries
	TopicAgents = "agents" // an agent changed: its name, or "" for all; the page fetches it again
	TopicRepo   = "repo"   // the status of the repository and of trust changes
	TopicHosts  = "hosts"  // the state or reachability of a host changed: its name, or "" for all
	// TopicFindings: the findings of a host changed: its name, or "" for those of the settings
	// (D-120).
	TopicFindings = "findings"
	// TopicUpdates: results of the image update checks changed, or a run started or ended
	// (D-129); the pages fetch them again.
	TopicUpdates = "updates"
	// TopicJobs: a deploy changed its status or got a new part of its log (B2.1); the event
	// names the job and the last part, and the page fetches what it shows.
	TopicJobs = "jobs"
)

var topics = []string{TopicNav, TopicAudit, TopicAgents, TopicRepo, TopicHosts, TopicFindings, TopicUpdates, TopicJobs}

// Limits of the streams.
const (
	MaxPerSession = 8   // tabs of one session
	MaxStreams    = 512 // all sessions together
	bufferSize    = 64  // a stream that falls this far behind is closed; the tab reconnects
	heartbeat     = 25 * time.Second
	writeTimeout  = 10 * time.Second
	retryMillis   = 3000
)

// Options of the hub.
type Options struct {
	Log     *slog.Logger
	Version string
	Commit  string
	// Session returns the key of the session of a request that passed the guard.
	Session func(r *http.Request) ([32]byte, bool)
	// Alive reports whether the session of r is still valid. It is asked at every heartbeat;
	// a stream of an ended or expired session closes.
	Alive func(r *http.Request) bool
	// Snapshots give the current state of a topic, sent when a stream opens.
	Snapshots map[string]func(context.Context) (any, error)
}

type message struct {
	name string
	data []byte
}

type stream struct {
	session [32]byte
	topics  []string
	ch      chan message
	done    chan struct{}
	once    sync.Once
}

func (s *stream) end() { s.once.Do(func() { close(s.done) }) }

// Hub keeps the open streams.
type Hub struct {
	o         Options
	heartbeat time.Duration

	mu         sync.Mutex
	streams    map[*stream]struct{}
	perSession map[[32]byte]int
	closed     bool
}

// New returns a hub.
func New(o Options) *Hub {
	return &Hub{o: o, heartbeat: heartbeat, streams: map[*stream]struct{}{}, perSession: map[[32]byte]int{}}
}

// Publish sends an event to every stream of the topic. It never blocks: a stream whose
// buffer is full is closed.
func (h *Hub) Publish(topic, name string, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		h.o.Log.Error("an event could not be encoded; this is a bug in rosdock, please report it", logx.KeyArea, "events", "event", name, "err", err)
		return
	}
	m := message{name: name, data: data}
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.streams {
		if !slices.Contains(s.topics, topic) {
			continue
		}
		select {
		case s.ch <- m:
		default:
			s.end()
		}
	}
}

// EndSession closes every stream of a session, at logout (M-AUTH-11).
func (h *Hub) EndSession(session [32]byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.streams {
		if s.session == session {
			s.end()
		}
	}
}

// Close closes every stream and refuses new ones, at shutdown.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for s := range h.streams {
		s.end()
	}
}

var (
	errTooMany = errors.New("too many streams")
	errClosed  = errors.New("closed")
)

func (h *Hub) add(s *stream) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.closed:
		return errClosed
	case len(h.streams) >= MaxStreams || h.perSession[s.session] >= MaxPerSession:
		return errTooMany
	}
	h.streams[s] = struct{}{}
	h.perSession[s.session]++
	return nil
}

func (h *Hub) remove(s *stream) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.streams, s)
	if h.perSession[s.session]--; h.perSession[s.session] <= 0 {
		delete(h.perSession, s.session)
	}
}

// parseTopics reads "?topics=nav,audit". Unknown topics are refused.
func parseTopics(raw string) ([]string, bool) {
	var out []string
	if raw == "" {
		return out, true
	}
	for t := range strings.SplitSeq(raw, ",") {
		if !slices.Contains(topics, t) {
			return nil, false
		}
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out, true
}

// ServeHTTP is GET /api/events?topics=… (class session).
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	session, ok := h.o.Session(r)
	if !ok {
		httpserver.WriteError(w, http.StatusUnauthorized, "auth.session.missing", nil)
		return
	}
	tops, ok := parseTopics(r.URL.Query().Get("topics"))
	if !ok {
		httpserver.WriteError(w, http.StatusBadRequest, "events.topic.invalid", nil)
		return
	}
	s := &stream{session: session, topics: tops, ch: make(chan message, bufferSize), done: make(chan struct{})}
	switch err := h.add(s); {
	case errors.Is(err, errTooMany):
		h.o.Log.Warn("too many open event streams; a browser opens more tabs than allowed or does not close them", logx.KeyArea, "events")
		w.Header().Set("Retry-After", "30")
		httpserver.WriteError(w, http.StatusTooManyRequests, "events.too_many", nil)
		return
	case err != nil:
		httpserver.WriteError(w, http.StatusServiceUnavailable, "http.unavailable", nil)
		return
	}
	defer h.remove(s)
	h.stream(w, r, s)
}

func (h *Hub) stream(w http.ResponseWriter, r *http.Request, s *stream) {
	ctx := r.Context()
	rc := http.NewResponseController(w)
	// The server's read timeout would end the stream (and cancel ctx) after 30 seconds.
	if err := rc.SetReadDeadline(time.Time{}); err != nil {
		h.o.Log.Error("cannot keep an event stream open; this is a bug in rosdock, please report it", logx.KeyArea, "events", "err", err)
		httpserver.WriteError(w, http.StatusInternalServerError, "http.internal", nil)
		return
	}
	hd := w.Header()
	hd.Set("Content-Type", "text/event-stream")
	hd.Set("X-Accel-Buffering", "no") // nginx: do not buffer the stream
	w.WriteHeader(http.StatusOK)

	send := func(format string, args ...any) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(writeTimeout))
		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	version, _ := json.Marshal(map[string]string{"version": h.o.Version, "commit": h.o.Commit})
	if !send("retry: %d\n\nevent: version\ndata: %s\n\n", retryMillis, version) {
		return
	}
	for _, t := range s.topics {
		snap := h.o.Snapshots[t]
		if snap == nil {
			continue
		}
		v, err := snap(ctx)
		if err != nil {
			return // the snapshot logged it; the tab reconnects
		}
		data, _ := json.Marshal(v)
		if !send("event: %s\ndata: %s\n\n", t, data) {
			return
		}
	}

	tick := time.NewTicker(h.heartbeat)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.done:
			return
		case m := <-s.ch:
			if !send("event: %s\ndata: %s\n\n", m.name, m.data) {
				return
			}
		case <-tick.C:
			if !h.o.Alive(r) || !send(": ping\n\n") {
				return
			}
		}
	}
}
