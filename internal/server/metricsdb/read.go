package metricsdb

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// MaxPoints bounds the points of one series in an answer of the read API (D-174, step 5): a
// longer range is put together into steps, each with the mean and the maximum, so that an
// answer stays small whatever the interval of measuring.
const MaxPoints = 1500

// bucketSteps are the steps a range is put together in, the shortest first.
var bucketSteps = []int64{10, 30, 60, 120, 300, 600, 900, 1800, 3600, 7200, 10800, 21600, 43200, 86400}

// Bucket is the step for a range of span seconds: the shortest of bucketSteps that is at
// least least and gives at most MaxPoints. The steps start at multiples of the step, not at
// the start of the range, so a range touches up to two steps more than span/step: the bound
// leaves room for them.
func Bucket(span, least int64) int64 {
	const most = MaxPoints - 2
	for _, b := range bucketSteps {
		if b >= least && span/b <= most {
			return b
		}
	}
	return max(least, (span+most-1)/most)
}

// Pair is a value over the steps of an answer: the mean and the maximum of each step.
type Pair struct {
	Avg []int64 `json:"avg"`
	Max []int64 `json:"max"`
}

func (p *Pair) add(avg float64, mx int64) {
	p.Avg = append(p.Avg, int64(math.Round(avg)))
	p.Max = append(p.Max, mx)
}

// HostSeries are the values of a host over a range, one entry per step with values; a step
// without values is not there, so the times show the gaps.
type HostSeries struct {
	Step int64   `json:"step"` // seconds a point stands for
	T    []int64 `json:"t"`    // Unix seconds, the start of each step

	CPUs        []int64 `json:"cpus"`         // the most in the step; 0 when Docker did not tell
	MemoryBytes []int64 `json:"memory_bytes"` // MemTotal, the most in the step; 0 when unknown

	ContainersCPUMilli    Pair `json:"containers_cpu_milli"`
	ContainersMemoryBytes Pair `json:"containers_memory_bytes"`
	NetRxBytes            Pair `json:"net_rx_bytes"` // per second
	NetTxBytes            Pair `json:"net_tx_bytes"`
	DiskReadBytes         Pair `json:"disk_read_bytes"`
	DiskWriteBytes        Pair `json:"disk_write_bytes"`

	// The space Docker takes, the most in the step; null while it was unknown.
	DockerImages     []*int64 `json:"docker_images"`
	DockerContainers []*int64 `json:"docker_containers"`
	DockerVolumes    []*int64 `json:"docker_volumes"`
	DockerBuildCache []*int64 `json:"docker_build_cache"`

	AgentCPUMilli    Pair    `json:"agent_cpu_milli"`
	AgentMemoryBytes Pair    `json:"agent_memory_bytes"`
	RoundMillis      Pair    `json:"round_millis"`
	BufferBytes      []int64 `json:"buffer_bytes"` // the most in the step
}

// ContainerSeries are the values of a container over a range, as HostSeries.
type ContainerSeries struct {
	Step int64   `json:"step"`
	T    []int64 `json:"t"`

	CPUMilli    Pair    `json:"cpu_milli"`
	MemoryBytes Pair    `json:"memory_bytes"`
	MemoryLimit []int64 `json:"memory_limit"` // the most in the step; 0: no limit of its own
	NetRxBytes  Pair    `json:"net_rx_bytes"`
	NetTxBytes  Pair    `json:"net_tx_bytes"`
	ReadBytes   Pair    `json:"read_bytes"`
	WriteBytes  Pair    `json:"write_bytes"`
	PIDs        []int64 `json:"pids"`
}

// StateRun is a run of minutes with the same counts of the states, from T on for Minutes
// minutes. Counts is nil for minutes without a count: the host was not reachable, or the
// server did not run. The page makes one point per minute of it (D-174).
type StateRun struct {
	T       int64   `json:"t"`
	Minutes int64   `json:"minutes"`
	Counts  *States `json:"counts"`
}

