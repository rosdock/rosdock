package metricsdb

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
)

// States counts the containers of a host in the seven states of D-174. Each container is
// in exactly one.
type States struct {
	Running    int `json:"running"`    // running, healthy or without a check (also while it starts)
	Unhealthy  int `json:"unhealthy"`  // running, its health check fails
	Restarting int `json:"restarting"` // Docker restarts it
	Paused     int `json:"paused"`
	Sleeping   int `json:"sleeping"` // not running, Sablier starts it on demand (D-70, D-123)
	Stopped    int `json:"stopped"`  // not running, exit code 0 (also created, never started)
	Failed     int `json:"failed"`   // not running, exit code not 0
}

// CountStates counts the containers of a state; sleeping says which names Sablier starts on
// demand, from the routes of the host.
func CountStates(o *protocol.StateObjects, sleeping func(name string) bool) States {
	var s States
	if o == nil {
		return s
	}
	for i := range o.Containers {
		c := &o.Containers[i]
		switch {
		case c.State == "running" && c.Health == "unhealthy":
			s.Unhealthy++
		case c.State == "running":
			s.Running++
		case c.State == "restarting":
			s.Restarting++
		case c.State == "paused":
			s.Paused++
		case sleeping != nil && sleeping(c.Name):
			s.Sleeping++
		case c.ExitCode == 0 && c.State != "dead":
			s.Stopped++
		default:
			s.Failed++
		}
	}
	return s
}

func statesTable(d int) string { return fmt.Sprintf("metrics_states_%08d", d) }

const statesColumns = `series INTEGER NOT NULL, t INTEGER NOT NULL,
	running INTEGER NOT NULL, unhealthy INTEGER NOT NULL, restarting INTEGER NOT NULL,
	paused INTEGER NOT NULL, sleeping INTEGER NOT NULL, stopped INTEGER NOT NULL, failed INTEGER NOT NULL,
	PRIMARY KEY (series, t)`

// AddStates stores the states of the containers of hosts at t, on the minute, under the
// series of each host. A host that is not there has no row: its time stays a gap. A minute
// stored already is passed over.
func (s *Store) AddStates(ctx context.Context, t time.Time, hosts map[string]States) error {
	if len(hosts) == 0 {
		return nil
	}
	at := t.Truncate(time.Minute).Unix()
	d := day(at)
	table := statesTable(d)
	s.clean.RLock()
	defer s.clean.RUnlock()
	var tx seriesTx
	err := s.o.DB.Write(ctx, func(sqlTx *sql.Tx) error {
		tx = seriesTx{Tx: sqlTx, got: map[seriesKey]seriesRow{}}
		// #nosec G202 -- table is statesTable: a fixed prefix and eight digits
		if _, err := sqlTx.Exec(`CREATE TABLE IF NOT EXISTS ` + table + ` (` + statesColumns + `) WITHOUT ROWID`); err != nil {
			return err
		}
		st, err := sqlTx.Prepare(`INSERT OR IGNORE INTO ` + table + ` VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`) // #nosec G202 -- as above
		if err != nil {
			return err
		}
		defer func() { _ = st.Close() }()
		for agent, n := range hosts {
			id, ok, err := s.seriesID(&tx, seriesKey{agent, ""}, d)
			if err != nil {
				return err
			}
			if !ok {
				continue // not reached: MaxSeries counts only containers
			}
			if _, err := st.Exec(id, at, n.Running, n.Unhealthy, n.Restarting, n.Paused, n.Sleeping, n.Stopped, n.Failed); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.remember(&tx)
	return nil
}
