package rosdockyml

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

// The settings of the IP plan and the graph (prompt 2.1) live in the global file, not in
// variables (D-92): ip_plan replaces ROSDOCK_NET_*, graph replaces the two ROSDOCK_UI_*
// settings of the old version. network_colors (6.21) can be global or per agent.

// IPPlanSettings is the key ip_plan as written in the file and sent by the UI.
type IPPlanSettings struct {
	ForbiddenCIDRs     []string          `yaml:"forbidden_cidrs,omitempty" json:"forbidden_cidrs"`
	LegacyNetwork      string            `yaml:"legacy_network,omitempty" json:"legacy_network"`
	StackCIDR          string            `yaml:"stack_cidr,omitempty" json:"stack_cidr"`
	StackReservedCIDRs []string          `yaml:"stack_reserved_cidrs,omitempty" json:"stack_reserved_cidrs"`
	Purposes           []PurposeSettings `yaml:"purposes,omitempty" json:"purposes"`
}

// PurposeSettings is one purpose of hub networks; the order of the list is the order of the
// columns, colours and lanes (old ROSDOCK_NET_ORDER).
type PurposeSettings struct {
	Name    string `yaml:"name" json:"name"`
	CIDR    string `yaml:"cidr" json:"cidr"`
	Pattern string `yaml:"pattern,omitempty" json:"pattern"`
	Hub     string `yaml:"hub,omitempty" json:"hub"`
	Label   string `yaml:"label,omitempty" json:"label"`
	Color   string `yaml:"color,omitempty" json:"color"`
}

// IPPlan is ip_plan, checked and ready to use.
type IPPlan struct {
	ForbiddenCIDRs     []netip.Prefix `json:"forbidden_cidrs"`
	LegacyNetwork      string         `json:"legacy_network,omitempty"`
	StackCIDR          netip.Prefix   `json:"stack_cidr"` // the zero prefix if not set (D-95)
	StackReservedCIDRs []netip.Prefix `json:"stack_reserved_cidrs"`
	Purposes           []Purpose      `json:"purposes"`
}

// Purpose is one purpose of hub networks (D-67).
type Purpose struct {
	Name string       `json:"name"`
	CIDR netip.Prefix `json:"cidr"`
	// Pattern is the name of the purpose's networks, with {service} for the service; {hub}
	// is already replaced by Name. Without a pattern in the file it is "{service}_<name>".
	Pattern string `json:"pattern"`
	// Strict: the pattern was set in the file, so a network must match it as well as lie in
	// the range (D-67: a name pattern counts only when set).
	Strict bool   `json:"pattern_set"`
	Hub    string `json:"hub,omitempty"`   // container name of the hub, may contain {service}
	Label  string `json:"label"`           // Name if not set
	Color  string `json:"color,omitempty"` // "" = automatic (6.21)
}

// GraphSettings is the key graph.
type GraphSettings struct {
	// CollapseNetworksAt: a card with more networks shows them folded (old ROSDOCK_COLLAPSE_AT).
	CollapseNetworksAt int `json:"collapse_networks_at"`
	// LinesMaxMembers: lines to networks with more members only when the card is selected; 0
	// shows all lines (old ROSDOCK_LINES_MAX_MEMBERS).
	LinesMaxMembers int `json:"lines_max_members"`
}

// DefaultGraph is graph without the key.
var DefaultGraph = GraphSettings{CollapseNetworksAt: 10, LinesMaxMembers: 0}

type graphYAML struct {
	CollapseNetworksAt *int `yaml:"collapse_networks_at"`
	LinesMaxMembers    *int `yaml:"lines_max_members"`
}

// Limits of the settings.
const (
	MaxPurposes      = 16
	MaxCIDRs         = 64
	MaxNetworkColors = 1000
	MaxLabelRunes    = 40
)