// tables returns the daily tables of prefix ("metrics_host_") that cover [from, to), oldest
// first; a day without a table is left out.
func (s *Store) tables(ctx context.Context, prefix string, from, to int64) ([]string, error) {
	var rows *sql.Rows
	var err error
	if names := dayNames(prefix, from, to); names != nil {
		// A short range asks for its days by name, so that not every table of a long retention
		// is read for each check of the thresholds.
		args := make([]any, len(names))
		for i, n := range names {
			args[i] = n
		}
		rows, err = s.o.DB.Read().QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type = 'table' AND name IN (?`+
			strings.Repeat(`, ?`, len(names)-1)+`)`, args...)
	} else {
		rows, err = s.o.DB.Read().QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type = 'table' AND substr(name, 1, ?) = ?`, len(prefix), prefix)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	first, last := day(from), day(to-1)
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		m := dayTable.FindStringSubmatch(name)
		if m == nil || !strings.HasPrefix(name, prefix) {
			continue
		}
		if d, _ := strconv.Atoi(m[1]); d >= first && d <= last {
			out = append(out, name)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.Sort(out)
	return out, nil
}

// maxNamedDays is the longest range whose days tables asks for by name.
const maxNamedDays = 31

// dayNames returns the names of the daily tables of prefix for the days of [from, to), nil when
// they are more than maxNamedDays or none.
func dayNames(prefix string, from, to int64) []string {
	if to <= from {
		return nil
	}
	first := time.Unix(from, 0).UTC().Truncate(24 * time.Hour)
	last := time.Unix(to-1, 0).UTC()
	var out []string
	for d := first; !d.After(last); d = d.AddDate(0, 0, 1) {
		if len(out) == maxNamedDays {
			return nil
		}
		out = append(out, prefix+d.Format("20060102"))
	}
	return out
}

// seriesOf returns the number of the series of a host (container "") or container; ok is
// false when it has none.
func (s *Store) seriesOf(ctx context.Context, agent, container string) (int64, bool, error) {
	var id int64
	err := s.o.DB.Read().QueryRowContext(ctx, `SELECT id FROM series WHERE agent = ? AND container = ?`, agent, container).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, false, nil
	case err != nil:
		return 0, false, err
	}
	return id, true, nil
}

// union is a query over the rows of a series in [from, to) of the given tables, with its
// arguments. The names come from sqlite_schema and matched dayTable.
func union(tables []string, id, from, to int64) (string, []any) {
	parts := make([]string, len(tables))
	args := make([]any, 0, 3*len(tables))
	for i, t := range tables {
		parts[i] = `SELECT * FROM ` + t + ` WHERE series = ? AND t >= ? AND t < ?`
		args = append(args, id, from, to)
	}
	return strings.Join(parts, ` UNION ALL `), args
}

