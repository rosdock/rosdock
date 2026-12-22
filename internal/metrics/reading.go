// Package metrics measures a Docker host from the Docker API alone (prompt 6.22,
// architecture 5.11, D-126, D-174): the counters of every running container from one
// stats sample per round, the rates between two rounds, the 5-minute windows of the
// containers, the sums for the host, and the buffer the agent keeps on its disk until the
// server has the values. No /proc, no /sys, no programs on the host.
package metrics

import (
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
)

// Reading are the counters of one container at one moment, from one stats sample.
type Reading struct {
	Time        time.Time // when Docker read the counters
	CPUNanos    uint64    // CPU time used since the container started
	MemoryBytes uint64    // memory in use, without the page cache
	MemoryLimit uint64    // the limit Docker reports; the host's memory without a limit
	NetRx       uint64    // bytes received over all networks since the start
	NetTx       uint64
	Read        uint64 // bytes read from block devices since the start
	Write       uint64
	PIDs        uint64
}

// ReadingOf takes the counters from a stats sample.
func ReadingOf(s container.StatsResponse) Reading {
	r := Reading{
		Time:        s.Read,
		CPUNanos:    s.CPUStats.CPUUsage.TotalUsage,
		MemoryBytes: memoryInUse(s.MemoryStats),
		MemoryLimit: s.MemoryStats.Limit,
		PIDs:        s.PidsStats.Current,
	}
	for _, n := range s.Networks {
		r.NetRx += n.RxBytes
		r.NetTx += n.TxBytes
	}
	// The same sums as `docker stats`: cgroup v1 names the operations "Read" and "Write",
	// v2 "read" and "write". Where a device sits on another one (LVM on a disk), both are
	// listed and counted, as `docker stats` does, so that the numbers can be compared.
	for _, e := range s.BlkioStats.IoServiceBytesRecursive {
		switch strings.ToLower(e.Op) {
		case "read":
			r.Read += e.Value
		case "write":
			r.Write += e.Value
		}
	}
	return r
}

// memoryInUse is the memory a container uses without the page cache it can give back, as
// `docker stats` shows it. The fields differ between cgroup v1 and v2 (prompt 6.22).
func memoryInUse(m container.MemoryStats) uint64 {
	// cgroup v1: total_inactive_file; only v1 has this field.
	if v, ok := m.Stats["total_inactive_file"]; ok {
		if v < m.Usage {
			return m.Usage - v
		}
		return m.Usage
	}
	// cgroup v2: inactive_file.
	if v := m.Stats["inactive_file"]; v < m.Usage {
		return m.Usage - v
	}
	return m.Usage
}

// Rates are what a container did per second between two readings. CPU is in thousandths
// of one CPU.
type Rates struct {
	CPUMilli        int64
	NetRx, NetTx    int64
	ReadBs, WriteBs int64
	MemoryBytes     int64 // of the later reading
	MemoryLimit     int64 // of the later reading
	PIDs            int64 // of the later reading
	HaveRates       bool  // false: only the memory and processes are known (first reading, restart)
	Time            time.Time
}

// RatesOf compares two readings of the same container. A counter that went down means the
// container started again in between: then there are no rates for this interval, only the
// values of the moment. prev is nil for the first reading.
func RatesOf(prev *Reading, cur Reading) Rates {
	out := Rates{MemoryBytes: clamp(cur.MemoryBytes), MemoryLimit: clamp(cur.MemoryLimit), PIDs: clamp(cur.PIDs), Time: cur.Time}
	if prev == nil {
		return out
	}
	d := cur.Time.Sub(prev.Time)
	if d < 100*time.Millisecond || cur.CPUNanos < prev.CPUNanos || cur.NetRx < prev.NetRx || cur.NetTx < prev.NetTx ||
		cur.Read < prev.Read || cur.Write < prev.Write {
		return out
	}
	sec := d.Seconds()
	per := func(delta uint64) int64 { return clamp(uint64(float64(delta)/sec + 0.5)) }
	out.CPUMilli = clamp(uint64(float64(cur.CPUNanos-prev.CPUNanos)/float64(d.Nanoseconds())*1000 + 0.5))
	out.NetRx, out.NetTx = per(cur.NetRx-prev.NetRx), per(cur.NetTx-prev.NetTx)
	out.ReadBs, out.WriteBs = per(cur.Read-prev.Read), per(cur.Write-prev.Write)
	out.HaveRates = true
	return out
}

// maxValue keeps every value below the bound of the protocol (2^53).
const maxValue = 1<<53 - 1

func clamp(v uint64) int64 {
	if v > maxValue {
		return maxValue
	}
	return int64(v)
}
