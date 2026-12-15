package rosdockyml

import (
	"errors"
	"net/netip"
	"strings"

	"go.yaml.in/yaml/v4"
)

// The forms of D-117 write the keys of A4.3.1 one level at a time: internet, vpn_cidrs and
// auth_providers of the global file, internet and vpn_cidrs of a site, all four of an agent.
// An empty value removes its key; comments and the order of the other keys stay (D-48).

// RouteLevel are the keys of A4.3.1 of one level as written.
type RouteLevel struct {
	Internet      InternetSettings                `json:"internet"`
	VPNCIDRs      []string                        `json:"vpn_cidrs"`
	Proxies       map[string]ProxySettings        `json:"proxies"`
	AuthProviders map[string]AuthProviderSettings `json:"auth_providers"`
}

// ErrUnknownSite is returned when the keys of a site that the global file does not name are
// written.
var ErrUnknownSite = errors.New("the site is not in the global file")

func level(i InternetSettings, vpn []netip.Prefix, proxies map[string]ProxySettings, auth map[string]AuthProviderSettings) RouteLevel {
	l := RouteLevel{Internet: i, VPNCIDRs: make([]string, 0, len(vpn)), Proxies: map[string]ProxySettings{}, AuthProviders: map[string]AuthProviderSettings{}}
	for _, p := range vpn {
		l.VPNCIDRs = append(l.VPNCIDRs, p.String())
	}
	for k, v := range proxies {
		l.Proxies[k] = v
	}
	for k, v := range auth {
		l.AuthProviders[k] = v
	}
	return l
}

// GlobalRoutes returns the keys of the global file.
func (c *Config) GlobalRoutes() RouteLevel {
	r := &c.routes
	return level(r.internetGlobal, r.vpnGlobal, nil, r.authGlobal)
}

// SiteRoutes returns the keys of a site in the global file.
func (c *Config) SiteRoutes(site string) RouteLevel {
	r := &c.routes
	return level(r.internetSite[site], r.vpnSite[site], nil, nil)
}

// AgentRoutes returns the keys of the file of an agent.
func (c *Config) AgentRoutes(agent string) RouteLevel {
	r := &c.routes
	return level(r.internetAgent[agent], r.vpnAgent[agent], r.proxies[agent], r.authAgent[agent])
}

// Levels of the route settings (D-117).
const (
	LevelGlobal = "global"
	LevelSite   = "site"
	LevelAgent  = "agent"
)

// Check checks the keys of a level and returns them without blank ranges: only an agent
// has proxies, a site has no auth_providers.
func (l RouteLevel) Check(lvl string) (RouteLevel, error) {
	if lvl != LevelAgent && len(l.Proxies) > 0 {
		return l, errors.New("proxies: only in the file of an agent")
	}
	if lvl == LevelSite && len(l.AuthProviders) > 0 {
		return l, errors.New("auth_providers: not for a site")
	}
	vpn := make([]string, 0, len(l.VPNCIDRs))
	for _, s := range l.VPNCIDRs {
		if s = strings.TrimSpace(s); s != "" {
			vpn = append(vpn, s)
		}
	}
	l.VPNCIDRs = vpn
	if err := checkRouteKeys(&l.Internet, l.VPNCIDRs, l.AuthProviders); err != nil {
		return l, err
	}
	return l, checkProxies(l.Proxies)
}

// putKey sets key in the mapping m to v, or removes it with del.
func putKey(m *yaml.Node, key string, v any, del bool) error {
	if del {
		remove(m, key)
		return nil
	}
	n, err := encode(v)
	if err != nil {
		return err
	}
	if old := lookup(m, key); old != nil {
		*old = *n
	} else {
		m.Content = append(m.Content, scalar(key), n)
	}
	return nil
}

// putLevel writes the keys of a level into the mapping m. yaml writes the keys of a map in
// order, so the same settings always give the same file.
func putLevel(m *yaml.Node, l RouteLevel, lvl string) error {
	in := l.Internet
	if err := putKey(m, "internet", in, in.Inbound == "" && in.Outbound == ""); err != nil {
		return err
	}
	if err := putKey(m, "vpn_cidrs", l.VPNCIDRs, len(l.VPNCIDRs) == 0); err != nil {
		return err
	}
	if lvl == LevelAgent {
		if err := putKey(m, "proxies", l.Proxies, len(l.Proxies) == 0); err != nil {
			return err
		}
	}
	if lvl != LevelSite {
		return putKey(m, "auth_providers", l.AuthProviders, len(l.AuthProviders) == 0)
	}
	return nil
}

// SetGlobalRoutes returns the global file with internet, vpn_cidrs and auth_providers of l.
func SetGlobalRoutes(data []byte, l RouteLevel) ([]byte, error) {
	l, err := l.Check(LevelGlobal)
	if err != nil {
		return nil, err
	}
	if _, err := parseGlobal(data); err != nil {
		return nil, err
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	if err := putLevel(root, l, LevelGlobal); err != nil {
		return nil, err
	}
	return checkedGlobal(finish(data, doc, root))
}

// SetSiteRoutes returns the global file with internet and vpn_cidrs of a site that the file
// names.
func SetSiteRoutes(data []byte, site string, l RouteLevel) ([]byte, error) {
	if !SitePattern.MatchString(site) {
		return nil, ErrUnknownSite
	}
	l, err := l.Check(LevelSite)
	if err != nil {
		return nil, err
	}
	g, err := parseGlobal(data)
	if err != nil {
		return nil, err
	}
	if _, ok := g.Sites[site]; !ok {
		return nil, ErrUnknownSite
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	// The site is in the file, so sites is a mapping and the block of the site a mapping or
	// null; child makes a null block an empty mapping.
	s := child(child(root, "sites", yaml.MappingNode), site, yaml.MappingNode)
	if err := putLevel(s, l, LevelSite); err != nil {
		return nil, err
	}
	return checkedGlobal(dump(doc))
}

// SetAgentRoutes returns the file of an agent with the four keys of l.
func SetAgentRoutes(data []byte, l RouteLevel) ([]byte, error) {
	l, err := l.Check(LevelAgent)
	if err != nil {
		return nil, err
	}
	if _, err := parseAgent(data); err != nil {
		return nil, err
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	if err := putLevel(root, l, LevelAgent); err != nil {
		return nil, err
	}
	return checkedAgent(finish(data, doc, root))
}
