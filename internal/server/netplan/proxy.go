package netplan

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v4"
	"golang.org/x/net/publicsuffix"

	"github.com/rosdock/rosdock/internal/yamlx"
)

// The way in through Traefik for a new stack (B2.4, D-189): the labels of a router and its
// service at the chosen service, with the entry points, the TLS and the login middleware that
// most routes of the proxy use, or the labels that mark the route as public on purpose with a
// reason. A service that has routers of its own keeps them, and nothing is added.

// Route is the way in that the person asked for.
type Route struct {
	// Router names the router and its service; free on the host (RouterName).
	Router  string
	Address string
	Port    int
	// Entrypoints, TLS and CertResolver come from the routes of the proxy; no entry points:
	// every entry point.
	Entrypoints  []string
	TLS          bool
	CertResolver string
	// Middleware brings the login; "" only for a public route.
	Middleware string
	Public     bool
	Reason     string
	// Networks are those of the Traefik container: without one shared, Traefik cannot reach
	// the service.
	Networks []string
}

// Codes of the notes of the way in.
const (
	// Changes.
	NoteRoute  = "proxy.route"  // service, address, router
	NoteLogin  = "proxy.login"  // middleware
	NotePublic = "proxy.public" // reason
	// Warnings.
	NoteHasRoutes   = "proxy.has_routes"     // service: it has routers of its own, nothing was added
	NoteNoNetwork   = "proxy.no_network"     // service: it shares no network with Traefik
	NoteRouterTaken = "proxy.router_taken"   // router: a router of the file has a name the host uses
	NoteAuthKept    = "proxy.auth_kept"      // service: it has rosdock.auth or its reason already, which stay
	NoteDisabled    = "proxy.disabled"       // service: traefik.enable is false, which stays
	NoteNoCert      = "proxy.no_certificate" // address: Let's Encrypt gives it no certificate
)

// RouterName returns the name for the router of a new stack: the stack, else the stack and the
// service, else that with a number, whichever the host and the files do not use yet. Only
// a-z, 0-9, _ and - stay, as a dot would split the name in a label.
func RouterName(stack, service string, taken map[string]bool) string {
	clean := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
				return r
			}
			return '-'
		}, strings.ToLower(s))
	}
	name := clean(stack)
	if !taken[name] {
		return name
	}
	base := name + "-" + clean(service)
	if !taken[base] {
		return base
	}
	for i := 2; ; i++ {
		if n := base + "-" + strconv.Itoa(i); !taken[n] {
			return n
		}
	}
}

// RouterNames adds the names of the HTTP routers in the labels, lower case.
func RouterNames(labels map[string]string, into map[string]bool) {
	for k := range labels {
		if name, ok := routerOf(k); ok {
			into[name] = true
		}
	}
}

// TraefikNames adds the names a container takes in the Docker provider of Traefik, lower case:
// its HTTP routers and services, and the name of the router and service that Traefik makes for
// a container that names none: for Compose <service>_<project>, else the container, both made
// letters, digits and dashes as Traefik does, so <service>-<project> for Compose. Traefik
// joins a service of the same name from two containers, so the name of a new router, which
// names its service too, must be free of both.
func TraefikNames(container string, labels map[string]string, into map[string]bool) {
	RouterNames(labels, into)
	for k := range labels {
		if name, ok := serviceOf(k); ok {
			into[name] = true
		}
	}
	name := container
	if svc, project := labels["com.docker.compose.service"], labels["com.docker.compose.project"]; svc != "" && project != "" {
		name = svc + "_" + project
	}
	if n := normalize(name); n != "" {
		into[n] = true
	}
}

// normalize is the name Traefik makes of a container or service: letters and digits, the rest
// joined by single dashes.
func normalize(s string) string {
	return strings.ToLower(strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	}), "-"))
}

// FileNames adds the names of the HTTP routers and services in the labels of a Compose file,
// lower case. A file that cannot be read adds none.
func FileNames(data []byte, into map[string]bool) {
	doc, err := yamlx.Parse(data, limits)
	if err != nil || doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return
	}
	services := lookup(doc.Content[0], "services")
	if services == nil || services.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(services.Content); i += 2 {
		for _, k := range labelKeys(lookup(services.Content[i+1], "labels")) {
			if name, ok := routerOf(k); ok {
				into[name] = true
			}
			if name, ok := serviceOf(k); ok {
				into[name] = true
			}
		}
	}
}

// routerOf returns the router of a label traefik.http.routers.<name>.<field>.
func routerOf(key string) (string, bool) {
	return nameOf(key, "traefik.http.routers.")
}

// serviceOf returns the service of a label traefik.http.services.<name>.<field>.
func serviceOf(key string) (string, bool) {
	return nameOf(key, "traefik.http.services.")
}

func nameOf(key, prefix string) (string, bool) {
	rest, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(key)), prefix)
	if !ok {
		return "", false
	}
	name, _, ok := strings.Cut(rest, ".")
	return name, ok && name != ""
}

