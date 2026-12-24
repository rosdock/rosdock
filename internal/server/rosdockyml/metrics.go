package rosdockyml

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
)

// The thresholds of the metrics (prompt 6.22, D-174, step 6a): limits at every level (the
// global file, a site, the file of an agent) that make findings while the values stay above
// them for a while. Without an entry there is no threshold (6.19: a rule checks only what is
// set).

// The names of the thresholds, as keys under metrics.thresholds.
const (
	ThresholdContainerMemory = "container_memory_percent_of_limit" // a container, of its own limit
	ThresholdHostMemory      = "containers_memory_percent_of_host" // the containers of a host, of its memory
	ThresholdHostCPU         = "host_cpu_percent"                  // the containers of a host, of all its CPUs (D-174)
	ThresholdDockerDisk      = "docker_disk_bytes"                 // the space Docker takes: images, containers, volumes, build cache
	ThresholdDockerGrowth    = "docker_disk_growth_per_day_bytes"  // how much of it was added in 24 hours
)

// ThresholdNames are the names of the thresholds in a fixed order.
var ThresholdNames = []string{ThresholdContainerMemory, ThresholdHostMemory, ThresholdHostCPU, ThresholdDockerDisk, ThresholdDockerGrowth}

// Limits of threshold_minutes.
const (
	DefaultThresholdMinutes = 5
	MaxThresholdMinutes     = 1440
)

// metricsYAML is the key metrics as written, at each level.
type metricsYAML struct {
	ThresholdMinutes *int            `yaml:"threshold_minutes"`
	Thresholds       *thresholdsYAML `yaml:"thresholds"`
}

// thresholdsYAML is metrics.thresholds. An entry without warning and error at a level ({})
// turns the threshold of the levels above it off; an empty entry (null) counts as missing, as
// everywhere in the file.
type thresholdsYAML struct {
	ContainerMemory *PercentLimits `yaml:"container_memory_percent_of_limit"`
	HostMemory      *PercentLimits `yaml:"containers_memory_percent_of_host"`
	HostCPU         *PercentLimits `yaml:"host_cpu_percent"`
	DockerDisk      *ByteLimits    `yaml:"docker_disk_bytes"`
	DockerGrowth    *ByteLimits    `yaml:"docker_disk_growth_per_day_bytes"`
}

// PercentLimits are a threshold in percent, as written.
type PercentLimits struct {
	Warning *float64 `yaml:"warning"`
	Error   *float64 `yaml:"error"`
}

// ByteLimits are a threshold in bytes, as written: a number with a unit such as 200GB or
// 20GiB.
type ByteLimits struct {
	Warning *string `yaml:"warning"`
	Error   *string `yaml:"error"`
}

// Limit is a threshold in effect for a host. A level that is not set is 0; Text is the limit
// as written, for the text of a finding.
type Limit struct {
	Name        string
	Warning     float64
	Error       float64
	WarningText string
	ErrorText   string
}

// Thresholds are the thresholds in effect for a host.
type Thresholds struct {
	// Minutes is how long a value must stay above a limit before a finding comes.
	Minutes int
	Limits  []Limit // only those set, in the order of ThresholdNames
}

// Of returns the limit of name, false if it is not set.
func (t Thresholds) Of(name string) (Limit, bool) {
	for _, l := range t.Limits {
		if l.Name == name {
			return l, true
		}
	}
	return Limit{}, false
}

// bytesPattern is a number of bytes with its unit: B, kB/KB, MB, GB, TB (powers of 1000, as
// Docker shows them) and KiB, MiB, GiB, TiB (powers of 1024). The unit is needed, so that a
// number alone, which YAML reads as a number and the schemas refuse, is refused here as well.
var bytesPattern = regexp.MustCompile(`^([0-9]{1,15}(?:\.[0-9]{1,6})?) ?(B|[kK]B|MB|GB|TB|KiB|MiB|GiB|TiB)$`)

// BytesPattern is bytesPattern for the schemas.
const BytesPattern = `^[0-9]{1,15}(\.[0-9]{1,6})? ?(B|[kK]B|MB|GB|TB|KiB|MiB|GiB|TiB)$`

var byteUnits = map[string]float64{"B": 1, "kB": 1e3, "KB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12,
	"KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30, "TiB": 1 << 40}

// ParseBytes reads a number of bytes as written in a threshold, such as 200GB.
func ParseBytes(s string) (float64, error) {
	m := bytesPattern.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("%q is not a size such as 200GB or 20GiB", s)
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not a size such as 200GB or 20GiB", s)
	}
	v := n * byteUnits[m[2]]
	if v < 1 || v > 1<<60 {
		return 0, fmt.Errorf("%q: from 1 byte to 1 EiB", s)
	}
	return v, nil
}

