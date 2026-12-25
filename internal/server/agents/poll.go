package agents

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"sort"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/store"
)

type signal int

const (
	sigReplaced signal = iota + 1 // a newer poll of the same agent
	sigRevoked                    // the agent's key was revoked: answer 401 at once (prompt 5.3)
	sigResync                     // ask for a full state
	sigJobs                       // a new job waits
	sigWake                       // the settings changed
)

type waiter struct {
	ch chan signal
}

// send delivers s, or nothing if a signal is waiting already: every signal ends the poll,
// and the answer is built from the current state, so a lost one changes nothing.
func (w *waiter) send(s signal) {
	select {
	case w.ch <- s:
	default:
	}
}

func clientAddr(req *http.Request, trusted []netip.Prefix) netip.Addr {
	return auth.ClientAddr(req, trusted)
}

func sortStrings(s []string) { sort.Strings(s) }

// ServePoll is POST /agent/v1/poll (architecture 5.7): it records the acknowledgements and
// answers at once if there are jobs, the agent lacks the current settings, or the server
// wants a full state; otherwise after the poll timeout. Every answer carries the settings.
// One open poll per agent: a new one answers the old one. A revocation answers the open
// poll at once with 401.
func (r *Registry) ServePoll(w http.ResponseWriter, req *http.Request) {
	in, ok := r.receive(w, req, endpoint{maxBody: protocol.MaxSmallRequest, maxPlain: protocol.MaxSmallRequest,
		types: []string{protocol.TypePoll}})
	if !ok {
		return
	}
	var p protocol.Poll
	if err := in.msg.DecodeBody(&p); err != nil || p.Check() != nil || (p.Platform != "" && !protocol.ValidPlatform(p.Platform)) {
		r.sealError(w, in, nil, http.StatusBadRequest, protocol.CodeBodyInvalid, nil)
		return
	}
	// The long poll outlives the read deadline of the server, which would otherwise end it.
	_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
	a := in.agent
	r.ack(req.Context(), a, p.Acks)
	wtr := &waiter{ch: make(chan signal, 1)}
	r.mu.Lock()
	// Revoked since receive checked the key: the revocation found no waiter to answer, so the
	// poll would wait for its whole timeout. Under the same lock as the revocation.
	if a.key == nil || a.key.ID() != in.key.ID() {
		r.mu.Unlock()
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	fresh := false
	if read, err := protocol.ParseTime(p.State.Read); err == nil {
		fresh = r.stillTrue(a, p.State.Epoch, p.State.Seq, read)
	}
	statusChanged := a.version != p.Version || a.platform != p.Platform || a.serverURL != p.ServerURL ||
		!a.dockerKnown || a.dockerOK != p.DockerOK
	a.version, a.platform, a.serverURL, a.dockerOK, a.dockerKnown = p.Version, p.Platform, p.ServerURL, p.DockerOK, true
	a.settings, a.metrics, a.watch = p.Settings, p.Metrics, p.Watch
	deployChanged := a.deploy != p.Deploy // kept in memory only: every poll tells it again
	a.deploy = p.Deploy
	// A poll may cross a delivery of the agent: a lower sequence of the same epoch is fine.
	// A higher one, or another epoch, means the server lacks deliveries (5.10).
	resync := p.State.Epoch != a.epoch || p.State.Seq > a.seq
	now := p.Settings != r.settingsFor(a.name).Version
	old := a.waiter
	a.waiter = wtr
	a.polls++
	name := a.name
	r.mu.Unlock()
	if old != nil {
		old.send(sigReplaced)
	}
	defer func() {
		r.mu.Lock()
		a.polls--
		if a.waiter == wtr {
			a.waiter = nil
		}
		if a.key != nil && a.key.ID() == in.key.ID() {
			r.contact(a, r.o.Now())
		}
		r.mu.Unlock()
	}()
	if statusChanged {
		r.storeStatus(req.Context(), name, p)
		r.changed(name)
	} else if deployChanged {
		r.changed(name)
	} else if fresh {
		r.freshened(name)
	}
	answer := protocol.PollOK{PollTimeoutSeconds: int(r.o.PollTimeout.Seconds()), ResyncState: resync}
	// Jobs are looked up after the waiter is set: a job created in between signals it.
	answer.Jobs = r.offer(req.Context(), a)
	if !resync && !now && len(answer.Jobs) == 0 {
		t := time.NewTimer(r.o.PollTimeout)
		defer t.Stop()
		select {
		case <-t.C:
		case s := <-wtr.ch:
			switch s {
			case sigRevoked:
				w.WriteHeader(http.StatusUnauthorized)
				return
			case sigResync:
				answer.ResyncState = true
			}
		case <-req.Context().Done():
			return
		case <-r.stop:
		}
		// Revoked while the poll was open, but the signal was lost to a newer poll: no answer.
		r.mu.Lock()
		revoked := a.key == nil || a.key.ID() != in.key.ID()
		r.mu.Unlock()
		if revoked {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		answer.Jobs = r.offer(req.Context(), a)
	}
	r.mu.Lock()
	settings := r.settingsFor(name)
	if settings.MetricsIntervalSeconds > 0 {
		answer.MetricsBackfill = r.metricsBackfill()
	}
	r.mu.Unlock()
	answer.Settings = &settings
	r.reply(w, in, http.StatusOK, protocol.TypePollOK, answer)
}

func (r *Registry) storeStatus(ctx context.Context, name string, p protocol.Poll) {
	docker := 0
	if p.DockerOK {
		docker = 1
	}
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE agents SET version = ?, platform = ?, server_url = ?, docker_ok = ? WHERE name = ?`,
			p.Version, p.Platform, p.ServerURL, docker, name)
		return err
	}); err != nil {
		r.writeFailed(ctx, "cannot store the status of an agent; check the data directory", "agent", name, "err", err)
	}
}

// ServeState is POST /agent/v1/state (architecture 5.10): a full state at agent start and
// on request, changes otherwise. Everything is stored under the agent that signed it; a
// replayed old delivery changes nothing (M-PROTO-13). The state in memory is current at
// once; the database gets it at most every SnapshotEvery.
func (r *Registry) ServeState(w http.ResponseWriter, req *http.Request) {
	in, ok := r.receive(w, req, endpoint{maxBody: protocol.MaxStateRequest, maxPlain: protocol.MaxStatePayload,
		types: []string{protocol.TypeState}})
	if !ok {
		return
	}
	var s protocol.State
	if err := in.msg.DecodeBody(&s); err != nil || s.Check() != nil {
		r.sealError(w, in, nil, http.StatusBadRequest, protocol.CodeBodyInvalid, nil)
		return
	}
	now := r.o.Now()
	collected, _ := protocol.ParseTime(s.Collected)
	if collected.After(now.Add(protocol.MaxClockSkew)) {
		r.sealError(w, in, nil, http.StatusBadRequest, protocol.CodeBodyInvalid, nil)
		return
	}
	a := in.agent
	r.mu.Lock()
	applied, resync, changes := r.applyState(a, s, collected)
	name := a.name
	r.mu.Unlock()
	if applied {
		r.recordHistory(req.Context(), name, changes)
		r.changed(name)
	}
	r.reply(w, in, http.StatusOK, protocol.TypeStateOK, protocol.StateOK{Resync: resync})
}

// applyState applies a checked delivery to the state of a: a full state if it is newer, a
// delta if it continues the state. resync asks for a full state; changes are the starts and
// stops it shows (D-78). Callers hold r.mu.
func (r *Registry) applyState(a *agent, s protocol.State, collected time.Time) (applied, resync bool, changes []change) {
	old := a.objects
	switch s.Mode {
	case protocol.StateFull:
		if a.collected.IsZero() || collected.After(a.collected) {
			protocol.SortObjects(s.Objects)
			a.epoch, a.seq, a.collected, a.objects = s.Epoch, s.Seq, collected, s.Objects
			a.told = collected
			applied = true
		}
	case protocol.StateDelta:
		if s.Epoch != a.epoch || s.BaseSeq != a.seq {
			resync = true
			break
		}
		next, err := protocol.Apply(a.objects, s.Upsert, s.Delete)
		if err != nil {
			resync = true // beyond the limits: the agent sends everything and is refused there
			break
		}
		a.seq, a.objects = s.Seq, next
		if collected.After(a.collected) {
			a.collected = collected
		}
		a.told = a.collected
		applied = true
	}
	if applied {
		a.dirty = true
		changes = changesOf(old, a.objects, collected)
		if len(changes) > 0 {
			a.stacks.soon(r.o.Now())
		}
	}
	return applied, resync, changes
}

// freshNotify is how much newer the time of the data must be than the one open pages last
// heard of (a delivery, or this event) for them to hear that it is fresh again: often enough that an open page does not show old data for long, rarely
// enough that a quiet host does not reload the pages at each poll.
const freshNotify = 2 * time.Minute

// stillTrue takes the time at which the agent last found its state unchanged as the time of
// the data, if it is the state the server has and the time is later and not in the future.
// It reports whether open pages should hear of it. The state is not written again: after a
// restart the time of the last delivery shows until the next read. Callers hold r.mu.
func (r *Registry) stillTrue(a *agent, epoch string, seq uint64, read time.Time) bool {
	now := r.o.Now()
	if epoch != a.epoch || seq != a.seq || a.objects == nil || !read.After(a.collected) || read.After(now.Add(protocol.MaxClockSkew)) {
		return false
	}
	a.collected = read
	// Measured from what the pages last heard of, not from the last read: the agent reads
	// every 30 seconds, so the step between two reads never reaches freshNotify.
	if read.Sub(a.told) < freshNotify {
		return false
	}
	a.told = read
	return true
}

func (r *Registry) freshened(name string) {
	if r.o.OnFresh != nil {
		r.o.OnFresh(name)
	}
}

type snapshot struct {
	Epoch     string
	Seq       uint64
	Collected time.Time
	Objects   *protocol.StateObjects
}

// flushSnapshots writes the states delivered since the last call.
func (r *Registry) flushSnapshots(ctx context.Context) {
	now := r.o.Now()
	var names []string
	var snaps []snapshot
	take := func(a *agent) {
		if a.dirty && a.objects != nil {
			a.dirty = false
			names = append(names, a.name)
			snaps = append(snaps, snapshot{Epoch: a.epoch, Seq: a.seq, Collected: a.collected, Objects: a.objects})
		}
	}
	r.mu.Lock()
	for _, a := range r.byName {
		take(a)
	}
	if r.local != nil {
		take(r.local)
	}
	r.mu.Unlock()
	for i := range names {
		r.storeSnapshot(ctx, names[i], snaps[i], now)
	}
}

func (r *Registry) storeSnapshot(ctx context.Context, name string, s snapshot, now time.Time) {
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	_ = json.NewEncoder(zw).Encode(s.Objects)
	_ = zw.Close()
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO host_snapshots (agent, epoch, seq, collected, received, snapshot) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (agent) DO UPDATE SET epoch = excluded.epoch, seq = excluded.seq, collected = excluded.collected,
			received = excluded.received, snapshot = excluded.snapshot`,
			name, s.Epoch, int64(s.Seq), store.Time(s.Collected), store.Time(now), b.Bytes()) // #nosec G115 -- seq counts deliveries
		return err
	}); err != nil {
		r.mu.Lock()
		if a := r.host(name); a != nil {
			a.dirty = true // try again with the next flush
		}
		r.mu.Unlock()
		r.writeFailed(ctx, "cannot store the state of an agent; check the data directory", "agent", name, "err", err)
	}
}

