// Package metricsdb keeps the metrics on the server (prompt 6.22, architecture 5.11 and 6.4,
// D-174): one table per day for the hosts and one for the containers, a row per series and
// time, the values as columns. Old days go as a whole table, so that cleaning stays quick and
// the file does not grow. A value that is there already is passed over, so that a delivery
// sent again, or the current round that comes once more with the buffer, changes nothing.
package metricsdb

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/store"
)

// Options configure a Store.
type Options struct {
	DB *store.DB
	// RetentionDays is ROSDOCK_CORE_METRICS_RETENTION_DAYS; 0 means 7.
	RetentionDays int
	Log           *slog.Logger
	Now           func() time.Time
}

// Store writes and cleans the metrics.
type Store struct {
	o   Options
	log *slog.Logger

	// clean holds off writes while old days and series go: a write holds it for reading.
	clean sync.RWMutex

	mu     sync.Mutex
	series map[seriesKey]seriesRow // the series written to since the start
}

type seriesKey struct{ agent, container string }

type seriesRow struct {
	id   int64
	seen int // YYYYMMDD
}

// New returns a store over the database.
func New(o Options) *Store {
	if o.RetentionDays <= 0 {
		o.RetentionDays = 7
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &Store{o: o, log: o.Log.With(logx.KeyArea, "metrics"), series: map[seriesKey]seriesRow{}}
}

// Retention is how long values are kept.
func (s *Store) Retention() time.Duration {
	return time.Duration(s.o.RetentionDays) * 24 * time.Hour
}

// day is the UTC day of a Unix time as YYYYMMDD, which also names its tables.
func day(t int64) int {
	d, _ := strconv.Atoi(time.Unix(t, 0).UTC().Format("20060102"))
	return d
}

// dayTable is the name of a daily table, with its day.
var dayTable = regexp.MustCompile(`^metrics_(?:host|container)_([0-9]{8})$`)

func hostTable(d int) string      { return fmt.Sprintf("metrics_host_%08d", d) }
func containerTable(d int) string { return fmt.Sprintf("metrics_container_%08d", d) }

const hostColumns = `series INTEGER NOT NULL, t INTEGER NOT NULL,
	cpus INTEGER NOT NULL, memory_bytes INTEGER NOT NULL,
	containers_cpu_milli INTEGER NOT NULL, containers_memory_bytes INTEGER NOT NULL,
	net_rx_bytes INTEGER NOT NULL, net_tx_bytes INTEGER NOT NULL,
	disk_read_bytes INTEGER NOT NULL, disk_write_bytes INTEGER NOT NULL, measured INTEGER NOT NULL,
	docker_images INTEGER, docker_containers INTEGER, docker_volumes INTEGER, docker_build_cache INTEGER,
	agent_cpu_milli INTEGER NOT NULL, agent_memory_bytes INTEGER NOT NULL,
	round_millis INTEGER NOT NULL, buffer_bytes INTEGER NOT NULL,
	PRIMARY KEY (series, t)`

const containerColumns = `series INTEGER NOT NULL, t INTEGER NOT NULL, readings INTEGER NOT NULL,
	cpu_milli_avg INTEGER NOT NULL, cpu_milli_max INTEGER NOT NULL,
	memory_bytes_avg INTEGER NOT NULL, memory_bytes_max INTEGER NOT NULL, memory_limit INTEGER NOT NULL,
	net_rx_bytes_avg INTEGER NOT NULL, net_rx_bytes_max INTEGER NOT NULL,
	net_tx_bytes_avg INTEGER NOT NULL, net_tx_bytes_max INTEGER NOT NULL,
	read_bytes_avg INTEGER NOT NULL, read_bytes_max INTEGER NOT NULL,
	write_bytes_avg INTEGER NOT NULL, write_bytes_max INTEGER NOT NULL, pids INTEGER NOT NULL,
	PRIMARY KEY (series, t)`

// Added counts what a delivery brought.
type Added struct {
	Hosts, Containers int // values within the retention, new or already there
	Outside           int // values before the retention or from the future, passed over
}

// Add stores the records of an agent. Values outside the retention or from more than the
// allowed clock skew in the future are passed over (D-126): they count in Outside, and the
// rest is stored, so that one old record never holds back the others.
func (s *Store) Add(ctx context.Context, agent string, recs []protocol.MetricsRecord) (Added, error) {
	now := s.o.Now()
	from, to := now.Add(-s.Retention()).Unix(), now.Add(protocol.MaxClockSkew).Unix()
	in := func(t int64) bool { return t >= from && t <= to }

	type hostRow struct {
		key seriesKey
		h   *protocol.HostSample
	}
	type containerRow struct {
		key seriesKey
		w   *protocol.ContainerWindow
	}
	var hosts []hostRow
	var windows []containerRow
	var n Added
	for i := range recs {
		if h := recs[i].Host; h != nil {
			if in(h.Time) {
				hosts = append(hosts, hostRow{seriesKey{agent, ""}, h})
			} else {
				n.Outside++
			}
		}
		for j := range recs[i].Containers {
			w := &recs[i].Containers[j]
			if in(w.Start) {
				windows = append(windows, containerRow{seriesKey{agent, w.Name}, w})
			} else {
				n.Outside++
			}
		}
	}
	n.Hosts, n.Containers = len(hosts), len(windows)
	if len(hosts) == 0 && len(windows) == 0 {
		return n, nil
	}

	s.clean.RLock()
	defer s.clean.RUnlock()
	got := map[seriesKey]seriesRow{}
	err := s.o.DB.Write(ctx, func(tx *sql.Tx) error {
		clear(got)
		ids := func(key seriesKey, t int64) (int64, error) {
			return s.seriesID(tx, key, day(t), got)
		}
		stmts := map[string]*sql.Stmt{}
		defer func() {
			for _, st := range stmts {
				_ = st.Close()
			}
		}()
		prepare := func(table, columns string, values int) (*sql.Stmt, error) {
			if st, ok := stmts[table]; ok {
				return st, nil
			}
			// #nosec G202 -- table is hostTable or containerTable: a fixed prefix and eight digits
			if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS ` + table + ` (` + columns + `) WITHOUT ROWID`); err != nil {
				return nil, err
			}
			st, err := tx.Prepare(`INSERT OR IGNORE INTO ` + table + ` VALUES (` + strings.TrimSuffix(strings.Repeat("?,", values), ",") + `)`) // #nosec G202 -- as above
			if err != nil {
				return nil, err
			}
			stmts[table] = st
			return st, nil
		}
		for _, r := range hosts {
			id, err := ids(r.key, r.h.Time)
			if err != nil {
				return err
			}
			st, err := prepare(hostTable(day(r.h.Time)), hostColumns, 19)
			if err != nil {
				return err
			}
			h := r.h
			var img, ctr, vol, bc any
			if d := h.Docker; d != nil {
				img, ctr, vol, bc = d.Images, d.Containers, d.Volumes, d.BuildCache
			}
			if _, err := st.Exec(id, h.Time, h.CPUs, h.MemoryBytes, h.ContainersCPUMilli, h.ContainersMemoryBytes,
				h.NetRxBytes, h.NetTxBytes, h.DiskReadBytes, h.DiskWriteBytes, h.Measured, img, ctr, vol, bc,
				h.AgentCPUMilli, h.AgentMemoryBytes, h.RoundMillis, h.BufferBytes); err != nil {
				return err
			}
		}
		for _, r := range windows {
			id, err := ids(r.key, r.w.Start)
			if err != nil {
				return err
			}
			st, err := prepare(containerTable(day(r.w.Start)), containerColumns, 17)
			if err != nil {
				return err
			}
			w := r.w
			if _, err := st.Exec(id, w.Start, w.Readings, w.CPUMilli.Avg, w.CPUMilli.Max, w.MemoryBytes.Avg, w.MemoryBytes.Max,
				w.MemoryLimit, w.NetRxBytes.Avg, w.NetRxBytes.Max, w.NetTxBytes.Avg, w.NetTxBytes.Max,
				w.ReadBytes.Avg, w.ReadBytes.Max, w.WriteBytes.Avg, w.WriteBytes.Max, w.PIDs); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Added{}, err
	}
	// Known only once committed: a write rolled back leaves no series behind.
	s.mu.Lock()
	for k, v := range got {
		if old, ok := s.series[k]; !ok || old.seen < v.seen {
			s.series[k] = v
		}
	}
	s.mu.Unlock()
	return n, nil
}

// seriesID returns the series of key in tx, made if needed, and marks it seen on day d.
func (s *Store) seriesID(tx *sql.Tx, key seriesKey, d int, got map[seriesKey]seriesRow) (int64, error) {
	r, ok := got[key]
	if !ok {
		s.mu.Lock()
		r, ok = s.series[key]
		s.mu.Unlock()
	}
	switch {
	case ok && r.seen >= d:
	case ok:
		if _, err := tx.Exec(`UPDATE series SET seen = max(seen, ?) WHERE id = ?`, d, r.id); err != nil {
			return 0, err
		}
		r.seen = d
	default:
		if _, err := tx.Exec(`INSERT INTO series (agent, container, seen) VALUES (?, ?, ?)
			ON CONFLICT (agent, container) DO UPDATE SET seen = max(seen, excluded.seen)`, key.agent, key.container, d); err != nil {
			return 0, err
		}
		if err := tx.QueryRow(`SELECT id, seen FROM series WHERE agent = ? AND container = ?`, key.agent, key.container).Scan(&r.id, &r.seen); err != nil {
			return 0, err
		}
	}
	got[key] = r
	return r.id, nil
}

// Clean drops the tables of the days past the retention and the series without values in
// them. Writes wait meanwhile; dropping a table is quick, whatever it holds.
func (s *Store) Clean(ctx context.Context) error {
	cutoff := day(s.o.Now().Add(-s.Retention()).Unix())
	rows, err := s.o.DB.Read().QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type = 'table' AND (name LIKE 'metrics_host_%' OR name LIKE 'metrics_container_%')`)
	if err != nil {
		return err
	}
	var old []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			return err
		}
		// LIKE takes _ for any character: only a name of exactly this form is a day.
		if m := dayTable.FindStringSubmatch(name); m != nil {
			if d, _ := strconv.Atoi(m[1]); d < cutoff {
				old = append(old, name)
			}
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	s.clean.Lock()
	defer s.clean.Unlock()
	err = s.o.DB.Write(ctx, func(tx *sql.Tx) error {
		for _, name := range old {
			// #nosec G202 -- a name from sqlite_schema that matched dayTable
			if _, err := tx.Exec(`DROP TABLE IF EXISTS ` + name); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`DELETE FROM series WHERE seen < ?`, cutoff)
		return err
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	for k, r := range s.series {
		if r.seen < cutoff {
			delete(s.series, k)
		}
	}
	s.mu.Unlock()
	if len(old) > 0 {
		s.log.Debug("old days of the metrics removed", "tables", len(old))
	}
	return nil
}

// Run cleans at the start and then every hour, so that a day goes soon after it is past,
// until ctx ends.
func (s *Store) Run(ctx context.Context) {
	for {
		if err := s.Clean(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("cannot remove old metrics; check the data directory", "err", err)
		}
		t := time.NewTimer(time.Hour)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}
