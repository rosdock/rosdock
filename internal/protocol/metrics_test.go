package protocol

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func goodRecord() MetricsRecord {
	return MetricsRecord{
		Host: &HostSample{Time: 1_800_000_000, CPUs: 4, MemoryBytes: 8 << 30, ContainersCPUMilli: 750, ContainersMemoryBytes: 1 << 30,
			Measured: 2, Docker: &DockerDisk{Images: 5 << 30}, AgentCPUMilli: 3, AgentMemoryBytes: 20 << 20, RoundMillis: 40, BufferBytes: 1 << 20},
		Containers: []ContainerWindow{
			{Name: "web", Start: 1_800_000_000, Readings: 5, CPUMilli: Stat{Avg: 10, Max: 50}, MemoryBytes: Stat{Avg: 1 << 20, Max: 2 << 20}, PIDs: 4},
			{Name: "db", Start: 1_800_000_000, Readings: 5},
		},
	}
}

// manyWindows returns n windows that are each valid: different names in the same window.
func manyWindows(n int) []ContainerWindow {
	out := make([]ContainerWindow, n)
	for i := range out {
		out[i] = ContainerWindow{Name: fmt.Sprintf("c%d", i), Start: 1_800_000_000, Readings: 1}
	}
	return out
}

// The server refuses records that are not well formed (prompt 5.4): what an agent sends,
// even a taken over one, cannot be more than numbers within bounds.
func TestMetricsRecordCheck(t *testing.T) {
	good := goodRecord()
	if err := good.Check(); err != nil {
		t.Fatal(err)
	}
	only := MetricsRecord{Containers: good.Containers}
	if err := only.Check(); err != nil {
		t.Errorf("windows without host values: %v", err)
	}
	// The bound itself: as many windows as allowed pass, one more is refused below.
	full := MetricsRecord{Containers: manyWindows(MaxContainers)}
	if err := full.Check(); err != nil {
		t.Errorf("%d windows: %v", MaxContainers, err)
	}
	bad := map[string]func(r *MetricsRecord){
		"empty":              func(r *MetricsRecord) { *r = MetricsRecord{} },
		"no time":            func(r *MetricsRecord) { r.Host.Time = 0 },
		"negative cpus":      func(r *MetricsRecord) { r.Host.CPUs = -1 },
		"negative memory":    func(r *MetricsRecord) { r.Host.ContainersMemoryBytes = -1 },
		"at 2^53":            func(r *MetricsRecord) { r.Host.NetRxBytes = 1 << 53 },
		"negative docker":    func(r *MetricsRecord) { r.Host.Docker.Volumes = -5 },
		"measured":           func(r *MetricsRecord) { r.Host.Measured = MaxContainers + 1 },
		"no name":            func(r *MetricsRecord) { r.Containers[0].Name = "" },
		"control characters": func(r *MetricsRecord) { r.Containers[0].Name = "web\x1b[2J" },
		"long name":          func(r *MetricsRecord) { r.Containers[0].Name = strings.Repeat("a", MaxText+1) },
		"same window twice":  func(r *MetricsRecord) { r.Containers[1].Name = "web" },
		"window not aligned": func(r *MetricsRecord) { r.Containers[0].Start++ },
		"no readings":        func(r *MetricsRecord) { r.Containers[0].Readings = 0 },
		"too many readings":  func(r *MetricsRecord) { r.Containers[0].Readings = maxWindowReadings + 1 },
		"mean above maximum": func(r *MetricsRecord) { r.Containers[0].CPUMilli = Stat{Avg: 60, Max: 50} },
		"negative stat":      func(r *MetricsRecord) { r.Containers[0].WriteBytes = Stat{Avg: -1, Max: 0} },
		"negative limit":     func(r *MetricsRecord) { r.Containers[0].MemoryLimit = -1 },
		"too many windows": func(r *MetricsRecord) {
			r.Containers = manyWindows(MaxContainers + 1)
		},
	}
	for name, change := range bad {
		r := goodRecord()
		change(&r)
		if err := r.Check(); !errors.Is(err, ErrPayload) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Settings without metrics are those of a server before them: their encoding and version do
// not change, so that an older agent and a newer server agree (D-174).
func TestSettingsMetrics(t *testing.T) {
	base := Settings{CollectIntervalSeconds: 60, DiskUsageIntervalSeconds: 3600}.WithVersion()
	b, _ := json.Marshal(base)
	if strings.Contains(string(b), "metrics") {
		t.Errorf("settings without metrics name them: %s", b)
	}
	if !base.MetricsOff() || base.Check() != nil {
		t.Errorf("without metrics: off %v, check %v", base.MetricsOff(), base.Check())
	}
	on := Settings{CollectIntervalSeconds: 60, DiskUsageIntervalSeconds: 3600, MetricsIntervalSeconds: 60, MetricsBufferHours: 24}.WithVersion()
	if on.MetricsOff() || on.Check() != nil || on.Version == base.Version {
		t.Errorf("with metrics: off %v, check %v", on.MetricsOff(), on.Check())
	}
	for _, s := range []Settings{
		{MetricsIntervalSeconds: 60}, // no buffer
		{MetricsBufferHours: 24},     // no interval
		{MetricsIntervalSeconds: MinMetricsInterval - 1, MetricsBufferHours: 24},
		{MetricsIntervalSeconds: MaxMetricsInterval + 1, MetricsBufferHours: 24},
		{MetricsIntervalSeconds: 60, MetricsBufferHours: MaxMetricsBufferHours + 1},
	} {
		s.CollectIntervalSeconds, s.DiskUsageIntervalSeconds = 60, 3600
		s = s.WithVersion()
		if err := s.Check(); !errors.Is(err, ErrPayload) {
			t.Errorf("%+v: %v", s, err)
		}
	}
}