func (r *Registry) loadSnapshots(ctx context.Context) error {
	rows, err := r.o.DB.Read().QueryContext(ctx, `SELECT agent, epoch, seq, collected, snapshot FROM host_snapshots`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name, epoch, collected string
		var seq int64
		var blob []byte
		if err := rows.Scan(&name, &epoch, &seq, &collected, &blob); err != nil {
			return err
		}
		a := r.host(name)
		if a == nil {
			continue
		}
		zr, err := gzip.NewReader(bytes.NewReader(blob))
		if err != nil {
			continue
		}
		var objs protocol.StateObjects
		err = json.NewDecoder(io.LimitReader(zr, protocol.MaxStatePayload)).Decode(&objs)
		_ = zr.Close()
		if err != nil {
			continue
		}
		a.epoch, a.seq, a.collected, a.objects = epoch, uint64(seq), parseTime(collected), &objs // #nosec G115 -- written from a uint64
	}
	return rows.Err()
}

// State returns the last state of an agent or of the server's own host with the time it
// was collected; nil if none arrived yet. The objects are shared: callers must not change
// them.
func (r *Registry) State(name string) (*protocol.StateObjects, time.Time, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.host(name)
	if a == nil {
		return nil, time.Time{}, ErrNotFound
	}
	return a.objects, a.collected, nil
}
