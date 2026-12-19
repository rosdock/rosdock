package findings

import (
	"strconv"
	"strings"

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
