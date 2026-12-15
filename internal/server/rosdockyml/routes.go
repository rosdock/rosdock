package rosdockyml

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// The settings of stage A4.3.1 (D-66, D-81, D-117): the internet access and the VPN ranges of
// a host at every level, the proxies of a host and login services of one's own (6.15). They
// change only how routes are judged and shown, never a security rule (D-92).

// Directions of the internet access (D-66).
const (
	InboundPublic    = "public"    // the host has an address the internet reaches
	InboundForwarded = "forwarded" // a router forwards ports from the internet to the host
	InboundNone      = "none"      // nothing from the internet reaches the host
	OutboundDirect   = "direct"
	OutboundProxy    = "proxy" // only through a proxy of the network (HTTP_PROXY)
	OutboundNone     = "none"
)

// Exposures of a listener and of a route (6.15, 6.19).
const (
	ExposureInternet = "internet"
	ExposureLAN      = "lan"
	ExposureVPN      = "vpn"
	ExposureLocal    = "local"
)

// Kinds of proxies (6.15). "none" says that a container recognised by its image is no proxy.
var ProxyKinds = []string{"traefik", "caddy", "nginx-proxy", "swag", "cloudflared", "npm", "none"}

// Kinds of login services of one's own (6.15).
var AuthKinds = []string{"login", "basic", "ip-allowlist", "mtls", "custom"}

// Limits of these settings.
const (
	MaxVPNCIDRs       = 64
	MaxProxies        = 64
	MaxEntrypoints    = 32
	MaxAuthProviders  = 64
	MaxAuthMatchItems = 64
)

// InternetSettings is the key internet as written; an empty field is not set at this level.
type InternetSettings struct {
	Inbound  string `yaml:"inbound,omitempty" json:"inbound"`
	Outbound string `yaml:"outbound,omitempty" json:"outbound"`
}

// Internet is the internet access in effect for a host: the most specific level that sets a
// direction wins, else public and direct (D-66).
type Internet struct {
	Inbound  string `json:"inbound"`
	Outbound string `json:"outbound"`
	// InboundSet: inbound is written at a level of the host, global, site or agent. Only then
	// is an open route from the internet an error (D-119).
	InboundSet bool `json:"inbound_set"`
}

// ProxySettings is one entry of proxies in the file of an agent, keyed by container name
// (D-81): the kind, if the image does not tell it, and the exposure of entry points.
type ProxySettings struct {
	Kind        string            `yaml:"kind,omitempty" json:"kind"`
	Entrypoints map[string]string `yaml:"entrypoints,omitempty" json:"entrypoints"`
}

// AuthProviderSettings is one login service of one's own (6.15).
type AuthProviderSettings struct {
	Kind  string            `yaml:"kind" json:"kind"`
	Match AuthMatchSettings `yaml:"match" json:"match"`
}

// AuthMatchSettings says how a route is recognised as passing the service: by a Traefik
// middleware, by the address of a forward-auth request, or by the image of the service.
type AuthMatchSettings struct {
	TraefikMiddlewares []string `yaml:"traefik_middlewares,omitempty" json:"traefik_middlewares"`
	ForwardAuthURLs    []string `yaml:"forward_auth_urls,omitempty" json:"forward_auth_urls"`
	Images             []string `yaml:"images,omitempty" json:"images"`
}

// AuthProvider is a login service of one's own with its name, as it applies to a host.
type AuthProvider struct {
	Name string `json:"name"`
	AuthProviderSettings
}

var (
	containerName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$`)
	entrypointName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$`)
	middlewareName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,126}(@[A-Za-z0-9_-]{1,63})?$`)
	imageName      = regexp.MustCompile(`^[a-z0-9][a-z0-9._/:-]{0,254}$`)
	httpURL        = regexp.MustCompile(`^https?://[^\s"'<>\\` + "`" + `]{1,500}$`)
)

// ContainerName reports whether s can be the name of a Docker container.
func ContainerName(s string) bool { return containerName.MatchString(s) }

func checkInternet(i *InternetSettings) error {
	if i == nil {
		return nil
	}
	if i.Inbound != "" && !slices.Contains([]string{InboundPublic, InboundForwarded, InboundNone}, i.Inbound) {
		return errors.New("internet.inbound: must be public, forwarded or none")
	}
	if i.Outbound != "" && !slices.Contains([]string{OutboundDirect, OutboundProxy, OutboundNone}, i.Outbound) {
		return errors.New("internet.outbound: must be direct, proxy or none")
	}
	return nil
}

