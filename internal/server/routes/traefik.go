package routes

import (
	"maps"
	"net/url"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// The Traefik adapter (6.15, D-69): routers, middlewares and services from the labels of every
// container, also stopped ones (a stopped container can start at any time), and from the
// dynamic files of the repository (files.go). Middlewares are resolved by their type, not
// their name.

type router struct {
	proto, name, provider string // provider: docker or file
	rule, middlewares     string
	entrypoints, service  string
	priority              string
	tlsOptions            string // tls.options: client certificates (mTLS) come from there
	tls                   bool   // tls=true or any other tls.* label, which turns it on
	certResolver          string // tls.certresolver
	container             string // the container whose labels define it
	file                  string // the file that defines it
}

type middleware struct {
	typ        string      // lower case: forwardauth, basicauth, redirectscheme, chain, plugin, …
	address    string      // forwardauth.address
	chain      []string    // chain.middlewares
	sablier    *sablierUse // the Sablier plugin
	ranges     []string    // ipallowlist.sourcerange
	ipStrategy bool        // ipallowlist.ipstrategy: the address from X-Forwarded-For
}

// isAllowlistType reports whether a middleware type is an IP filter (ipWhiteList is the name
// before Traefik 3).
func isAllowlistType(typ string) bool { return typ == "ipallowlist" || typ == "ipwhitelist" }

type service struct {
	port      int    // loadbalancer.server.port
	url       string // loadbalancer.servers[0].url, from files
	container string
}

type traefikConf struct {
	routers     []*router
	middlewares map[string]*middleware // name@provider
	services    map[string]*service    // name@provider
	tlsOptions  map[string]bool        // name@file → requires client certificates
	files       []FileStatus
	byFile      bool // dynamic files were read
}

// redirectTypes are middlewares that only redirect (D-69).
var redirectTypes = map[string]bool{"redirectscheme": true, "redirectregex": true}

// labelConf reads the Traefik configuration from the labels of every container.
func (h *host) labelConf() *traefikConf {
	t := &traefikConf{middlewares: map[string]*middleware{}, services: map[string]*service{}, tlsOptions: map[string]bool{}}
	names := make([]string, 0, len(h.byName))
	for n := range h.byName {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		c := h.byName[n]
		routers := map[string]*router{}
		keys := make([]string, 0, len(c.Labels))
		for k := range c.Labels {
			if strings.HasPrefix(k, "traefik.") {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := c.Labels[k]
			parts := strings.Split(k, ".")
			if len(parts) < 5 {
				continue
			}
			proto, section, name, field := parts[1], parts[2], parts[3], strings.ToLower(parts[4])
			if proto != "http" && proto != "tcp" && proto != "udp" {
				continue
			}
			switch section {
			case "routers":
				r := routers[proto+"/"+name]
				if r == nil {
					r = &router{proto: proto, name: name, provider: "docker", container: c.Name}
					routers[proto+"/"+name] = r
				}
				switch field {
				case "rule":
					r.rule = v
				case "middlewares":
					r.middlewares = v
				case "entrypoints":
					r.entrypoints = v
				case "service":
					r.service = v
				case "priority":
					r.priority = v
				case "tls":
					// Any tls.* label turns TLS on, as Traefik reads them.
					switch {
					case len(parts) == 5:
						if on, _ := strconv.ParseBool(strings.TrimSpace(v)); on {
							r.tls = true
						}
					case len(parts) == 6 && strings.EqualFold(parts[5], "options"):
						r.tlsOptions, r.tls = v, true
					case len(parts) == 6 && strings.EqualFold(parts[5], "certresolver"):
						r.certResolver, r.tls = v, true
					default:
						r.tls = true
					}
				}
			case "middlewares":
				key := name + "@docker"
				m := t.middlewares[key]
				if m == nil {
					m = &middleware{typ: field}
					t.middlewares[key] = m // the first definition wins, as in the old version
				}
				if m.typ != field {
					continue
				}
				switch {
				case field == "forwardauth" && len(parts) == 6 && strings.EqualFold(parts[5], "address"):
					m.address = v
				case field == "chain" && len(parts) == 6 && strings.EqualFold(parts[5], "middlewares"):
					m.chain = splitList(v)
				case field == "plugin" && len(parts) >= 6 && strings.EqualFold(parts[5], "sablier"):
					if m.sablier == nil {
						m.sablier = &sablierUse{}
					}
					if len(parts) == 7 {
						m.sablier.set(parts[6], v)
					}
				case isAllowlistType(field) && len(parts) == 6 && strings.EqualFold(parts[5], "sourcerange"):
					m.ranges = splitList(v)
				case isAllowlistType(field) && len(parts) >= 6 && strings.EqualFold(parts[5], "ipstrategy"):
					m.ipStrategy = true
				}
			case "services":
				key := name + "@docker"
				s := t.services[key]
				if s == nil {
					s = &service{container: c.Name}
					t.services[key] = s
				}
				if len(parts) == 7 && strings.EqualFold(parts[4], "loadbalancer") && strings.EqualFold(parts[5], "server") && strings.EqualFold(parts[6], "port") {
					s.port, _ = strconv.Atoi(strings.TrimSpace(v))
				}
			}
		}
		rk := make([]string, 0, len(routers))
		for k := range routers {
			rk = append(rk, k)
		}
		sort.Strings(rk)
		for _, k := range rk {
			t.routers = append(t.routers, routers[k])
		}
	}
	return t
}

// traefikArgs are the settings of a Traefik container from its command line: entry points
// with their port, and whether containers need traefik.enable=true.
type traefikArgs struct {
	entrypoints     map[string]int // name as written → port; 0 if not readable
	exposedDefault  bool
	exposedSet      bool // the command line sets exposedByDefault
	fileDirectory   string
	fileName        string
	configFile      string
	entrypointOrder []string
	internal        internalUse
	fileInternal    bool // the static file makes Traefik add the entry point "traefik"
}

// internalUse is what makes Traefik add its own entry point "traefik" on port 8080, as it does
// in SetEffectiveConfiguration: the API without TLS, the REST provider without TLS, or ping and
// the Prometheus metrics on their default entry point.
type internalUse struct {
	api, rest, ping, metrics        bool
	pingElsewhere, metricsElsewhere bool // a manual routing or another entry point
}

// on reports whether Traefik adds the entry point "traefik".
func (u internalUse) on() bool {
	return u.api || u.rest || u.ping && !u.pingElsewhere || u.metrics && !u.metricsElsewhere
}

// internalEntrypoint is the name and port of the entry point Traefik adds itself.
const internalEntrypoint, internalPort = "traefik", 8080

// set reads one key of the static configuration, lowercase, with its value.
func (u *internalUse) set(k, val string) {
	on := func() bool { b, err := strconv.ParseBool(strings.TrimSpace(val)); return err != nil || b }
	switch {
	case k == "api.insecure":
		u.api = on()
	case k == "providers.rest.insecure":
		u.rest = on()
	case k == "ping":
		u.ping = on()
	case strings.HasPrefix(k, "ping."):
		u.ping = true
		u.pingElsewhere = u.pingElsewhere || elsewhere(k[len("ping."):], val)
	case k == "metrics.prometheus":
		u.metrics = on()
	case strings.HasPrefix(k, "metrics.prometheus."):
		u.metrics = true
		u.metricsElsewhere = u.metricsElsewhere || elsewhere(k[len("metrics.prometheus."):], val)
	}
}

// elsewhere reports whether a key of ping or the Prometheus metrics moves them off the entry
// point "traefik". An empty entry point counts as none: rather a finding too few than a wrong one.
func elsewhere(k, val string) bool {
	switch k {
	case "entrypoint":
		v := strings.TrimSpace(val)
		return v != "" && v != internalEntrypoint
	case "manualrouting":
		b, err := strconv.ParseBool(strings.TrimSpace(val))
		return err != nil || b
	}
	return false
}

func argsOf(c *protocol.Container) traefikArgs {
	a := traefikArgs{entrypoints: map[string]int{}, exposedDefault: true}
	args := append(append([]string{}, c.Entrypoint...), c.Cmd...)
	for i := 0; i < len(args); i++ {
		s := args[i]
		if !strings.HasPrefix(s, "-") {
			continue
		}
		// Traefik reads its flags as the package flag does: with one dash or two.
		key, val, ok := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(s, "-"), "-"), "=")
		if key == "" {
			continue
		}
		if !ok && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			val, ok = args[i+1], true
		}
		if !ok {
			val = "true"
		}
		k := strings.ToLower(key)
		switch {
		case len(key) > len("entrypoints..address") && strings.EqualFold(key[:len("entrypoints.")], "entrypoints.") &&
			strings.EqualFold(key[len(key)-len(".address"):], ".address"):
			// The name keeps its spelling, only entryPoints and address are read without regard
			// to case: Traefik compares the names of entry points exactly (D-190). The length
			// keeps prefix and suffix apart, as in --entryPoints.address; the original key keeps
			// a name with letters that change their length in lowercase.
			name := key[len("entrypoints.") : len(key)-len(".address")]
			if !strings.Contains(name, ".") {
				if _, seen := a.entrypoints[name]; !seen {
					a.entrypointOrder = append(a.entrypointOrder, name)
				}
				a.entrypoints[name] = addressPort(val)
			}
		case k == "providers.docker.exposedbydefault":
			on, err := strconv.ParseBool(val) // as Traefik reads it: "0", "f" and "false" are false
			a.exposedDefault, a.exposedSet = err != nil || on, true
		case k == "providers.file.directory":
			a.fileDirectory = val
		case k == "providers.file.filename":
			a.fileName = val
		case k == "configfile":
			a.configFile = val
		default:
			a.internal.set(k, val)
		}
	}
	return a
}