// labelKeys returns the keys of the labels of a service, as a mapping or a list of key=value.
func labelKeys(labels *yaml.Node) []string {
	var out []string
	switch {
	case labels == nil:
	case labels.Kind == yaml.MappingNode:
		for i := 0; i+1 < len(labels.Content); i += 2 {
			out = append(out, labels.Content[i].Value)
		}
	case labels.Kind == yaml.SequenceNode:
		for _, x := range labels.Content {
			k, _, _ := strings.Cut(x.Value, "=")
			out = append(out, k)
		}
	}
	return out
}

// routers warns of every router in the labels of the file whose name the host uses already: a
// copy brings the routers of its source, and Traefik would join them with the source's.
func (p *planner) routers(services *yaml.Node) {
	if len(p.h.Routers) == 0 {
		return
	}
	seen := map[string]bool{}
	for i := 0; i+1 < len(services.Content); i += 2 {
		for _, k := range labelKeys(lookup(services.Content[i+1], "labels")) {
			if name, ok := routerOf(k); ok && p.h.Routers[name] && !seen[name] {
				seen[name] = true
				p.warn(NoteRouterTaken, map[string]string{"router": name})
			}
		}
	}
}

// route writes the labels of the way in at the service.
func (p *planner) route(root, svc *yaml.Node, c Choice) bool {
	r := c.Proxy
	if svc.Kind != yaml.MappingNode || shared(svc) || shared(lookup(svc, "labels")) {
		p.warnOnce(NoteAnchorService, map[string]string{"service": c.Service})
		return false
	}
	labels := lookup(svc, "labels")
	// labels: without a value, as a file may have it to fill in later, is filled where it is.
	blank := empty(labels)
	if blank {
		labels = nil
	}
	keys := labelKeys(labels)
	for _, k := range keys {
		if _, ok := routerOf(k); ok {
			p.warn(NoteHasRoutes, map[string]string{"service": c.Service})
			return false
		}
	}
	if labels != nil && labels.Kind != yaml.MappingNode && labels.Kind != yaml.SequenceNode {
		p.warnOnce(NoteAnchorService, map[string]string{"service": c.Service})
		return false
	}
	pre := "traefik.http.routers." + r.Router + "."
	list := [][2]string{
		{"traefik.enable", "true"},
		{pre + "rule", "Host(`" + r.Address + "`)"},
	}
	if len(r.Entrypoints) > 0 {
		list = append(list, [2]string{pre + "entrypoints", strings.Join(r.Entrypoints, ",")})
	}
	if r.TLS {
		list = append(list, [2]string{pre + "tls", "true"})
	}
	if r.CertResolver != "" {
		list = append(list, [2]string{pre + "tls.certresolver", r.CertResolver})
	}
	if !r.Public {
		list = append(list, [2]string{pre + "middlewares", r.Middleware})
	}
	list = append(list,
		[2]string{pre + "service", r.Router},
		[2]string{"traefik.http.services." + r.Router + ".loadbalancer.server.port", strconv.Itoa(r.Port)})
	// An earlier rosdock.auth or reason is the person's own and stays, as does traefik.enable;
	// a rosdock.auth of its own also decides how a route behind the login counts.
	kept := r.Public && (hasKey(keys, "rosdock.auth") || hasKey(keys, "rosdock.auth.reason"))
	if kept || !r.Public && hasKey(keys, "rosdock.auth") {
		p.warn(NoteAuthKept, map[string]string{"service": c.Service})
	}
	if r.Public && !kept {
		list = append(list, [2]string{"rosdock.auth", "public"}, [2]string{"rosdock.auth.reason", r.Reason})
	}
	if v, ok := labelValue(labels, "traefik.enable"); ok {
		if on, err := strconv.ParseBool(strings.TrimSpace(v)); err != nil || !on {
			p.warn(NoteDisabled, map[string]string{"service": c.Service})
		}
	}
	if labels == nil {
		labels = &yaml.Node{Kind: yaml.MappingNode}
		if blank {
			old := lookup(svc, "labels")
			labels.HeadComment, labels.LineComment, labels.FootComment = old.HeadComment, old.LineComment, old.FootComment
		}
		set(svc, "labels", labels)
	}
	for _, kv := range list {
		if hasKey(labelKeys(labels), kv[0]) {
			continue // traefik.enable written already
		}
		// Compose fills in variables in labels too: $$ keeps a $ of the reason as it is.
		v := strings.ReplaceAll(kv[1], "$", "$$")
		if labels.Kind == yaml.MappingNode {
			labels.Content = append(labels.Content, str(kv[0]), str(v))
		} else {
			labels.Content = append(labels.Content, str(kv[0]+"="+v))
		}
	}
	p.change(NoteRoute, map[string]string{"service": c.Service, "address": r.Address, "router": r.Router})
	switch {
	case kept:
	case r.Public:
		p.change(NotePublic, map[string]string{"reason": r.Reason})
	default:
		p.change(NoteLogin, map[string]string{"middleware": r.Middleware})
	}
	// Compose names the networks after the project: the name of the file, else the stack.
	project := c.Stack
	if n := lookup(root, "name"); n != nil && n.Kind == yaml.ScalarNode && n.Value != "" && !strings.Contains(n.Value, "$") {
		project = n.Value
	}
	if !p.reaches(root, svc, project, r.Networks) {
		p.warn(NoteNoNetwork, map[string]string{"service": c.Service})
	}
	if r.CertResolver != "" && !certifiable(r.Address) {
		p.warn(NoteNoCert, map[string]string{"address": r.Address})
	}
	return true
}

