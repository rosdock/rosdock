package routes

import (
	"net/netip"
	"strings"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// Classes of the address a port is published on (6.19).
const (
	ClassLocal    = "local"    // 127.0.0.1, ::1
	ClassVPN      = "vpn"      // Tailscale, the WireGuard ranges of vpn_cidrs
	ClassLAN      = "lan"      // private ranges (RFC 1918, ULA, link-local)
	ClassAll      = "all"      // 0.0.0.0, ::
	ClassInternet = "internet" // a public address
)

var (
	tailscale4 = netip.MustParsePrefix("100.64.0.0/10")
	tailscale6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

// Classify returns the class of the address a port is published on (6.19). An empty or
// unreadable address counts as every address, the widest reading.
func Classify(hostIP string, vpn []netip.Prefix) string {
	a, err := netip.ParseAddr(strings.Trim(hostIP, "[]"))
	if err != nil || a.IsUnspecified() {
		return ClassAll
	}
	a = a.Unmap()
	switch {
	case a.IsLoopback():
		return ClassLocal
	case tailscale4.Contains(a) || tailscale6.Contains(a):
		return ClassVPN
	}
	for _, p := range vpn {
		if p.Contains(a) {
			return ClassVPN
		}
	}
	if a.IsPrivate() || a.IsLinkLocalUnicast() {
		return ClassLAN
	}
	return ClassInternet
}

// ExposureOf turns the class of an address into how far a listener on it reaches, with the
// internet access of the host (D-66): with inbound none nothing comes from the internet; with
// forwarded a router passes ports to the host's LAN address, so every address but the local
// and VPN ones may be reached from the internet. rosdock does not know which ports a router
// forwards and takes the wider reading.
func ExposureOf(class string, in rosdockyml.Internet) string {
	switch class {
	case ClassLocal:
		return rosdockyml.ExposureLocal
	case ClassVPN:
		return rosdockyml.ExposureVPN
	case ClassLAN:
		if in.Inbound == rosdockyml.InboundForwarded {
			return rosdockyml.ExposureInternet
		}
		return rosdockyml.ExposureLAN
	default: // all, internet
		if in.Inbound == rosdockyml.InboundNone {
			return rosdockyml.ExposureLAN
		}
		return rosdockyml.ExposureInternet
	}
}

var exposureRank = map[string]int{rosdockyml.ExposureLocal: 1, rosdockyml.ExposureVPN: 2, rosdockyml.ExposureLAN: 3, rosdockyml.ExposureInternet: 4}

// Wider returns the wider of two exposures; "" is narrower than any.
func Wider(a, b string) string {
	if exposureRank[b] > exposureRank[a] {
		return b
	}
	return a
}

// portExposure returns how far the container port of a container reaches: the widest of the
// addresses it is published on. A container in the network of the host listens on every
// address; one that does not publish the port is reachable only from its Docker networks.
func (h *host) portExposure(c *protocol.Container, port int) string {
	if t := h.tunnels[c.Name]; t[port] || t[0] || port == 0 && len(t) > 0 {
		return rosdockyml.ExposureInternet // a tunnel leads here (cloudflared)
	}
	if c.NetworkMode == "host" {
		return ExposureOf(ClassAll, h.internet)
	}
	out := ""
	for _, p := range c.Ports {
		if p.HostPort != 0 && (port == 0 || p.Port == port) {
			out = Wider(out, ExposureOf(Classify(p.HostIP, h.vpn), h.internet))
		}
	}
	if out == "" {
		return rosdockyml.ExposureLocal
	}
	return out
}

var (
	loopback4 = netip.MustParsePrefix("127.0.0.0/8")
	loopback6 = netip.MustParsePrefix("::1/128")
	private   = []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("fc00::/7"), netip.MustParsePrefix("fe80::/10"),
	}
)

// within reports whether the range p lies wholly in q.
func within(p, q netip.Prefix) bool {
	return q.Addr().Is4() == p.Addr().Is4() && q.Bits() <= p.Bits() && q.Contains(p.Addr())
}

// rangeExposure returns from how far a request may come that a source range lets through:
// local, vpn, lan or internet. A range that is not wholly in one class counts as internet.
func rangeExposure(p netip.Prefix, vpn []netip.Prefix) string {
	switch {
	case within(p, loopback4) || within(p, loopback6):
		return rosdockyml.ExposureLocal
	case within(p, tailscale4) || within(p, tailscale6):
		return rosdockyml.ExposureVPN
	}
	for _, v := range vpn {
		if within(p, v.Masked()) {
			return rosdockyml.ExposureVPN
		}
	}
	for _, q := range private {
		if within(p, q) {
			return rosdockyml.ExposureLAN
		}
	}
	return rosdockyml.ExposureInternet
}

// parseRange reads a source range of Traefik: an address or a range in CIDR notation.
func parseRange(s string) (netip.Prefix, bool) {
	s = strings.TrimSpace(s)
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked(), !p.Addr().Is4In6()
	}
	if a, err := netip.ParseAddr(s); err == nil && !a.Is4In6() && a.Zone() == "" {
		return netip.PrefixFrom(a, a.BitLen()), true
	}
	return netip.Prefix{}, false
}

