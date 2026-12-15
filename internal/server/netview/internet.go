package netview

import (
	"net/netip"
	"slices"
	"strings"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/routes"
)

// Internet access in the graph (D-66, D-74, A4.3.1): the cloud, the globe of each container
// and how far each container is reached from outside the host.

// Modes of outbound access (the globe).
const (
	OutDirect = "direct" // through a network that is not internal, or the network of the host
	OutProxy  = "proxy"  // only through an egress proxy (rosdock.role: egress) or the host's proxy (outbound: proxy)
	OutNone   = "none"
)

// Internet is the internet access of the host and whether the graph draws the cloud.
type Internet struct {
	rosdockyml.Internet
	// Cloud: something is reached from the internet. With inbound none nothing is (D-66).
	Cloud bool `json:"cloud"`
}

// Outbound is how a container reaches the internet (D-66, D-74).
type Outbound struct {
	Mode string `json:"mode"`
	// Via are the egress proxies it reaches through an internal network, with their own access.
	Via []EgressVia `json:"via,omitzero"`
	// Bypass: it reaches an egress proxy but has direct access as well, so it can go around it.
	Bypass bool `json:"bypass,omitzero"`
	// ProxyVars are the names of the proxy variables set in the container, never their values.
	ProxyVars []string `json:"proxy_vars,omitzero"`
}

// EgressVia is an egress proxy a container reaches.
type EgressVia struct {
	Proxy   string `json:"proxy"`
	Network string `json:"network"`
	Online  bool   `json:"online"` // the proxy has access itself
}

// Reach is how far a container is reached from outside the host and how it is protected.
type Reach struct {
	Exposure string `json:"exposure"` // internet, lan or vpn; reaching only the host is no reach
	// State is the weakest state of the routes to it at that exposure (routes.State*), "open" for a
	// published port; empty for a reverse proxy, which is the way in itself.
	State  string `json:"state,omitempty"`
	Direct bool   `json:"direct,omitzero"` // a published port, past every reverse proxy
	Routes int    `json:"routes,omitzero"` // routes that lead to it
	Proxy  bool   `json:"proxy,omitzero"`  // a recognised reverse proxy (D-73)
	// Cloud: the graph draws a line from the internet cloud: a reverse proxy or a published port
	// the internet reaches.
	Cloud bool `json:"cloud,omitzero"`
}

// proxyVars are the variables that send traffic through a proxy (D-66).
var proxyVars = []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"}

// internetOf fills the globes, the reach of the containers and the cloud of m.
func internetOf(m *Model, objs *protocol.StateObjects, cfg *rosdockyml.Config, agent string, rh *routes.Host) {
	in := cfg.Internet(agent)
	vpn := cfg.VPNCIDRs(agent)
	m.Internet = Internet{Internet: in}
	if objs == nil {
		return
	}
	internal := map[string]bool{}
	for _, n := range objs.Networks {
		internal[n.Name] = n.Internal
	}
	byName := map[string]*Container{}
	for i := range m.Containers {
		byName[m.Containers[i].Name] = &m.Containers[i]
	}
	// Direct access first: an egress proxy is online if it gets out itself, which with
	// outbound none nothing does.
	direct, online := map[string]bool{}, map[string]bool{}
	for _, c := range m.Containers {
		direct[c.Name] = directOf(c, byName, internal, map[string]bool{})
		online[c.Name] = direct[c.Name] && in.Outbound != rosdockyml.OutboundNone
	}
	sleeping := map[string]bool{}
	if rh != nil {
		for _, s := range rh.Sablier {
			sleeping[s] = true
		}
	}
	envOf := map[string][]string{}
	for _, c := range objs.Containers {
		envOf[c.Name] = c.Env
	}
	for i := range m.Containers {
		c := &m.Containers[i]
		c.Outbound = outboundOf(c, byName, internal, direct, online, in.Outbound)
		for _, e := range envOf[c.Name] {
			name, _, _ := strings.Cut(e, "=")
			if slices.Contains(proxyVars, name) && !slices.Contains(c.Outbound.ProxyVars, name) {
				c.Outbound.ProxyVars = append(c.Outbound.ProxyVars, name)
			}
		}
		c.Sleeping = sleeping[c.Name] && c.State != "running"
	}
	reachOf(m, objs, rh, in, vpn)
	for _, c := range m.Containers {
		if c.Reach != nil && c.Reach.Cloud {
			m.Internet.Cloud = true
		}
	}
}

// directOf reports whether a container has a network that is not internal, or the network of
// the host; a shared namespace follows the container it shares.
func directOf(c Container, byName map[string]*Container, internal map[string]bool, seen map[string]bool) bool {
	switch {
	case c.NetworkMode == "host":
		return true
	case c.NetworkMode == "none":
		return false
	case c.Shares != "":
		o := byName[c.Shares]
		if o == nil || seen[c.Name] {
			return false
		}
		seen[c.Name] = true
		return directOf(*o, byName, internal, seen)
	}
	for _, e := range c.Networks {
		if e.Network != "none" && !internal[e.Network] {
			return true
		}
	}
	return false
}