// foldNames maps every name in lowercase to the first name in names that has it.
func foldNames(names []string) map[string]string {
	out := make(map[string]string, len(names))
	for _, n := range names {
		if _, seen := out[strings.ToLower(n)]; !seen {
			out[strings.ToLower(n)] = n
		}
	}
	return out
}

// entrypointsFromEnv reports whether the variables of the container set entry points of
// Traefik (TRAEFIK_ENTRYPOINTS_…), which rosdock does not read.
func entrypointsFromEnv(c *protocol.Container) bool {
	for _, e := range c.Env {
		name, _, _ := strings.Cut(e, "=")
		if strings.HasPrefix(strings.ToUpper(name), "TRAEFIK_ENTRYPOINTS_") {
			return true
		}
	}
	return false
}

// addressPort returns the port of an entry point address such as ":443", "0.0.0.0:443/tcp" or
// "[::]:443"; 0 if there is none.
func addressPort(s string) int {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "/")
	i := strings.LastIndex(s, ":")
	if i < 0 {
		return 0
	}
	p, err := strconv.Atoi(s[i+1:])
	if err != nil || p < 1 || p > 65535 {
		return 0
	}
	return p
}

// traefik builds the routes of one Traefik container.
func (h *host) traefik(p *proxyState) {
	if h.traefikCfg == nil {
		h.traefikCfg = h.labelConf()
	}
	args := argsOf(p.c)
	eps := args.entrypoints
	order := args.entrypointOrder
	static, sure := h.staticTraefik(p, &args)
	for _, name := range slices.Sorted(maps.Keys(static)) {
		if _, ok := eps[name]; !ok {
			eps[name] = static[name]
			order = append(order, name)
		}
	}
	// known: rosdock read every entry point the proxy has, so a router that names another one
	// is one Traefik turns off, or uses on its other entry points only. Not so if a static file
	// could not be read, if the variables of the container set entry points, or if none was
	// found at all (Traefik then has entry points of its own).
	known := sure && len(eps) > 0 && !entrypointsFromEnv(p.c)
	p.epKnown = known
	if _, ok := eps[internalEntrypoint]; !ok && (args.internal.on() || args.fileInternal) {
		eps[internalEntrypoint] = internalPort
		order = append(order, internalEntrypoint)
	}
	conf := h.traefikCfg
	if dyn := h.dynamicTraefik(p, &args); dyn != nil {
		conf = merge(conf, dyn)
	}
	p.Files = append(p.Files, conf.files...)
	// The person writes the names in the settings without regard to case: websecure there is
	// the entry point webSecure. A name the proxy does not have is added as written.
	settings := h.in.Config.Proxies(h.in.Agent)[p.Container].Entrypoints
	lower := map[string]string{}
	for _, k := range slices.Sorted(maps.Keys(settings)) {
		if _, seen := lower[strings.ToLower(k)]; !seen {
			lower[strings.ToLower(k)] = settings[k]
		}
	}
	have := map[string]bool{}
	for name := range eps {
		have[strings.ToLower(name)] = true
	}
	fromSettings := map[string]bool{}
	for _, k := range slices.Sorted(maps.Keys(settings)) {
		if l := strings.ToLower(k); !have[l] {
			have[l] = true
			eps[k] = 0
			order = append(order, k)
			fromSettings[k] = true
		}
	}
	sort.Strings(order)
	folded := foldNames(order)
	exposure := map[string]string{}
	for _, name := range order {
		l := Listener{Name: name, Port: eps[name]}
		switch {
		case lower[strings.ToLower(name)] != "":
			l.Exposure, l.FromSettings = lower[strings.ToLower(name)], true
		case l.Port != 0:
			l.Exposure = h.portExposure(p.c, l.Port)
		default:
			l.Exposure = h.portExposure(p.c, 0)
		}
		exposure[name] = l.Exposure
		p.Listeners = append(p.Listeners, l)
		p.Exposure = Wider(p.Exposure, l.Exposure)
	}
	if p.Exposure == "" {
		p.Exposure = h.portExposure(p.c, 0)
	}
	for _, r := range conf.routers {
		owner := h.byName[r.container]
		if r.provider == "docker" && owner != nil {
			// Traefik reads the label with strconv.ParseBool: 1, t, 0 and f count too
			on, err := strconv.ParseBool(strings.TrimSpace(owner.Labels["traefik.enable"]))
			explicit := err == nil
			if explicit && !on || !args.exposedDefault && !(explicit && on) {
				continue
			}
		}
		route := Route{Proxy: p.Container, ProxyKind: KindTraefik, Name: r.name, Proto: r.proto, Rule: r.rule,
			Hosts: RuleHosts(r.rule), Paths: RulePaths(r.rule), Kind: KindService, Source: SourceLabel, definedBy: r.container}
		if r.provider == "file" {
			route.Source, route.File = SourceFile, r.file
		}
		// Entry points: as listed, else every entry point of the proxy (Traefik's default).
		listed := splitList(r.entrypoints)
		if len(listed) == 0 {
			listed = order
		}
		seen, seenLike := map[string]bool{}, map[string]bool{}
		for _, ep := range listed {
			if seen[ep] {
				continue
			}
			seen[ep] = true
			route.Listeners = append(route.Listeners, ep)
			e, ok := exposure[ep]
			if !ok {
				// Only in the settings, or rosdock does not know every entry point: the name
				// is compared without regard to case, as before (D-190).
				like := folded[strings.ToLower(ep)]
				switch {
				case like != "" && (fromSettings[like] || !known):
					e = exposure[like]
				case known:
					route.MissingEntrypoints = append(route.MissingEntrypoints, ep)
					if like != "" && !seenLike[like] {
						seenLike[like] = true
						route.MissingLike = append(route.MissingLike, like)
					}
					continue
				default:
					e = p.Exposure // an entry point rosdock does not know: the widest of the proxy
				}
			}
			route.Exposure = Wider(route.Exposure, e)
		}
		if route.Exposure == "" {
			// Without an entry point Traefik has, it turns the router off. rosdock may still be
			// wrong about that, so it takes the widest of the proxy.
			route.Exposure = p.Exposure
		}
		route.Target = h.traefikTarget(conf, r, p)
		route.traefik = &traefikUse{entrypoints: splitList(r.entrypoints), tls: r.tls, certResolver: r.certResolver}
		h.traefikProtection(conf, r, &route)
		if route.Kind == KindService && r.proto == "http" && IsCatchAll(r.rule) {
			route.Kind = KindCatchAll
		}
		if route.Kind == KindService {
			h.labelProtections(&route)
		}
		h.routes = append(h.routes, route)
	}
}

