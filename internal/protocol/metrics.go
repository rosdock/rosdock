package protocol

import "fmt"

// Metrics (prompt 6.22, architecture 5.11, D-126, D-174). The agent measures from the Docker
// API only and keeps what it measured in its buffer until the server has it. A record is
// what one round of measuring gives: the values of the host, and the 5-minute windows of the
// containers that ended in that round.

// Bounds of the metrics, checked by the server whatever the agent does (prompt 5.4).
const (
	// MinMetricsInterval and MaxMetricsInterval bound ROSDOCK_CORE_METRICS_INTERVAL_SECONDS.
	MinMetricsInterval = 10
	MaxMetricsInterval = 3600
	// MaxMetricsBufferHours bounds ROSDOCK_CORE_METRICS_BUFFER_HOURS: at most the longest
	// retention (3650 days, D-126).
	MaxMetricsBufferHours = 3650 * 24
	// WindowSeconds is the length of a window of container values, in seconds (5.11).
	WindowSeconds = 300
	// maxWindowReadings bounds the readings in one window: one every MinMetricsInterval.
	maxWindowReadings = WindowSeconds / MinMetricsInterval
	// maxMetric bounds every measured value: no counter of a real host reaches 2^53, and a
	// bound below it keeps the values exact in JavaScript and in SQLite's REAL as well.
	maxMetric = 1 << 53
)

// MetricsRecord is one round of measuring.
type MetricsRecord struct {
	Host       *HostSample       `json:"host,omitempty"`       // nil when Docker could not be read
	Containers []ContainerWindow `json:"containers,omitempty"` // the windows that ended in this round
}

// HostSample are the values of the host at one moment (prompt 6.22, table "Host" and
// "Agent"). Rates are per second, measured since the round before; CPU is in thousandths of
// one CPU, so 1500 is one and a half CPUs busy. What the Docker API does not tell is not
// here (no free memory, no free disk, no host CPU without the containers, D-174).
type HostSample struct {
	Time int64 `json:"t"` // Unix seconds

	CPUs        int   `json:"cpus"`         // from info; 0 when Docker did not tell
	MemoryBytes int64 `json:"memory_bytes"` // MemTotal from info; 0 when Docker did not tell

	ContainersCPUMilli    int64 `json:"containers_cpu_milli"`    // CPU used by the containers
	ContainersMemoryBytes int64 `json:"containers_memory_bytes"` // memory used by the containers, without the page cache
	NetRxBytes            int64 `json:"net_rx_bytes"`            // received by the containers, per second
	NetTxBytes            int64 `json:"net_tx_bytes"`            // sent by the containers, per second
	DiskReadBytes         int64 `json:"disk_read_bytes"`         // read by the containers, per second
	DiskWriteBytes        int64 `json:"disk_write_bytes"`        // written by the containers, per second
	Measured              int   `json:"measured"`                // containers that gave values

	Docker *DockerDisk `json:"docker,omitempty"` // from the last system/df; nil while it is unknown

	AgentCPUMilli    int64 `json:"agent_cpu_milli"`    // the agent's own process
	AgentMemoryBytes int64 `json:"agent_memory_bytes"` // the agent's own process
	RoundMillis      int64 `json:"round_millis"`       // how long this round of measuring took
	BufferBytes      int64 `json:"buffer_bytes"`       // the size of the agent's buffer
}

// DockerDisk is the space Docker takes on the host (system/df), in bytes.
type DockerDisk struct {
	Images     int64 `json:"images"`
	Containers int64 `json:"containers"`
	Volumes    int64 `json:"volumes"`
	BuildCache int64 `json:"build_cache"`
}

// ContainerWindow are the values of one container over one window of 5 minutes, as mean and
// maximum (5.11). A container is known by its name, so that its history goes on across new
// containers of the same name (architecture 6.4, `series`).
type ContainerWindow struct {
	Name     string `json:"name"`
	Start    int64  `json:"start"`    // Unix seconds, a multiple of WindowSeconds
	Readings int    `json:"readings"` // how many readings the window has

	CPUMilli    Stat  `json:"cpu_milli"`    // thousandths of one CPU
	MemoryBytes Stat  `json:"memory_bytes"` // without the page cache
	MemoryLimit int64 `json:"memory_limit"` // 0: no limit of its own
	NetRxBytes  Stat  `json:"net_rx_bytes"` // per second
	NetTxBytes  Stat  `json:"net_tx_bytes"` // per second
	ReadBytes   Stat  `json:"read_bytes"`   // per second
	WriteBytes  Stat  `json:"write_bytes"`  // per second
	PIDs        int64 `json:"pids"`         // the most processes seen
}

