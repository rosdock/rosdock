package netview

import (
	"net/netip"
	"slices"
	"sort"
	"strings"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/routes"
)

// Kinds of networks besides the purposes of ip_plan.
const (
	KindStack  = "stack"  // any other network
	KindHost   = "host"   // the network host
	KindSystem = "system" // bridge and none
)

// Roles of containers (labels rosdock.role and rosdock.hub, prompt 2.1).
const (
	RoleEntry  = "entry"
	RoleHub    = "hub"
	RoleEgress = "egress"
)

// Where the colour of a network comes from (6.21: the first wins).
const (
	ColorFromAgent   = "agent"   // UI, this host
	ColorFromGlobal  = "global"  // UI, all hosts
	ColorFromLabel   = "label"   // rosdock.color at the network
	ColorFromPurpose = "purpose" // the colour of its purpose
	ColorFromAuto    = "auto"    // the palette (D-83)
)

// Labels rosdock reads here.
const (
	LabelProject = "com.docker.compose.project"
	LabelService = "com.docker.compose.service"
	LabelRole    = "rosdock.role"
	LabelHub     = "rosdock.hub"
	LabelColor   = "rosdock.color"
)

// Model is the prepared view of one host.
type Model struct {
	Purposes   []PurposeInfo `json:"purposes"`
	Networks   []Network     `json:"networks"`
	Containers []Container   `json:"containers"`
	Internet   Internet      `json:"internet"`
}

// PurposeInfo is a purpose as the graph and the IP plan show it.
type PurposeInfo struct {
	Name      string `json:"name"`
	Label     string `json:"label"`
	CIDR      string `json:"cidr"`
	Pattern   string `json:"pattern"`
	Hub       string `json:"hub,omitempty"`
	Color     string `json:"color"`
	TextColor string `json:"text_color"`
}

// Network is a network with its place in the plan.
type Network struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Project     string   `json:"project,omitempty"`
	Driver      string   `json:"driver"`
	Internal    bool     `json:"internal,omitzero"`
	Subnets     []string `json:"subnets"`
	Purpose     string   `json:"purpose"`           // a purpose, stack, host or system (D-67)
	Service     string   `json:"service,omitempty"` // the service in the name of a purpose network
	Hub         string   `json:"hub,omitempty"`     // the member that is its hub; none is guessed (D-67)
	Color       string   `json:"color"`
	ColorSource string   `json:"color_source"`
	TextColor   string   `json:"text_color"`
	Members     []string `json:"members"` // container names, sorted
	// Names are the aliases and extra_hosts entries that lead to a member (D-124).
	Names []NetName `json:"names,omitzero"`
}

// Container is a container as the graph needs it.
type Container struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Project     string          `json:"project,omitempty"`
	Service     string          `json:"service,omitempty"`
	Image       string          `json:"image"`
	State       string          `json:"state"`
	Health      string          `json:"health,omitempty"`
	Role        string          `json:"role,omitempty"`
	Shares      string          `json:"shares,omitempty"` // network_mode container:<name>
	NetworkMode string          `json:"network_mode,omitempty"`
	Networks    []Endpoint      `json:"networks"`
	Ports       []protocol.Port `json:"ports"`
	Outbound    Outbound        `json:"outbound"`
	Reach       *Reach          `json:"reach,omitempty"`   // nil: reached only on the host
	Sleeping    bool            `json:"sleeping,omitzero"` // stopped, Sablier starts it on demand (D-70)
}

// Endpoint is the membership of a container in a network.
type Endpoint struct {
	Network string `json:"network"`
	IPv4    string `json:"ipv4,omitempty"`
	IPv6    string `json:"ipv6,omitempty"`
}

// Build prepares the objects of a host with the settings of the repository and its routes
// (A4.3.1). objs may be nil (no state yet), rh too (no routes).
func Build(agent string, objs *protocol.StateObjects, cfg *rosdockyml.Config, rh *routes.Host) *Model {
	plan := cfg.IPPlan()
	m := &Model{Purposes: purposeInfos(plan), Networks: []Network{}, Containers: []Container{}}
	if objs == nil {
		m.Internet = Internet{Internet: cfg.Internet(agent)}
		return m
	}
	members := map[string][]string{}
	for _, c := range objs.Containers {
		mc := Container{ID: c.ID, Name: c.Name, Project: c.Labels[LabelProject], Service: c.Labels[LabelService], Image: c.Image,
			State: c.State, Health: c.Health, Role: roleOf(c, plan, rh), NetworkMode: c.NetworkMode, Networks: []Endpoint{}, Ports: c.Ports}
		if mc.Ports == nil {
			mc.Ports = []protocol.Port{}
		}
		if s, ok := strings.CutPrefix(c.NetworkMode, "container:"); ok {
			mc.Shares = s
		}
		for _, e := range c.Networks {
			mc.Networks = append(mc.Networks, Endpoint{Network: e.Network, IPv4: e.IPv4, IPv6: e.IPv6})
			members[e.Network] = append(members[e.Network], c.Name)
		}
		m.Containers = append(m.Containers, mc)
	}
	sort.Slice(m.Containers, func(i, j int) bool { return m.Containers[i].Name < m.Containers[j].Name })
	roles := map[string]string{}
	for _, c := range m.Containers {
		roles[c.Name] = c.Role
	}
	for _, n := range objs.Networks {
		mn := Network{ID: n.ID, Name: n.Name, Project: n.Labels[LabelProject], Driver: n.Driver, Internal: n.Internal,
			Subnets: []string{}, Members: slices.Sorted(slices.Values(members[n.Name]))}
		if mn.Members == nil {
			mn.Members = []string{}
		}
		var subnets []netip.Prefix
		for _, s := range n.Subnets {
			mn.Subnets = append(mn.Subnets, s.Subnet)
			if p, err := netip.ParsePrefix(s.Subnet); err == nil {
				subnets = append(subnets, p.Masked())
			}
		}
		mn.Purpose = PurposeOf(n.Name, subnets, plan)
		if p := purpose(plan, mn.Purpose); p != nil {
			mn.Service = p.ServiceOf(n.Name)
			mn.Hub = hubOf(p, mn.Service, mn.Members, roles)
		}
		mn.Color, mn.ColorSource = colorOf(agent, n, mn.Purpose, plan, cfg)
		mn.TextColor = TextOn(mn.Color)
		m.Networks = append(m.Networks, mn)
	}
	sort.Slice(m.Networks, func(i, j int) bool { return m.Networks[i].Name < m.Networks[j].Name })
	internetOf(m, objs, cfg, agent, rh)
	namesOf(m, objs, rh)
	return m
}