// traefikElsewhere looks at the entry points a router names that its proxy does not have, when
// the host has more than one Traefik. Each reads the labels of every container, and a router is
// often meant for another one, kept apart by a constraint or by entry points of its own. An entry
// point that another Traefik has, or may have, is no finding; a router that its proxy turns off
// and another Traefik serves, or may serve, is left out at that proxy. It stays in the list at
// the other one, which reads the same labels.
func (h *host) traefikElsewhere() {
	var all []*proxyState
	for _, p := range h.proxies {
		if p.Kind == KindTraefik {
			all = append(all, p)
		}
	}
	if len(all) < 2 {
		return
	}
	// The entry points of the other proxies, for each proxy; nil if one of them may have any.
	others := map[string]map[string]bool{}
	for _, p := range all {
		names := map[string]bool{}
		for _, q := range all {
			if q == p {
				continue
			}
			if !q.epKnown {
				names = nil
				break
			}
			for _, l := range q.Listeners {
				names[l.Name] = true
			}
		}
		others[p.Container] = names
	}
	kept := h.routes[:0]
	for _, r := range h.routes {
		if r.ProxyKind == KindTraefik && len(r.MissingEntrypoints) > 0 {
			names := others[r.Proxy]
			off := len(r.Listeners) == len(r.MissingEntrypoints)
			var still []string
			for _, ep := range r.MissingEntrypoints {
				if names != nil && !names[ep] {
					still = append(still, ep)
				}
			}
			if off && len(still) == 0 {
				continue // turned off here; another Traefik serves it, or may serve it, and lists it
			}
			var like []string
			for _, l := range r.MissingLike {
				if slices.ContainsFunc(still, func(ep string) bool { return strings.EqualFold(ep, l) }) {
					like = append(like, l)
				}
			}
			r.MissingEntrypoints, r.MissingLike = still, like
		}
		kept = append(kept, r)
	}
	h.routes = kept
}