var (
	purposeName  = regexp.MustCompile(`^[a-z][a-z0-9]{0,15}$`)
	networkName  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	patternChars = regexp.MustCompile(`^[a-z0-9_.-]*$`)
	hubChars     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	hexColor     = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

// reservedPurposes are the kinds of networks the graph knows by itself.
var reservedPurposes = []string{"stack", "host", "system", "shares", "none", "entry", "gate", "internet", "egress"}

// NetworkName reports whether s can be the name of a Docker network.
func NetworkName(s string) bool { return networkName.MatchString(s) }

// CheckColor accepts a colour as #rrggbb and returns it in lower case.
func CheckColor(s string) (string, error) {
	if !hexColor.MatchString(s) {
		return "", errors.New("a colour is written as #rrggbb")
	}
	return strings.ToLower(s), nil
}

// prefix reads a range written in its shortest form, such as 10.12.0.0/16.
func prefix(s string, v4 bool) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("%q is not a range such as 10.12.0.0/16", s)
	}
	if p != p.Masked() {
		return netip.Prefix{}, fmt.Errorf("%q: write the range as %s", s, p.Masked())
	}
	if v4 && !p.Addr().Is4() {
		return netip.Prefix{}, fmt.Errorf("%q: only IPv4", s)
	}
	return p, nil
}

func prefixes(key string, list []string, v4 bool) ([]netip.Prefix, error) {
	if len(list) > MaxCIDRs {
		return nil, fmt.Errorf("%s: at most %d ranges", key, MaxCIDRs)
	}
	out := make([]netip.Prefix, 0, len(list))
	for _, s := range list {
		p, err := prefix(s, v4)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", key, err)
		}
		out = append(out, p)
	}
	return out, nil
}

// Compile checks the settings and returns them ready to use. The messages name the key.
func (s IPPlanSettings) Compile() (*IPPlan, error) {
	p := &IPPlan{LegacyNetwork: s.LegacyNetwork}
	var err error
	if p.ForbiddenCIDRs, err = prefixes("ip_plan.forbidden_cidrs", s.ForbiddenCIDRs, false); err != nil {
		return nil, err
	}
	if s.LegacyNetwork != "" && !NetworkName(s.LegacyNetwork) {
		return nil, fmt.Errorf("ip_plan.legacy_network: %q is not a network name", s.LegacyNetwork)
	}
	if s.StackCIDR != "" {
		if p.StackCIDR, err = prefix(s.StackCIDR, true); err != nil {
			return nil, fmt.Errorf("ip_plan.stack_cidr: %v", err)
		}
		if b := p.StackCIDR.Bits(); b < 14 || b > 24 {
			return nil, errors.New("ip_plan.stack_cidr: from /14 to /24")
		}
	}
	if p.StackReservedCIDRs, err = prefixes("ip_plan.stack_reserved_cidrs", s.StackReservedCIDRs, true); err != nil {
		return nil, err
	}
	if len(s.Purposes) > MaxPurposes {
		return nil, fmt.Errorf("ip_plan.purposes: at most %d", MaxPurposes)
	}
	seen := map[string]bool{}
	for i, ps := range s.Purposes {
		at := fmt.Sprintf("ip_plan.purposes[%d]", i)
		if !purposeName.MatchString(ps.Name) {
			return nil, fmt.Errorf("%s.name: %q must be a-z and 0-9, starting with a letter, at most 16 characters", at, ps.Name)
		}
		if seen[ps.Name] {
			return nil, fmt.Errorf("%s.name: %s comes twice", at, ps.Name)
		}
		seen[ps.Name] = true
		for _, r := range reservedPurposes {
			if ps.Name == r {
				return nil, fmt.Errorf("%s.name: %s is a kind of network rosdock knows by itself", at, ps.Name)
			}
		}
		at = "ip_plan.purposes." + ps.Name
		cidr, err := prefix(ps.CIDR, true)
		if err != nil {
			return nil, fmt.Errorf("%s.cidr: %v", at, err)
		}
		if b := cidr.Bits(); b < 16 || b > 23 {
			return nil, fmt.Errorf("%s.cidr: from /16 to /23 (D-95)", at)
		}
		pu := Purpose{Name: ps.Name, CIDR: cidr, Hub: ps.Hub, Label: ps.Label, Strict: ps.Pattern != ""}
		pattern := ps.Pattern
		if pattern == "" {
			pattern = "{service}_{hub}"
		}
		if pu.Pattern, err = checkPattern(pattern, ps.Name); err != nil {
			return nil, fmt.Errorf("%s.pattern: %v", at, err)
		}
		if ps.Hub != "" {
			if strings.Count(ps.Hub, "{service}") > 1 || !hubChars.MatchString(strings.ReplaceAll(ps.Hub, "{service}", "x")) {
				return nil, fmt.Errorf("%s.hub: %q is not a container name (with {service} at most once)", at, ps.Hub)
			}
		}
		if utf8.RuneCountInString(ps.Label) > MaxLabelRunes || !utf8.ValidString(ps.Label) || strings.ContainsFunc(ps.Label, isControl) {
			return nil, fmt.Errorf("%s.label: at most %d characters on one line", at, MaxLabelRunes)
		}
		if pu.Label == "" {
			pu.Label = ps.Name
		}
		if ps.Color != "" {
			if pu.Color, err = CheckColor(ps.Color); err != nil {
				return nil, fmt.Errorf("%s.color: %v", at, err)
			}
		}
		p.Purposes = append(p.Purposes, pu)
	}
	return p, nil
}

