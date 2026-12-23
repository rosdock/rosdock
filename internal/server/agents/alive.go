package agents

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/rosdock/rosdock/internal/server/store"
)

// The time the server itself was down is unknown for every host (D-126 (5)): after a
// restart the agents count as in contact since the start (6.23), so without this the
// history would show the time between as known. The server stamps the time it runs at
// every aliveEvery and when it stops; at its start the time from the last stamp to the
// start is a gap of every host. After a crash the gap begins up to aliveEvery too early.

const (
	kvAlive    = "server.alive"
	aliveEvery = 30 * time.Second
)

// stampAlive records that the server runs at now.
func (r *Registry) stampAlive(ctx context.Context, now time.Time) {
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO kv (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
			kvAlive, store.Time(now))
		return err
	}); err != nil && ctx.Err() == nil {
		r.writeFailed(ctx, "cannot record that the server runs; check the data directory", "err", err)
	}
}

// recordDowntime enters the time from the last stamp to the start of this server as a gap
// of every host, then stamps the start.
func (r *Registry) recordDowntime(ctx context.Context) {
	var last string
	err := r.o.DB.Read().QueryRowContext(ctx, `SELECT value FROM kv WHERE key = ?`, kvAlive).Scan(&last)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// The first start: there was no time before.
	case ctx.Err() != nil:
		// Stopped right after the start: the old stamp stays (Close does not stamp), so the
		// next start marks the downtime from it.
		return
	case err != nil:
		r.log.Warn("cannot read when the server last ran; its downtime is not marked as unknown", "err", err)
	default:
		r.markDowntime(ctx, parseTime(last))
	}
	r.stampAlive(ctx, r.start)
	r.downtimeRecorded.Store(true)
}

func (r *Registry) markDowntime(ctx context.Context, from time.Time) {
	if from.IsZero() || !from.Before(r.start) {
		// Unreadable, or the clock went back: nothing known to mark.
		return
	}
	if oldest := r.start.Add(-r.retention()); from.Before(oldest) {
		// Down longer than the history is kept, or the stamp came from a clock that was
		// wrong (a server that started before its time was set): the gap would hide the whole
		// history, so it begins at the oldest time kept.
		r.log.Warn("the server was down longer than the history is kept, or its clock was wrong; the history shows it as unknown from its oldest time on",
			"last_running", from, "started", r.start)
		from = oldest
	}
	r.mu.Lock()
	var names []string
	for _, a := range r.byName {
		// An agent never enrolled or revoked has no history; one already unreachable has
		// an open gap that covers the downtime.
		if a.key == nil || !a.revoked.IsZero() || a.reach == Unreachable {
			continue
		}
		names = append(names, a.name)
	}
	if r.local != nil {
		names = append(names, r.local.name)
	}
	r.mu.Unlock()
	if len(names) == 0 {
		return
	}
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		for _, n := range names {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO host_gaps (agent, start, end) VALUES (?, ?, ?)`,
				n, store.Time(from), store.Time(r.start)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		if ctx.Err() == nil {
			r.writeFailed(ctx, "cannot mark the downtime of the server as unknown; check the data directory", "err", err)
		}
		return
	}
	r.log.Info("the time the server was down is unknown in the history of the hosts", "from", from, "to", r.start, "hosts", len(names))
}
