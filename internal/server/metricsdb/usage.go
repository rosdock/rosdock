package metricsdb

import (
	"context"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
)

// The host list shows what the containers of each host use (D-174, step 5b): the share of
// the CPUs and of the memory of the host, now and over the last 24 hours in quarter hours.
// It is asked for at every load of the list, for every host at once, so the store keeps it in
// memory: a few hundred numbers per host, filled from the database once and then from every
// value written.

// UsageStep is the length of one point of the 24 hours of the host list.
const UsageStep = 900

// UsagePoints are the points of the 24 hours, the current quarter hour the last.
const UsagePoints = 24 * 3600 / UsageStep

// HostUsage is what the containers of a host used, as a share in percent of the CPUs and of
// the memory of the host; nil where the host did not tell its CPUs or its memory.
type HostUsage struct {
	At int64 `json:"at"` // Unix seconds of the newest value
	// Stale: the newest value is older than three intervals of measuring, at least 15 minutes;
	// then CPU and Memory are nil, so that the list does not show an old value as now.
	Stale  bool     `json:"stale,omitempty"`
	CPU    *float64 `json:"cpu"`
	Memory *float64 `json:"memory"`
	// CPU24h and Memory24h are the means of the quarter hours of the last 24 hours, oldest
	// first; null where nothing was measured.
	CPU24h    []*float64 `json:"cpu_24h"`
	Memory24h []*float64 `json:"memory_24h"`
}

// usageSum adds up the shares of one quarter hour.
type usageSum struct {
	cpu, mem   float64
	cpuN, memN int
}

type usageHost struct {
	buckets     map[int64]*usageSum // by the start of the quarter hour
	at          int64
	cpu, memory *float64
}

// usage is the summary of all hosts. load serializes filling it from the database with the
// writes, so that a value is counted once: either it was in the database when it was read, or
// it comes from its write after. Both take clean for reading first, then load.
type usage struct {
	load   sync.Mutex
	loaded bool
	mu     sync.Mutex
	hosts  map[string]*usageHost
}

// shares are the shares of the CPUs and the memory of one value; nil where unknown.
func shares(cpus int, memory, cpuMilli, memBytes int64) (cpu, mem *float64) {
	if cpus > 0 {
		v := float64(cpuMilli) / float64(cpus) / 10 // milli-CPUs of all CPUs in percent
		cpu = &v
	}
	if memory > 0 {
		v := float64(memBytes) * 100 / float64(memory)
		mem = &v
	}
	return cpu, mem
}

// usageSample is one host value that is new in the database.
type usageSample struct {
	t   int64
	cpu *float64
	mem *float64
}

// add takes values of an agent into the summary; values older than 24 hours before now are
// passed over. A new quarter hour takes the old ones of the host away, so that a host keeps
// at most the quarter hours of 24 hours also while nobody looks at the list. Call with u.mu
// held.
func (u *usage) add(agent string, now int64, samples []usageSample) {
	first := now - now%UsageStep - (UsagePoints-1)*UsageStep
	for _, x := range samples {
		if x.t < first {
			continue
		}
		hu := u.hosts[agent]
		if hu == nil {
			hu = &usageHost{buckets: map[int64]*usageSum{}}
			u.hosts[agent] = hu
		}
		b := x.t - x.t%UsageStep
		s := hu.buckets[b]
		if s == nil {
			for old := range hu.buckets {
				if old < first {
					delete(hu.buckets, old)
				}
			}
			s = &usageSum{}
			hu.buckets[b] = s
		}
		if x.cpu != nil {
			s.cpu += *x.cpu
			s.cpuN++
		}
		if x.mem != nil {
			s.mem += *x.mem
			s.memN++
		}
		if x.t > hu.at {
			hu.at, hu.cpu, hu.memory = x.t, x.cpu, x.mem
		}
	}
}

