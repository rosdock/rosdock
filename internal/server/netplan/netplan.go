// Package netplan plans the networks of a new stack into its Compose file (B2.4, D-189, D-95):
// the stack network with the next free /24 of the stack range and a random IPv6 ULA /64, the hub
// networks of the chosen purposes under the number of the stack (internal when new, external
// when the host has them), the label traefik.docker.network when Traefik is a hub, and the
// commands that connect the hubs. Every subnet a copy brings that the host has already, or that
// lies in a forbidden or reserved range, gets a free one, and a network with a fixed name that
// the host has becomes external. Nothing is saved: the result goes back into the editor.
package netplan

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/yamlx"
)

// Host is what the plan needs of the host.
type Host struct {
	Plan *rosdockyml.IPPlan
	// Number is the number of the stack's hub networks: the one it has, else the next free
	// one, 0 when none is left (D-95).
	Number int
	// Networks are the networks of the host by name with their subnets.
	Networks map[string][]netip.Prefix
	// Traefik are the containers of the Traefik proxies of the host.
	Traefik []string
	// Used are the subnets planned for earlier files of the stack; Apply adds those it plans.
	Used []netip.Prefix
}

// Choice is what the person chose.
type Choice struct {
	// Stack is the name of the new stack: {service} of the names of the hub networks, and the
	// project of its stack network <stack>_default.
	Stack string
	// Service is the Compose service that joins the networks; "" plans no networks.
	Service string
	// Purposes are the purposes of the hub networks, by name.
	Purposes []string
	// StackNet asks for the stack network with a subnet of the stack range.
	StackNet bool
}

// Note is a change made or a warning, with its parameters for the text of the interface.
type Note struct {
	Code   string            `json:"code"`
	Params map[string]string `json:"params,omitempty"`
}

// Codes of the notes.
const (
	// Changes.
	NoteJoined      = "net.joined"       // service, networks
	NoteAdded       = "net.added"        // network, subnet
	NoteExternal    = "net.external"     // network: the host has it, so the file uses it
	NoteStackSubnet = "net.stack_subnet" // subnet, ula
	NoteReplaced    = "net.replaced"     // network, old, new
	NoteLabel       = "net.label"        // service, network
	// Warnings.
	NoteMissing      = "net.missing_external" // network: external, but the host does not have it
	NoteNoFree       = "net.no_free"          // network, subnet: taken, and the stack range has no free /24
	NoteRangeFull    = "net.range_full"       // the stack range has no free /24 for the stack network
	NoteTooSmall     = "net.too_small"        // purpose: its range has no block for the number
	NoteFixedAddress = "net.fixed_address"    // network, service: a fixed address in a replaced subnet
	NoteNetworkMode  = "net.network_mode"     // service: network_mode leaves no room for networks
	NoteNoNumber     = "net.no_number"        // no number is free for the hub networks
)

// Result is the plan: the new content when something changed, what changed, warnings, and the
// commands to connect the hubs once the stack runs.
type Result struct {
	Content  string   `json:"content,omitempty"`
	Changes  []Note   `json:"changes"`
	Warnings []Note   `json:"warnings"`
	Connect  []string `json:"connect"`
}

// ErrNoService is returned when the chosen service is not in the file.
var ErrNoService = errors.New("the service is not in the Compose file")

// limits for the Compose file, as for every file of a stack.
var limits = yamlx.Default

// Apply plans the networks into the Compose file data. A file without services is no Compose
// file and comes back unchanged.
func Apply(data []byte, c Choice, h *Host) (Result, error) {
	res := Result{Changes: []Note{}, Warnings: []Note{}, Connect: []string{}}
	doc, err := yamlx.Parse(data, limits)
	if err != nil {
		return res, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return res, errors.New("the Compose file is not a mapping")
	}
	root := doc.Content[0]
	services := lookup(root, "services")
	if services == nil || services.Kind != yaml.MappingNode {
		if c.Service != "" {
			return res, ErrNoService
		}
		return res, nil
	}
	// The service is looked for first, so that a file without it can be planned again without.
	var svc *yaml.Node
	if c.Service != "" {
		if svc = lookup(services, c.Service); svc == nil {
			return res, ErrNoService
		}
	}
	p := planner{h: *h, res: &res, taken: h.taken()}
	known := len(p.taken)
	// What this file takes counts for the next file, also when it changes nothing.
	defer func() { h.Used = append(h.Used, p.taken[known:]...) }()
	changed := p.replace(root, services)
	if svc != nil && p.plan(root, svc, c) {
		changed = true
	}
	if !changed {
		return res, nil
	}
	// Lists indented under their key and long lines kept whole, as Compose files are written.
	out, err := yaml.Dump(doc, yaml.WithIndent(2), yaml.WithCompactSeqIndent(false), yaml.WithLineWidth(-1))
	if err != nil {
		return res, err
	}
	if len(out) > limits.MaxBytes {
		return res, errors.New("the Compose file would become too large")
	}
	res.Content = string(out)
	return res, nil
}