// percentLimit checks and reads a threshold in percent.
func percentLimit(name string, p *PercentLimits) (Limit, error) {
	l := Limit{Name: name}
	for _, x := range []struct {
		key  string
		v    *float64
		out  *float64
		text *string
	}{{"warning", p.Warning, &l.Warning, &l.WarningText}, {"error", p.Error, &l.Error, &l.ErrorText}} {
		if x.v == nil {
			continue
		}
		if math.IsNaN(*x.v) || *x.v <= 0 || *x.v >= 100 {
			return l, fmt.Errorf("metrics.thresholds.%s.%s: a share above 0 and below 100", name, x.key)
		}
		*x.out = *x.v
		*x.text = percentText(*x.v)
	}
	return l, orderLimits(l)
}

// percentText is a share for the text of a finding, exact; a very small one, such as 1e-300,
// with an exponent instead of hundreds of zeros.
func percentText(v float64) string {
	if t := strconv.FormatFloat(v, 'f', -1, 64); len(t) <= 10 {
		return t
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// byteLimit checks and reads a threshold in bytes.
func byteLimit(name string, b *ByteLimits) (Limit, error) {
	l := Limit{Name: name}
	for _, x := range []struct {
		key  string
		v    *string
		out  *float64
		text *string
	}{{"warning", b.Warning, &l.Warning, &l.WarningText}, {"error", b.Error, &l.Error, &l.ErrorText}} {
		if x.v == nil {
			continue
		}
		v, err := ParseBytes(*x.v)
		if err != nil {
			return l, fmt.Errorf("metrics.thresholds.%s.%s: %v", name, x.key, err)
		}
		*x.out, *x.text = v, *x.v
	}
	return l, orderLimits(l)
}

func orderLimits(l Limit) error {
	if l.Warning > 0 && l.Error > 0 && l.Warning >= l.Error {
		return fmt.Errorf("metrics.thresholds.%s: warning must be below error", l.Name)
	}
	return nil
}

// limits returns the entries written at one level by name; nil for a name without an entry.
func (t *thresholdsYAML) limits() (map[string]Limit, error) {
	out := map[string]Limit{}
	if t == nil {
		return out, nil
	}
	for _, p := range []struct {
		name string
		v    *PercentLimits
	}{{ThresholdContainerMemory, t.ContainerMemory}, {ThresholdHostMemory, t.HostMemory}, {ThresholdHostCPU, t.HostCPU}} {
		if p.v != nil {
			l, err := percentLimit(p.name, p.v)
			if err != nil {
				return nil, err
			}
			out[p.name] = l
		}
	}
	for _, b := range []struct {
		name string
		v    *ByteLimits
	}{{ThresholdDockerDisk, t.DockerDisk}, {ThresholdDockerGrowth, t.DockerGrowth}} {
		if b.v != nil {
			l, err := byteLimit(b.name, b.v)
			if err != nil {
				return nil, err
			}
			out[b.name] = l
		}
	}
	return out, nil
}

// metricsLevel is the key metrics of one level, checked.
type metricsLevel struct {
	minutes int              // 0: not set at this level
	limits  map[string]Limit // by name; an entry without warning and error turns it off
}

func (m *metricsYAML) compile() (metricsLevel, error) {
	if m == nil {
		return metricsLevel{}, nil
	}
	out := metricsLevel{}
	if m.ThresholdMinutes != nil {
		if *m.ThresholdMinutes < 1 || *m.ThresholdMinutes > MaxThresholdMinutes {
			return out, fmt.Errorf("metrics.threshold_minutes: 1 to %d", MaxThresholdMinutes)
		}
		out.minutes = *m.ThresholdMinutes
	}
	var err error
	out.limits, err = m.Thresholds.limits()
	return out, err
}

// metricsSettings are the keys metrics of all files, by level.
type metricsSettings struct {
	global metricsLevel
	site   map[string]metricsLevel
	agent  map[string]metricsLevel
}

// deriveMetrics collects the keys metrics. The files are checked already.
func (c *Config) deriveMetrics(g *global, agents map[string]*agentFile) {
	m := &c.metrics
	m.site, m.agent = map[string]metricsLevel{}, map[string]metricsLevel{}
	if g != nil {
		m.global, _ = g.Metrics.compile()
		for name, s := range g.Sites {
			if s.Metrics != nil {
				m.site[name], _ = s.Metrics.compile()
			}
		}
	}
	for agent, a := range agents {
		if a.Metrics != nil {
			m.agent[agent], _ = a.Metrics.compile()
		}
	}
}

// Thresholds returns the thresholds of a host (6.22): each threshold and threshold_minutes from
// the most specific level that writes it, the file of the agent, else its site, else the global
// file; 5 minutes without any.
func (c *Config) Thresholds(agent string) Thresholds {
	levels := []metricsLevel{c.metrics.global, c.metrics.site[c.SiteOf[agent]], c.metrics.agent[agent]}
	out := Thresholds{Minutes: DefaultThresholdMinutes}
	set := map[string]Limit{}
	for _, l := range levels {
		if l.minutes > 0 {
			out.Minutes = l.minutes
		}
		for n, v := range l.limits {
			set[n] = v
		}
	}
	for _, n := range ThresholdNames {
		if l, ok := set[n]; ok && (l.Warning > 0 || l.Error > 0) {
			out.Limits = append(out.Limits, l)
		}
	}
	return out
}
