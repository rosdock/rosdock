// Package metricsdb keeps the metrics on the server (prompt 6.22, architecture 5.11 and 6.4,
// D-174): one table per day for the hosts, one for the containers and one for the states of
// the containers of each host, a row per series and time, the values as columns. Old days go as a whole table, so that cleaning stays quick and
// the file does not grow. A value that is there already is passed over, so that a delivery
// sent again, or the current round that comes once more with the buffer, changes nothing.
package metricsdb

import (
	"context"
	"database/sql"
	"errors"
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
	// HostStepSeconds is the grid of the host values; 0 means protocol.MinMetricsInterval.
	// Tests that measure faster set 1.
	HostStepSeconds int
	// IntervalSeconds is ROSDOCK_CORE_METRICS_INTERVAL_SECONDS, how often the hosts measure;
	// 0 means 60. The host list takes a value older than three of them, and at least 15
	// minutes, as no value now.
	IntervalSeconds int
	// OnAdd is called after values of an agent within the retention were stored, so that its
	// thresholds are checked (D-174, step 6a); nil for none. It must not block.
	OnAdd func(agent string)
}

// Store writes and cleans the metrics.
type Store struct {
	o   Options
	log *slog.Logger

	// clean holds off writes while old days and series go: a write holds it for reading.
	clean sync.RWMutex

	mu     sync.Mutex
	series map[seriesKey]seriesRow // the series written to since the start
	counts map[string]int          // container series per agent, as committed; filled at first use

	usage usage // what the containers of each host used in the last 24 hours (step 5b)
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
	if o.HostStepSeconds <= 0 {
		o.HostStepSeconds = protocol.MinMetricsInterval
	}
	if o.IntervalSeconds <= 0 {
		o.IntervalSeconds = 60
	}
	return &Store{o: o, log: o.Log.With(logx.KeyArea, "metrics"), series: map[seriesKey]seriesRow{}, counts: map[string]int{},
		usage: usage{hosts: map[string]*usageHost{}}}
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
var dayTable = regexp.MustCompile(`^metrics_(?:host|container|states)_([0-9]{8})$`)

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
	// Refused are values of containers past the series an agent may have (MaxSeries).
	Refused int
}

// MaxSeries bounds the container series of one agent within the retention: as many names as
// a state may hold; its host has one besides. A taken over agent cannot fill the disk of the
// server with names of its own making (review M1 2a, 1).
const MaxSeries = protocol.MaxContainers

// writeRows bounds the rows of one transaction, so that a large delivery does not hold up
// the writer goroutine, which every other write of the server waits for.
const writeRows = 5000

type hostRow struct {
	t int64 // on the grid of HostStep
	h *protocol.HostSample
}

type containerRow struct {
	name string
	w    *protocol.ContainerWindow
}

// Add stores the records of an agent. Values outside the retention or from more than the
// allowed clock skew in the future are passed over (D-126): they count in Outside, and the
// rest is stored, so that one old record never holds back the others. Host values lie on a
// grid of MinMetricsInterval seconds, the shortest interval: one per step, however often an
// agent sends. The rows go in parts of at most writeRows; a value written twice changes
// nothing, so a part that fails is sent again by the agent.
func (s *Store) Add(ctx context.Context, agent string, recs []protocol.MetricsRecord) (Added, error) {
	now := s.o.Now()
	from, to := now.Add(-s.Retention()).Unix(), now.Add(protocol.MaxClockSkew).Unix()
	in := func(t int64) bool { return t >= from && t <= to }
	step := int64(s.o.HostStepSeconds)

	var hosts []hostRow
	var windows []containerRow
	var n Added
	for i := range recs {
		if h := recs[i].Host; h != nil {
			if in(h.Time) {
				hosts = append(hosts, hostRow{h.Time - h.Time%step, h})
			} else {
				n.Outside++
			}
		}
		for j := range recs[i].Containers {
			w := &recs[i].Containers[j]
			if in(w.Start) {
				windows = append(windows, containerRow{w.Name, w})
			} else {
				n.Outside++
			}
		}
	}
	n.Hosts, n.Containers = len(hosts), len(windows)
	for len(hosts) > 0 || len(windows) > 0 {
		hn := min(len(hosts), writeRows)
		wn := min(len(windows), writeRows-hn)
		refused, err := s.write(ctx, agent, hosts[:hn], windows[:wn])
		if err != nil {
			return Added{}, err
		}
		n.Refused += refused
		hosts, windows = hosts[hn:], windows[wn:]
	}
	n.Containers -= n.Refused
	if s.o.OnAdd != nil && n.Hosts+n.Containers > 0 {
		s.o.OnAdd(agent)
	}
	return n, nil
}