// dockerRanges returns the subnets of the Docker networks of the host. A request relayed by
// docker-proxy (an IPv6 client of a container without IPv6, for one) or by another container
// comes from one of them.
func (h *host) dockerRanges() []netip.Prefix {
	var out []netip.Prefix
	if h.in.Objects != nil {
		for _, n := range h.in.Objects.Networks {
			for _, s := range n.Subnets {
				if p, err := netip.ParsePrefix(s.Subnet); err == nil {
					out = append(out, p.Masked())
				}
			}
		}
	}
	return out
}

// ipFilters judges the IP filters of a route whose ranges rosdock read (D-139). A filter
// narrows how far the route reaches to the widest of its ranges, but only where the address
// it checks is the client's: not with ipStrategy (X-Forwarded-For can be set by anyone in
// front), not behind a tunnel, and not when a range overlaps a Docker network of the host or those networks are unknown.
// Several filters must all let a request through, so the narrowest one counts.
func (h *host) ipFilters(r *Route) {
	limit := ""
	for i := range r.Protection {
		p := &r.Protection[i]
		if p.Kind != ProtIPAllowlist || p.Ranges == "" {
			continue
		}
		var ranges []netip.Prefix
		for _, s := range strings.Split(p.Ranges, ",") {
			pr, ok := parseRange(s)
			if !ok {
				p.Note = NoteBadRange
				break
			}
			ranges = append(ranges, pr)
		}
		if p.Note != "" {
			continue
		}
		reach := ""
		for _, pr := range ranges {
			reach = Wider(reach, rangeExposure(pr, h.vpn))
		}
		switch {
		case reach == rosdockyml.ExposureInternet:
			continue // lets the internet in anyway: nothing to narrow, nothing to explain
		case p.ipStrategy:
			p.Note = NoteIPStrategy
		case len(h.tunnels[r.Proxy]) > 0:
			p.Note = NoteTunnel
		case len(h.dockerRanges()) == 0:
			p.Note = NoteNoDocker // nothing to compare with: every Docker host has a network
		case overlapsAny(ranges, h.dockerRanges()):
			p.Note = NoteDocker
		}
		if p.Note != "" {
			continue
		}
		p.Limit = reach
		if limit == "" || exposureRank[p.Limit] < exposureRank[limit] {
			limit = p.Limit
		}
	}
	if limit != "" && exposureRank[limit] < exposureRank[r.Exposure] {
		r.ListenerExposure, r.Exposure = r.Exposure, limit
	}
}

func overlapsAny(a, b []netip.Prefix) bool {
	for _, x := range a {
		for _, y := range b {
			if x.Overlaps(y) {
				return true
			}
		}
	}
	return false
}