// outboundOf returns the access of a container (D-66, D-74). A container with direct access
// inherits outbound of the host; one only in internal networks gets out through an egress
// proxy there, unless that proxy belongs to its own stack (a helper of the proxy, such as its
// DNS) or the container is an entry or an egress proxy itself.
func outboundOf(c *Container, byName map[string]*Container, internal, direct, online map[string]bool, outbound string) Outbound {
	out := Outbound{Mode: OutNone}
	if c.NetworkMode == "none" {
		return out
	}
	via := egressVia(c, byName, internal, online, map[string]bool{})
	out.Via = via
	switch {
	case direct[c.Name]:
		switch outbound {
		case rosdockyml.OutboundNone:
			out.Mode = OutNone
		case rosdockyml.OutboundProxy:
			out.Mode = OutProxy
		default:
			out.Mode = OutDirect
		}
		out.Bypass = len(via) > 0
	case slices.ContainsFunc(via, func(v EgressVia) bool { return v.Online }):
		out.Mode = OutProxy
	}
	return out
}

// egressVia lists the egress proxies a container reaches through its internal networks.
func egressVia(c *Container, byName map[string]*Container, internal, online map[string]bool, seen map[string]bool) []EgressVia {
	if c.Role == RoleEgress || c.Role == RoleEntry || c.NetworkMode == "host" {
		return nil
	}
	if c.Shares != "" {
		o := byName[c.Shares]
		if o == nil || seen[c.Name] {
			return nil
		}
		seen[c.Name] = true
		return egressVia(o, byName, internal, online, seen)
	}
	var out []EgressVia
	for _, e := range c.Networks {
		if !internal[e.Network] {
			continue
		}
		for _, p := range byName {
			if p == c || p.Role != RoleEgress || (c.Project != "" && c.Project == p.Project) {
				continue
			}
			if slices.ContainsFunc(p.Networks, func(x Endpoint) bool { return x.Network == e.Network }) {
				out = append(out, EgressVia{Proxy: p.Name, Network: e.Network, Online: online[p.Name]})
			}
		}
	}
	slices.SortFunc(out, func(a, b EgressVia) int {
		return strings.Compare(a.Proxy+"\x00"+a.Network, b.Proxy+"\x00"+b.Network)
	})
	return out
}

// weak orders the states of routes from the weakest.
var weak = map[string]int{routes.StateOpen: 0, routes.StateCustom: 1, routes.StatePublic: 2, routes.StateAppLogin: 3, routes.StateProtected: 4}

// reachOf sets how far each container is reached from outside the host: through the routes
// of the reverse proxies, through ports it publishes, or as a reverse proxy itself.
func reachOf(m *Model, objs *protocol.StateObjects, rh *routes.Host, in rosdockyml.Internet, vpn []netip.Prefix) {
	proxyExp := map[string]string{}
	type acc struct {
		exp, state string
		n          int
	}
	viaRoutes := map[string]*acc{}
	if rh != nil {
		for _, p := range rh.Proxies {
			proxyExp[p.Container] = p.Exposure
		}
		for _, r := range rh.Routes {
			if r.Kind != routes.KindService || r.Target.Container == "" || r.Exposure == rosdockyml.ExposureLocal || r.Exposure == "" {
				continue
			}
			a := viaRoutes[r.Target.Container]
			if a == nil {
				a = &acc{}
				viaRoutes[r.Target.Container] = a
			}
			a.n++
			switch {
			case routes.Wider(a.exp, r.Exposure) != a.exp:
				a.exp, a.state = r.Exposure, r.State
			case r.Exposure == a.exp && weak[r.State] < weak[a.state]:
				a.state = r.State
			}
		}
	}
	ports := map[string][]protocol.Port{}
	for _, c := range objs.Containers {
		ports[c.Name] = c.Ports
	}
	for i := range m.Containers {
		c := &m.Containers[i]
		if exp, ok := proxyExp[c.Name]; ok {
			if exp != "" && exp != rosdockyml.ExposureLocal {
				c.Reach = &Reach{Exposure: exp, Proxy: true, Cloud: exp == rosdockyml.ExposureInternet}
			}
			continue
		}
		var r Reach
		for _, p := range ports[c.Name] {
			if p.HostPort == 0 {
				continue
			}
			if e := routes.ExposureOf(routes.Classify(p.HostIP, vpn), in); e != rosdockyml.ExposureLocal {
				r.Exposure, r.Direct = routes.Wider(r.Exposure, e), true
			}
		}
		if r.Direct {
			r.State = routes.StateOpen // nothing stands in front of a published port
			r.Cloud = r.Exposure == rosdockyml.ExposureInternet
		}
		if a := viaRoutes[c.Name]; a != nil {
			r.Routes = a.n
			switch {
			case routes.Wider(r.Exposure, a.exp) != r.Exposure:
				r.Exposure, r.State = a.exp, a.state
			case a.exp == r.Exposure && weak[a.state] < weak[r.State]:
				r.State = a.state
			}
		}
		if r.Exposure != "" {
			c.Reach = &r
		}
	}
}
