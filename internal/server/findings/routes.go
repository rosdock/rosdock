package findings

import (
	"slices"
	"strconv"
	"strings"

	"github.com/rosdock/rosdock/internal/server/dnscheck"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/routes"
)

// routeRules reports routes without protection that the internet reaches (D-119): an error
// only if internet.inbound: public is written at a level of the host, else a warning. A route
// to a known application with its own login suggests marking it (D-121); rosdock never marks
// it itself.
func (r *run) routeRules() {
	in := r.cfg.Internet(r.in.Agent)
	level := Warning
	if in.InboundSet && in.Inbound == rosdockyml.InboundPublic {
		level = Error
	}
	for _, rt := range r.rh.Routes {
		if rt.State != routes.StateOpen || rt.Exposure != rosdockyml.ExposureInternet || rt.Kind != routes.KindService {
			continue
		}
		port := ""
		if rt.Target.Port != 0 {
			port = strconv.Itoa(rt.Target.Port)
		}
		target := rt.Target.Container
		if target == "" {
			target = rt.Target.Address
		}
		r.add(level, CodeRouteOpen, KindRoute, RouteAddress(rt), "proxy", rt.Proxy, "container", rt.Target.Container,
			"target", target, "port", port, "hosts", joinMax(rt.Hosts, maxListed), "paths", joinMax(rt.Paths, maxListed),
			"app_login", strconv.FormatBool(rt.AppLoginKnown))
	}
}

// entrypointRules reports Traefik routers that name an entry point their proxy does not have
// (D-190): Traefik turns such a router off, or uses it on its other entry points only, and says
// so only in its own log. A finding names a route by its address, so the routers of one address
// make one finding: off only if no router of the address has an entry point that works, such as
// a second router for https; proxy and container are those of the first.
func (r *run) entrypointRules() {
	byAddr := map[string]*entrypointGroup{}
	var order []string
	for _, rt := range r.rh.Routes {
		if len(rt.MissingEntrypoints) == 0 {
			continue
		}
		addr := RouteAddress(rt)
		g := byAddr[addr]
		if g == nil {
			g = &entrypointGroup{first: rt}
			byAddr[addr] = g
			order = append(order, addr)
		}
		g.routers.add(rt.Name)
		for _, ep := range rt.MissingEntrypoints {
			g.missing.add(ep)
		}
		for _, l := range rt.MissingLike {
			g.like.add(l)
		}
	}
	for _, rt := range r.rh.Routes {
		if g := byAddr[RouteAddress(rt)]; g != nil {
			for _, l := range rt.Listeners {
				if !slices.Contains(rt.MissingEntrypoints, l) {
					g.active.add(l)
				}
			}
		}
	}
	for _, addr := range order {
		g := byAddr[addr]
		r.add(Warning, CodeRouteEntrypointMissing, KindRoute, addr, "proxy", g.first.Proxy, "container", g.first.Target.Container,
			"router", joinMax(g.routers.items, maxListed), "entrypoints", joinMax(g.missing.items, maxListed),
			"like", joinMax(g.like.items, maxListed), "active", joinMax(g.active.items, maxListed),
			"off", strconv.FormatBool(len(g.active.items) == 0), "spelling", strconv.FormatBool(len(g.like.items) > 0))
	}
}

// entrypointGroup collects the routers of one address for entrypointRules.
type entrypointGroup struct {
	first                          routes.Route
	routers, missing, like, active nameSet
}

// nameSet keeps names once, in the order they came.
type nameSet struct {
	items []string
	seen  map[string]bool
}

func (s *nameSet) add(name string) {
	if s.seen == nil {
		s.seen = map[string]bool{}
	}
	if !s.seen[name] {
		s.seen[name] = true
		s.items = append(s.items, name)
	}
}

// sablierRules reports what keeps a container that Sablier stops from waking (D-148).
func (r *run) sablierRules() {
	for _, p := range r.rh.SablierProblems {
		switch p.Kind {
		case routes.SablierGroupEmpty:
			r.add(Warning, CodeSablierGroupEmpty, KindRoute, RouteAddress(*p.Route), "proxy", p.Route.Proxy, "container", p.Route.Target.Container, "group", p.Group)
		case routes.SablierNeverWoken:
			r.add(Info, CodeSablierNeverWoken, KindContainer, p.Container)
		case routes.SablierRouteLost:
			r.add(Warning, CodeSablierRouteLost, KindContainer, p.Container, "proxy", p.Route.Proxy, "route", RouteAddress(*p.Route))
		}
	}
}

// RouteAddress is how a finding names a route: its first host name and first path, "*" for
// every host name.
func RouteAddress(rt routes.Route) string {
	host := "*"
	if len(rt.Hosts) > 0 {
		host = rt.Hosts[0]
	}
	if len(rt.Paths) > 0 && rt.Paths[0] != "/" {
		return host + "/" + strings.TrimPrefix(rt.Paths[0], "/")
	}
	return host
}

// dnsRules reports the names that the DNS check found missing or leading elsewhere twice in a
// row (D-162), at the container that asks for them or, for names entered by hand, at the host,
// with the DNS servers that answered so; with codes of their own the hosts whose agents found so
// at the DNS server of their own system (D-171).
func (r *run) dnsRules() {
	type found struct{ names, servers, answers []string }
	by := map[[2]string]*found{}
	var order [][2]string
	for _, res := range r.in.DNS {
		if !res.Report {
			continue
		}
		code := CodeDNSMissing
		if res.State == dnscheck.StateOther {
			code = CodeDNSOtherTarget
		}
		server := res.Server
		if res.View != "" {
			code, server = CodeDNSMissingAtAgent, res.View
			if res.State == dnscheck.StateOther {
				code = CodeDNSOtherAtAgent
			}
		}
		k := [2]string{res.Container, code}
		f := by[k]
		if f == nil {
			f = &found{}
			by[k] = f
			order = append(order, k)
		}
		if !slices.Contains(f.names, res.Name) {
			f.names = append(f.names, res.Name)
		}
		if !slices.Contains(f.servers, server) {
			f.servers = append(f.servers, server)
		}
		for _, a := range res.Answers {
			if !slices.Contains(f.answers, a) {
				f.answers = append(f.answers, a)
			}
		}
	}
	for _, k := range order {
		f := by[k]
		// A name entered by hand at the host has no container: the finding is at the host.
		kind, object := KindContainer, k[0]
		if object == "" {
			kind, object = KindHost, r.in.Agent
		}
		who := "servers"
		if k[1] == CodeDNSMissingAtAgent || k[1] == CodeDNSOtherAtAgent {
			who = "agents"
		}
		if k[1] == CodeDNSMissing || k[1] == CodeDNSMissingAtAgent {
			r.add(Warning, k[1], kind, object, "names", joinMax(f.names, maxListed), who, joinMax(f.servers, maxListed))
			continue
		}
		r.add(Warning, k[1], kind, object, "names", joinMax(f.names, maxListed), who, joinMax(f.servers, maxListed),
			"answers", joinMax(f.answers, maxListed))
	}
}
