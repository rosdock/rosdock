package findings

import (
	"net/netip"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/netview"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/routes"
)

// maxListed bounds the items named in one parameter.
const maxListed = 12

// containers runs the rules of 6.19 for every container: ports past the reverse proxy, the
// Docker socket, privileges, stopped containers, containers without Compose, and the egress
// proxy (D-74). rosdock judges no container by its image or tool (6.19): the same rules hold
// for Portainer, rosdock itself and the reverse proxy, known by its routes; only the ports
// past the reverse proxy spare a reverse proxy.
func (r *run) containers() {
	vpn := r.cfg.VPNCIDRs(r.in.Agent)
	routed := map[string]bool{}
	for _, rt := range r.rh.Routes {
		if rt.Target.Container != "" {
			routed[rt.Target.Container] = true
		}
	}
	outbound := r.cfg.Internet(r.in.Agent).Outbound
	for i := range r.objs.Containers {
		c := &r.objs.Containers[i]
		public := r.ports(c, vpn, routed[c.Name])
		if src := socketOf(c); src != "" {
			switch {
			case len(public) > 0:
				r.add(Error, CodeSocketPublic, KindContainer, c.Name, "ports", joinMax(public, maxListed))
			case c.NetworkMode == "host":
				r.add(Warning, CodeSocketHostNetwork, KindContainer, c.Name)
			default:
				r.add(Warning, CodeSocketMounted, KindContainer, c.Name, "source", src)
			}
		}
		if c.Privileged {
			r.add(Warning, CodePrivileged, KindContainer, c.Name)
		}
		if c.PidMode == "host" {
			r.add(Warning, CodePidHost, KindContainer, c.Name)
		}
		for _, cp := range c.CapAdd {
			if s := strings.TrimPrefix(strings.ToUpper(cp), "CAP_"); s == "SYS_ADMIN" || s == "ALL" {
				r.add(Warning, CodeSysAdmin, KindContainer, c.Name, "capability", cp)
				break
			}
		}
		m := r.mc[c.Name]
		if stopped(c, m) {
			r.add(Warning, CodeStopped, KindContainer, c.Name, "state", c.State, "restart", c.RestartPolicy, "exit_code", strconv.Itoa(c.ExitCode))
		}
		if c.Labels[labelProject] == "" {
			r.add(Info, CodeNoCompose, KindContainer, c.Name)
		}
		if m == nil {
			continue
		}
		if m.Outbound.Bypass {
			var via []string
			for _, v := range m.Outbound.Via {
				via = append(via, v.Proxy)
			}
			r.add(Warning, CodeEgressBypass, KindContainer, c.Name, "proxies", joinMax(slices.Compact(via), maxListed))
		}
		if m.Role == netview.RoleEgress && m.Outbound.Mode == netview.OutNone && outbound != rosdockyml.OutboundNone {
			r.add(Warning, CodeEgressOffline, KindContainer, c.Name)
		}
	}
}

// ports reports the ports of c that go past the reverse proxy (6.19): published on every
// address or on a public one, at a container that is not a reverse proxy itself. Expected ports,
// named in the label rosdock.hostports with a reason, make it a hint; an entry with an address
// counts only for a port published on that address. A container in the
// network of the host publishes nothing Docker knows; the label names its ports. It returns
// the ports on every address or a public one, also for a proxy, for the rule of the socket.
func (r *run) ports(c *protocol.Container, vpn []netip.Prefix, routed bool) []string {
	declared := hostPorts(c.Labels[LabelHostPorts])
	reason := strings.TrimSpace(c.Labels[LabelHostPortsReason])
	type item struct {
		text     string
		expected bool
	}
	var items []item
	seen := map[string]bool{}
	add := func(text string, port int, proto, addr string) {
		if seen[text] {
			return
		}
		seen[text] = true
		exp := reason != "" && slices.ContainsFunc(declared, func(d hostPort) bool {
			return d.port == port && d.proto == proto && (d.addr == "" || d.addr == addr)
		})
		items = append(items, item{text, exp})
	}
	if c.NetworkMode == "host" {
		for _, d := range declared {
			if wide(routes.Classify(d.addr, vpn)) {
				add(d.text(), d.port, d.proto, d.addr)
			}
		}
	} else {
		for _, p := range c.Ports {
			if p.HostPort == 0 {
				continue
			}
			if class := routes.Classify(p.HostIP, vpn); wide(class) {
				add(portText(p, class), p.HostPort, p.Proto, addrText(p.HostIP))
			}
		}
	}
	if len(items) == 0 {
		return nil
	}
	all := make([]string, 0, len(items))
	var expected []string
	level := Info
	for _, it := range items {
		all = append(all, it.text)
		if it.expected {
			expected = append(expected, it.text)
		} else {
			level = Warning
		}
	}
	if !r.rh.IsProxy(c.Name) {
		kv := []string{"ports", joinMax(all, maxListed), "expected", joinMax(expected, maxListed), "routed", strconv.FormatBool(routed)}
		if level == Info {
			kv = append(kv, "reason", clip(reason, rosdockyml.MaxReasonRunes))
		}
		r.add(level, CodePortBypass, KindContainer, c.Name, kv...)
	}
	return all
}