// HostRange returns the values of the host of an agent in [from, to), put together in steps
// of at least least seconds.
func (s *Store) HostRange(ctx context.Context, agent string, from, to, least int64) (HostSeries, error) {
	step := Bucket(to-from, max(least, int64(s.o.HostStepSeconds)))
	out := HostSeries{Step: step, T: []int64{}, CPUs: []int64{}, MemoryBytes: []int64{}, BufferBytes: []int64{},
		DockerImages: []*int64{}, DockerContainers: []*int64{}, DockerVolumes: []*int64{}, DockerBuildCache: []*int64{}}
	for _, p := range []*Pair{&out.ContainersCPUMilli, &out.ContainersMemoryBytes, &out.NetRxBytes, &out.NetTxBytes,
		&out.DiskReadBytes, &out.DiskWriteBytes, &out.AgentCPUMilli, &out.AgentMemoryBytes, &out.RoundMillis} {
		p.Avg, p.Max = []int64{}, []int64{}
	}
	s.clean.RLock()
	defer s.clean.RUnlock()
	id, ok, err := s.seriesOf(ctx, agent, "")
	if err != nil || !ok {
		return out, err
	}
	tables, err := s.tables(ctx, "metrics_host_", from, to)
	if err != nil || len(tables) == 0 {
		return out, err
	}
	q, args := union(tables, id, from, to)
	// #nosec G202 -- q joins names of daily tables from sqlite_schema that matched dayTable
	rows, err := s.o.DB.Read().QueryContext(ctx, `SELECT t - t % ? AS b, max(cpus), max(memory_bytes),
		avg(containers_cpu_milli), max(containers_cpu_milli), avg(containers_memory_bytes), max(containers_memory_bytes),
		avg(net_rx_bytes), max(net_rx_bytes), avg(net_tx_bytes), max(net_tx_bytes),
		avg(disk_read_bytes), max(disk_read_bytes), avg(disk_write_bytes), max(disk_write_bytes),
		max(docker_images), max(docker_containers), max(docker_volumes), max(docker_build_cache),
		avg(agent_cpu_milli), max(agent_cpu_milli), avg(agent_memory_bytes), max(agent_memory_bytes),
		avg(round_millis), max(round_millis), max(buffer_bytes)
		FROM (`+q+`) GROUP BY b ORDER BY b`, append([]any{step}, args...)...)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var t, cpus, mem, cpuM, memM, rxM, txM, rdM, wrM, aCPUM, aMemM, roundM, buf int64
		var cpuA, memA, rxA, txA, rdA, wrA, aCPUA, aMemA, roundA float64
		var img, ctr, vol, bc sql.NullInt64
		if err := rows.Scan(&t, &cpus, &mem, &cpuA, &cpuM, &memA, &memM, &rxA, &rxM, &txA, &txM, &rdA, &rdM, &wrA, &wrM,
			&img, &ctr, &vol, &bc, &aCPUA, &aCPUM, &aMemA, &aMemM, &roundA, &roundM, &buf); err != nil {
			return out, err
		}
		out.T = append(out.T, t)
		out.CPUs = append(out.CPUs, cpus)
		out.MemoryBytes = append(out.MemoryBytes, mem)
		out.ContainersCPUMilli.add(cpuA, cpuM)
		out.ContainersMemoryBytes.add(memA, memM)
		out.NetRxBytes.add(rxA, rxM)
		out.NetTxBytes.add(txA, txM)
		out.DiskReadBytes.add(rdA, rdM)
		out.DiskWriteBytes.add(wrA, wrM)
		out.DockerImages = append(out.DockerImages, nullable(img))
		out.DockerContainers = append(out.DockerContainers, nullable(ctr))
		out.DockerVolumes = append(out.DockerVolumes, nullable(vol))
		out.DockerBuildCache = append(out.DockerBuildCache, nullable(bc))
		out.AgentCPUMilli.add(aCPUA, aCPUM)
		out.AgentMemoryBytes.add(aMemA, aMemM)
		out.RoundMillis.add(roundA, roundM)
		out.BufferBytes = append(out.BufferBytes, buf)
	}
	return out, rows.Err()
}

func nullable(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	return &v.Int64
}