// checkPattern replaces {hub} by the name of the purpose (D-67) and checks that {service}
// comes exactly once.
func checkPattern(pattern, name string) (string, error) {
	p := strings.ReplaceAll(pattern, "{hub}", name)
	if strings.Count(p, "{service}") != 1 {
		return "", fmt.Errorf("%q must contain {service} exactly once", pattern)
	}
	rest := strings.Replace(p, "{service}", "", 1)
	if len(p) > 64 || !patternChars.MatchString(rest) {
		return "", fmt.Errorf("%q: only a-z, 0-9, _ . - besides {service} and {hub}", pattern)
	}
	return p, nil
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) }

// ServiceOf returns the service in a network name that matches the pattern, or "".
func (p *Purpose) ServiceOf(network string) string {
	before, after, _ := strings.Cut(p.Pattern, "{service}")
	if len(network) <= len(before)+len(after) || !strings.HasPrefix(network, before) || !strings.HasSuffix(network, after) {
		return ""
	}
	return network[len(before) : len(network)-len(after)]
}

// NetworkOf returns the name of the purpose's network for a service.
func (p *Purpose) NetworkOf(service string) string {
	return strings.Replace(p.Pattern, "{service}", service, 1)
}

// HubOf returns the container name of the hub for a service, or "" if the purpose names no
// hub.
func (p *Purpose) HubOf(service string) string {
	return strings.ReplaceAll(p.Hub, "{service}", service)
}

func (g graphYAML) compile() (GraphSettings, error) {
	out := DefaultGraph
	if g.CollapseNetworksAt != nil {
		out.CollapseNetworksAt = *g.CollapseNetworksAt
	}
	if g.LinesMaxMembers != nil {
		out.LinesMaxMembers = *g.LinesMaxMembers
	}
	return out, out.Check()
}

// Check checks the graph settings.
func (g GraphSettings) Check() error {
	if g.CollapseNetworksAt < 1 || g.CollapseNetworksAt > 100 {
		return errors.New("graph.collapse_networks_at: from 1 to 100")
	}
	if g.LinesMaxMembers < 0 || g.LinesMaxMembers > 10000 {
		return errors.New("graph.lines_max_members: from 0 (all lines) to 10000")
	}
	return nil
}

// checkColors checks network_colors of one file and writes the colours in lower case.
func checkColors(m map[string]string) error {
	if len(m) > MaxNetworkColors {
		return fmt.Errorf("network_colors: at most %d networks", MaxNetworkColors)
	}
	for name, c := range m {
		if !NetworkName(name) {
			return fmt.Errorf("network_colors: %q is not a network name", name)
		}
		lc, err := CheckColor(c)
		if err != nil {
			return fmt.Errorf("network_colors.%s: %v", name, err)
		}
		m[name] = lc
	}
	return nil
}

// IPPlan returns the IP plan of the global file; without the key, an empty plan.
func (c *Config) IPPlan() *IPPlan {
	if c.ipPlan == nil {
		return &IPPlan{}
	}
	return c.ipPlan
}

// IPPlanSettings returns ip_plan as written, for the form of the UI.
func (c *Config) IPPlanSettings() IPPlanSettings {
	if g, ok := c.files[GlobalPath].(*global); ok && g.IPPlan != nil {
		return *g.IPPlan
	}
	return IPPlanSettings{}
}

// Graph returns the graph settings.
func (c *Config) Graph() GraphSettings {
	return c.graph
}

// ColorScope says where a colour of a network was set.
type ColorScope string

// Where a network colour comes from (6.21: the UI first).
const (
	ColorAgent  ColorScope = "agent"
	ColorGlobal ColorScope = "global"
)

