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
