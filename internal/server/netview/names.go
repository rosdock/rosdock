package netview

import (
	"net/netip"
	"sort"
	"strings"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/routes"
)

// Names in internal networks (D-124): a container only in internal networks reaches another
// service through an alias at a container of a shared network, or through extra_hosts with a
// fixed address. The details of a network in the graph name both.

// Sources of a name in a network.
const (
	NameAlias     = "alias"
	NameExtraHost = "extra_hosts"
)

// maxNames bounds the names listed for one network.
const maxNames = 200

// NetName is a name that leads to a container in a network.
type NetName struct {
	Name      string `json:"name"`
	Container string `json:"container,omitempty"` // the container it leads to; "" if none has the address
	Source    string `json:"source"`              // alias or extra_hosts
	// From is the container whose extra_hosts has the entry; Address its address.
	From    string `json:"from,omitempty"`
	Address string `json:"address,omitempty"`
	// Fixed: the address of the target in this network is set in the compose file.
	Fixed bool `json:"fixed,omitzero"`
	// Protection is the state of the route with this host name when the target is a reverse
	// proxy (routes.State*).
	Protection string `json:"protection,omitempty"`
}

// ExtraHost is one entry of extra_hosts.
type ExtraHost struct {
	Name    string
	Address string // as written, without brackets; HostGateway for the host
}

// HostGateway is the address Docker replaces with the one of the host.
const HostGateway = "host-gateway"

// ParseExtraHost reads an entry as Docker keeps it: "name:address" or, since Docker 25,
// "name=address"; an IPv6 address may stand in brackets.
func ParseExtraHost(s string) (ExtraHost, bool) {
	name, addr, ok := strings.Cut(s, "=")
	if !ok {
		name, addr, ok = strings.Cut(s, ":")
	}
	name, addr = strings.TrimSpace(name), strings.Trim(strings.TrimSpace(addr), "[]")
	if !ok || name == "" || addr == "" {
		return ExtraHost{}, false
	}
	return ExtraHost{Name: name, Address: addr}, true
}

// Holder is the container that has an address in a network.
type Holder struct {
	Container string
	Fixed     bool // the address is ipv4_address or ipv6_address of the compose file
}

// Holders maps network and address to the container that has it: running containers by their
// address, every container, a stopped one too, by its fixed address.
func Holders(objs *protocol.StateObjects) map[string]map[netip.Addr]Holder {
	out := map[string]map[netip.Addr]Holder{}
	if objs == nil {
		return out
	}
	put := func(network string, a netip.Addr, h Holder) {
		if !a.IsValid() {
			return
		}
		m := out[network]
		if m == nil {
			m = map[netip.Addr]Holder{}
			out[network] = m
		}
		if old, ok := m[a]; ok && old.Fixed && !h.Fixed {
			return
		}
		m[a] = h
	}
	for _, c := range objs.Containers {
		for _, e := range c.Networks {
			fixed4, fixed6 := AddrOf(e.FixedIPv4), AddrOf(e.FixedIPv6)
			for _, a := range []netip.Addr{AddrOf(e.IPv4), AddrOf(e.IPv6)} {
				if a.IsValid() {
					put(e.Network, a, Holder{Container: c.Name, Fixed: a == fixed4 || a == fixed6})
				}
			}
			put(e.Network, fixed4, Holder{Container: c.Name, Fixed: true})
			put(e.Network, fixed6, Holder{Container: c.Name, Fixed: true})
		}
	}
	return out
}

// AddrOf reads an address with or without prefix length; the zero address if s is none.
func AddrOf(s string) netip.Addr {
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Addr().Unmap()
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}
	}
	return a.Unmap()
}

// namesOf fills the names of every network of m: the aliases of its members, without the names
// Docker gives itself (container name, service name, short ID), and the extra_hosts entries
// of members that point to an address in it.
func namesOf(m *Model, objs *protocol.StateObjects, rh *routes.Host) {
	byNet := map[string][]NetName{}
	holders := Holders(objs)
	subnets := map[string][]netip.Prefix{}
	for _, n := range objs.Networks {
		for _, s := range n.Subnets {
			if p, err := netip.ParsePrefix(s.Subnet); err == nil {
				subnets[n.Name] = append(subnets[n.Name], p)
			}
		}
	}
	byName := map[string]*protocol.Container{}
	for i := range objs.Containers {
		byName[objs.Containers[i].Name] = &objs.Containers[i]
	}
	prot := protections(rh)
	protectionOf := func(container, name string) string { return prot[container][strings.ToLower(name)] }
	for _, c := range objs.Containers {
		own := map[string]bool{c.Name: true, c.Labels[LabelService]: true}
		if len(c.ID) >= 12 {
			own[c.ID[:12]] = true
		}
		for _, e := range c.Networks {
			for _, a := range e.Aliases {
				if !own[a] && len(byNet[e.Network]) < maxNames {
					byNet[e.Network] = append(byNet[e.Network], NetName{Name: a, Container: c.Name, Source: NameAlias,
						Protection: protectionOf(c.Name, a)})
				}
			}
		}
		eps := c.Networks
		if other, ok := strings.CutPrefix(c.NetworkMode, "container:"); ok && byName[other] != nil {
			eps = byName[other].Networks
		}
		for _, s := range c.ExtraHosts {
			x, ok := ParseExtraHost(s)
			if !ok {
				continue
			}
			a, err := netip.ParseAddr(x.Address)
			if err != nil {
				continue
			}
			a = a.Unmap()
			for _, e := range eps {
				if !containsAddr(subnets[e.Network], a) || len(byNet[e.Network]) >= maxNames {
					continue
				}
				h := holders[e.Network][a]
				byNet[e.Network] = append(byNet[e.Network], NetName{Name: x.Name, Container: h.Container, Source: NameExtraHost,
					From: c.Name, Address: a.String(), Fixed: h.Fixed, Protection: protectionOf(h.Container, x.Name)})
				break
			}
		}
	}
	for i := range m.Networks {
		names := byNet[m.Networks[i].Name]
		sort.SliceStable(names, func(a, b int) bool {
			if names[a].Name != names[b].Name {
				return names[a].Name < names[b].Name
			}
			return names[a].From < names[b].From
		})
		m.Networks[i].Names = names
	}
}

func containsAddr(ps []netip.Prefix, a netip.Addr) bool {
	for _, p := range ps {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// protections maps a reverse proxy and a host name of its routes, in lower case, to the state
// of the first route with that name (routes.State*).
func protections(rh *routes.Host) map[string]map[string]string {
	out := map[string]map[string]string{}
	if rh == nil {
		return out
	}
	for _, r := range rh.Routes {
		m := out[r.Proxy]
		if m == nil {
			m = map[string]string{}
			out[r.Proxy] = m
		}
		for _, h := range r.Hosts {
			if h = strings.ToLower(h); m[h] == "" {
				m[h] = r.State
			}
		}
	}
	return out
}