// ensureUsage fills the summary from the database at its first use.
func (s *Store) ensureUsage(ctx context.Context) error {
	u := &s.usage
	u.mu.Lock()
	done := u.loaded
	u.mu.Unlock()
	if done {
		return nil
	}
	s.clean.RLock()
	defer s.clean.RUnlock()
	u.load.Lock()
	defer u.load.Unlock()
	if u.loaded {
		return nil
	}
	now := s.o.Now().Unix()
	first := now - now%UsageStep - (UsagePoints-1)*UsageStep
	agents := map[int64]string{}
	rows, err := s.o.DB.Read().QueryContext(ctx, `SELECT id, agent FROM series WHERE container = ''`)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			u.mu.Lock()
			u.hosts, u.loaded = map[string]*usageHost{}, true
			u.mu.Unlock()
			return nil
		}
		return err
	}
	for rows.Next() {
		var id int64
		var agent string
		if err := rows.Scan(&id, &agent); err != nil {
			_ = rows.Close()
			return err
		}
		agents[id] = agent
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// To the end of the allowed skew of the clocks: a value ahead of now may lie in tomorrow's table.
	tables, err := s.tables(ctx, "metrics_host_", first, now+int64(protocol.MaxClockSkew/time.Second)+1)
	if err != nil {
		return err
	}
	hosts := map[string]*usageHost{}
	for _, t := range tables {
		// #nosec G202 -- t comes from sqlite_schema and matched dayTable
		rows, err := s.o.DB.Read().QueryContext(ctx, `SELECT series, t - t % ?,
			SUM(CASE WHEN cpus > 0 THEN containers_cpu_milli * 1.0 / cpus / 10 END), SUM(cpus > 0),
			SUM(CASE WHEN memory_bytes > 0 THEN containers_memory_bytes * 100.0 / memory_bytes END), SUM(memory_bytes > 0)
			FROM `+t+` WHERE t >= ? GROUP BY series, t - t % ?`, UsageStep, first, UsageStep)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, b int64
			var cpu, mem *float64
			var sum usageSum
			if err := rows.Scan(&id, &b, &cpu, &sum.cpuN, &mem, &sum.memN); err != nil {
				_ = rows.Close()
				return err
			}
			agent, ok := agents[id]
			if !ok {
				continue
			}
			if cpu != nil {
				sum.cpu = *cpu
			}
			if mem != nil {
				sum.mem = *mem
			}
			hu := hosts[agent]
			if hu == nil {
				hu = &usageHost{buckets: map[int64]*usageSum{}}
				hosts[agent] = hu
			}
			hu.buckets[b] = &sum
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		// The newest value of each series: SQLite takes the other columns from the row of max(t).
		// #nosec G202 -- as above
		rows, err = s.o.DB.Read().QueryContext(ctx, `SELECT series, max(t), cpus, memory_bytes, containers_cpu_milli, containers_memory_bytes
			FROM `+t+` WHERE t >= ? GROUP BY series`, first)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, at, memory, cpuMilli, memBytes int64
			var cpus int
			if err := rows.Scan(&id, &at, &cpus, &memory, &cpuMilli, &memBytes); err != nil {
				_ = rows.Close()
				return err
			}
			if hu := hosts[agents[id]]; hu != nil && at > hu.at {
				hu.at = at
				hu.cpu, hu.memory = shares(cpus, memory, cpuMilli, memBytes)
			}
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	u.mu.Lock()
	u.hosts, u.loaded = hosts, true
	u.mu.Unlock()
	return nil
}

// Usage returns what the containers of each host used, by agent: now and in the quarter
// hours of the last 24 hours. A host without a value in these 24 hours is not there.
func (s *Store) Usage(ctx context.Context) (map[string]HostUsage, error) {
	if err := s.ensureUsage(ctx); err != nil {
		return nil, err
	}
	now := s.o.Now().Unix()
	cur := now - now%UsageStep
	first := cur - (UsagePoints-1)*UsageStep
	fresh := now - max(3*int64(s.o.IntervalSeconds), 15*60)
	u := &s.usage
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make(map[string]HostUsage, len(u.hosts))
	for agent, hu := range u.hosts {
		for b := range hu.buckets {
			if b < first {
				delete(hu.buckets, b)
			}
		}
		if hu.at < first {
			delete(u.hosts, agent)
			continue
		}
		x := HostUsage{At: hu.at, CPU24h: make([]*float64, UsagePoints), Memory24h: make([]*float64, UsagePoints)}
		if hu.at < fresh {
			x.Stale = true
		} else {
			x.CPU, x.Memory = round1(hu.cpu), round1(hu.memory)
		}
		for i := range UsagePoints {
			if s := hu.buckets[first+int64(i)*UsageStep]; s != nil {
				if s.cpuN > 0 {
					x.CPU24h[i] = round1(new(s.cpu / float64(s.cpuN)))
				}
				if s.memN > 0 {
					x.Memory24h[i] = round1(new(s.mem / float64(s.memN)))
				}
			}
		}
		out[agent] = x
	}
	return out, nil
}

// round1 rounds a share to a tenth of a percent.
func round1(v *float64) *float64 {
	if v == nil {
		return nil
	}
	r := math.Round(*v*10) / 10
	return &r
}

// usageOf are the shares of host values that are new in the database.
func usageOf(rows []hostRow) []usageSample {
	out := make([]usageSample, 0, len(rows))
	for _, r := range rows {
		cpu, mem := shares(r.h.CPUs, r.h.MemoryBytes, r.h.ContainersCPUMilli, r.h.ContainersMemoryBytes)
		out = append(out, usageSample{t: r.t, cpu: cpu, mem: mem})
	}
	return out
}
