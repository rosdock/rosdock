package routes

import (
	"net/netip"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// D-139: an IP filter narrows how far a route reaches to the widest of its ranges, but only
// where the address it checks is the client's.
func TestIPAllowlist(t *testing.T) {
	app := ctr("app", "x",
		"traefik.http.middlewares.lan.ipallowlist.sourcerange=192.168.0.0/16, 10.10.0.0/16",
		"traefik.http.middlewares.vpn.ipallowlist.sourcerange=100.64.0.0/10,fd7a:115c:a1e0::/48",
		"traefik.http.middlewares.wide.ipallowlist.sourcerange=192.168.0.0/16,0.0.0.0/0",
		"traefik.http.middlewares.docker.ipallowlist.sourcerange=192.168.0.0/16,172.16.0.0/12",
		"traefik.http.middlewares.xff.ipallowlist.sourcerange=192.168.0.0/16",
		"traefik.http.middlewares.xff.ipallowlist.ipstrategy.depth=1",
		"traefik.http.middlewares.bad.ipwhitelist.sourcerange=192.168.0.0/16,lan",
		"traefik.http.middlewares.chain.chain.middlewares=lan,vpn",
		"traefik.http.routers.lan.rule=Host(`l.x`)", "traefik.http.routers.lan.middlewares=lan",
		"traefik.http.routers.vpn.rule=Host(`v.x`)", "traefik.http.routers.vpn.middlewares=vpn",
		"traefik.http.routers.wide.rule=Host(`w.x`)", "traefik.http.routers.wide.middlewares=wide",
		"traefik.http.routers.docker.rule=Host(`d.x`)", "traefik.http.routers.docker.middlewares=docker",
		"traefik.http.routers.xff.rule=Host(`f.x`)", "traefik.http.routers.xff.middlewares=xff",
		"traefik.http.routers.bad.rule=Host(`b.x`)", "traefik.http.routers.bad.middlewares=bad",
		"traefik.http.routers.chain.rule=Host(`c.x`)", "traefik.http.routers.chain.middlewares=chain",
		"traefik.http.routers.file.rule=Host(`file.x`)", "traefik.http.routers.file.middlewares=office@file",
	)
	objs := &protocol.StateObjects{
		Containers: []protocol.Container{traefikProxy(), app},
		Networks:   []protocol.Network{{Name: "proxy", Subnets: []protocol.Subnet{{Subnet: "172.18.0.0/16", Gateway: "172.18.0.1"}}}},
	}
	h := Build(Input{Agent: "nas", Objects: objs, Config: rosdockyml.Empty()})
	cases := []struct {
		name, exposure, listener, note string
	}{
		{"lan", rosdockyml.ExposureLAN, rosdockyml.ExposureInternet, ""},
		{"vpn", rosdockyml.ExposureVPN, rosdockyml.ExposureInternet, ""},
		{"wide", rosdockyml.ExposureInternet, "", ""},
		{"docker", rosdockyml.ExposureInternet, "", NoteDocker},
		{"xff", rosdockyml.ExposureInternet, "", NoteIPStrategy},
		{"bad", rosdockyml.ExposureInternet, "", NoteBadRange},
		{"chain", rosdockyml.ExposureVPN, rosdockyml.ExposureInternet, ""}, // both filters: the narrower counts
		{"file", rosdockyml.ExposureInternet, "", ""},                      // not read: no ranges, no change
	}
	for _, c := range cases {
		r := route(t, h, c.name)
		if r.Exposure != c.exposure || r.ListenerExposure != c.listener || r.State != StateProtected && c.name != "file" {
			t.Errorf("%s: exposure %q listener %q state %s", c.name, r.Exposure, r.ListenerExposure, r.State)
		}
		if c.name != "file" && r.Protection[0].Note != c.note {
			t.Errorf("%s: note %q, want %q", c.name, r.Protection[0].Note, c.note)
		}
	}
	if p := route(t, h, "lan").Protection[0]; p.Ranges != "192.168.0.0/16,10.10.0.0/16" || p.Limit != rosdockyml.ExposureLAN {
		t.Errorf("lan protection: %+v", p)
	}
	// Without the Docker networks there is nothing to compare with: no narrowing.
	blind := Build(Input{Agent: "nas", Objects: &protocol.StateObjects{Containers: objs.Containers}, Config: rosdockyml.Empty()})
	if r := route(t, blind, "lan"); r.Exposure != rosdockyml.ExposureInternet || r.ListenerExposure != "" || r.Protection[0].Note != NoteNoDocker {
		t.Errorf("unknown networks: exposure %q listener %q note %q", r.Exposure, r.ListenerExposure, r.Protection[0].Note)
	}
	// A VPN range of the settings counts as VPN.
	cfg, err := rosdockyml.FromFiles(map[string]string{rosdockyml.GlobalPath: "vpn_cidrs: [10.10.0.0/16]\n"})
	if err != nil {
		t.Fatal(err)
	}
	h = Build(Input{Agent: "nas", Objects: objs, Config: cfg})
	if r := route(t, h, "lan"); r.Exposure != rosdockyml.ExposureLAN || r.Protection[0].Limit != rosdockyml.ExposureLAN {
		t.Errorf("lan with a vpn range: %+v", r)
	}
}

// D-139: ranges from a dynamic file of Traefik count the same.
func TestIPAllowlistFile(t *testing.T) {
	conf := &traefikConf{middlewares: map[string]*middleware{}, services: map[string]*service{}, tlsOptions: map[string]bool{}}
	parseDynamic([]byte("http:\n  middlewares:\n    office:\n      ipAllowList:\n        sourceRange: [\"192.168.1.0/24\", \"fd00::/8\"]\n    proxied:\n      ipAllowList:\n        sourceRange: [\"192.168.1.0/24\"]\n        ipStrategy: {depth: 2}\n"), "dyn.yml", conf)
	if m := conf.middlewares["office@file"]; m == nil || len(m.ranges) != 2 || m.ipStrategy {
		t.Fatalf("office: %+v", m)
	}
	if m := conf.middlewares["proxied@file"]; m == nil || !m.ipStrategy {
		t.Fatalf("proxied: %+v", m)
	}
}

func TestRangeExposure(t *testing.T) {
	vpn := []netip.Prefix{netip.MustParsePrefix("10.8.0.0/24")}
	for s, want := range map[string]string{
		"127.0.0.1": "local", "::1": "local", "10.8.0.5": "vpn", "10.8.0.0/24": "vpn", "10.8.0.0/16": "lan",
		"100.100.1.1": "vpn", "192.168.1.0/24": "lan", "fe80::/64": "lan", "fd12::/16": "lan",
		"8.8.8.8": "internet", "0.0.0.0/0": "internet", "::/0": "internet", "172.0.0.0/8": "internet",
	} {
		p, ok := parseRange(s)
		if !ok {
			t.Fatalf("parseRange(%q)", s)
		}
		if got := rangeExposure(p, vpn); got != want {
			t.Errorf("rangeExposure(%s) = %s, want %s", s, got, want)
		}
	}
	for _, s := range []string{"", "lan", "::ffff:10.0.0.1", "10.0.0.0/33", "fe80::1%eth0"} {
		if _, ok := parseRange(s); ok {
			t.Errorf("parseRange(%q) accepted", s)
		}
	}
}
