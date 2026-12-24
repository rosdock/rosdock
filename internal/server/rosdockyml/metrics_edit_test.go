package rosdockyml

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// D-174, step 6b: the forms write the key metrics of each level, one line per threshold; the
// file reads back what was written, and an empty level loses the key.
func TestEditMetrics(t *testing.T) {
	src := []byte("# Settings\ninternet:\n  inbound: none\nsites:\n  zingst:\n    agents: [nas]\n  berlin:\n")
	global := MetricsSettings{ThresholdMinutes: 10, Thresholds: map[string]LimitSettings{
		ThresholdHostCPU:      {Warning: "85", Error: "95,5"},
		ThresholdDockerDisk:   {Warning: " 200GB "},
		ThresholdDockerGrowth: {},
	}}
	out, err := SetGlobalMetrics(src, global)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# Settings", "inbound: none", "zingst", "threshold_minutes: 10",
		"host_cpu_percent: {warning: 85, error: 95.5}", "docker_disk_bytes: {warning: 200GB}", "docker_disk_growth_per_day_bytes: {}"} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("no %q in\n%s", want, out)
		}
	}
	// The thresholds in their fixed order.
	if strings.Index(string(out), "host_cpu_percent") > strings.Index(string(out), "docker_disk_bytes") {
		t.Errorf("order\n%s", out)
	}
	c := configOf(t, map[string]string{GlobalPath: string(out)})
	want := MetricsSettings{ThresholdMinutes: 10, Thresholds: map[string]LimitSettings{
		ThresholdHostCPU:      {Warning: "85", Error: "95.5"},
		ThresholdDockerDisk:   {Warning: "200GB"},
		ThresholdDockerGrowth: {},
	}}
	if got := c.GlobalMetrics(); !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v\n%s", got, out)
	}
	if got, err := global.Check(); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("check: %+v %v", got, err)
	}

	// A site: its key goes into its block, the agents stay; a site without block works too.
	out, err = SetSiteMetrics(out, "zingst", MetricsSettings{Thresholds: map[string]LimitSettings{ThresholdHostCPU: {Warning: "70"}}})
	if err != nil {
		t.Fatal(err)
	}
	out, err = SetSiteMetrics(out, "berlin", MetricsSettings{ThresholdMinutes: 2})
	if err != nil {
		t.Fatal(err)
	}
	c = configOf(t, map[string]string{GlobalPath: string(out)})
	if got := c.SiteMetrics("zingst"); got.Thresholds[ThresholdHostCPU].Warning != "70" || got.ThresholdMinutes != 0 {
		t.Errorf("zingst: %+v\n%s", got, out)
	}
	if got := c.SiteMetrics("berlin"); got.ThresholdMinutes != 2 || len(got.Thresholds) != 0 {
		t.Errorf("berlin: %+v\n%s", got, out)
	}
	if got := c.Thresholds("nas"); got.Minutes != 10 || len(got.Limits) != 2 {
		t.Errorf("nas: %+v", got)
	}
	if _, err := SetSiteMetrics(out, "rostock", MetricsSettings{}); !errors.Is(err, ErrUnknownSite) {
		t.Errorf("unknown site: %v", err)
	}
	if _, err := SetSiteMetrics(out, "../x", MetricsSettings{}); !errors.Is(err, ErrUnknownSite) {
		t.Errorf("a site that is no name: %v", err)
	}

	// An agent; empty again, the key goes and the rest stays.
	agent, err := SetAgentMetrics([]byte("# nas\naccess:\n  ssh: root@nas\n"), MetricsSettings{Thresholds: map[string]LimitSettings{
		ThresholdContainerMemory: {Error: "1e-300"}}})
	if err != nil {
		t.Fatal(err)
	}
	c = configOf(t, map[string]string{AgentPath("nas"): string(agent)})
	if got := c.AgentMetrics("nas").Thresholds[ThresholdContainerMemory]; got.Error != "1e-300" {
		t.Errorf("agent: %+v\n%s", got, agent)
	}
	agent, err = SetAgentMetrics(agent, MetricsSettings{})
	if err != nil || strings.Contains(string(agent), "metrics") || !strings.Contains(string(agent), "ssh: root@nas") {
		t.Fatalf("emptied: %v\n%s", err, agent)
	}
	out, err = SetGlobalMetrics(out, MetricsSettings{})
	if err != nil || strings.Contains(string(out), "threshold_minutes: 10") || !strings.Contains(string(out), "threshold_minutes: 2") {
		t.Fatalf("global emptied: %v\n%s", err, out)
	}

	for _, bad := range []MetricsSettings{
		{ThresholdMinutes: -1},
		{ThresholdMinutes: 1441},
		{Thresholds: map[string]LimitSettings{"disk_free_percent": {Warning: "10"}}},
		{Thresholds: map[string]LimitSettings{ThresholdHostCPU: {Warning: "100"}}},
		{Thresholds: map[string]LimitSettings{ThresholdHostCPU: {Warning: "high"}}},
		{Thresholds: map[string]LimitSettings{ThresholdHostCPU: {Warning: "NaN"}}},
		{Thresholds: map[string]LimitSettings{ThresholdHostCPU: {Warning: "90", Error: "80"}}},
		{Thresholds: map[string]LimitSettings{ThresholdDockerDisk: {Warning: "200"}}},
		{Thresholds: map[string]LimitSettings{ThresholdDockerDisk: {Warning: "200GB\nx: y"}}},
	} {
		if _, err := SetGlobalMetrics(src, bad); err == nil {
			t.Errorf("%+v was written", bad)
		}
		if _, err := bad.Check(); err == nil {
			t.Errorf("%+v passed the check", bad)
		}
	}
}
