package agents

import (
	"context"
	"database/sql"
	"slices"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/store"
)

// The history of starts and stops (D-78): derived from StartedAt and FinishedAt of the
// delivered state, which Docker sets to the exact times; a container that disappears is
// gone at the time of the state. Times a host was not reachable are unknown (host_gaps).

// Kinds of history entries.
const (
	HistoryStart = "start"
	HistoryStop  = "stop"
	HistoryGone  = "gone"
	// The changes of health (D-174), at the time of the state that shows them: Docker gives
	// no time of its own for them in the state.
	HistoryUnhealthy = "unhealthy"
	HistoryHealthy   = "healthy"
)

// maxChangesPerState bounds what one delivery adds to the history.
const maxChangesPerState = 2000

// change is a start, stop or removal of a container.
type change struct {
	id, name, kind string
	time           time.Time
	exitCode       *int
}

func dockerTime(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	return t.UTC(), err == nil
}

// changesOf compares the containers of two states: a new StartedAt is a start, a new
// FinishedAt a stop, a container that is no longer there is gone at collected, and a change
// of health of a running container is unhealthy or healthy at collected. Without an
// old state every known time counts; repeated entries are ignored when they are stored.
func changesOf(old, cur *protocol.StateObjects, collected time.Time) []change {
	prev := map[string]*protocol.Container{}
	if old != nil {
		for i := range old.Containers {
			prev[old.Containers[i].ID] = &old.Containers[i]
		}
	}
	var out []change
	if cur != nil {
		for i := range cur.Containers {
			c := &cur.Containers[i]
			p := prev[c.ID]
			delete(prev, c.ID)
			if t, ok := dockerTime(c.StartedAt); ok && (p == nil || p.StartedAt != c.StartedAt) {
				out = append(out, change{id: c.ID, name: c.Name, kind: HistoryStart, time: t})
			}
			if t, ok := dockerTime(c.FinishedAt); ok && (p == nil || p.FinishedAt != c.FinishedAt) {
				ch := change{id: c.ID, name: c.Name, kind: HistoryStop, time: t}
				if c.State != "running" && c.State != "restarting" && c.State != "paused" {
					code := c.ExitCode // the exit code belongs to the last stop only while it is not running again
					ch.exitCode = &code
				}
				out = append(out, ch)
			}
			// A running container became unhealthy, or healthy again without a new start
			// (a new start begins a new history of its health, so one unhealthy again after
			// it is marked anew). Without an old state an unhealthy one counts: after a
			// restart of the server it is marked once more.
			// An older agent sends the unhealthy Docker writes on pausing: not a change of health.
			was := p != nil && p.State == "running" && p.Health == "unhealthy"
			switch {
			case c.State == "running" && c.Health == "unhealthy" && (!was || c.StartedAt != p.StartedAt):
				out = append(out, change{id: c.ID, name: c.Name, kind: HistoryUnhealthy, time: collected})
			case was && c.State == "running" && c.Health != "unhealthy" && c.StartedAt == p.StartedAt:
				out = append(out, change{id: c.ID, name: c.Name, kind: HistoryHealthy, time: collected})
			}
		}
	}
	if old != nil {
		for _, p := range prev {
			out = append(out, change{id: p.ID, name: p.Name, kind: HistoryGone, time: collected})
		}
	}
	return out
}

// retention is how long the history is kept.
func (r *Registry) retention() time.Duration {
	days := r.o.HistoryRetentionDays
	if days <= 0 {
		days = 7
	}
	return time.Duration(days) * 24 * time.Hour
}

// recordHistory stores the changes of one delivery: only times inside the kept window and
// not ahead of the server's clock, at most maxChangesPerState.
func (r *Registry) recordHistory(ctx context.Context, agent string, changes []change) {
	if len(changes) == 0 {
		return
	}
	now := r.o.Now()
	from, to := now.Add(-r.retention()), now.Add(protocol.MaxClockSkew)
	kept := changes[:0:0]
	for _, c := range changes {
		if c.time.Before(from) || c.time.After(to) {
			continue
		}
		if len(kept) == maxChangesPerState {
			r.log.Warn("a delivery changed more containers than the history takes at once; the rest is left out", "agent", agent)
			break
		}
		kept = append(kept, c)
	}
	if len(kept) == 0 {
		return
	}
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		for _, c := range kept {
			var code any
			if c.exitCode != nil {
				code = *c.exitCode
			}
			if _, err := tx.Exec(`INSERT OR IGNORE INTO container_history (agent, container_id, name, kind, time, exit_code)
				VALUES (?, ?, ?, ?, ?, ?)`, agent, c.id, c.name, c.kind, store.Time(c.time), code); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		r.writeFailed(ctx, "cannot store the history of containers; check the data directory", "agent", agent, "err", err)
	}
}

