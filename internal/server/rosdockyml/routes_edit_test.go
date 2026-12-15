package rosdockyml

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestEditRoutes(t *testing.T) {
	src := []byte("# Settings\nsites:\n  zingst:\n    agents: [nas]\n  berlin:\n")
	sso := AuthProviderSettings{Kind: "login", Match: AuthMatchSettings{TraefikMiddlewares: []string{"sso@file"}}}
	out, err := SetGlobalRoutes(src, RouteLevel{
		Internet:      InternetSettings{Outbound: OutboundProxy},
		VPNCIDRs:      []string{" 10.8.0.0/24 ", ""},
		AuthProviders: map[string]AuthProviderSettings{"my-sso": sso},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(out), "# Settings") || !strings.Contains(string(out), "zingst") {
		t.Fatalf("%s", out)
	}
	c := configOf(t, map[string]string{GlobalPath: string(out)})
	g := c.GlobalRoutes()
	if g.Internet.Outbound != OutboundProxy || !reflect.DeepEqual(g.VPNCIDRs, []string{"10.8.0.0/24"}) || g.AuthProviders["my-sso"].Kind != "login" {
		t.Fatalf("%+v\n%s", g, out)
	}

	// A site: its keys go into its block, the agents stay; a site without block works too.
	out, err = SetSiteRoutes(out, "zingst", RouteLevel{Internet: InternetSettings{Inbound: InboundForwarded}, VPNCIDRs: []string{"10.9.0.0/24"}})
	if err != nil {
		t.Fatal(err)
	}
	out, err = SetSiteRoutes(out, "berlin", RouteLevel{Internet: InternetSettings{Inbound: InboundNone}})
	if err != nil {
		t.Fatal(err)
	}
	c = configOf(t, map[string]string{GlobalPath: string(out)})
	if c.SiteOf["nas"] != "zingst" || c.Internet("nas").Inbound != InboundForwarded || c.Internet("nas").Outbound != OutboundProxy {
		t.Fatalf("%+v\n%s", c.Internet("nas"), out)
	}
	if s := c.SiteRoutes("berlin"); s.Internet.Inbound != InboundNone || len(s.VPNCIDRs) != 0 {
		t.Fatalf("berlin: %+v", s)
	}
	if _, err := SetSiteRoutes(out, "rostock", RouteLevel{}); !errors.Is(err, ErrUnknownSite) {
		t.Fatalf("unknown site: %v", err)
	}
	if _, err := SetSiteRoutes(out, "zingst", RouteLevel{AuthProviders: map[string]AuthProviderSettings{"a": sso}}); err == nil {
		t.Fatal("auth_providers for a site")
	}
	// Empty values remove the keys of the site, but not the site.
	out, err = SetSiteRoutes(out, "zingst", RouteLevel{})
	if err != nil || strings.Contains(string(out), "10.9.0.0") || !strings.Contains(string(out), "agents: [nas]") {
		t.Fatalf("%s %v", out, err)
	}
	// Empty values remove the global keys.
	out, err = SetGlobalRoutes(out, RouteLevel{})
	if err != nil || strings.Contains(string(out), "auth_providers") || strings.Contains(string(out), "vpn_cidrs") || strings.Contains(string(out), "outbound") {
		t.Fatalf("%s %v", out, err)
	}
	if _, err := SetGlobalRoutes(out, RouteLevel{Proxies: map[string]ProxySettings{"traefik": {Kind: "traefik"}}}); err == nil {
		t.Fatal("proxies in the global file")
	}
	if _, err := SetGlobalRoutes(out, RouteLevel{Internet: InternetSettings{Inbound: "maybe"}}); err == nil {
		t.Fatal("bad inbound")
	}
	if _, err := SetGlobalRoutes(out, RouteLevel{VPNCIDRs: []string{"wireguard"}}); err == nil {
		t.Fatal("bad range")
	}
	if _, err := SetGlobalRoutes([]byte("deploy: x\n"), RouteLevel{}); err == nil {
		t.Fatal("edited an invalid file")
	}

	// An agent: all four keys, and back to the header.
	agent := NewAgentFile("nas")
	l := RouteLevel{
		Internet:      InternetSettings{Inbound: InboundNone, Outbound: OutboundNone},
		VPNCIDRs:      []string{"100.100.0.0/16"},
		Proxies:       map[string]ProxySettings{"traefik": {Kind: "traefik", Entrypoints: map[string]string{"websecure": ExposureInternet, "wg": ExposureVPN}}},
		AuthProviders: map[string]AuthProviderSettings{"lan-only": {Kind: "ip-allowlist", Match: AuthMatchSettings{TraefikMiddlewares: []string{"lan@docker"}}}},
	}
	out, err = SetAgentRoutes(agent, l)
	if err != nil {
		t.Fatal(err)
	}
	c = configOf(t, map[string]string{AgentPath("nas"): string(out)})
	a := c.AgentRoutes("nas")
	if a.Internet != l.Internet || !reflect.DeepEqual(a.VPNCIDRs, l.VPNCIDRs) || !reflect.DeepEqual(a.Proxies, l.Proxies) || !reflect.DeepEqual(a.AuthProviders, l.AuthProviders) {
		t.Fatalf("%+v\n%s", a, out)
	}
	if again, _ := SetAgentRoutes(out, l); string(again) != string(out) {
		t.Fatalf("not stable:\n%s\n%s", out, again)
	}
	if back, err := SetAgentRoutes(out, RouteLevel{}); err != nil || strings.TrimSpace(string(back)) != strings.TrimSpace(string(agent)) {
		t.Fatalf("back to the header only: %q %v", back, err)
	}
	bad := []RouteLevel{
		{Proxies: map[string]ProxySettings{"traefik": {Kind: "haproxy"}}},
		{Proxies: map[string]ProxySettings{"-x": {Kind: "traefik"}}},
		{Proxies: map[string]ProxySettings{"traefik": {Entrypoints: map[string]string{"web": "public"}}}},
		{AuthProviders: map[string]AuthProviderSettings{"a": {Kind: "login"}}},
		{AuthProviders: map[string]AuthProviderSettings{"a": {Kind: "login", Match: AuthMatchSettings{ForwardAuthURLs: []string{"javascript:alert(1)"}}}}},
	}
	for i, l := range bad {
		if _, err := SetAgentRoutes(agent, l); err == nil {
			t.Errorf("%d accepted", i)
		}
	}
}

// The levels read as the form shows them: empty lists and maps, never null.
func TestRouteLevelsEmpty(t *testing.T) {
	c := Empty()
	for _, l := range []RouteLevel{c.GlobalRoutes(), c.SiteRoutes("x"), c.AgentRoutes("y")} {
		if l.VPNCIDRs == nil || l.Proxies == nil || l.AuthProviders == nil {
			t.Fatalf("%+v", l)
		}
	}
}
