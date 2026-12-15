package findings

import (
	"net/netip"
	"strings"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/netview"
)

// Names in internal networks (D-124): an entry of extra_hosts that leads nowhere, and one that
// leads to a container whose address is not fixed.

// extraHosts checks the entries of extra_hosts of every container (D-124). With network_mode
// host there is no check; with container:<name> the networks of that container count.
func (r *run) extraHosts() {
	var holders map[string]map[netip.Addr]netview.Holder
	for i := range r.objs.Containers {
		c := &r.objs.Containers[i]
		if len(c.ExtraHosts) == 0 || c.NetworkMode == "host" || c.NetworkMode == "none" {
			continue
		}
		eps := c.Networks
		if other, ok := strings.CutPrefix(c.NetworkMode, "container:"); ok {
			o := r.byName[other]
			if o == nil {
				continue
			}
			eps = o.Networks
		}
		if len(eps) == 0 {
			continue
		}
		if holders == nil {
			holders = netview.Holders(r.objs)
		}
		allInternal := true
		for _, e := range eps {
			if n := r.networks[e.Network]; n == nil || !n.Internal {
				allInternal = false
			}
		}
		var nowhere, unfixed, targets []string
		for _, s := range c.ExtraHosts {
			x, ok := netview.ParseExtraHost(s)
			if !ok {
				continue
			}
			if x.Address == netview.HostGateway {
				if allInternal {
					nowhere = append(nowhere, s)
				}
				continue
			}
			a, err := netip.ParseAddr(x.Address)
			if err != nil {
				continue
			}
			a = a.Unmap()
			network := r.networkOf(eps, a)
			if network == "" {
				if allInternal {
					nowhere = append(nowhere, s)
				}
				continue
			}
			h, ok := holders[network][a]
			switch {
			case !ok:
				nowhere = append(nowhere, s)
			case !h.Fixed:
				unfixed = append(unfixed, s)
				targets = append(targets, h.Container)
			}
		}
		if len(nowhere) > 0 {
			r.add(Warning, CodeExtraHostNowhere, KindContainer, c.Name, "entries", joinMax(nowhere, maxListed))
		}
		if len(unfixed) > 0 {
			r.add(Info, CodeExtraHostNotFixed, KindContainer, c.Name, "entries", joinMax(unfixed, maxListed), "targets", joinMax(targets, maxListed))
		}
	}
}

// networkOf returns the network among eps whose subnet holds a, or "".
func (r *run) networkOf(eps []protocol.Endpoint, a netip.Addr) string {
	for _, e := range eps {
		n := r.networks[e.Network]
		if n == nil {
			continue
		}
		for _, s := range n.Subnets {
			if p, err := netip.ParsePrefix(s.Subnet); err == nil && p.Contains(a) {
				return n.Name
			}
		}
	}
	return ""
}