// reaches reports whether Traefik can reach the service: Traefik runs in the network of the
// host, which reaches every container, the service names the network for Traefik in
// traefik.docker.network (the plan of the hub networks does), shares a network with it, or uses
// the network of something else; with network_mode: none it has no network. A network of the
// file without a name of its own is named after the project.
func (p *planner) reaches(root, svc *yaml.Node, project string, traefik []string) bool {
	if mode := lookup(svc, "network_mode"); mode != nil {
		return mode.Kind != yaml.ScalarNode || strings.TrimSpace(mode.Value) != "none"
	}
	if slices.Contains(traefik, "host") {
		return true
	}
	if hasKey(labelKeys(lookup(svc, "labels")), "traefik.docker.network") {
		return true
	}
	defs := lookup(root, "networks")
	var keys []string
	switch nets := lookup(svc, "networks"); {
	case nets == nil, empty(nets):
		keys = []string{"default"}
	case nets.Kind == yaml.MappingNode:
		for i := 0; i+1 < len(nets.Content); i += 2 {
			keys = append(keys, nets.Content[i].Value)
		}
	case nets.Kind == yaml.SequenceNode:
		for _, x := range nets.Content {
			keys = append(keys, x.Value)
		}
	default:
		return true // an alias of a value elsewhere: not known here
	}
	for _, k := range keys {
		name := project + "_" + k
		if def := lookup(defs, k); def != nil {
			if n := lookup(def, "name"); n != nil && n.Kind == yaml.ScalarNode {
				name = n.Value
			} else if external(def) {
				name = externalName(k, def)
			}
		}
		for _, t := range traefik {
			if t == name {
				return true
			}
		}
	}
	return false
}

// certifiable reports whether Let's Encrypt can give the address a certificate, as far as the
// name tells, by the rules of Boulder, its software: no IP address, which Traefik cannot match
// to a certificate either, as a client names no server for an IP address; no _, no - at the edge
// of a label, no label of the form ab--, which only punycode (xn--) may have, at most 10 labels;
// and an ending of the public suffix list, as app.lan or nas.local of a home network get none,
// nor does an ending itself (tested with Traefik 3.8 and Pebble, D-189). Traefik answers such an
// address with its own certificate, which browsers warn of.
func certifiable(addr string) bool {
	if _, err := netip.ParseAddr(addr); err == nil {
		return false
	}
	labels := strings.Split(addr, ".")
	if len(labels) > 10 {
		return false
	}
	for _, l := range labels {
		if l == "" || strings.Contains(l, "_") || l[0] == '-' || l[len(l)-1] == '-' ||
			len(l) >= 4 && l[2:4] == "--" && !strings.HasPrefix(l, "xn--") {
			return false
		}
	}
	ps, icann := publicsuffix.PublicSuffix(addr)
	return addr != ps && (icann || strings.Contains(ps, "."))
}

// empty reports whether a node is a null value, as a key without a value has.
func empty(n *yaml.Node) bool {
	return n != nil && n.Kind == yaml.ScalarNode && (n.Tag == "!!null" || n.Value == "" || n.Value == "~" || n.Value == "null")
}

// hasKey reports whether a label has the key, written exactly so, as Traefik and rosdock read
// their labels.
func hasKey(keys []string, key string) bool {
	for _, k := range keys {
		if strings.TrimSpace(k) == key {
			return true
		}
	}
	return false
}

// labelValue returns the value of a label of a mapping or a list of key=value.
func labelValue(labels *yaml.Node, key string) (string, bool) {
	switch {
	case labels == nil:
	case labels.Kind == yaml.MappingNode:
		for i := 0; i+1 < len(labels.Content); i += 2 {
			if strings.TrimSpace(labels.Content[i].Value) == key {
				return labels.Content[i+1].Value, true
			}
		}
	case labels.Kind == yaml.SequenceNode:
		for _, x := range labels.Content {
			if k, v, _ := strings.Cut(x.Value, "="); strings.TrimSpace(k) == key {
				return v, true
			}
		}
	}
	return "", false
}

// warnOnce warns unless the same warning was given already.
func (p *planner) warnOnce(code string, params map[string]string) {
	for _, n := range p.res.Warnings {
		if n.Code == code && n.Params["service"] == params["service"] {
			return
		}
	}
	p.warn(code, params)
}
