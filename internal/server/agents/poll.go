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
)

type waiter struct {
	ch chan signal
}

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

// ServePoll is POST /agent/v1/poll (architecture 5.7): it answers at once if the server
// wants a full state, otherwise after the poll timeout. One open poll per agent: a new one
// answers the old one. A revocation answers the open poll at once with 401.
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
	wtr := &waiter{ch: make(chan signal, 1)}
	r.mu.Lock()
	statusChanged := a.version != p.Version || a.platform != p.Platform || a.serverURL != p.ServerURL ||
		!a.dockerKnown || a.dockerOK != p.DockerOK
	a.version, a.platform, a.serverURL, a.dockerOK, a.dockerKnown = p.Version, p.Platform, p.ServerURL, p.DockerOK, true
	resync := p.State.Epoch != a.epoch || p.State.Seq != a.seq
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
	}
	answer := protocol.PollOK{PollTimeoutSeconds: int(r.o.PollTimeout.Seconds())}
	if resync {
		answer.ResyncState = true
		r.reply(w, in, http.StatusOK, protocol.TypePollOK, answer)
		return
	}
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
		r.log.Error("cannot store the status of an agent; check the data directory", "agent", name, "err", err)
	}
}

// ServeState is POST /agent/v1/state (architecture 5.10): a full state at agent start and
// on request, changes otherwise. Everything is stored under the agent that signed it; a
// replayed old delivery changes nothing (M-PROTO-13).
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
	applied, resync := false, false
	switch s.Mode {
	case protocol.StateFull:
		if a.collected.IsZero() || collected.After(a.collected) {
			a.epoch, a.seq, a.collected = s.Epoch, s.Seq, collected
			a.host = s.Objects.Host
			applied = true
		}
	case protocol.StateDelta:
		if s.Epoch != a.epoch || s.BaseSeq != a.seq {
			resync = true
			break
		}
		a.seq = s.Seq
		if collected.After(a.collected) {
			a.collected = collected
		}
		if s.Upsert.Host != nil {
			a.host = s.Upsert.Host
		}
		applied = true
	}
	snap := snapshot{Epoch: a.epoch, Seq: a.seq, Collected: a.collected, Objects: protocol.StateObjects{Host: a.host}}
	name := a.name
	r.mu.Unlock()
	if applied {
		r.storeSnapshot(req.Context(), name, snap, now)
		r.changed(name)
	}
	r.reply(w, in, http.StatusOK, protocol.TypeStateOK, protocol.StateOK{Resync: resync})
}

type snapshot struct {
	Epoch     string
	Seq       uint64
	Collected time.Time
	Objects   protocol.StateObjects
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
		r.log.Error("cannot store the state of an agent; check the data directory", "agent", name, "err", err)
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
		a, ok := r.byName[name]
		if !ok {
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
		a.epoch, a.seq, a.collected, a.host = epoch, uint64(seq), parseTime(collected), objs.Host // #nosec G115 -- written from a uint64
	}
	return rows.Err()
}
