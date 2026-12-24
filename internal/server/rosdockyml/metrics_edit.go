package rosdockyml

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// The forms of the thresholds (D-174, step 6b) write the key metrics one level at a time: the
// global file, a site in it, the file of an agent. A level without minutes and thresholds loses
// the key; comments and the order of the other keys stay (D-48), the key metrics itself is
// written anew.

// MetricsSettings are the key metrics of one level as a form shows and writes it.
type MetricsSettings struct {
	// ThresholdMinutes is 0 where the level does not set it.
	ThresholdMinutes int `json:"threshold_minutes"`
	// Thresholds by name: a name without an entry takes the one of the level above, an entry
	// with neither warning nor error turns it off.
	Thresholds map[string]LimitSettings `json:"thresholds"`
}

// LimitSettings are the two levels of a threshold as written: a share such as 85, a size such
// as 200GB; "" where the level is not set.
type LimitSettings struct {
	Warning string `json:"warning"`
	Error   string `json:"error"`
}

// percentNames are the thresholds in percent; the others are sizes.
var percentNames = []string{ThresholdContainerMemory, ThresholdHostMemory, ThresholdHostCPU}

// IsPercent tells whether a threshold is a share in percent, not a size.
func IsPercent(name string) bool { return slices.Contains(percentNames, name) }

func settingsOf(l metricsLevel) MetricsSettings {
	out := MetricsSettings{ThresholdMinutes: l.minutes, Thresholds: map[string]LimitSettings{}}
	for n, v := range l.limits {
		out.Thresholds[n] = LimitSettings{Warning: v.WarningText, Error: v.ErrorText}
	}
	return out
}

// GlobalMetrics returns the key metrics of the global file.
func (c *Config) GlobalMetrics() MetricsSettings { return settingsOf(c.metrics.global) }

// SiteMetrics returns the key metrics of a site in the global file.
func (c *Config) SiteMetrics(site string) MetricsSettings { return settingsOf(c.metrics.site[site]) }

// AgentMetrics returns the key metrics of the file of an agent.
func (c *Config) AgentMetrics(agent string) MetricsSettings {
	return settingsOf(c.metrics.agent[agent])
}

// yaml returns the key as it is written into a file, checked like a file; nil when the level
// sets nothing.
func (m MetricsSettings) yaml() (*metricsYAML, error) {
	for n := range m.Thresholds {
		if !slices.Contains(ThresholdNames, n) {
			return nil, fmt.Errorf("metrics.thresholds: no threshold %q", n)
		}
	}
	if m.ThresholdMinutes == 0 && len(m.Thresholds) == 0 {
		return nil, nil
	}
	out := &metricsYAML{}
	if m.ThresholdMinutes != 0 {
		out.ThresholdMinutes = &m.ThresholdMinutes
	}
	if len(m.Thresholds) > 0 {
		t := &thresholdsYAML{}
		for n, l := range m.Thresholds {
			if IsPercent(n) {
				p := &PercentLimits{}
				var err error
				if p.Warning, err = share(n, "warning", l.Warning); err != nil {
					return nil, err
				}
				if p.Error, err = share(n, "error", l.Error); err != nil {
					return nil, err
				}
				switch n {
				case ThresholdContainerMemory:
					t.ContainerMemory = p
				case ThresholdHostMemory:
					t.HostMemory = p
				default:
					t.HostCPU = p
				}
				continue
			}
			b := &ByteLimits{Warning: size(l.Warning), Error: size(l.Error)}
			if n == ThresholdDockerDisk {
				t.DockerDisk = b
			} else {
				t.DockerGrowth = b
			}
		}
		out.Thresholds = t
	}
	if _, err := out.compile(); err != nil {
		return nil, err
	}
	return out, nil
}

// share reads a share as a form writes it; a comma counts as the point.
func share(name, key, s string) (*float64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	v, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
	if err != nil {
		return nil, fmt.Errorf("metrics.thresholds.%s.%s: a share above 0 and below 100", name, key)
	}
	return &v, nil
}

func size(s string) *string {
	if s = strings.TrimSpace(s); s == "" {
		return nil
	}
	return &s
}