// CheckInternet checks the key internet as the UI sends it.
func CheckInternet(i InternetSettings) error { return checkInternet(&i) }

func compileVPN(list []string) ([]netip.Prefix, error) {
	if len(list) > MaxVPNCIDRs {
		return nil, fmt.Errorf("vpn_cidrs: at most %d ranges", MaxVPNCIDRs)
	}
	out := make([]netip.Prefix, 0, len(list))
	for _, s := range list {
		p, err := netip.ParsePrefix(strings.TrimSpace(s))
		if err != nil {
			return nil, fmt.Errorf("vpn_cidrs: %q is not a range such as 10.8.0.0/24 or fd00:8::/64", s)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// CheckVPNCIDRs checks the key vpn_cidrs as the UI sends it.
func CheckVPNCIDRs(list []string) error {
	_, err := compileVPN(list)
	return err
}

func checkProxies(m map[string]ProxySettings) error {
	if len(m) > MaxProxies {
		return fmt.Errorf("proxies: at most %d containers", MaxProxies)
	}
	for name, p := range m {
		if !ContainerName(name) {
			return fmt.Errorf("proxies: %q is not a container name", name)
		}
		if err := CheckProxy(p); err != nil {
			return fmt.Errorf("proxies.%s.%v", name, err)
		}
	}
	return nil
}

// CheckProxy checks one entry of proxies; the message starts with the key inside the entry.
func CheckProxy(p ProxySettings) error {
	if p.Kind != "" && !slices.Contains(ProxyKinds, p.Kind) {
		return fmt.Errorf("kind: must be one of %s", strings.Join(ProxyKinds, ", "))
	}
	if len(p.Entrypoints) > MaxEntrypoints {
		return fmt.Errorf("entrypoints: at most %d", MaxEntrypoints)
	}
	for ep, exp := range p.Entrypoints {
		if !entrypointName.MatchString(ep) {
			return fmt.Errorf("entrypoints: %q is not the name of an entry point", ep)
		}
		if !slices.Contains([]string{ExposureInternet, ExposureLAN, ExposureVPN, ExposureLocal}, exp) {
			return fmt.Errorf("entrypoints.%s: must be internet, lan, vpn or local", ep)
		}
	}
	return nil
}

func checkAuthProviders(m map[string]AuthProviderSettings) error {
	if len(m) > MaxAuthProviders {
		return fmt.Errorf("auth_providers: at most %d", MaxAuthProviders)
	}
	for name, p := range m {
		if !SitePattern.MatchString(name) {
			return fmt.Errorf("auth_providers: %q is not a valid name (a-z, 0-9, _, . and -, at most 63 characters)", name)
		}
		if err := CheckAuthProvider(p); err != nil {
			return fmt.Errorf("auth_providers.%s.%v", name, err)
		}
	}
	return nil
}

// CheckAuthProvider checks one login service; the message starts with the key inside it.
func CheckAuthProvider(p AuthProviderSettings) error {
	if !slices.Contains(AuthKinds, p.Kind) {
		return fmt.Errorf("kind: must be one of %s", strings.Join(AuthKinds, ", "))
	}
	m := p.Match
	if len(m.TraefikMiddlewares)+len(m.ForwardAuthURLs)+len(m.Images) == 0 {
		return errors.New("match: needs at least one middleware, address or image")
	}
	for _, l := range []struct {
		key  string
		list []string
		re   *regexp.Regexp
		what string
	}{
		{"traefik_middlewares", m.TraefikMiddlewares, middlewareName, "a Traefik middleware such as sso@file"},
		{"forward_auth_urls", m.ForwardAuthURLs, httpURL, "an http(s) address"},
		{"images", m.Images, imageName, "an image such as example/sso"},
	} {
		if len(l.list) > MaxAuthMatchItems {
			return fmt.Errorf("match.%s: at most %d", l.key, MaxAuthMatchItems)
		}
		for _, s := range l.list {
			if !l.re.MatchString(s) {
				return fmt.Errorf("match.%s: %q is not %s", l.key, s, l.what)
			}
		}
	}
	return nil
}

// checkRouteKeys checks internet, vpn_cidrs and auth_providers of one level.
func checkRouteKeys(i *InternetSettings, vpn []string, auth map[string]AuthProviderSettings) error {
	if err := checkInternet(i); err != nil {
		return err
	}
	if _, err := compileVPN(vpn); err != nil {
		return err
	}
	return checkAuthProviders(auth)
}

// routeSettings are the keys of A4.3.1 of all files, by level.
type routeSettings struct {
	internetGlobal InternetSettings
	internetSite   map[string]InternetSettings
	internetAgent  map[string]InternetSettings
	vpnGlobal      []netip.Prefix
	vpnSite        map[string][]netip.Prefix
	vpnAgent       map[string][]netip.Prefix
	proxies        map[string]map[string]ProxySettings        // agent → container → entry
	authGlobal     map[string]AuthProviderSettings            // name → service
	authAgent      map[string]map[string]AuthProviderSettings // agent → name → service
}

// Internet returns the internet access of a host (D-66): per direction the agent's file, else
// its site, else the global file, else public and direct.
func (c *Config) Internet(agent string) Internet {
	out := Internet{Inbound: InboundPublic, Outbound: OutboundDirect}
	levels := []InternetSettings{c.routes.internetGlobal, c.routes.internetSite[c.SiteOf[agent]], c.routes.internetAgent[agent]}
	for _, l := range levels {
		if l.Inbound != "" {
			out.Inbound, out.InboundSet = l.Inbound, true
		}
		if l.Outbound != "" {
			out.Outbound = l.Outbound
		}
	}
	return out
}

// VPNCIDRs returns the VPN ranges of a host besides Tailscale (6.19): those of the global
// file, of its site and of its own file together.
func (c *Config) VPNCIDRs(agent string) []netip.Prefix {
	var out []netip.Prefix
	for _, l := range [][]netip.Prefix{c.routes.vpnGlobal, c.routes.vpnSite[c.SiteOf[agent]], c.routes.vpnAgent[agent]} {
		for _, p := range l {
			if !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

// Proxies returns the entries of proxies in the file of an agent, by container name.
func (c *Config) Proxies(agent string) map[string]ProxySettings {
	return c.routes.proxies[agent]
}

// AuthProviders returns the login services of one's own for a host, sorted by name: the
// global ones, with an entry of the same name in the agent's file in their place.
func (c *Config) AuthProviders(agent string) []AuthProvider {
	m := map[string]AuthProviderSettings{}
	for n, p := range c.routes.authGlobal {
		m[n] = p
	}
	for n, p := range c.routes.authAgent[agent] {
		m[n] = p
	}
	out := make([]AuthProvider, 0, len(m))
	for n, p := range m {
		out = append(out, AuthProvider{Name: n, AuthProviderSettings: p})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// deriveRoutes collects the keys of A4.3.1. The files are checked already.
func (c *Config) deriveRoutes(g *global, agents map[string]*agentFile) {
	r := &c.routes
	r.internetSite, r.internetAgent = map[string]InternetSettings{}, map[string]InternetSettings{}
	r.vpnSite, r.vpnAgent = map[string][]netip.Prefix{}, map[string][]netip.Prefix{}
	r.proxies, r.authAgent = map[string]map[string]ProxySettings{}, map[string]map[string]AuthProviderSettings{}
	if g != nil {
		if g.Internet != nil {
			r.internetGlobal = *g.Internet
		}
		r.vpnGlobal, _ = compileVPN(g.VPNCIDRs)
		r.authGlobal = g.AuthProviders
		for name, s := range g.Sites {
			if s.Internet != nil {
				r.internetSite[name] = *s.Internet
			}
			if v, _ := compileVPN(s.VPNCIDRs); len(v) > 0 {
				r.vpnSite[name] = v
			}
		}
	}
	for agent, a := range agents {
		if a.Internet != nil {
			r.internetAgent[agent] = *a.Internet
		}
		if v, _ := compileVPN(a.VPNCIDRs); len(v) > 0 {
			r.vpnAgent[agent] = v
		}
		if len(a.Proxies) > 0 {
			r.proxies[agent] = a.Proxies
		}
		if len(a.AuthProviders) > 0 {
			r.authAgent[agent] = a.AuthProviders
		}
	}
}