// write stores one part of a delivery in one transaction.
func (s *Store) write(ctx context.Context, agent string, hosts []hostRow, windows []containerRow) (int, error) {
	s.clean.RLock()
	defer s.clean.RUnlock()
	// Before the summary of the host list was read from the database, a write of host values
	// holds it off (after clean, as ensureUsage), so that the values are either in what it reads
	// or added after; once it was read, writes go on side by side.
	s.usage.mu.Lock()
	loaded := s.usage.loaded
	s.usage.mu.Unlock()
	if !loaded && len(hosts) > 0 {
		s.usage.load.Lock()
		s.usage.mu.Lock()
		loaded = s.usage.loaded // it may have been read while this write waited
		s.usage.mu.Unlock()
		if loaded {
			// Read meanwhile: on side by side, so that the writes that waited still share
			// a commit; loaded never turns false again.
			s.usage.load.Unlock()
		} else {
			defer s.usage.load.Unlock()
		}
	}
	var tx seriesTx
	refused := 0
	var fresh []hostRow // host values new in the database, for the summary of the host list
	err := s.o.DB.Write(ctx, func(sqlTx *sql.Tx) error {
		tx = seriesTx{Tx: sqlTx, got: map[seriesKey]seriesRow{}}
		refused = 0
		fresh = fresh[:0]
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
			if _, err := sqlTx.Exec(`CREATE TABLE IF NOT EXISTS ` + table + ` (` + columns + `) WITHOUT ROWID`); err != nil {
				return nil, err
			}
			st, err := sqlTx.Prepare(`INSERT OR IGNORE INTO ` + table + ` VALUES (` + strings.TrimSuffix(strings.Repeat("?,", values), ",") + `)`) // #nosec G202 -- as above
			if err != nil {
				return nil, err
			}
			stmts[table] = st
			return st, nil
		}
		for _, r := range hosts {
			id, ok, err := s.seriesID(&tx, seriesKey{agent, ""}, day(r.t))
			if err != nil {
				return err
			}
			if !ok {
				continue // not reached: MaxSeries counts only containers
			}
			st, err := prepare(hostTable(day(r.t)), hostColumns, 19)
			if err != nil {
				return err
			}
			h := r.h
			var img, ctr, vol, bc any
			if d := h.Docker; d != nil {
				img, ctr, vol, bc = d.Images, d.Containers, d.Volumes, d.BuildCache
			}
			res, err := st.Exec(id, r.t, h.CPUs, h.MemoryBytes, h.ContainersCPUMilli, h.ContainersMemoryBytes,
				h.NetRxBytes, h.NetTxBytes, h.DiskReadBytes, h.DiskWriteBytes, h.Measured, img, ctr, vol, bc,
				h.AgentCPUMilli, h.AgentMemoryBytes, h.RoundMillis, h.BufferBytes)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err // the agent sends the part again; the summary must not miss a value
			}
			if n == 1 {
				fresh = append(fresh, r) // a value there already is passed over by the insert
			}
		}
		for _, r := range windows {
			id, ok, err := s.seriesID(&tx, seriesKey{agent, r.name}, day(r.w.Start))
			if err != nil {
				return err
			}
			if !ok {
				refused++
				continue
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
		return 0, err
	}
	s.remember(&tx)
	if loaded && len(fresh) > 0 { // else ensureUsage reads them from the database
		s.usage.mu.Lock()
		s.usage.add(agent, s.o.Now().Unix(), usageOf(fresh))
		s.usage.mu.Unlock()
	}
	return refused, nil
}

// remember takes the series of a committed transaction into the caches. Known only once
// committed: a write rolled back leaves no series behind.
func (s *Store) remember(tx *seriesTx) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range tx.got {
		if old, ok := s.series[k]; !ok || old.seen < v.seen {
			s.series[k] = v
		}
	}
	for a, c := range tx.made {
		if _, ok := s.counts[a]; ok {
			s.counts[a] += c
		}
	}
}

// seriesTx is a transaction with the series it touched.
type seriesTx struct {
	*sql.Tx
	got  map[seriesKey]seriesRow
	made map[string]int // series made per agent
}