// traefikTarget finds the container and port a router leads to: its service, else the only
// service of its container, else the container with its only exposed port.
func (h *host) traefikTarget(conf *traefikConf, r *router, p *proxyState) Target {
	svc := r.service
	if svc != "" && !strings.Contains(svc, "@") {
		svc += "@" + r.provider
	}
	if svc == "" && r.container != "" {
		var own []string
		for k, s := range conf.services {
			if s.container == r.container {
				own = append(own, k)
			}
		}
		if len(own) == 1 {
			svc = own[0]
		}
	}
	if strings.HasSuffix(svc, "@internal") {
		return Target{Container: p.Container, Address: svc} // the dashboard or API of Traefik itself
	}
	if s := conf.services[svc]; s != nil {
		if s.container != "" {
			return Target{Container: s.container, Port: s.port}
		}
		return h.urlTarget(s.url)
	}
	if svc != "" && !strings.HasSuffix(svc, "@docker") {
		return Target{Address: svc}
	}
	if c := h.byName[r.container]; c != nil {
		t := Target{Container: c.Name}
		var exposed []int
		for _, pt := range c.Ports {
			if pt.Proto == "tcp" && !containsInt(exposed, pt.Port) {
				exposed = append(exposed, pt.Port)
			}
		}
		if len(exposed) == 1 {
			t.Port = exposed[0]
		}
		return t
	}
	return Target{}
}