// gapTx records the start or the end of a time in which a host was not reachable, with the
// transition of its reachability.
func gapTx(tx *sql.Tx, c transition, now time.Time) error {
	switch {
	case c.to == Unreachable:
		start := c.lastContact
		if start.IsZero() {
			start = now
		}
		_, err := tx.Exec(`INSERT OR IGNORE INTO host_gaps (agent, start, end) VALUES (?, ?, NULL)`, c.name, store.Time(start))
		return err
	case c.from == Unreachable:
		_, err := tx.Exec(`UPDATE host_gaps SET end = ? WHERE agent = ? AND end IS NULL`, store.Time(now), c.name)
		return err
	}
	return nil
}

// cleanHistory removes what is older than the kept window.
func (r *Registry) cleanHistory(ctx context.Context) {
	cutoff := store.Time(r.o.Now().Add(-r.retention()))
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM container_history WHERE time < ?`, cutoff); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM host_gaps WHERE end IS NOT NULL AND end < ?`, cutoff)
		return err
	}); err != nil {
		r.writeFailed(ctx, "cannot remove the old history of containers; check the data directory", "err", err)
	}
}

// HistoryEntry is a start, stop or removal of a container.
type HistoryEntry struct {
	Kind        string    `json:"kind"`
	Time        time.Time `json:"time"`
	ExitCode    *int      `json:"exit_code,omitempty"`
	ContainerID string    `json:"container_id"`
}

// Gap is a time in which the host was not reachable; To is zero while it still is not.
type Gap struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to,omitzero"`
}

// History is the history of one container name on a host over the kept window. With more
// entries than one answer holds, From moves to the oldest entry given (Truncated).
type History struct {
	From      time.Time      `json:"from"`
	To        time.Time      `json:"to"`
	Entries   []HistoryEntry `json:"entries"`
	Unknown   []Gap          `json:"unknown"`
	Truncated bool           `json:"truncated,omitzero"`
}

// maxHistoryEntries and maxGaps bound one answer.
const (
	maxHistoryEntries = 10_000
	maxGaps           = 1_000
)

// History returns the starts and stops of the containers named name on host over the kept
// window, oldest first, and the times the host was not reachable.
func (r *Registry) History(ctx context.Context, host, name string) (History, error) {
	r.mu.Lock()
	known := r.host(host) != nil
	r.mu.Unlock()
	if !known {
		return History{}, ErrNotFound
	}
	now := r.o.Now()
	h := History{From: now.Add(-r.retention()), To: now, Entries: []HistoryEntry{}, Unknown: []Gap{}}
	// The newest entries, if there are more than one answer holds; turned around below.
	rows, err := r.o.DB.Read().QueryContext(ctx, `SELECT kind, time, exit_code, container_id FROM container_history
		WHERE agent = ? AND name = ? AND time >= ? ORDER BY time DESC, kind ASC LIMIT ?`, host, name, store.Time(h.From), maxHistoryEntries+1)
	if err != nil {
		return History{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var e HistoryEntry
		var t string
		var code sql.NullInt64
		if err := rows.Scan(&e.Kind, &t, &code, &e.ContainerID); err != nil {
			return History{}, err
		}
		e.Time = parseTime(t)
		if code.Valid {
			c := int(code.Int64)
			e.ExitCode = &c
		}
		h.Entries = append(h.Entries, e)
	}
	if err := rows.Err(); err != nil {
		return History{}, err
	}
	if len(h.Entries) > maxHistoryEntries {
		h.Entries, h.Truncated = h.Entries[:maxHistoryEntries], true
		h.From = h.Entries[maxHistoryEntries-1].Time
	}
	slices.Reverse(h.Entries)
	gaps, err := r.o.DB.Read().QueryContext(ctx, `SELECT start, end FROM host_gaps WHERE agent = ? AND (end IS NULL OR end >= ?)
		ORDER BY start DESC LIMIT ?`, host, store.Time(h.From), maxGaps)
	if err != nil {
		return History{}, err
	}
	defer gaps.Close()
	for gaps.Next() {
		var start string
		var end sql.NullString
		if err := gaps.Scan(&start, &end); err != nil {
			return History{}, err
		}
		h.Unknown = append(h.Unknown, Gap{From: parseTime(start), To: parseTime(end.String)})
	}
	slices.Reverse(h.Unknown)
	return h, gaps.Err()
}