// seriesID returns the series of key in tx and marks it seen on day d. A new one is made
// while the agent has fewer than MaxSeries; ok is false past that.
func (s *Store) seriesID(tx *seriesTx, key seriesKey, d int) (id int64, ok bool, err error) {
	r, ok := tx.got[key]
	if !ok {
		s.mu.Lock()
		r, ok = s.series[key]
		s.mu.Unlock()
	}
	if !ok {
		// Not known since the start: it may be in the table all the same.
		switch err := tx.QueryRow(`SELECT id, seen FROM series WHERE agent = ? AND container = ?`, key.agent, key.container).Scan(&r.id, &r.seen); {
		case err == nil:
			ok = true
		case !errors.Is(err, sql.ErrNoRows):
			return 0, false, err
		}
	}
	switch {
	case ok && r.seen >= d:
	case ok:
		if _, err := tx.Exec(`UPDATE series SET seen = max(seen, ?) WHERE id = ?`, d, r.id); err != nil {
			return 0, false, err
		}
		r.seen = d
	default:
		if key.container != "" {
			have, err := s.count(tx, key.agent)
			if err != nil {
				return 0, false, err
			}
			if have+tx.made[key.agent] >= MaxSeries {
				return 0, false, nil
			}
		}
		if err := tx.QueryRow(`INSERT INTO series (agent, container, seen) VALUES (?, ?, ?) RETURNING id`,
			key.agent, key.container, d).Scan(&r.id); err != nil {
			return 0, false, err
		}
		r.seen = d
		if key.container != "" {
			if tx.made == nil {
				tx.made = map[string]int{}
			}
			tx.made[key.agent]++
		}
	}
	tx.got[key] = r
	return r.id, true, nil
}

// count returns the container series of an agent as committed, from the table at its first
// use.
func (s *Store) count(tx *seriesTx, agent string) (int, error) {
	s.mu.Lock()
	c, ok := s.counts[agent]
	s.mu.Unlock()
	if ok {
		return c, nil
	}
	if err := tx.QueryRow(`SELECT count(*) FROM series WHERE agent = ? AND container != ''`, agent).Scan(&c); err != nil {
		return 0, err
	}
	s.mu.Lock()
	if _, ok := s.counts[agent]; !ok {
		s.counts[agent] = c
	}
	c = s.counts[agent]
	s.mu.Unlock()
	return c, nil
}

// Clean drops the tables of the days past the retention and the series without values in
// them. Writes wait meanwhile. Dropping a table costs time with its pages, but far less than
// deleting its rows, and the file does not grow (6.22).
func (s *Store) Clean(ctx context.Context) error {
	cutoff := day(s.o.Now().Add(-s.Retention()).Unix())
	rows, err := s.o.DB.Read().QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type = 'table' AND (name LIKE 'metrics_host_%' OR name LIKE 'metrics_container_%' OR name LIKE 'metrics_states_%')`)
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
	clear(s.counts) // read again at their next use
	s.mu.Unlock()
	if len(old) > 0 {
		s.log.Debug("old days of the metrics removed", "tables", len(old))
	}
	return nil
}

// warmRetry is how long a failed read of the summary of the host list waits before the next,
// doubled after each failure up to warmRetryMax, so that a lasting fault does not fill the log.
const (
	warmRetry    = 30 * time.Second
	warmRetryMax = 10 * time.Minute
)

// Run cleans at the start and then every hour, so that a day goes soon after it is past,
// until ctx ends. After the first cleaning it reads the summary of the host list beside it:
// until then, deliveries with host values wait for each other (write), just when every agent
// sends what it buffered after a restart of the server. Not before: a cleaning that waits for
// the long read would hold off every other use of the metrics (clean).
func (s *Store) Run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	for first := true; ; first = false {
		if err := s.Clean(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("cannot remove old metrics; check the data directory", "err", err)
		}
		if first {
			wg.Go(func() { s.warm(ctx) })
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

// warm reads the summary of the host list, again after a failure, until it was read or ctx
// ends.
func (s *Store) warm(ctx context.Context) {
	for wait := warmRetry; ; wait = min(2*wait, warmRetryMax) {
		err := s.ensureUsage(ctx)
		if err == nil || ctx.Err() != nil {
			return
		}
		s.log.Warn("cannot read what the containers of the hosts use; trying again", "err", err, "in", wait)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}
