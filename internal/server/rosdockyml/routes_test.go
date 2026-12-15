package rosdockyml

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"
)

func TestRouteKeys(t *testing.T) {
	good := map[string]string{
		"internet":    "internet:\n  inbound: forwarded\n  outbound: proxy\n",
		"inbound":     "internet:\n  inbound: none\n",
		"vpn":         "vpn_cidrs: [10.8.0.0/24, 'fd00:8::/64']\n",
		"site":        "sites:\n  home:\n    agents: [nas]\n    internet: {inbound: forwarded}\n    vpn_cidrs: [10.9.0.0/24]\n",
		"auth":        "auth_providers:\n  my-sso:\n    kind: login\n    match:\n      traefik_middlewares: [sso@file]\n      forward_auth_urls: ['http://sso:9000/verify']\n      images: [example/sso]\n",
		"auth basic":  "auth_providers:\n  office:\n    kind: ip-allowlist\n    match: {traefik_middlewares: [office-only]}\n",
		"empty lists": "vpn_cidrs: []\nauth_providers: {}\n",
	}
	for name, src := range good {
		if _, err := parseGlobal([]byte(src)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := map[string]string{
		"inbound":           "internet:\n  inbound: yes\n",
		"outbound":          "internet:\n  outbound: vpn\n",
		"internet extra":    "internet:\n  inbound: none\n  via: x\n",
		"vpn":               "vpn_cidrs: [10.8.0.0]\n",
		"vpn text":          "vpn_cidrs: [wireguard]\n",
		"site inbound":      "sites:\n  home:\n    internet: {inbound: open}\n",
		"site vpn":          "sites:\n  home:\n    vpn_cidrs: [x]\n",
		"auth kind":         "auth_providers:\n  a:\n    kind: sso\n    match: {images: [a/b]}\n",
		"auth no match":     "auth_providers:\n  a:\n    kind: login\n    match: {}\n",
		"auth name":         "auth_providers:\n  My SSO:\n    kind: login\n    match: {images: [a/b]}\n",
		"auth url":          "auth_providers:\n  a:\n    kind: login\n    match: {forward_auth_urls: ['javascript:alert(1)']}\n",
		"auth middleware":   "auth_providers:\n  a:\n    kind: login\n    match: {traefik_middlewares: ['a b']}\n",
		"auth image":        "auth_providers:\n  a:\n    kind: login\n    match: {images: ['Example/SSO']}\n",
		"auth unknown":      "auth_providers:\n  a:\n    kind: login\n    match: {images: [a/b], hosts: [x]}\n",
		"proxies in global": "proxies:\n  traefik: {kind: traefik}\n",
	}
	for name, src := range bad {
		if _, err := parseGlobal([]byte(src)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	goodAgent := map[string]string{
		"proxies":  "proxies:\n  traefik:\n    kind: traefik\n    entrypoints: {wg_signage: vpn, websecure: internet, '443': lan}\n",
		"not one":  "proxies:\n  my-nginx: {kind: none}\n",
		"internet": "internet: {inbound: none, outbound: none}\nvpn_cidrs: [100.100.0.0/16]\n",
		"auth":     "auth_providers:\n  lan-only:\n    kind: ip-allowlist\n    match: {traefik_middlewares: [lan@docker]}\n",
	}
	for name, src := range goodAgent {
		if _, err := parseAgent([]byte(src)); err != nil {
			t.Errorf("agent %s: %v", name, err)
		}
	}
	badAgent := map[string]string{
		"kind":          "proxies:\n  traefik: {kind: haproxy}\n",
		"exposure":      "proxies:\n  traefik:\n    entrypoints: {web: public}\n",
		"entrypoint":    "proxies:\n  traefik:\n    entrypoints: {'a b': lan}\n",
		"container":     "proxies:\n  '-x': {kind: traefik}\n",
		"proxy unknown": "proxies:\n  traefik: {kind: traefik, network: x}\n",
		"inbound":       "internet: {inbound: maybe}\n",
	}
	for name, src := range badAgent {
		if _, err := parseAgent([]byte(src)); err == nil {
			t.Errorf("agent %s: accepted", name)
		}
	}
	_, err := parseAgent([]byte("proxies:\n  traefik:\n    entrypoints: {web: public}\n"))
	if err == nil || !strings.Contains(err.Error(), "proxies.traefik.entrypoints.web") {
		t.Errorf("message does not name the key: %v", err)
	}
}

func TestInternetLevels(t *testing.T) {
	c, err := FromFiles(map[string]string{
		GlobalPath:              "internet: {outbound: proxy}\nsites:\n  home:\n    agents: [nas, pi]\n    internet: {inbound: forwarded}\n",
		AgentPath("pi"):         "internet: {inbound: none}\n",
		AgentPath("vps"):        "internet: {inbound: public}\n",
		AgentPath("standalone"): "timezone: Europe/Berlin\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	for agent, want := range map[string]Internet{
		"nas":        {Inbound: InboundForwarded, Outbound: OutboundProxy, InboundSet: true},
		"pi":         {Inbound: InboundNone, Outbound: OutboundProxy, InboundSet: true},
		"vps":        {Inbound: InboundPublic, Outbound: OutboundProxy, InboundSet: true},
		"standalone": {Inbound: InboundPublic, Outbound: OutboundProxy}, // the default, not written (D-119)
	} {
		if got := c.Internet(agent); got != want {
			t.Errorf("%s: %+v, want %+v", agent, got, want)
		}
	}
	if got := Empty().Internet("x"); got != (Internet{Inbound: InboundPublic, Outbound: OutboundDirect}) {
		t.Errorf("default: %+v", got)
	}
}

func TestVPNAndProviders(t *testing.T) {
	c, err := FromFiles(map[string]string{
		GlobalPath: "vpn_cidrs: [10.8.0.1/24]\nsites:\n  home:\n    agents: [nas]\n    vpn_cidrs: [10.9.0.0/24, 10.8.0.0/24]\n" +
			"auth_providers:\n  sso:\n    kind: login\n    match: {images: [example/sso]}\n  lan:\n    kind: ip-allowlist\n    match: {traefik_middlewares: [lan@file]}\n",
		AgentPath("nas"): "vpn_cidrs: ['fd00:8::1/64']\nauth_providers:\n  sso:\n    kind: basic\n    match: {traefik_middlewares: [users@docker]}\n" +
			"proxies:\n  traefik: {entrypoints: {wg: vpn}}\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []netip.Prefix{netip.MustParsePrefix("10.8.0.0/24"), netip.MustParsePrefix("10.9.0.0/24"), netip.MustParsePrefix("fd00:8::/64")}
	if got := c.VPNCIDRs("nas"); !reflect.DeepEqual(got, want) {
		t.Errorf("vpn: %v", got)
	}
	if got := c.VPNCIDRs("other"); !reflect.DeepEqual(got, want[:1]) {
		t.Errorf("vpn of a host without site: %v", got)
	}
	ps := c.AuthProviders("nas")
	if len(ps) != 2 || ps[0].Name != "lan" || ps[1].Name != "sso" || ps[1].Kind != "basic" {
		t.Errorf("providers of nas: %+v", ps)
	}
	if ps := c.AuthProviders("other"); len(ps) != 2 || ps[1].Kind != "login" {
		t.Errorf("providers of other: %+v", ps)
	}
	if p := c.Proxies("nas")["traefik"]; p.Entrypoints["wg"] != ExposureVPN {
		t.Errorf("proxies: %+v", c.Proxies("nas"))
	}
}