// taken are the subnets the host has and the ranges no new network may use.
func (h Host) taken() []netip.Prefix {
	var out []netip.Prefix
	for _, list := range h.Networks {
		out = append(out, list...)
	}
	if h.Plan != nil {
		out = append(out, h.Plan.ForbiddenCIDRs...)
		out = append(out, h.Plan.StackReservedCIDRs...)
	}
	return append(out, h.Used...)
}

type planner struct {
	h     Host
	res   *Result
	taken []netip.Prefix
}

func (p *planner) change(code string, params map[string]string) {
	p.res.Changes = append(p.res.Changes, Note{Code: code, Params: params})
}

func (p *planner) warn(code string, params map[string]string) {
	p.res.Warnings = append(p.res.Warnings, Note{Code: code, Params: params})
}

func (p *planner) free(q netip.Prefix) bool {
	for _, t := range p.taken {
		if t.Overlaps(q) {
			return false
		}
	}
	return true
}

// nextStack returns the next free /24 of the stack range, counting on from the lowest one in
// use and wrapping as the IP plan does (D-95), and marks it taken; false when none is left.
func (p *planner) nextStack() (netip.Prefix, bool) {
	if p.h.Plan == nil || !p.h.Plan.StackCIDR.IsValid() || !p.h.Plan.StackCIDR.Addr().Is4() {
		return netip.Prefix{}, false
	}
	r := p.h.Plan.StackCIDR.Masked()
	cells := min(1<<(32-r.Bits())/256, maxCells)
	start := v4(r.Addr())
	block := func(i int) netip.Prefix {
		return netip.PrefixFrom(addr(start+uint32(i)*256), 24) // #nosec G115 -- i < cells ≤ maxCells
	}
	first := 0
	for i := range cells {
		if !p.free(block(i)) {
			first = i
			break
		}
	}
	for k := range cells {
		if b := block((first + k) % cells); p.free(b) {
			p.taken = append(p.taken, b)
			return b, true
		}
	}
	return netip.Prefix{}, false
}

// maxCells bounds the blocks of the stack range that are looked at: a /14 has 1024.
const maxCells = 1024

// ula returns a random unique local IPv6 /64 (RFC 4193) that the host does not have.
func (p *planner) ula() netip.Prefix {
	for {
		var b [16]byte
		b[0] = 0xfd
		_, _ = rand.Read(b[1:8])
		q := netip.PrefixFrom(netip.AddrFrom16(b), 64)
		if p.free(q) {
			p.taken = append(p.taken, q)
			return q
		}
	}
}

// replace gives every subnet of the file that is taken a free one, and makes a network with a
// fixed name that the host has external. It reports whether it changed something.
func (p *planner) replace(root, services *yaml.Node) bool {
	nets := lookup(root, "networks")
	if nets == nil || nets.Kind != yaml.MappingNode {
		return false
	}
	changed := false
	for i := 0; i+1 < len(nets.Content); i += 2 {
		key, def := nets.Content[i].Value, nets.Content[i+1]
		named := false // the fixed addresses in the network are named once
		name := key
		if def.Kind == yaml.MappingNode {
			if n := lookup(def, "name"); n != nil && n.Kind == yaml.ScalarNode {
				name = n.Value
			}
		}
		if external(def) {
			if _, ok := p.h.Networks[name]; !ok {
				p.warn(NoteMissing, map[string]string{"network": name})
			}
			continue
		}
		if def.Kind != yaml.MappingNode {
			continue
		}
		// Only a fixed name can be one the host has: Compose puts the project in front of others.
		if n := lookup(def, "name"); n != nil {
			if _, ok := p.h.Networks[name]; ok {
				def.Content = []*yaml.Node{str("name"), str(name), str("external"), boolean(true)}
				p.change(NoteExternal, map[string]string{"network": name})
				changed = true
				continue
			}
		}
		for _, cfg := range items(lookup(lookup(def, "ipam"), "config")) {
			s := lookup(cfg, "subnet")
			if s == nil || s.Kind != yaml.ScalarNode {
				continue
			}
			old, err := netip.ParsePrefix(s.Value)
			if err != nil {
				continue
			}
			if p.free(old.Masked()) {
				p.taken = append(p.taken, old.Masked())
				continue
			}
			var next netip.Prefix
			if old.Addr().Is4() {
				b, ok := p.nextStack()
				if !ok {
					p.warn(NoteNoFree, map[string]string{"network": key, "subnet": s.Value})
					continue
				}
				next = b
			} else {
				next = p.ula()
			}
			p.change(NoteReplaced, map[string]string{"network": key, "old": s.Value, "new": next.String()})
			s.Value, s.Style, s.Tag = next.String(), 0, "!!str"
			// The gateway and ranges of the old subnet lie outside the new one.
			remove(cfg, "gateway", "ip_range", "aux_addresses")
			for _, svc := range fixedIn(services, key) {
				if !named {
					p.warn(NoteFixedAddress, map[string]string{"network": key, "service": svc})
				}
			}
			named = true
			changed = true
		}
	}
	return changed
}

