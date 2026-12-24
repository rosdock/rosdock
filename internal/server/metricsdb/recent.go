package metricsdb

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// What the thresholds read (D-174, step 6a): the values of a host and its containers over the
// last minutes, as shares, and the space Docker took at an earlier time.

// HostPoint is a value of a host. A share is nil where the host did not tell its CPUs or its
// memory; Docker is nil while the space Docker takes is unknown.
type HostPoint struct {
	T      int64
	CPU    *float64 // of all CPUs, in percent
	Memory *float64 // of the memory of the host, in percent
	Docker *int64   // images, containers, volumes and build cache together, in bytes
}

// ContainerPoint is a window of a container: End is the end of the window, Memory the mean of
// its memory as a share of its limit, nil without a limit of its own.
type ContainerPoint struct {
	End    int64
	Memory *float64
}

// Recent are the values of a host and its containers in a range, oldest first.
type Recent struct {
	Host       []HostPoint
	Containers map[string][]ContainerPoint
}

// unionOf is a query over the rows of the given tables in [from, to) of the series that where
// selects, with its arguments; the names come from sqlite_schema and matched dayTable.
func unionOf(tables []string, cols, where string, whereArgs []any, from, to int64) (string, []any) {
	parts := make([]string, len(tables))
	var args []any
	for i, t := range tables {
		parts[i] = `SELECT ` + cols + ` FROM ` + t + ` WHERE series IN (` + where + `) AND t >= ? AND t < ?`
		args = append(append(args, whereArgs...), from, to)
	}
	return strings.Join(parts, ` UNION ALL `), args
}

// dockerSum is the space Docker takes from the four columns of system/df; NULL while unknown.
const dockerSum = `CASE WHEN docker_images IS NULL THEN NULL ELSE docker_images + coalesce(docker_containers, 0) + coalesce(docker_volumes, 0) + coalesce(docker_build_cache, 0) END`

// RecentValues returns the values of the host of an agent with t in [from, to), if host, and the
// windows of its containers that end in it, if containers.
func (s *Store) RecentValues(ctx context.Context, agent string, from, to int64, host, containers bool) (Recent, error) {
	out := Recent{Containers: map[string][]ContainerPoint{}}
	s.clean.RLock()
	defer s.clean.RUnlock()
	var hostTables []string
	var err error
	if host {
		if hostTables, err = s.tables(ctx, "metrics_host_", from, to); err != nil {
			return out, err
		}
	}
	if len(hostTables) > 0 {
		q, args := unionOf(hostTables, `t, cpus, memory_bytes, containers_cpu_milli, containers_memory_bytes, `+dockerSum,
			`SELECT id FROM series WHERE agent = ? AND container = ''`, []any{agent}, from, to)
		// #nosec G202 -- q joins names of daily tables from sqlite_schema that matched dayTable
		rows, err := s.o.DB.Read().QueryContext(ctx, q+` ORDER BY t`, args...)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var p HostPoint
			var cpus int
			var mem, cpuMilli, memBytes int64
			var docker sql.NullInt64
			if err := rows.Scan(&p.T, &cpus, &mem, &cpuMilli, &memBytes, &docker); err != nil {
				_ = rows.Close()
				return out, err
			}
			p.CPU, p.Memory = shares(cpus, mem, cpuMilli, memBytes)
			p.Docker = nullable(docker)
			out.Host = append(out.Host, p)
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return out, err
		}
	}
	if !containers {
		return out, nil
	}
	// A window starts a window before its end.
	ctrTables, err := s.tables(ctx, "metrics_container_", from-windowSeconds, to-windowSeconds)
	if err != nil || len(ctrTables) == 0 {
		return out, err
	}
	q, args := unionOf(ctrTables, `series, t, memory_bytes_avg, memory_limit`,
		`SELECT id FROM series WHERE agent = ? AND container != ''`, []any{agent}, from-windowSeconds, to-windowSeconds)
	// #nosec G202 -- as above
	rows, err := s.o.DB.Read().QueryContext(ctx, `SELECT s.container, v.t, v.memory_bytes_avg, v.memory_limit
		FROM (`+q+`) AS v JOIN series AS s ON s.id = v.series ORDER BY s.container, v.t`, args...)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name string
		var start, mem, limit int64
		if err := rows.Scan(&name, &start, &mem, &limit); err != nil {
			return out, err
		}
		p := ContainerPoint{End: start + windowSeconds}
		if limit > 0 {
			p.Memory = new(float64(mem) * 100 / float64(limit))
		}
		out.Containers[name] = append(out.Containers[name], p)
	}
	return out, rows.Err()
}

// DockerBefore returns the space Docker took on the host of an agent at its newest value with
// t in [from, to); nil when there is none or it is unknown there.
func (s *Store) DockerBefore(ctx context.Context, agent string, from, to int64) (*int64, error) {
	s.clean.RLock()
	defer s.clean.RUnlock()
	tables, err := s.tables(ctx, "metrics_host_", from, to)
	if err != nil || len(tables) == 0 {
		return nil, err
	}
	q, args := unionOf(tables, `t, `+dockerSum+` AS docker`, `SELECT id FROM series WHERE agent = ? AND container = ''`, []any{agent}, from, to)
	var docker sql.NullInt64
	// #nosec G202 -- as in RecentValues
	err = s.o.DB.Read().QueryRowContext(ctx, `SELECT docker FROM (`+q+`) WHERE docker IS NOT NULL ORDER BY t DESC LIMIT 1`, args...).Scan(&docker)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return nullable(docker), nil
}