func purposeInfos(plan *rosdockyml.IPPlan) []PurposeInfo {
	out := []PurposeInfo{}
	for _, p := range plan.Purposes {
		c := p.Color
		if c == "" {
			c = FamilyColor(p.Name)
		}
		out = append(out, PurposeInfo{Name: p.Name, Label: p.Label, CIDR: p.CIDR.String(), Pattern: p.Pattern, Hub: p.Hub, Color: c, TextColor: TextOn(c)})
	}
	return out
}

func purpose(plan *rosdockyml.IPPlan, name string) *rosdockyml.Purpose {
	for i := range plan.Purposes {
		if plan.Purposes[i].Name == name {
			return &plan.Purposes[i]
		}
	}
	return nil
}

// PurposeOf returns the kind of a network (D-67): host and system by name; a purpose whose
// range holds one of its IPv4 subnets, where a purpose with a pattern set counts only for
// names that match it and comes first; else stack.
func PurposeOf(name string, subnets []netip.Prefix, plan *rosdockyml.IPPlan) string {
	switch name {
	case "host":
		return KindHost
	case "bridge", "none":
		return KindSystem
	}
	for _, strict := range []bool{true, false} {
		for i := range plan.Purposes {
			p := &plan.Purposes[i]
			if p.Strict != strict || (strict && p.ServiceOf(name) == "") {
				continue
			}
			for _, s := range subnets {
				if s.Addr().Is4() && s.Bits() >= p.CIDR.Bits() && p.CIDR.Contains(s.Addr()) {
					return p.Name
				}
			}
		}
	}
	return KindStack
}

// roleOf returns the role of a container: the label rosdock.role (entry, hub, egress), the
// label rosdock.hub=true, a recognised reverse proxy as entry (D-73), or the name of a
// purpose's hub without {service}.
func roleOf(c protocol.Container, plan *rosdockyml.IPPlan, rh *routes.Host) string {
	switch r := c.Labels[LabelRole]; r {
	case RoleEntry, RoleHub, RoleEgress:
		return r
	}
	if strings.EqualFold(c.Labels[LabelHub], "true") {
		return RoleHub
	}
	if rh != nil && rh.IsProxy(c.Name) {
		return RoleEntry
	}
	for _, p := range plan.Purposes {
		if p.Hub != "" && !strings.Contains(p.Hub, "{service}") && p.Hub == c.Name {
			return RoleHub
		}
	}
	return ""
}

// hubOf returns the member that is the hub of a purpose network (D-67): the container the
// purpose names, with {service} from the network name; else a member with a role, the first
// by name. Without either the network has no hub and is drawn as a line between stacks.
func hubOf(p *rosdockyml.Purpose, service string, members []string, roles map[string]string) string {
	if p.Hub != "" && (service != "" || !strings.Contains(p.Hub, "{service}")) {
		if want := p.HubOf(service); slices.Contains(members, want) {
			return want
		}
	}
	for _, name := range members { // sorted
		if roles[name] != "" {
			return name
		}
	}
	return ""
}

// colorOf returns the colour of a network and its source (6.21): the UI for this host, the
// UI for all hosts, the label rosdock.color, the purpose, the palette.
func colorOf(agent string, n protocol.Network, kind string, plan *rosdockyml.IPPlan, cfg *rosdockyml.Config) (string, string) {
	if c, scope := cfg.NetworkColor(agent, n.Name); c != "" {
		if scope == rosdockyml.ColorAgent {
			return c, ColorFromAgent
		}
		return c, ColorFromGlobal
	}
	if c, err := rosdockyml.CheckColor(n.Labels[LabelColor]); err == nil {
		return c, ColorFromLabel
	}
	if p := purpose(plan, kind); p != nil && p.Color != "" {
		return p.Color, ColorFromPurpose
	}
	return AutoColor(n.Labels[LabelProject], n.Name), ColorFromAuto
}