// wide reports whether a class of address reaches past the host's own networks: every address
// or a public one (6.19).
func wide(class string) bool {
	return class == routes.ClassAll || class == routes.ClassInternet
}

// portText writes a published port as the UI does, without the address when it is every
// address: "8080 → 80/tcp", "203.0.113.5:443 → 443/tcp". The arrow is one character: "->"
// would break in two at the end of a line.
func portText(p protocol.Port, class string) string {
	s := strconv.Itoa(p.HostPort) + " → " + strconv.Itoa(p.Port) + "/" + p.Proto
	if class == routes.ClassAll || p.HostIP == "" {
		return s
	}
	if strings.Contains(p.HostIP, ":") {
		return "[" + p.HostIP + "]:" + s
	}
	return p.HostIP + ":" + s
}

// hostPort is one entry of the label rosdock.hostports: "53/udp", "127.0.0.1:3333/tcp",
// "[::1]:53"; without a protocol tcp.
type hostPort struct {
	addr  string
	port  int
	proto string
}

func (h hostPort) text() string {
	s := strconv.Itoa(h.port) + "/" + h.proto
	switch {
	case h.addr == "":
		return s
	case strings.Contains(h.addr, ":"):
		return "[" + h.addr + "]:" + s
	}
	return h.addr + ":" + s
}

// addrText writes an address as hostPorts does, so that the two compare; "" if it is none.
func addrText(s string) string {
	a, err := netip.ParseAddr(strings.Trim(s, "[]"))
	if err != nil {
		return ""
	}
	return a.String()
}

// hostPorts reads the label rosdock.hostports; entries it does not understand are left out.
func hostPorts(label string) []hostPort {
	var out []hostPort
	for _, e := range splitList(label) {
		if len(out) >= protocol.MaxListItems {
			break
		}
		h := hostPort{proto: "tcp"}
		if p, proto, ok := strings.Cut(e, "/"); ok {
			e, h.proto = p, strings.ToLower(proto)
		}
		if h.proto != "tcp" && h.proto != "udp" && h.proto != "sctp" {
			continue
		}
		if i := strings.LastIndex(e, ":"); i >= 0 {
			a, err := netip.ParseAddr(strings.Trim(e[:i], "[]"))
			if err != nil {
				continue
			}
			h.addr, e = a.String(), e[i+1:]
		}
		n, err := strconv.Atoi(e)
		if err != nil || n < 1 || n > 65535 {
			continue
		}
		h.port = n
		out = append(out, h)
	}
	return out
}

// HasSocket reports whether a container can reach the Docker socket of its host.
func HasSocket(c *protocol.Container) bool { return socketOf(c) != "" }

// socketOf returns the source of a mount of the Docker socket, or "".
func socketOf(c *protocol.Container) string {
	for _, m := range c.Mounts {
		if m.Type == "bind" && (path.Base(m.Source) == "docker.sock" || path.Base(m.Destination) == "docker.sock") {
			return m.Source
		}
	}
	return ""
}

// stopped reports a container that does not run although its restart policy wants it to
// (6.19): always or unless-stopped, or on-failure after a failure. Sablier stops containers
// on purpose (D-70).
func stopped(c *protocol.Container, m *netview.Container) bool {
	switch c.State {
	case "exited", "dead", "created":
	default:
		return false
	}
	if m != nil && m.Sleeping {
		return false
	}
	switch c.RestartPolicy {
	case "always", "unless-stopped":
		return true
	case "on-failure":
		return c.ExitCode != 0
	}
	return false
}
