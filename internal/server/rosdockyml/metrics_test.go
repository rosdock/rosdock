package rosdockyml

import (
	"reflect"
	"testing"
)

// D-174, step 6a: the thresholds of the metrics at every level; each from the most specific
// level that writes it, an empty entry turns one off.
func TestThresholds(t *testing.T) {
	c, err := FromFiles(map[string]string{
		"_rosdock.yml": `metrics:
  thresholds:
    host_cpu_percent: { warning: 85, error: 95 }
    containers_memory_percent_of_host: { warning: 80 }
    docker_disk_bytes: { warning: 200GB, error: 1.5 TiB }
sites:
  home:
    agents: [nas, pi]
    metrics:
      threshold_minutes: 10
      thresholds:
        host_cpu_percent: { warning: 70.5 }
`,
		"pi/_rosdock.yml": `metrics:
  threshold_minutes: 2
  thresholds:
    containers_memory_percent_of_host: {}
    container_memory_percent_of_limit: { error: 98 }
    docker_disk_growth_per_day_bytes: { warning: 20MB }
    host_cpu_percent:
`,
	})
	if err != nil {
		t.Fatal(err)
	}
	other := c.Thresholds("other")
	want := Thresholds{Minutes: 5, Limits: []Limit{
		{Name: ThresholdHostMemory, Warning: 80, WarningText: "80"},
		{Name: ThresholdHostCPU, Warning: 85, Error: 95, WarningText: "85", ErrorText: "95"},
		{Name: ThresholdDockerDisk, Warning: 200e9, Error: 1.5 * (1 << 40), WarningText: "200GB", ErrorText: "1.5 TiB"},
	}}
	if !reflect.DeepEqual(other, want) {
		t.Errorf("a host without a site\n%+v\nwant\n%+v", other, want)
	}
	nas := c.Thresholds("nas")
	if nas.Minutes != 10 {
		t.Errorf("minutes of the site: %d", nas.Minutes)
	}
	// The entry of the site takes the place of the global one as a whole: no error.
	if l, _ := nas.Of(ThresholdHostCPU); l.Warning != 70.5 || l.Error != 0 {
		t.Errorf("site: %+v", l)
	}
	pi := c.Thresholds("pi")
	if pi.Minutes != 2 {
		t.Errorf("minutes of the agent: %d", pi.Minutes)
	}
	if _, ok := pi.Of(ThresholdHostMemory); ok {
		t.Error("an empty entry did not turn the threshold off")
	}
	if l, _ := pi.Of(ThresholdContainerMemory); l.Error != 98 || l.Warning != 0 {
		t.Errorf("agent: %+v", l)
	}
	if l, _ := pi.Of(ThresholdDockerGrowth); l.Warning != 20e6 {
		t.Errorf("bytes of the agent: %+v", l)
	}
	// An empty entry counts as missing, as everywhere in the file: the threshold of the site.
	if l, _ := pi.Of(ThresholdHostCPU); l.Warning != 70.5 {
		t.Errorf("an empty entry: %+v", l)
	}
	// A very small share is written short in the text of a finding.
	tiny, err := FromFiles(map[string]string{"_rosdock.yml": "metrics:\n  thresholds:\n    host_cpu_percent: { warning: 1e-300, error: 99.99999999 }\n"})
	if err != nil {
		t.Fatal(err)
	}
	if l, _ := tiny.Thresholds("x").Of(ThresholdHostCPU); l.WarningText != "1e-300" || l.ErrorText != "99.99999999" {
		t.Errorf("texts %q %q", l.WarningText, l.ErrorText)
	}
	if got := Empty().Thresholds("x"); got.Minutes != DefaultThresholdMinutes || len(got.Limits) != 0 {
		t.Errorf("without a file: %+v", got)
	}

	for _, bad := range []string{
		"metrics:\n  threshold_minutes: 0\n",
		"metrics:\n  threshold_minutes: 1441\n",
		"metrics:\n  thresholds:\n    host_cpu_percent: { warning: 0 }\n",
		"metrics:\n  thresholds:\n    host_cpu_percent: { warning: 100 }\n",
		"metrics:\n  thresholds:\n    host_cpu_percent: { warning: 90, error: 90 }\n",
		"metrics:\n  thresholds:\n    host_cpu_percent: { warning: .nan }\n",
		"metrics:\n  thresholds:\n    host_cpu_percent: { warning: high }\n",
		"metrics:\n  thresholds:\n    docker_disk_bytes: { warning: 200 GBs }\n",
		"metrics:\n  thresholds:\n    docker_disk_bytes: { warning: -5GB }\n",
		"metrics:\n  thresholds:\n    docker_disk_bytes: { warning: 200 }\n",
		"metrics:\n  thresholds:\n    docker_disk_bytes: { warning: '200' }\n",
		"metrics:\n  thresholds:\n    docker_disk_bytes: { warning: 0GB }\n",
		"metrics:\n  thresholds:\n    docker_disk_bytes: { warning: 300GB, error: 200GB }\n",
		"metrics:\n  thresholds:\n    disk_free_percent: { warning: 10 }\n",
		"metrics:\n  thresholds:\n    host_cpu_percent: { warn: 10 }\n",
		"sites:\n  home:\n    metrics:\n      threshold_minutes: -1\n",
	} {
		if _, err := FromFiles(map[string]string{"_rosdock.yml": bad}); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
	if _, err := FromFiles(map[string]string{"pi/_rosdock.yml": "metrics:\n  thresholds:\n    host_cpu_percent: { error: 101 }\n"}); err == nil {
		t.Error("the file of an agent with a share above 100 was read")
	}
}

func TestParseBytes(t *testing.T) {
	for in, want := range map[string]float64{"1B": 1, "512B": 512, "2kB": 2000, "2KB": 2000, "3 MB": 3e6, "200GB": 200e9,
		"1TB": 1e12, "1KiB": 1024, "1MiB": 1 << 20, "20GiB": 20 << 30, "0.5TiB": 1 << 39, "1048576TiB": 1 << 60} {
		if got, err := ParseBytes(in); err != nil || got != want {
			t.Errorf("%q: %v %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "GB", "1 gb", "1GB ", "1e9", "1,5GB", "0.1B", "2000000PB", "1  GB", "1", "200", "1048577TiB", "0B"} {
		if _, err := ParseBytes(bad); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
}
