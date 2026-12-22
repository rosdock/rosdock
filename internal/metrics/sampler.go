package metrics

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/rosdock/rosdock/internal/collect"
	"github.com/rosdock/rosdock/internal/dockerapi"
	"github.com/rosdock/rosdock/internal/protocol"
)

// Docker is the part of the Docker client the metrics need: read calls only (prompt 6.18).
type Docker interface {
	Host(ctx context.Context) (dockerapi.HostInfo, error)
	Containers(ctx context.Context) ([]container.Summary, error)
	Stats(ctx context.Context, id string) (container.StatsResponse, error)
}

// Bounds of one round: stats of a few containers at once, so that a host with many
// containers does not get a burst of requests, and each with a time limit, so that one
// container that hangs does not stop the round.
const (
	parallelStats = 4
	statsTimeout  = 15 * time.Second
	listTimeout   = 30 * time.Second
)

// Sampler measures one host in rounds. Rates need two rounds: the first round after the
// start gives the containers' memory, but no values of the host yet.
type Sampler struct {
	docker  Docker
	now     func() time.Time
	prev    map[string]Reading // by container ID: a new container of the same name starts anew
	windows *Windows
	self    *Self
	primed  bool
}

// NewSampler returns a sampler; now nil means time.Now.
func NewSampler(d Docker, now func() time.Time) *Sampler {
	if now == nil {
		now = time.Now
	}
	return &Sampler{docker: d, now: now, prev: map[string]Reading{}, windows: NewWindows(), self: NewSelf()}
}

// Round is the outcome of one round.
type Round struct {
	Record   protocol.MetricsRecord
	Measured int // containers with a stats sample
	Failed   int // containers whose stats could not be read (most of them stopped in between)
}

// Empty reports that the round gave nothing to keep.
func (r *Round) Empty() bool {
	return r.Record.Host == nil && len(r.Record.Containers) == 0
}

// Measure runs one round. disk is the space Docker takes from the last system/df (nil while
// unknown), bufferBytes the size of the buffer; both are reported with the host. An error
// means Docker could not be read: the round has no values, which shows as a gap.
func (s *Sampler) Measure(ctx context.Context, disk *protocol.DockerDisk, bufferBytes int64) (Round, error) {
	start := s.now()
	lctx, cancel := context.WithTimeout(ctx, listTimeout)
	host, err := s.docker.Host(lctx)
	var list []container.Summary
	if err == nil {
		list, err = s.docker.Containers(lctx)
	}
	cancel()
	if err != nil {
		return Round{}, err
	}
	type result struct {
		id, name string
		r        Reading
		ok       bool
	}
	var running []result
	for _, c := range list {
		if (c.State != container.StateRunning && c.State != container.StatePaused) || len(c.Names) == 0 {
			continue
		}
		// The same name as in the state: printable and cut to the protocol's limit, which
		// Docker's own names do not keep to.
		// Two names that differ only past the limit become one series, as in the state.
		name := collect.Short(strings.TrimPrefix(c.Names[0], "/"))
		if name == "" {
			continue // Docker gives every container a name; a series needs one
		}
		running = append(running, result{id: c.ID, name: name})
	}
	if len(running) > protocol.MaxContainers {
		running = running[:protocol.MaxContainers] // the most the server takes in a state, too
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, parallelStats)
	for i := range running {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			sctx, cancel := context.WithTimeout(ctx, statsTimeout)
			defer cancel()
			st, err := s.docker.Stats(sctx, running[i].id)
			if err == nil && !st.Read.IsZero() {
				running[i].r, running[i].ok = ReadingOf(st), true
			}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return Round{}, ctx.Err()
	}

	var out Round
	// Within the bounds of the protocol whatever Docker says, so that the server takes the record.
	h := protocol.HostSample{CPUs: min(max(host.CPUs, 0), maxCPUs), MemoryBytes: bound(host.MemoryBytes),
		BufferBytes: bound(bufferBytes)}
	if disk != nil {
		h.Docker = &protocol.DockerDisk{Images: bound(disk.Images), Containers: bound(disk.Containers),
			Volumes: bound(disk.Volumes), BuildCache: bound(disk.BuildCache)}
	}
	next := make(map[string]Reading, len(running))
	for _, res := range running {
		if !res.ok {
			out.Failed++
			if p, ok := s.prev[res.id]; ok {
				next[res.id] = p // the next reading rates over both intervals
			}
			continue
		}
		out.Measured++
		var prev *Reading
		if p, ok := s.prev[res.id]; ok {
			prev = &p
		}
		next[res.id] = res.r
		r := RatesOf(prev, res.r)
		// Without a limit of its own Docker reports the memory of the host (or of the machine
		// in an LXC without lxcfs): no limit.
		if h.MemoryBytes > 0 && r.MemoryLimit >= h.MemoryBytes {
			r.MemoryLimit = 0
		}
		s.windows.Add(res.name, r)
		// Each value is below the bound of the protocol, their sum need not be: it stops there.
		h.ContainersMemoryBytes = bound(h.ContainersMemoryBytes + r.MemoryBytes)
		if r.HaveRates {
			h.ContainersCPUMilli = bound(h.ContainersCPUMilli + r.CPUMilli)
			h.NetRxBytes = bound(h.NetRxBytes + r.NetRx)
			h.NetTxBytes = bound(h.NetTxBytes + r.NetTx)
			h.DiskReadBytes = bound(h.DiskReadBytes + r.ReadBs)
			h.DiskWriteBytes = bound(h.DiskWriteBytes + r.WriteBs)
		}
	}
	s.prev = next
	h.Measured = out.Measured
	end := s.now()
	h.AgentCPUMilli, h.AgentMemoryBytes = s.self.Measure(end)
	h.Time = end.Unix()
	h.RoundMillis = end.Sub(start).Milliseconds()
	if s.primed && h.Time > 0 {
		out.Record.Host = &h
	}
	s.primed = true
	out.Record.Containers = s.windows.Flush(end)
	return out, nil
}

// maxCPUs is the most CPUs the protocol takes.
const maxCPUs = 1 << 20

// bound keeps a value of Docker within the protocol: not negative, below 2^53. Both values
// of a sum are within it, so their sum cannot overflow.
func bound(v int64) int64 { return min(max(v, 0), maxValue) }