// ContainerRange returns the values of a container of an agent, by its name, in [from, to),
// put together in steps of at least a window (5 minutes).
func (s *Store) ContainerRange(ctx context.Context, agent, name string, from, to int64) (ContainerSeries, error) {
	step := Bucket(to-from, windowSeconds)
	out := ContainerSeries{Step: step, T: []int64{}, MemoryLimit: []int64{}, PIDs: []int64{}}
	for _, p := range []*Pair{&out.CPUMilli, &out.MemoryBytes, &out.NetRxBytes, &out.NetTxBytes, &out.ReadBytes, &out.WriteBytes} {
		p.Avg, p.Max = []int64{}, []int64{}
	}
	if name == "" {
		return out, nil
	}
	s.clean.RLock()
	defer s.clean.RUnlock()
	id, ok, err := s.seriesOf(ctx, agent, name)
	if err != nil || !ok {
		return out, err
	}
	tables, err := s.tables(ctx, "metrics_container_", from, to)
	if err != nil || len(tables) == 0 {
		return out, err
	}
	q, args := union(tables, id, from, to)
	// #nosec G202 -- as in HostRange
	rows, err := s.o.DB.Read().QueryContext(ctx, `SELECT t - t % ? AS b,
		avg(cpu_milli_avg), max(cpu_milli_max), avg(memory_bytes_avg), max(memory_bytes_max), max(memory_limit),
		avg(net_rx_bytes_avg), max(net_rx_bytes_max), avg(net_tx_bytes_avg), max(net_tx_bytes_max),
		avg(read_bytes_avg), max(read_bytes_max), avg(write_bytes_avg), max(write_bytes_max), max(pids)
		FROM (`+q+`) GROUP BY b ORDER BY b`, append([]any{step}, args...)...)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var t, cpuM, memM, limit, rxM, txM, rdM, wrM, pids int64
		var cpuA, memA, rxA, txA, rdA, wrA float64
		if err := rows.Scan(&t, &cpuA, &cpuM, &memA, &memM, &limit, &rxA, &rxM, &txA, &txM, &rdA, &rdM, &wrA, &wrM, &pids); err != nil {
			return out, err
		}
		out.T = append(out.T, t)
		out.CPUMilli.add(cpuA, cpuM)
		out.MemoryBytes.add(memA, memM)
		out.MemoryLimit = append(out.MemoryLimit, limit)
		out.NetRxBytes.add(rxA, rxM)
		out.NetTxBytes.add(txA, txM)
		out.ReadBytes.add(rdA, rdM)
		out.WriteBytes.add(wrA, wrM)
		out.PIDs = append(out.PIDs, pids)
	}
	return out, rows.Err()
}

// windowSeconds is the window of the container values.
const windowSeconds = 300

// StateRange returns the counts of the states of the host of an agent for the minutes in
// [from, to) as runs: every minute of the range is in exactly one run, a minute without a
// count in a run without counts.
func (s *Store) StateRange(ctx context.Context, agent string, from, to int64) ([]StateRun, error) {
	from = (from + 59) / 60 * 60
	to = (to + 59) / 60 * 60
	out := []StateRun{}
	if to <= from {
		return out, nil
	}
	gap := func(at, until int64) {
		if until <= at {
			return
		}
		if n := len(out); n > 0 && out[n-1].Counts == nil {
			out[n-1].Minutes += (until - at) / 60
			return
		}
		out = append(out, StateRun{T: at, Minutes: (until - at) / 60})
	}
	s.clean.RLock()
	defer s.clean.RUnlock()
	id, ok, err := s.seriesOf(ctx, agent, "")
	if err != nil {
		return nil, err
	}
	var tables []string
	if ok {
		if tables, err = s.tables(ctx, "metrics_states_", from, to); err != nil {
			return nil, err
		}
	}
	next := from
	if len(tables) > 0 {
		q, args := union(tables, id, from, to)
		// #nosec G202 -- as in HostRange
		rows, err := s.o.DB.Read().QueryContext(ctx, `SELECT t, running, unhealthy, restarting, paused, sleeping, stopped, failed FROM (`+q+`) ORDER BY t`, args...)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var t int64
			var c States
			if err := rows.Scan(&t, &c.Running, &c.Unhealthy, &c.Restarting, &c.Paused, &c.Sleeping, &c.Stopped, &c.Failed); err != nil {
				return nil, err
			}
			if t%60 != 0 || t < next {
				continue // not on a minute, or a minute had already: not written so
			}
			gap(next, t)
			if n := len(out); n > 0 && out[n-1].Counts != nil && *out[n-1].Counts == c && out[n-1].T+out[n-1].Minutes*60 == t {
				out[n-1].Minutes++
			} else {
				out = append(out, StateRun{T: t, Minutes: 1, Counts: &c})
			}
			next = t + 60
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	gap(next, to)
	return out, nil
}