// plan adds the networks of the choice to the service and the file.
func (p *planner) plan(root, svc *yaml.Node, c Choice) bool {
	if svc.Kind != yaml.MappingNode {
		return false
	}
	if lookup(svc, "network_mode") != nil {
		p.warn(NoteNetworkMode, map[string]string{"service": c.Service})
		return false
	}
	nets := lookup(root, "networks")
	if nets == nil || nets.Kind != yaml.MappingNode {
		nets = &yaml.Node{Kind: yaml.MappingNode}
		set(root, "networks", nets)
	}
	var join []string
	changed := false
	if c.StackNet {
		if p.stackNet(nets, c.Stack) {
			changed = true
		}
	}
	// Hub networks, in the order of the purposes of the plan.
	var traefik string
	if p.h.Plan != nil && len(c.Purposes) > 0 {
		if p.h.Number < 1 {
			p.warn(NoteNoNumber, nil)
		}
		for _, pur := range p.h.Plan.Purposes {
			if !slices.Contains(c.Purposes, pur.Name) || p.h.Number < 1 {
				continue
			}
			name := pur.NetworkOf(c.Stack)
			hub := strings.ReplaceAll(pur.Hub, "{service}", c.Stack)
			_, exists := p.h.Networks[name]
			if lookup(nets, name) == nil {
				if exists {
					set(nets, name, mapOf(str("name"), str(name), str("external"), boolean(true)))
					p.change(NoteExternal, map[string]string{"network": name})
				} else {
					subnet, ok := subnetOf(pur.CIDR, p.h.Number)
					if !ok {
						p.warn(NoteTooSmall, map[string]string{"purpose": pur.Name})
						continue
					}
					set(nets, name, mapOf(str("name"), str(name), str("internal"), boolean(true),
						str("ipam"), mapOf(str("config"), seqOf(mapOf(str("subnet"), str(subnet.String()))))))
					p.taken = append(p.taken, subnet)
					p.change(NoteAdded, map[string]string{"network": name, "subnet": subnet.String()})
					if hub != "" {
						p.res.Connect = append(p.res.Connect, fmt.Sprintf("docker network connect %s %s", name, hub))
					}
				}
				changed = true
			}
			join = append(join, name)
			if traefik == "" && hub != "" && slices.Contains(p.h.Traefik, hub) {
				traefik = name
			}
		}
	}
	if len(join) == 0 {
		return changed
	}
	if p.join(svc, c.Service, join) {
		changed = true
	}
	if traefik != "" && p.label(svc, c.Service, traefik) {
		changed = true
	}
	return changed
}

// stackNet gives the default network of the stack a subnet of the stack range and an IPv6 ULA,
// unless the host has the network already or the file gives it a subnet.
func (p *planner) stackNet(nets *yaml.Node, stack string) bool {
	if _, ok := p.h.Networks[stack+"_default"]; ok {
		return false
	}
	def := lookup(nets, "default")
	if def != nil && (external(def) || lookup(lookup(def, "ipam"), "config") != nil || lookup(def, "name") != nil) {
		return false
	}
	b, ok := p.nextStack()
	if !ok {
		p.warn(NoteRangeFull, nil)
		return false
	}
	u := p.ula()
	ipam := mapOf(str("config"), seqOf(mapOf(str("subnet"), str(b.String())), mapOf(str("subnet"), str(u.String()))))
	if def == nil || def.Kind != yaml.MappingNode {
		// The default network comes first, as a person writes it.
		nets.Content = append([]*yaml.Node{str("default"), mapOf(str("enable_ipv6"), boolean(true), str("ipam"), ipam)}, nets.Content...)
	} else {
		set(def, "enable_ipv6", boolean(true))
		set(def, "ipam", ipam)
	}
	p.change(NoteStackSubnet, map[string]string{"subnet": b.String(), "ula": u.String()})
	return true
}