// NetworkColor returns the colour set in the UI for a network of an agent, and where:
// the agent's file wins over the global one. "" if none is set.
func (c *Config) NetworkColor(agent, network string) (string, ColorScope) {
	if col, ok := c.colorsAgent[agent][network]; ok {
		return col, ColorAgent
	}
	if col, ok := c.colorsGlobal[network]; ok {
		return col, ColorGlobal
	}
	return "", ""
}

// SetIPPlan returns the global file with ip_plan replaced; empty settings remove the key.
func SetIPPlan(data []byte, s IPPlanSettings) ([]byte, error) {
	if _, err := s.Compile(); err != nil {
		return nil, err
	}
	if _, err := parseGlobal(data); err != nil {
		return nil, err
	}
	empty := len(s.ForbiddenCIDRs) == 0 && s.LegacyNetwork == "" && s.StackCIDR == "" && len(s.StackReservedCIDRs) == 0 && len(s.Purposes) == 0
	return checkedGlobal(setKey(data, "ip_plan", s, empty))
}

// SetGraph returns the global file with graph replaced; the defaults remove the key.
func SetGraph(data []byte, g GraphSettings) ([]byte, error) {
	if err := g.Check(); err != nil {
		return nil, err
	}
	if _, err := parseGlobal(data); err != nil {
		return nil, err
	}
	v := map[string]int{"collapse_networks_at": g.CollapseNetworksAt, "lines_max_members": g.LinesMaxMembers}
	return checkedGlobal(setKey(data, "graph", v, g == DefaultGraph))
}

// SetGlobalNetworkColor returns the global file with the colour of a network set, or
// removed if color is "".
func SetGlobalNetworkColor(data []byte, network, color string) ([]byte, error) {
	if _, err := parseGlobal(data); err != nil {
		return nil, err
	}
	return checkedGlobal(setNetworkColor(data, network, color))
}

// SetAgentNetworkColor is SetGlobalNetworkColor for the file of an agent.
func SetAgentNetworkColor(data []byte, network, color string) ([]byte, error) {
	if _, err := parseAgent(data); err != nil {
		return nil, err
	}
	return checkedAgent(setNetworkColor(data, network, color))
}

func setNetworkColor(data []byte, network, color string) ([]byte, error) {
	if !NetworkName(network) {
		return nil, errors.New("invalid network name")
	}
	if color != "" {
		var err error
		if color, err = CheckColor(color); err != nil {
			return nil, err
		}
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	if color == "" {
		if m := lookup(root, "network_colors"); m != nil && m.Kind == yaml.MappingNode {
			remove(m, network)
			if len(m.Content) == 0 {
				remove(root, "network_colors")
			}
		}
		return finish(data, doc, root)
	}
	m := child(root, "network_colors", yaml.MappingNode)
	if len(m.Content)/2 >= MaxNetworkColors && lookup(m, network) == nil {
		return nil, fmt.Errorf("network_colors: at most %d networks", MaxNetworkColors)
	}
	v := &yaml.Node{Kind: yaml.ScalarNode, Value: color, Style: yaml.DoubleQuotedStyle}
	if old := lookup(m, network); old != nil {
		*old = *v
	} else {
		m.Content = append(m.Content, scalar(network), v)
	}
	return dump(doc)
}

// lookup returns the value of key in the mapping m, or nil.
func lookup(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// setKey replaces the value of key in the root mapping with v, or removes the key.
func setKey(data []byte, key string, v any, del bool) ([]byte, error) {
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	if del {
		remove(root, key)
		return finish(data, doc, root)
	}
	var n yaml.Node
	if err := n.Encode(v); err != nil {
		return nil, err
	}
	quoteColors(&n)
	if old := lookup(root, key); old != nil {
		*old = n
	} else {
		root.Content = append(root.Content, scalar(key), &n)
	}
	return dump(doc)
}

// quoteColors writes colours in double quotes, as a person would: # starts a comment.
func quoteColors(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode && strings.HasPrefix(n.Value, "#") {
		n.Style = yaml.DoubleQuotedStyle
	}
	for _, c := range n.Content {
		quoteColors(c)
	}
}

// finish dumps doc; if no key is left, it keeps only the comments at the top of the file.
func finish(data []byte, doc, root *yaml.Node) ([]byte, error) {
	if len(root.Content) > 0 {
		return dump(doc)
	}
	var b strings.Builder
	for line := range strings.SplitSeq(string(data), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			break
		}
		b.WriteString(line + "\n")
	}
	return []byte(b.String()), nil
}
