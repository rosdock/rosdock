// Package routes builds the routes of a host from its state and its settings (prompt 6.15,
// stage A4.3.1): one model for every reverse proxy, filled by an adapter per proxy. The
// graph, the route lists, the counts and later the findings (A4.3.2) work only with this
// model, never with the details of a proxy.
//
// The adapters only read. What one does not understand it marks as "custom" (not evaluated);
// it never reports a route as protected unless it is sure (6.15).
package routes

import (
	"net/netip"
	"slices"
	"sort"
	"strings"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// Kinds of protection of a route (6.15).
const (
	ProtLogin       = "login"        // a login service in front, Provider names it
	ProtBasic       = "basic"        // basic or digest authentication at the proxy
	ProtIPAllowlist = "ip-allowlist" // only some addresses
	ProtMTLS        = "mtls"         // client certificates
	ProtAppLogin    = "app-login"    // open, the application has its own login (label rosdock.auth: app)
	ProtPublic      = "public"       // open on purpose (label rosdock.auth: public with a reason, or a health path)
	ProtCustom      = "custom"       // a middleware or directive rosdock does not evaluate
)

// States of a route, from its protections: what the lists, the graph and the counts show.
const (
	StateProtected = "protected"
	StateAppLogin  = "app-login"
	StatePublic    = "public"
	StateCustom    = "custom" // "not evaluated"
	StateOpen      = "open"
	StateRedirect  = "redirect"
	StateCatchAll  = "catch-all"
)

// Kinds of routes (6.15).
const (
	KindService  = "service"
	KindRedirect = "redirect"
	KindCatchAll = "catch-all"
)

// Sources of a route (6.15).
const (
	SourceLabel = "label"
	SourceFile  = "file"
)

// Route is one way in through a reverse proxy.
type Route struct {
	Proxy     string   `json:"proxy"`          // container name of the proxy
	ProxyKind string   `json:"proxy_kind"`     // traefik, caddy, …
	Name      string   `json:"name,omitempty"` // name at the proxy: Traefik router, cloudflared rule number
	Proto     string   `json:"proto"`          // http, tcp, udp
	Hosts     []string `json:"hosts,omitzero"` // host names; empty: every host name
	Paths     []string `json:"paths,omitzero"` // paths; empty: every path
	Rule      string   `json:"rule,omitempty"` // as written, for Traefik
	Listeners []string `json:"listeners,omitzero"`
	Target    Target   `json:"target"`
	Exposure  string   `json:"exposure"` // internet, lan, vpn, local
	// ListenerExposure is how far the entry point reaches when an IP filter narrows Exposure.
	ListenerExposure string       `json:"listener_exposure,omitempty"`
	Protection       []Protection `json:"protection,omitzero"`
	State            string       `json:"state"`
	Kind             string       `json:"kind"`
	Source           string       `json:"source"`
	File             string       `json:"file,omitempty"` // path in the repository, for SourceFile
	HealthOnly       bool         `json:"health_only,omitzero"`
	// Sleeping: the target is stopped and Sablier starts it on demand (D-70); no problem.
	Sleeping bool `json:"sleeping,omitzero"`
	// AppLoginKnown: the target's image is a known application with its own login (D-121).
	AppLoginKnown bool `json:"app_login_known,omitzero"`
	// DNS is the dnsweaver of the host that makes a DNS record for the host names (D-149).
	DNS string `json:"dns,omitempty"`

	// MissingEntrypoints are the entry points the router names that the proxy does not have,
	// as written (D-190): Traefik turns the router off if it has none of them, else it leaves
	// them out. Only when rosdock read every entry point of the proxy.
	MissingEntrypoints []string `json:"missing_entrypoints,omitzero"`
	// MissingLike are the entry points of the proxy that one of MissingEntrypoints names in
	// another case, such as webSecure for websecure.
	MissingLike []string `json:"missing_like,omitzero"`

	definedBy string        // the container whose labels define it; "" for files
	sablier   []*sablierUse // the Sablier middlewares in front
	traefik   *traefikUse   // what a new route takes from a Traefik router (D-189)
}

// Target is where a route leads.
type Target struct {
	Container string `json:"container,omitempty"` // a container of the host; "" if unknown or elsewhere
	Port      int    `json:"port,omitzero"`
	Address   string `json:"address,omitempty"` // as written, when it is no container of the host
	State     string `json:"state,omitempty"`   // the state of the container
}

// Protection is one protection of a route.
type Protection struct {
	Kind     string `json:"kind"`
	Provider string `json:"provider,omitempty"` // login service or auth_providers entry; middleware for custom
	Reason   string `json:"reason,omitempty"`   // for public, from rosdock.auth.reason
	// For an IP filter whose ranges rosdock read (D-139): the ranges as written, how far
	// they let a request come from (Limit), or why they do not narrow the route (Note).
	Ranges string `json:"ranges,omitempty"`
	Limit  string `json:"limit,omitempty"`
	Note   string `json:"note,omitempty"`

	ipStrategy bool // the client address comes from X-Forwarded-For
}

// Notes on an IP filter that does not narrow its route (D-139).
const (
	NoteIPStrategy = "ip-strategy"     // the address is read from a header a client can set
	NoteTunnel     = "tunnel"          // a tunnel delivers the requests: they come from its address
	NoteDocker     = "docker-networks" // a range overlaps a Docker network: relayed requests pass
	NoteNoDocker   = "docker-unknown"  // the Docker networks of the host are not known
	NoteBadRange   = "invalid-range"   // a range is not readable
)

// Proxy is a reverse proxy of the host.
type Proxy struct {
	Container string `json:"container"`
	Kind      string `json:"kind"`
	// FromSettings: the kind comes from proxies in _rosdock.yml, not from the image.
	FromSettings bool         `json:"from_settings,omitzero"`
	Listeners    []Listener   `json:"listeners,omitzero"`
	Exposure     string       `json:"exposure"` // the widest of its listeners
	NotEvaluated string       `json:"not_evaluated,omitempty"`
	Files        []FileStatus `json:"files,omitzero"`
}

// Listener is an entry point of a proxy and how far it reaches.
type Listener struct {
	Name     string `json:"name"`
	Port     int    `json:"port,omitzero"`
	Exposure string `json:"exposure"`
	// FromSettings: the exposure comes from proxies.<container>.entrypoints.
	FromSettings bool `json:"from_settings,omitzero"`
}

// FileStatus tells whether a configuration file of a proxy was read from the repository.
type FileStatus struct {
	Mount string `json:"mount"`          // the path inside the proxy container
	Path  string `json:"path,omitempty"` // in the repository; "" when it is not there
	Read  bool   `json:"read"`
	Note  string `json:"note,omitempty"` // a code: file.missing, file.outside, file.unsupported, file.invalid
}

// Counts are the routes of a host by state (6.15: open apart from own login and public).
type Counts struct {
	Open      int `json:"open"`
	AppLogin  int `json:"app_login"`
	Public    int `json:"public"`
	Protected int `json:"protected"`
	Custom    int `json:"custom"`
}

// Host is everything about the routes of one host.
type Host struct {
	Proxies []Proxy  `json:"proxies"`
	Routes  []Route  `json:"routes"`
	Sablier []string `json:"sablier,omitzero"` // containers Sablier starts on demand, sorted
	// Sleepers are the same containers with what Sablier is told about them (D-148).
	Sleepers []Sleeper `json:"sleepers,omitzero"`
	DNS      *DNS      `json:"dns,omitempty"` // dnsweaver (D-149)
	Counts   Counts    `json:"counts"`
	// SablierProblems are what keeps containers from waking, for the findings.
	SablierProblems []SablierProblem `json:"-"`
}

// Files gives the files of the repository at a fixed commit (D-116).
type Files interface {
	// Below returns the regular files at the path p or below the folder p, keyed by path.
	Below(p string) map[string][]byte
}

// Input is what the routes of one host are built from.
type Input struct {
	Agent   string
	Objects *protocol.StateObjects
	Config  *rosdockyml.Config
	Files   Files // nil: no files
}

// host holds what the adapters share while building.
type host struct {
	in         Input
	byName     map[string]*protocol.Container
	byDNS      map[string]*protocol.Container // names, aliases and DNS names in networks
	internet   rosdockyml.Internet
	vpn        []netip.Prefix
	providers  []rosdockyml.AuthProvider
	sablier    map[string]*Sleeper // what Sablier looks after, by container
	groups     map[string][]string // group of Sablier → its containers, sorted
	wakeLinks  int                 // routes to containers counted so far, see maxWakeLinks
	problems   []SablierProblem
	proxies    []*proxyState
	routes     []Route
	traefikCfg *traefikConf            // the configuration from labels and files, shared by every Traefik
	tunnels    map[string]map[int]bool // proxy container → ports a tunnel leads to
	// middlewareUnknown: a Traefik router names a middleware or plugin rosdock does not know.
	middlewareUnknown bool
}

type proxyState struct {
	Proxy
	c       *protocol.Container
	epKnown bool // Traefik: rosdock read every entry point the proxy has (D-190)
}

// Build returns the routes of a host.
func Build(in Input) *Host {
	h := &host{in: in, byName: map[string]*protocol.Container{}, byDNS: map[string]*protocol.Container{}, sablier: map[string]*Sleeper{}}
	cfg := in.Config
	if cfg == nil {
		cfg = rosdockyml.Empty()
		h.in.Config = cfg
	}
	h.internet, h.vpn, h.providers = cfg.Internet(in.Agent), cfg.VPNCIDRs(in.Agent), cfg.AuthProviders(in.Agent)
	var containers []protocol.Container
	if in.Objects != nil {
		containers = in.Objects.Containers
	}
	for i := range containers {
		c := &containers[i]
		h.byName[c.Name] = c
		h.byDNS[c.Name] = c
	}
	for i := range containers { // a container name wins over an alias of another one
		c := &containers[i]
		for _, e := range c.Networks {
			for _, n := range append(slices.Clone(e.Aliases), e.DNSNames...) {
				if _, ok := h.byDNS[n]; !ok {
					h.byDNS[n] = c
				}
			}
		}
	}
	h.findProxies(containers)
	// Tunnels first: a tunnel to another proxy makes that proxy's port reachable from the internet.
	for _, p := range h.proxies {
		if p.Kind == KindCloudflared {
			h.cloudflared(p)
		}
	}
	for _, p := range h.proxies {
		switch p.Kind {
		case KindTraefik:
			h.traefik(p)
		case KindCaddy:
			h.caddy(p)
		case KindNginxProxy:
			h.nginxProxy(p)
		case KindSWAG:
			h.swag(p)
		case KindNPM:
			p.NotEvaluated = "proxy.npm" // read through its API from B3 (D-62)
		}
	}
	h.traefikElsewhere()
	h.sleepers()
	dns := h.dns()
	out := &Host{Proxies: []Proxy{}, Routes: h.routes, DNS: dns, SablierProblems: h.problems}
	for _, p := range h.proxies {
		out.Proxies = append(out.Proxies, p.Proxy)
	}
	for i := range out.Routes {
		h.finish(&out.Routes[i])
	}
	sort.SliceStable(out.Routes, func(i, j int) bool {
		a, b := out.Routes[i], out.Routes[j]
		return a.Proxy < b.Proxy || a.Proxy == b.Proxy && (a.Proto < b.Proto || a.Proto == b.Proto && a.Name < b.Name)
	})
	if out.Routes == nil {
		out.Routes = []Route{}
	}
	for name := range h.sablier {
		out.Sablier = append(out.Sablier, name)
	}
	sort.Strings(out.Sablier)
	for _, name := range out.Sablier {
		out.Sleepers = append(out.Sleepers, *h.sablier[name])
	}
	out.Counts = countOf(out.Routes)
	return out
}

// countOf counts routes by state.
func countOf(routes []Route) Counts {
	var n Counts
	for _, r := range routes {
		switch r.State {
		case StateOpen:
			n.Open++
		case StateAppLogin:
			n.AppLogin++
		case StatePublic:
			n.Public++
		case StateProtected:
			n.Protected++
		case StateCustom:
			n.Custom++
		}
	}
	return n
}

// Overview is the host without what only the page of a container shows: who wakes whom and the
// records of dnsweaver. For all containers together it can be much.
func (x *Host) Overview() *Host {
	out := *x
	out.Sleepers = nil
	if x.DNS != nil {
		out.DNS = &DNS{Container: x.DNS.Container}
	}
	return &out
}

// ForContainer returns the routes that lead to the container and, if it is a proxy, the
// proxy with its routes, with their counts. It shares lists with x: callers must not change it.
func (x *Host) ForContainer(name string) *Host {
	out := &Host{Proxies: []Proxy{}, Routes: []Route{}}
	for _, p := range x.Proxies {
		if p.Container == name {
			out.Proxies = append(out.Proxies, p)
		}
	}
	for _, r := range x.Routes {
		if r.Target.Container == name || r.Proxy == name {
			out.Routes = append(out.Routes, r)
		}
	}
	if slices.Contains(x.Sablier, name) {
		out.Sablier = []string{name}
	}
	for _, s := range x.Sleepers {
		if s.Container == name {
			out.Sleepers = append(out.Sleepers, s)
		}
	}
	if x.DNS != nil {
		dns := DNS{Container: x.DNS.Container}
		for _, r := range x.DNS.Records {
			if r.Container == name {
				dns.Records = append(dns.Records, r)
			}
		}
		if len(dns.Records) > 0 || dns.Container == name {
			out.DNS = &dns
		}
	}
	out.Counts = countOf(out.Routes)
	return out
}

// findProxies recognises the proxies of the host: by image, or by proxies.<name>.kind.
func (h *host) findProxies(containers []protocol.Container) {
	set := h.in.Config.Proxies(h.in.Agent)
	for i := range containers {
		c := &containers[i]
		kind, fromSettings := ProxyKindOf(c.Image), false
		if s, ok := set[c.Name]; ok && s.Kind != "" {
			kind, fromSettings = s.Kind, true
		}
		if kind == "" || kind == KindNone {
			continue
		}
		h.proxies = append(h.proxies, &proxyState{Proxy: Proxy{Container: c.Name, Kind: kind, FromSettings: fromSettings}, c: c})
	}
	sort.Slice(h.proxies, func(i, j int) bool { return h.proxies[i].Container < h.proxies[j].Container })
}

// IsProxy reports whether a container of the host is a recognised reverse proxy (D-73).
func (x *Host) IsProxy(name string) bool {
	for _, p := range x.Proxies {
		if p.Container == name {
			return true
		}
	}
	return false
}

// finish sets the state of a route from its protections and kind, and what the target tells.
func (h *host) finish(r *Route) {
	if c := h.byName[r.Target.Container]; c != nil {
		r.Target.State = c.State
		r.Sleeping = h.sablier[c.Name] != nil && c.State != "running"
		r.AppLoginKnown = HasAppLogin(c.Image)
	}
	h.ipFilters(r)
	switch r.Kind {
	case KindRedirect:
		r.State = StateRedirect
		return
	case KindCatchAll:
		r.State = StateCatchAll
		return
	}
	r.State = StateOf(r.Protection)
}

// StateOf returns the state that protections give a route: protected beats own login, own
// login beats public, public beats not evaluated; nothing is open.
func StateOf(ps []Protection) string {
	state := StateOpen
	rank := map[string]int{StateOpen: 0, StateCustom: 1, StatePublic: 2, StateAppLogin: 3, StateProtected: 4}
	for _, p := range ps {
		s := StateProtected
		switch p.Kind {
		case ProtAppLogin:
			s = StateAppLogin
		case ProtPublic:
			s = StatePublic
		case ProtCustom:
			s = StateCustom
		}
		if rank[s] > rank[state] {
			state = s
		}
	}
	return state
}

// labelProtections adds what the labels rosdock.auth, rosdock.auth.<router> and
// rosdock.health of the target say (6.15, D-69). Only a person sets them.
func (h *host) labelProtections(r *Route) {
	c := h.byName[r.Target.Container]
	if c == nil {
		return
	}
	v := strings.ToLower(strings.TrimSpace(c.Labels["rosdock.auth"]))
	if r.Name != "" {
		if own, ok := c.Labels["rosdock.auth."+r.Name]; ok && r.Name != "reason" {
			v = strings.ToLower(strings.TrimSpace(own))
		}
	}
	reason := strings.TrimSpace(c.Labels["rosdock.auth.reason"])
	switch {
	case v == "app":
		r.Protection = append(r.Protection, Protection{Kind: ProtAppLogin})
	case v == "public" && reason != "":
		r.Protection = append(r.Protection, Protection{Kind: ProtPublic, Reason: clipRunes(reason, 200)})
	}
	if StateOf(r.Protection) == StateOpen && r.Proto == "http" && IsHealthRule(r.Rule, c.Labels["rosdock.health"]) {
		r.HealthOnly = true
		r.Protection = append(r.Protection, Protection{Kind: ProtPublic})
	}
}

// clipRunes keeps the first n characters of s, as the reason of a new stack is bounded.
func clipRunes(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

// clip keeps at most n bytes of s, in whole characters.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}