// urlTarget resolves an address such as http://whoami:80 to a container of the host.
func (h *host) urlTarget(raw string) Target {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return Target{Address: clip(raw, 300)}
	}
	t := Target{Address: clip(raw, 300)}
	if c := h.byDNS[u.Hostname()]; c != nil {
		t.Container, t.Address = c.Name, ""
		t.Port, _ = strconv.Atoi(u.Port())
		if t.Port == 0 {
			t.Port = map[string]int{"http": 80, "https": 443}[u.Scheme]
		}
	}
	return t
}

// maxMiddlewares bounds how many middlewares of one router are followed: a chain can name
// thousands, and many routers the same chain.
const maxMiddlewares = 50

// traefikProtection resolves the middlewares of a router into protections, or marks the route
// as a redirect.
func (h *host) traefikProtection(conf *traefikConf, r *router, route *Route) {
	refs := splitList(r.middlewares)
	if HasClientIP(r.rule) {
		route.Protection = append(route.Protection, Protection{Kind: ProtIPAllowlist})
	}
	if opt := r.tlsOptions; opt != "" {
		if !strings.Contains(opt, "@") {
			opt += "@file" // TLS options exist only in files
		}
		if conf.tlsOptions[opt] {
			route.Protection = append(route.Protection, Protection{Kind: ProtMTLS})
		}
	}
	redirects, others := 0, 0
	var walk func(ref, provider string, depth int)
	seen := map[string]bool{} // a middleware named twice in chains adds nothing new
	walk = func(ref, provider string, depth int) {
		full := ref
		if !strings.Contains(ref, "@") {
			full = ref + "@" + provider
		}
		if seen[full] {
			return
		}
		if len(seen) >= maxMiddlewares {
			// What is not followed never makes a route look protected.
			h.middlewareUnknown = true
			others++
			return
		}
		seen[full] = true
		if p, ok := h.providerByMiddleware(full); ok {
			route.Protection = append(route.Protection, p)
			others++
			return
		}
		m := conf.middlewares[full]
		if m == nil || depth > 8 {
			h.middlewareUnknown = true
			route.Protection = append(route.Protection, Protection{Kind: ProtCustom, Provider: clip(full, 128)})
			others++
			return
		}
		switch {
		case redirectTypes[m.typ]:
			redirects++
		case m.typ == "chain":
			_, prov, _ := strings.Cut(full, "@")
			for _, c := range m.chain {
				walk(c, prov, depth+1)
			}
		case m.typ == "basicauth" || m.typ == "digestauth":
			route.Protection = append(route.Protection, Protection{Kind: ProtBasic})
			others++
		case isAllowlistType(m.typ):
			route.Protection = append(route.Protection, Protection{Kind: ProtIPAllowlist, Ranges: clip(strings.Join(m.ranges, ","), 512), ipStrategy: m.ipStrategy})
			others++
		case m.typ == "forwardauth":
			route.Protection = append(route.Protection, h.forwardAuth(m.address, full))
			others++
		case m.typ == "plugin":
			if m.sablier != nil {
				route.sablier = append(route.sablier, m.sablier)
			} else {
				h.middlewareUnknown = true // Sablier may be installed under another name
			}
			others++
		default:
			others++ // headers, compress, stripprefix …: no protection, no harm
		}
	}
	for _, ref := range refs {
		at := len(route.Protection)
		walk(ref, r.provider, 0)
		// The middleware named on the router that brings a login, for a new route (D-189).
		if route.traefik != nil && route.traefik.login == "" {
			for _, p := range route.Protection[at:] {
				if p.Kind == ProtLogin && p.Provider != "" {
					full := ref
					if !strings.Contains(ref, "@") {
						full = ref + "@" + r.provider
					}
					route.traefik.login, route.traefik.middleware = p.Provider, full
					break
				}
			}
		}
	}
	if redirects > 0 && others == 0 {
		route.Kind = KindRedirect
		route.Protection = nil
	}
}

