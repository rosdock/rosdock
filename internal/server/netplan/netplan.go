// Package netplan plans the networks of a new stack into its Compose file (B2.4, D-189, D-95):
// the stack network with the next free /24 of the stack range and a random IPv6 ULA /64, the hub
// networks of the chosen purposes under the number of the stack (internal when new, external
// when the host has them), the label traefik.docker.network when Traefik is a hub, and the
// commands that connect the hubs. Every subnet a copy brings that the host has already, or that
// lies in a forbidden or reserved range, gets a free one, and a network with a fixed name that
// the host has becomes external. A way in through Traefik becomes labels at the service
// (proxy.go). Nothing is saved: the result goes back into the editor.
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
	// Routers are the names of the HTTP routers in the labels of the containers of the host,
	// lower case: a router of a copy with one of them is a warning.
	Routers map[string]bool
	// Used are the subnets planned for earlier files of the stack; Apply adds those it plans.
	Used []netip.Prefix
	// checked counts the subnets of the files looked at so far (maxSubnets).
	checked int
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
	// Proxy asks for a way in through Traefik to Service; nil for none.
	Proxy *Route
}

// Note is a change made or a warning, with its parameters for the text of the interface.
type Note struct {
	Code   string            `json:"code"`
	Params map[string]string `json:"params,omitempty"`
}