// join adds the networks to the service. A service without networks is in default only, so
// default stays when the list is made.
func (p *planner) join(svc *yaml.Node, service string, names []string) bool {
	if len(names) == 0 {
		return false
	}
	list := lookup(svc, "networks")
	var added []string
	switch {
	case list == nil || (list.Kind == yaml.ScalarNode && list.Tag == "!!null"):
		seq := seqOf(str("default"))
		for _, n := range names {
			seq.Content = append(seq.Content, str(n))
		}
		set(svc, "networks", seq)
		added = names
	case list.Kind == yaml.SequenceNode:
		for _, n := range names {
			if !slices.ContainsFunc(list.Content, func(x *yaml.Node) bool { return x.Value == n }) {
				list.Content = append(list.Content, str(n))
				added = append(added, n)
			}
		}
	case list.Kind == yaml.MappingNode:
		for _, n := range names {
			if lookup(list, n) == nil {
				list.Content = append(list.Content, str(n), &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle})
				added = append(added, n)
			}
		}
	}
	if len(added) == 0 {
		return false
	}
	p.change(NoteJoined, map[string]string{"service": service, "networks": strings.Join(added, ", ")})
	return true
}

// label tells Traefik the network through which it reaches the service (D-95).
func (p *planner) label(svc *yaml.Node, service, network string) bool {
	const key = "traefik.docker.network"
	labels := lookup(svc, "labels")
	switch {
	case labels == nil:
		set(svc, "labels", mapOf(str(key), str(network)))
	case labels.Kind == yaml.MappingNode:
		if lookup(labels, key) != nil {
			return false
		}
		labels.Content = append(labels.Content, str(key), str(network))
	case labels.Kind == yaml.SequenceNode:
		if slices.ContainsFunc(labels.Content, func(x *yaml.Node) bool { return strings.HasPrefix(x.Value, key+"=") }) {
			return false
		}
		labels.Content = append(labels.Content, str(key+"="+network))
	default:
		return false
	}
	p.change(NoteLabel, map[string]string{"service": service, "network": network})
	return true
}

// fixedIn returns the services that give themselves a fixed address in the network.
func fixedIn(services *yaml.Node, network string) []string {
	var out []string
	for i := 0; i+1 < len(services.Content); i += 2 {
		n := lookup(lookup(services.Content[i+1], "networks"), network)
		if n != nil && (lookup(n, "ipv4_address") != nil || lookup(n, "ipv6_address") != nil) {
			out = append(out, services.Content[i].Value)
		}
	}
	return out
}

// external reports whether a network definition is external.
func external(def *yaml.Node) bool {
	if def == nil || def.Kind != yaml.MappingNode {
		return false
	}
	e := lookup(def, "external")
	if e == nil {
		return false
	}
	return e.Kind == yaml.MappingNode || (e.Kind == yaml.ScalarNode && e.Value == "true")
}

// subnetOf is the /24 with the number in a purpose range: number × 256 from its start (D-95).
func subnetOf(cidr netip.Prefix, number int) (netip.Prefix, bool) {
	if !cidr.Addr().Is4() || number < 1 || number >= 1<<(32-cidr.Bits())/256 {
		return netip.Prefix{}, false
	}
	return netip.PrefixFrom(addr(v4(cidr.Masked().Addr())+uint32(number)*256), 24), true // #nosec G115 -- number below the blocks of the range
}

func v4(a netip.Addr) uint32 {
	b := a.As4()
	return binary.BigEndian.Uint32(b[:])
}

func addr(n uint32) netip.Addr {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], n)
	return netip.AddrFrom4(b)
}

// lookup returns the value of key in the mapping m, or nil; m may be nil.
func lookup(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// items returns the entries of a sequence that are mappings.
func items(n *yaml.Node) []*yaml.Node {
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil
	}
	var out []*yaml.Node
	for _, x := range n.Content {
		if x.Kind == yaml.MappingNode {
			out = append(out, x)
		}
	}
	return out
}

// set replaces the value of key in the mapping m, or appends it.
func set(m *yaml.Node, key string, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = v
			return
		}
	}
	m.Content = append(m.Content, str(key), v)
}

// remove deletes the keys from the mapping m.
func remove(m *yaml.Node, keys ...string) {
	for i := 0; i+1 < len(m.Content); {
		if slices.Contains(keys, m.Content[i].Value) {
			m.Content = slices.Delete(m.Content, i, i+2)
			continue
		}
		i += 2
	}
}

func str(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }

func boolean(v bool) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: fmt.Sprint(v)}
}

func mapOf(kv ...*yaml.Node) *yaml.Node { return &yaml.Node{Kind: yaml.MappingNode, Content: kv} }

func seqOf(v ...*yaml.Node) *yaml.Node { return &yaml.Node{Kind: yaml.SequenceNode, Content: v} }