// providerByMiddleware returns the protection of an auth_providers entry that names this
// middleware (6.15). A name without @ in the settings matches that name at every provider.
func (h *host) providerByMiddleware(full string) (Protection, bool) {
	base, _, _ := strings.Cut(full, "@")
	for _, p := range h.providers {
		for _, m := range p.Match.TraefikMiddlewares {
			if m == full || !strings.Contains(m, "@") && m == base {
				return providerProtection(p), true
			}
		}
	}
	return Protection{}, false
}

func providerProtection(p rosdockyml.AuthProvider) Protection {
	switch p.Kind {
	case "basic":
		return Protection{Kind: ProtBasic, Provider: p.Name}
	case "ip-allowlist":
		return Protection{Kind: ProtIPAllowlist, Provider: p.Name}
	case "mtls":
		return Protection{Kind: ProtMTLS, Provider: p.Name}
	case "custom":
		return Protection{Kind: ProtCustom, Provider: p.Name}
	}
	return Protection{Kind: ProtLogin, Provider: p.Name}
}

// addressUnder reports whether a forward-auth address is the configured address or lies below
// it: same scheme and host, no user part (http://auth:9091@evil.example names evil.example), and
// the path at a segment boundary (http://auth:90910 is not http://auth:9091).
func addressUnder(address, base string) bool {
	a, errA := url.Parse(address)
	b, errB := url.Parse(base)
	if errA != nil || errB != nil || a.Host == "" || b.Host == "" || a.User != nil || b.User != nil {
		return false
	}
	if a.Scheme != b.Scheme || !strings.EqualFold(a.Host, b.Host) { // DNS names ignore the case
		return false
	}
	ap := cleanPath(a.Path) // "/auth/../evil" is "/evil": the path the request ends up at
	bp := strings.TrimSuffix(cleanPath(b.Path), "/")
	return ap == cleanPath(b.Path) || bp == "" || strings.HasPrefix(ap, bp+"/")
}