// Codes of the notes.
const (
	// Changes.
	NoteJoined       = "net.joined"        // service, networks
	NoteAdded        = "net.added"         // network, subnet
	NoteExternal     = "net.external"      // network: the host has it, so the file uses it
	NoteStackSubnet  = "net.stack_subnet"  // subnet, ula
	NoteStackSubnet4 = "net.stack_subnet4" // subnet: no free ULA, so IPv4 only
	NoteReplaced     = "net.replaced"      // network, old, new
	NoteLabel        = "net.label"         // service, network
	// Warnings.
	NoteMissing       = "net.missing_external" // network: external, but the host does not have it
	NoteNoFree        = "net.no_free"          // network, subnet: taken, and the stack range has no free /24
	NoteRangeFull     = "net.range_full"       // the stack range has no free /24 for the stack network
	NoteTooSmall      = "net.too_small"        // purpose: its range has no block for the number
	NoteFixedAddress  = "net.fixed_address"    // network, service: a fixed address in a replaced subnet
	NoteNetworkMode   = "net.network_mode"     // service: network_mode leaves no room for networks
	NoteNoNumber      = "net.no_number"        // no number is free for the hub networks
	NoteNoULA         = "net.no_ula"           // no free IPv6 ULA was found: the stack network gets IPv4 only
	NoteHubTaken      = "net.hub_taken"        // network, subnet: the block of the number is taken
	NoteAnchor        = "net.anchor"           // network: shared through an anchor, left as it is
	NoteAnchorService = "net.anchor_service"   // service: shared through an anchor or a merge, left as it is
	NoteTooMany       = "net.too_many"         // count: more subnets than are looked at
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

// Bounds of the work one plan does, whatever the file and the host hold: the subnets of the
// files that are looked at, and the random ULAs tried.
const (
	maxSubnets = 256
	ulaTries   = 64
)

// Apply plans the networks into the Compose file data. A file without services is checked for
// its subnets only.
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
		services = &yaml.Node{Kind: yaml.MappingNode}
	}
	// The service is looked for first, so that a file without it can be planned again without.
	var svc *yaml.Node
	if c.Service != "" {
		if svc = lookup(services, c.Service); svc == nil {
			return res, ErrNoService
		}
	}
	p := newPlanner(h, &res)
	known := len(p.taken)
	// What this file takes counts for the next file, also when it changes nothing.
	defer func() {
		h.Used = append(h.Used, p.taken[known:]...)
		h.checked = p.checked
	}()
	changed := p.replace(root, services)
	p.routers(services)
	// Without networks asked for, as for the way in alone, the file gets no networks: of its own.
	if svc != nil && (len(c.Purposes) > 0 || c.StackNet) && p.plan(root, svc, c) {
		changed = true
	}
	// After the networks, so that the label for the hub of Traefik counts as reaching it.
	if svc != nil && c.Proxy != nil && p.route(root, svc, c) {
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

type planner struct {
	h   Host
	res *Result
	// taken are the subnets no new network may use: those of the host, the forbidden and
	// reserved ranges, and those of the files so far.
	taken []netip.Prefix
	// blocks marks the /24 blocks of the stack range that are taken, made at the first need;
	// first is the lowest one the host uses or reserves, where counting starts (D-95).
	blocks []bool
	first  int
	// checked counts the subnets of the files looked at, over all files of the stack.
	checked int
}

func newPlanner(h *Host, res *Result) *planner {
	p := &planner{h: *h, res: res, checked: h.checked}
	seen := map[netip.Prefix]bool{}
	add := func(list []netip.Prefix) {
		for _, q := range list {
			if q = q.Masked(); !seen[q] {
				seen[q] = true
				p.taken = append(p.taken, q)
			}
		}
	}
	for _, list := range h.Networks {
		add(list)
	}
	if h.Plan != nil {
		add(h.Plan.ForbiddenCIDRs)
		add(h.Plan.StackReservedCIDRs)
	}
	add(h.Used)
	return p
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

// take marks q as used by the stack.
func (p *planner) take(q netip.Prefix) {
	p.taken = append(p.taken, q)
	p.mark(q, nil)
}

// stackRange is the stack range of the IP plan and its number of /24 blocks; false without one.
func (p *planner) stackRange() (netip.Prefix, int, bool) {
	if p.h.Plan == nil || !p.h.Plan.StackCIDR.IsValid() || !p.h.Plan.StackCIDR.Addr().Is4() {
		return netip.Prefix{}, 0, false
	}
	r := p.h.Plan.StackCIDR.Masked()
	return r, min(1<<(32-r.Bits())/256, maxCells), true
}

// mark sets the blocks of the stack range that q covers, once the blocks are made, and calls
// f for each; it visits only the blocks inside the range.
func (p *planner) mark(q netip.Prefix, f func(i int)) {
	r, cells, ok := p.stackRange()
	if !ok || p.blocks == nil || !q.Addr().Is4() {
		return
	}
	lo := uint64(v4(r.Addr()))
	hi := lo + uint64(cells)*256 // #nosec G115 -- cells is between 1 and maxCells
	from := max(uint64(v4(q.Masked().Addr()))&^0xff, lo)
	to := min(uint64(v4(q.Masked().Addr()))+uint64(1)<<(32-q.Bits()), hi)
	for b := from; b < to; b += 256 {
		i := int((b - lo) / 256) // #nosec G115 -- below cells ≤ maxCells
		p.blocks[i] = true
		if f != nil {
			f(i)
		}
	}
}

// nextStack returns the next free /24 of the stack range, counting on from the lowest one the
// host uses or reserves and wrapping, as the IP plan does (D-95), and takes it; false when none
// is left or there is no stack range.
func (p *planner) nextStack() (netip.Prefix, bool) {
	r, cells, ok := p.stackRange()
	if !ok {
		return netip.Prefix{}, false
	}
	if p.blocks == nil {
		p.blocks = make([]bool, cells)
		p.first = cells
		grid := func(i int) { p.first = min(p.first, i) }
		for _, list := range p.h.Networks {
			for _, q := range list {
				p.mark(q, grid)
			}
		}
		for _, q := range p.h.Plan.StackReservedCIDRs {
			p.mark(q, grid)
		}
		if p.first == cells {
			p.first = 0
		}
		for _, q := range p.taken {
			p.mark(q, nil)
		}
	}
	for k := range cells {
		if i := (p.first + k) % cells; !p.blocks[i] {
			b := netip.PrefixFrom(addr(v4(r.Addr())+uint32(i)*256), 24) // #nosec G115 -- i < cells ≤ maxCells
			p.take(b)
			return b, true
		}
	}
	return netip.Prefix{}, false
}

// maxCells bounds the blocks of the stack range that are looked at: a /14 has 1024.
const maxCells = 1024

// ula returns a random unique local IPv6 /64 (RFC 4193) that nothing takes, and takes it; false
// when ulaTries random ones were all taken, such as by a forbidden fd00::/8.
func (p *planner) ula() (netip.Prefix, bool) {
	for range ulaTries {
		var b [16]byte
		b[0] = 0xfd
		_, _ = rand.Read(b[1:8])
		q := netip.PrefixFrom(netip.AddrFrom16(b), 64)
		if p.free(q) {
			p.take(q)
			return q, true
		}
	}
	return netip.Prefix{}, false
}

// shared reports whether a node is an alias, an anchor or merges one: changing it would change
// other places of the file too, or be overridden by what it merges.
func shared(n *yaml.Node) bool {
	if n == nil {
		return false
	}
	if n.Kind == yaml.AliasNode || n.Anchor != "" {
		return true
	}
	return n.Kind == yaml.MappingNode && lookup(n, "<<") != nil
}

// externalName is the name of an external network: external.name of the old form, else name,
// else the key.
func externalName(key string, def *yaml.Node) string {
	if n := lookup(lookup(def, "external"), "name"); n != nil && n.Kind == yaml.ScalarNode {
		return n.Value
	}
	if n := lookup(def, "name"); n != nil && n.Kind == yaml.ScalarNode {
		return n.Value
	}
	return key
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
		if external(def) {
			if _, ok := p.h.Networks[externalName(key, def)]; !ok {
				p.warn(NoteMissing, map[string]string{"network": externalName(key, def)})
			}
			continue
		}
		if def.Kind != yaml.MappingNode && def.Kind != yaml.AliasNode {
			continue
		}
		ipam := lookup(def, "ipam")
		if shared(def) || shared(ipam) || shared(lookup(ipam, "config")) {
			p.warn(NoteAnchor, map[string]string{"network": key})
			continue
		}
		// Only a fixed name can be one the host has: Compose puts the project in front of others.
		if n := lookup(def, "name"); n != nil && n.Kind == yaml.ScalarNode {
			if _, ok := p.h.Networks[n.Value]; ok {
				def.Content = []*yaml.Node{str("name"), str(n.Value), str("external"), boolean(true)}
				p.change(NoteExternal, map[string]string{"network": n.Value})
				changed = true
				continue
			}
		}
		named := false // the fixed addresses in the network are named once
		for _, cfg := range items(lookup(ipam, "config")) {
			s := lookup(cfg, "subnet")
			if s == nil || s.Kind != yaml.ScalarNode {
				continue
			}
			old, err := netip.ParsePrefix(s.Value)
			if err != nil {
				continue
			}
			if p.checked++; p.checked > maxSubnets {
				if p.checked == maxSubnets+1 {
					p.warn(NoteTooMany, map[string]string{"count": fmt.Sprint(maxSubnets)})
				}
				return changed
			}
			if p.free(old.Masked()) {
				p.take(old.Masked())
				continue
			}
			var next netip.Prefix
			ok := false
			if old.Addr().Is4() {
				next, ok = p.nextStack()
			} else {
				next, ok = p.ula()
			}
			if !ok {
				p.warn(NoteNoFree, map[string]string{"network": key, "subnet": s.Value})
				continue
			}
			p.change(NoteReplaced, map[string]string{"network": key, "old": s.Value, "new": next.String()})
			s.Value, s.Style, s.Tag = next.String(), 0, "!!str"
			// The gateway and ranges of the old subnet lie outside the new one.
			remove(cfg, "gateway", "ip_range", "aux_addresses")
			if !named {
				for _, svc := range fixedIn(services, key) {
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
	// What the service merges or shares with others is left as it is: a list written on it
	// would replace the merged one.
	if svc.Kind != yaml.MappingNode || shared(svc) || shared(lookup(svc, "networks")) || shared(lookup(svc, "labels")) {
		p.warn(NoteAnchorService, map[string]string{"service": c.Service})
		return false
	}
	if lookup(svc, "network_mode") != nil {
		p.warn(NoteNetworkMode, map[string]string{"service": c.Service})
		return false
	}
	nets := lookup(root, "networks")
	if shared(nets) {
		p.warn(NoteAnchorService, map[string]string{"service": c.Service})
		return false
	}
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
					// The block of the number may be taken all the same: by a network of the
					// host over the whole range, or by one the copy brings.
					if !p.free(subnet) {
						p.warn(NoteHubTaken, map[string]string{"network": name, "subnet": subnet.String()})
						continue
					}
					set(nets, name, mapOf(str("name"), str(name), str("internal"), boolean(true),
						str("ipam"), mapOf(str("config"), seqOf(mapOf(str("subnet"), str(subnet.String()))))))
					p.take(subnet)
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
// unless the host has the network already, the file gives it a subnet, or there is no stack
// range.
func (p *planner) stackNet(nets *yaml.Node, stack string) bool {
	if _, _, ok := p.stackRange(); !ok {
		return false
	}
	if _, ok := p.h.Networks[stack+"_default"]; ok {
		return false
	}
	def := lookup(nets, "default")
	if def != nil && (shared(def) || external(def) || lookup(lookup(def, "ipam"), "config") != nil || lookup(def, "name") != nil) {
		return false
	}
	b, ok := p.nextStack()
	if !ok {
		p.warn(NoteRangeFull, nil)
		return false
	}
	config := seqOf(mapOf(str("subnet"), str(b.String())))
	u, v6 := p.ula()
	if v6 {
		config.Content = append(config.Content, mapOf(str("subnet"), str(u.String())))
	} else {
		p.warn(NoteNoULA, nil)
	}
	fresh := mapOf(str("ipam"), mapOf(str("config"), config))
	if v6 {
		fresh.Content = append([]*yaml.Node{str("enable_ipv6"), boolean(true)}, fresh.Content...)
	}
	switch {
	case def == nil:
		// The default network comes first, as a person writes it.
		nets.Content = append([]*yaml.Node{str("default"), fresh}, nets.Content...)
	case def.Kind != yaml.MappingNode:
		set(nets, "default", fresh)
	default:
		for k := 0; k+1 < len(fresh.Content); k += 2 {
			set(def, fresh.Content[k].Value, fresh.Content[k+1])
		}
	}
	if v6 {
		p.change(NoteStackSubnet, map[string]string{"subnet": b.String(), "ula": u.String()})
	} else {
		p.change(NoteStackSubnet4, map[string]string{"subnet": b.String()})
	}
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
	case empty(labels):
		// labels: without a value is filled where it is, with its comments.
		m := mapOf(str(key), str(network))
		m.HeadComment, m.LineComment, m.FootComment = labels.HeadComment, labels.LineComment, labels.FootComment
		set(svc, "labels", m)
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
	return e.Kind == yaml.MappingNode || (e.Kind == yaml.ScalarNode && strings.EqualFold(e.Value, "true"))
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