// Stat is the mean and the maximum of a value over a window.
type Stat struct {
	Avg int64 `json:"avg"`
	Max int64 `json:"max"`
}

// Check checks the form of a record: the server refuses records that are not well formed.
// Whether the times lie within the retention and not in the future is for the server to
// check, which knows the time and the retention.
func (r *MetricsRecord) Check() error {
	c := checker{}
	if r.Host == nil && len(r.Containers) == 0 {
		c.fail("metrics: empty record")
	}
	if h := r.Host; h != nil {
		if h.Time <= 0 || h.CPUs < 0 || h.CPUs > 1<<20 {
			c.fail("metrics.host")
		}
		c.metric("metrics.host", h.MemoryBytes, h.ContainersCPUMilli, h.ContainersMemoryBytes, h.NetRxBytes, h.NetTxBytes,
			h.DiskReadBytes, h.DiskWriteBytes, h.AgentCPUMilli, h.AgentMemoryBytes, h.RoundMillis, h.BufferBytes)
		if h.Measured < 0 || h.Measured > MaxContainers {
			c.fail("metrics.host.measured")
		}
		if d := h.Docker; d != nil {
			c.metric("metrics.host.docker", d.Images, d.Containers, d.Volumes, d.BuildCache)
		}
	}
	if len(r.Containers) > MaxContainers {
		c.fail("metrics: too many containers")
		return c.err
	}
	seen := map[string]bool{}
	for i := range r.Containers {
		w := &r.Containers[i]
		key := fmt.Sprint(w.Name, "\x00", w.Start)
		if w.Name == "" || seen[key] {
			c.fail("metrics.container.name")
		}
		seen[key] = true
		c.text("metrics.container.name", w.Name)
		if w.Start <= 0 || w.Start%WindowSeconds != 0 || w.Readings < 1 || w.Readings > maxWindowReadings {
			c.fail("metrics.container.window")
		}
		c.metric("metrics.container", w.MemoryLimit, w.PIDs)
		for _, s := range []Stat{w.CPUMilli, w.MemoryBytes, w.NetRxBytes, w.NetTxBytes, w.ReadBytes, w.WriteBytes} {
			c.metric("metrics.container", s.Avg, s.Max)
			if s.Avg > s.Max {
				c.fail("metrics.container: mean above maximum")
			}
		}
	}
	return c.err
}

// metric checks measured values: not negative and below maxMetric.
func (c *checker) metric(what string, n ...int64) {
	for _, x := range n {
		if x < 0 || x >= maxMetric {
			c.fail(what)
		}
	}
}

// Metrics is the body of "metrics" (POST /agent/v1/metrics, architecture 5.11): measured
// records, from the buffer oldest first, or the current one. The server stores each value
// once; a record sent again changes nothing.
type Metrics struct {
	Records []MetricsRecord `json:"records"`
}

// MetricsOK is the body of "metrics.ok": the server has every record of the delivery.
type MetricsOK struct{}

// Bounds of a delivery of metrics.
const (
	// MaxMetricsRecords bounds the records of one delivery; the agent sends about a
	// MetricsDeliveryBytes of them, at least one.
	MaxMetricsRecords = 1000
	// MetricsDeliveryBytes is about how much of the buffer the agent sends at once: what it
	// aims at, not the limit, which is MaxMetricsRequest.
	MetricsDeliveryBytes = 1 << 20
	// DefaultMetricsBackfill and MaxMetricsBackfill are deliveries from the buffer per minute.
	DefaultMetricsBackfill = 6
	MaxMetricsBackfill     = 600
)

// Check checks the form of every record.
func (m *Metrics) Check() error {
	if len(m.Records) == 0 || len(m.Records) > MaxMetricsRecords {
		return fmt.Errorf("%w: metrics", ErrPayload)
	}
	for i := range m.Records {
		if err := m.Records[i].Check(); err != nil {
			return err
		}
	}
	return nil
}