// cleanPath resolves "." and ".." in a URL path; an empty path stays empty.
func cleanPath(p string) string {
	if p == "" {
		return ""
	}
	return path.Clean("/" + p)
}

// forwardAuth judges the address a proxy asks before it lets a request through (6.15): an
// address of auth_providers; else the container behind the address, by its image; else the
// path of a known login service, unless the address names a container of the host that is
// none. Anything else is not evaluated.
func (h *host) forwardAuth(address, mw string) Protection {
	for _, p := range h.providers {
		for _, u := range p.Match.ForwardAuthURLs {
			if addressUnder(address, u) {
				return providerProtection(p)
			}
		}
	}
	var target *protocol.Container
	if u, err := url.Parse(address); err == nil && u.Hostname() != "" {
		target = h.byDNS[u.Hostname()]
	}
	if target != nil {
		for _, p := range h.providers {
			for _, img := range p.Match.Images {
				if imageIs(target.Image, img) || strings.HasPrefix(Repository(target.Image), img+"/") {
					return providerProtection(p)
				}
			}
		}
		if s := LoginServiceOf(target.Image); s != "" {
			return Protection{Kind: ProtLogin, Provider: s}
		}
		return Protection{Kind: ProtCustom, Provider: clip(mw, 128)}
	}
	if s := loginServiceByPath(address); s != "" && s != ProviderVouch {
		return Protection{Kind: ProtLogin, Provider: s}
	}
	return Protection{Kind: ProtCustom, Provider: clip(mw, 128)}
}

func splitList(s string) []string {
	var out []string
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func containsInt(l []int, n int) bool {
	for _, x := range l {
		if x == n {
			return true
		}
	}
	return false
}

// merge returns the configuration of labels with that of files added; files do not replace
// what the labels define, as each has its own provider name.
func merge(a, b *traefikConf) *traefikConf {
	out := &traefikConf{middlewares: map[string]*middleware{}, services: map[string]*service{}, tlsOptions: b.tlsOptions, files: b.files, byFile: b.byFile}
	out.routers = append(append(out.routers, a.routers...), b.routers...)
	for k, v := range a.middlewares {
		out.middlewares[k] = v
	}
	for k, v := range b.middlewares {
		out.middlewares[k] = v
	}
	for k, v := range a.services {
		out.services[k] = v
	}
	for k, v := range b.services {
		out.services[k] = v
	}
	return out
}