// node writes the key: threshold_minutes, then the thresholds in their fixed order, each on
// one line.
func (m *metricsYAML) node() *yaml.Node {
	out := &yaml.Node{Kind: yaml.MappingNode}
	if m.ThresholdMinutes != nil {
		out.Content = append(out.Content, scalar("threshold_minutes"), &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(*m.ThresholdMinutes)})
	}
	if m.Thresholds == nil {
		return out
	}
	t := &yaml.Node{Kind: yaml.MappingNode}
	entry := func(name string, warning, err *yaml.Node) {
		e := &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle}
		for _, x := range []struct {
			key string
			v   *yaml.Node
		}{{"warning", warning}, {"error", err}} {
			if x.v != nil {
				e.Content = append(e.Content, scalar(x.key), x.v)
			}
		}
		t.Content = append(t.Content, scalar(name), e)
	}
	number := func(v *float64) *yaml.Node {
		if v == nil {
			return nil
		}
		// Plain, so that 85 stays 85 and not 85.0; the server reads an integer as a share too.
		return &yaml.Node{Kind: yaml.ScalarNode, Value: strconv.FormatFloat(*v, 'g', -1, 64)}
	}
	text := func(v *string) *yaml.Node {
		if v == nil {
			return nil
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: *v}
	}
	y := m.Thresholds
	for _, p := range []struct {
		name string
		v    *PercentLimits
	}{{ThresholdContainerMemory, y.ContainerMemory}, {ThresholdHostMemory, y.HostMemory}, {ThresholdHostCPU, y.HostCPU}} {
		if p.v != nil {
			entry(p.name, number(p.v.Warning), number(p.v.Error))
		}
	}
	for _, b := range []struct {
		name string
		v    *ByteLimits
	}{{ThresholdDockerDisk, y.DockerDisk}, {ThresholdDockerGrowth, y.DockerGrowth}} {
		if b.v != nil {
			entry(b.name, text(b.v.Warning), text(b.v.Error))
		}
	}
	out.Content = append(out.Content, scalar("thresholds"), t)
	return out
}

// Check checks the settings of a level like a file and returns them as they will be read
// back: the values without spaces, a level without anything empty.
func (m MetricsSettings) Check() (MetricsSettings, error) {
	y, err := m.yaml()
	if err != nil || y == nil {
		return MetricsSettings{Thresholds: map[string]LimitSettings{}}, err
	}
	l, err := y.compile()
	return settingsOf(l), err
}

// putMetrics writes the key metrics of m into the mapping root, or removes it.
func putMetrics(root *yaml.Node, m MetricsSettings) error {
	y, err := m.yaml()
	if err != nil {
		return err
	}
	if y == nil {
		remove(root, "metrics")
		return nil
	}
	n := y.node()
	if old := lookup(root, "metrics"); old != nil {
		*old = *n
	} else {
		root.Content = append(root.Content, scalar("metrics"), n)
	}
	return nil
}

// SetGlobalMetrics returns the global file with the key metrics of m.
func SetGlobalMetrics(data []byte, m MetricsSettings) ([]byte, error) {
	if _, err := parseGlobal(data); err != nil {
		return nil, err
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	if err := putMetrics(root, m); err != nil {
		return nil, err
	}
	return checkedGlobal(finish(data, doc, root))
}

// SetSiteMetrics returns the global file with the key metrics of a site that the file names.
func SetSiteMetrics(data []byte, site string, m MetricsSettings) ([]byte, error) {
	if !SitePattern.MatchString(site) {
		return nil, ErrUnknownSite
	}
	if _, err := m.yaml(); err != nil {
		return nil, err
	}
	g, err := parseGlobal(data)
	if err != nil {
		return nil, err
	}
	if _, ok := g.Sites[site]; !ok {
		return nil, ErrUnknownSite
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	s := child(child(root, "sites", yaml.MappingNode), site, yaml.MappingNode)
	if err := putMetrics(s, m); err != nil {
		return nil, err
	}
	return checkedGlobal(dump(doc))
}

// SetAgentMetrics returns the file of an agent with the key metrics of m.
func SetAgentMetrics(data []byte, m MetricsSettings) ([]byte, error) {
	if _, err := parseAgent(data); err != nil {
		return nil, err
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	if err := putMetrics(root, m); err != nil {
		return nil, err
	}
	return checkedAgent(finish(data, doc, root))
}

// Counts are the thresholds a level sets and those it turns off, for the audit log.
func (m MetricsSettings) Counts() (set, off int) {
	for _, l := range m.Thresholds {
		if l.Warning == "" && l.Error == "" {
			off++
		} else {
			set++
		}
	}
	return set, off
}
