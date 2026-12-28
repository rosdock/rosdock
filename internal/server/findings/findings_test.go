package findings

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/dnscheck"
	"github.com/rosdock/rosdock/internal/server/leaks"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/routes"
)

func config(t *testing.T, global string, agent string) *rosdockyml.Config {
	t.Helper()
	c, err := rosdockyml.FromFiles(map[string]string{rosdockyml.GlobalPath: global, rosdockyml.AgentPath("h"): agent})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func network(name, project, subnet string, internal bool) protocol.Network {
	n := protocol.Network{ID: name + "-id", Name: name, Driver: "bridge", Internal: internal, Labels: map[string]string{}}
	if project != "" {
		n.Labels[labelProject] = project
	}
	if subnet != "" {
		n.Subnets = []protocol.Subnet{{Subnet: subnet}}
	}
	return n
}

func ctr(name, project string, labels map[string]string, nets ...string) protocol.Container {
	c := protocol.Container{ID: name + "-id", Name: name, Image: "example/" + name, State: "running", Labels: map[string]string{}}
	if project != "" {
		c.Labels[labelProject] = project
	}
	for k, v := range labels {
		c.Labels[k] = v
	}
	for _, n := range nets {
		c.Networks = append(c.Networks, protocol.Endpoint{Network: n})
	}
	return c
}

func publish(c protocol.Container, hostIP string, host, port int) protocol.Container {
	c.Ports = append(c.Ports, protocol.Port{Port: port, Proto: "tcp", HostIP: hostIP, HostPort: host})
	return c
}

func socket(c protocol.Container) protocol.Container {
	c.Mounts = append(c.Mounts, protocol.Mount{Type: "bind", Source: "/var/run/docker.sock", Destination: "/var/run/docker.sock"})
	return c
}

// lines writes findings as "level code kind object", hidden ones with "hidden:<by>".
func lines(fs []Finding) []string {
	var out []string
	for _, f := range fs {
		s := fmt.Sprintf("%s %s %s %s", f.Level, f.Code, f.Kind, f.Object)
		if f.Hidden != nil {
			s += " hidden:" + f.Hidden.By
		}
		out = append(out, s)
	}
	return out
}

func run1(t *testing.T, objs *protocol.StateObjects, cfg *rosdockyml.Config) []Finding {
	t.Helper()
	rh := routes.Build(routes.Input{Agent: "h", Objects: objs, Config: cfg})
	return checkCodes(t, Host(Input{Agent: "h", Objects: objs, Config: cfg, Routes: rh}))
}

// checkCodes fails for a code that is not in Codes or a parameter its entry does not name, so
// that every text the UI shows has its parameters (web/locales_test.go).
func checkCodes(t *testing.T, fs []Finding) []Finding {
	t.Helper()
	for _, f := range fs {
		params, ok := Codes[f.Code]
		if !ok {
			t.Errorf("code %s not in Codes", f.Code)
			continue
		}
		for k := range f.Params {
			if k != "ignore_reason_missing" && !slices.Contains(params, k) {
				t.Errorf("%s: parameter %s not in Codes", f.Code, k)
			}
		}
	}
	return fs
}

func expect(t *testing.T, got []Finding, want ...string) {
	t.Helper()
	g := lines(got)
	for _, w := range want {
		if !slices.Contains(g, w) {
			t.Errorf("missing %q", w)
		}
	}
	for _, x := range g {
		if !slices.Contains(want, x) {
			t.Errorf("unexpected %q", x)
		}
	}
	if t.Failed() {
		t.Logf("got:\n%s", strings.Join(g, "\n"))
	}
}

func find(fs []Finding, code, object string) *Finding {
	for i := range fs {
		if fs[i].Code == code && fs[i].Object == object {
			return &fs[i]
		}
	}
	return nil
}

// must is find for a finding a test needs: without it, the test stops and says which one is
// missing, instead of a nil pointer.
func must(t *testing.T, fs []Finding, code, object string) *Finding {
	t.Helper()
	f := find(fs, code, object)
	if f == nil {
		t.Fatalf("no %s for %s in %v", code, object, lines(fs))
	}
	return f
}

// 6.19: ports past the proxy, the socket, privileges, stopped containers, no Compose; the same
// rules for every image, the reverse proxy included.
func TestContainers(t *testing.T) {
	traefik := socket(publish(publish(ctr("traefik", "traefik", nil, "proxy"), "0.0.0.0", 80, 80), "::", 80, 80))
	traefik.Image = "traefik:v3.6"
	traefik.Cmd = []string{"--providers.docker=true", "--entrypoints.web.address=:80"}
	app := publish(ctr("app", "shop", map[string]string{"traefik.enable": "true", "traefik.http.routers.app.rule": "Host(`a.x`)",
		"traefik.http.routers.app.middlewares": "auth@file"}, "proxy"), "0.0.0.0", 8080, 80)
	lanOnly := publish(ctr("lanonly", "shop", nil, "proxy"), "192.168.1.5", 8081, 80)
	local := publish(ctr("local", "shop", nil, "proxy"), "127.0.0.1", 9000, 9000)
	public := publish(ctr("public", "shop", nil, "proxy"), "203.0.113.5", 443, 443)
	dns := publish(publish(ctr("pihole", "dns", map[string]string{LabelHostPorts: "53/tcp,53/udp", LabelHostPortsReason: "DNS für das LAN"}, "proxy"),
		"0.0.0.0", 53, 53), "0.0.0.0", 8053, 80)
	dns.Ports[0].Proto = "udp"
	dns.Ports = append(dns.Ports, protocol.Port{Port: 53, Proto: "tcp", HostPort: 53})
	expected := publish(ctr("expected", "dns", map[string]string{LabelHostPorts: "5353/udp", LabelHostPortsReason: "mDNS"}, "proxy"), "0.0.0.0", 5353, 5353)
	expected.Ports[0].Proto = "udp"
	portainer := socket(publish(ctr("portainer_agent", "portainer", nil, "proxy"), "0.0.0.0", 9001, 9001))
	watch := socket(ctr("watchtower", "watch", nil, "proxy"))
	hostsock := socket(ctr("hostsock", "mon", map[string]string{LabelHostPorts: "127.0.0.1:9100"}, "proxy"))
	hostpub := socket(ctr("hostpub", "mon", map[string]string{LabelHostPorts: "9100"}, "proxy"))
	hostpub.Networks, hostpub.NetworkMode = nil, "host"
	hostsock.Networks, hostsock.NetworkMode = nil, "host"
	priv := ctr("priv", "sys", nil, "proxy")
	priv.Privileged, priv.PidMode, priv.CapAdd = true, "host", []string{"CAP_SYS_ADMIN"}
	stopped := ctr("stopped", "shop", nil, "proxy")
	stopped.State, stopped.RestartPolicy, stopped.ExitCode = "exited", "unless-stopped", 137
	oneshot := ctr("migrate", "shop", nil, "proxy")
	oneshot.State, oneshot.RestartPolicy = "exited", "on-failure"
	failed := ctr("failed", "shop", nil, "proxy")
	failed.State, failed.RestartPolicy, failed.ExitCode = "exited", "on-failure", 1
	off := ctr("off", "shop", nil, "proxy")
	off.State, off.RestartPolicy = "exited", "no"
	sleeping := ctr("sleepy", "shop", map[string]string{"sablier.enable": "true"}, "proxy")
	sleeping.State, sleeping.RestartPolicy = "exited", "always"
	loose := ctr("loose", "", nil, "proxy")
	// An entry with an address counts only for that address: local only, but published on all.
	bound := publish(ctr("bound", "shop", map[string]string{LabelHostPorts: "127.0.0.1:8090", LabelHostPortsReason: "nur lokal"}, "proxy"), "0.0.0.0", 8090, 80)
	boundAll := publish(ctr("boundall", "shop", map[string]string{LabelHostPorts: "0.0.0.0:8091/tcp", LabelHostPortsReason: "LAN"}, "proxy"), "0.0.0.0", 8091, 80)

	objs := &protocol.StateObjects{
		Networks:   []protocol.Network{network("proxy", "", "", false)},
		Containers: []protocol.Container{traefik, app, lanOnly, local, public, dns, expected, portainer, watch, hostsock, hostpub, priv, stopped, oneshot, failed, off, sleeping, loose, bound, boundAll},
	}
	got := run1(t, objs, config(t, "", ""))
	expect(t, got,
		"error socket.public container portainer_agent",
		"error socket.public container traefik",
		"warning port.bypass container app",
		"warning port.bypass container pihole",
		"warning port.bypass container portainer_agent",
		"warning port.bypass container public",
		"warning socket.host-network container hostsock",
		"error socket.public container hostpub",
		"warning port.bypass container hostpub",
		"warning socket.mounted container watchtower",
		"warning container.privileged container priv",
		"warning container.pid-host container priv",
		"warning container.sys-admin container priv",
		"warning container.stopped container stopped",
		"warning container.stopped container failed",
		"info port.bypass container expected",
		"warning port.bypass container bound",
		"info port.bypass container boundall",
		"info container.no-compose container loose",
	)
	if f := must(t, got, CodePortBypass, "app"); f.Params["routed"] != "true" || f.Params["ports"] != "8080 → 80/tcp" {
		t.Errorf("app: %v", f.Params)
	}
	// 53/tcp and 53/udp are expected, 8053 is not: a warning that names both.
	if f := must(t, got, CodePortBypass, "pihole"); f.Params["ports"] != "53 → 53/udp, 8053 → 80/tcp, 53 → 53/tcp" || f.Params["expected"] != "53 → 53/udp, 53 → 53/tcp" {
		t.Errorf("pihole: %v", f.Params)
	}
	if f := must(t, got, CodePortBypass, "expected"); f.Params["reason"] != "mDNS" {
		t.Errorf("expected: %v", f.Params)
	}
	if f := must(t, got, CodePortBypass, "public"); f.Params["ports"] != "203.0.113.5:443 → 443/tcp" {
		t.Errorf("public: %v", f.Params)
	}
	if f := must(t, got, CodeSocketPublic, "traefik"); f.Params["ports"] != "80 → 80/tcp" {
		t.Errorf("traefik: %v", f.Params)
	}
	// Errors come first.
	if got[0].Level != Error {
		t.Errorf("order: %v", lines(got))
	}
}

// D-118: hidden by label with a reason, by ignore.containers and ignore.networks; a label
// without a reason hides nothing and says so.
func TestHidden(t *testing.T) {
	a := socket(ctr("a", "x", map[string]string{LabelIgnore: "socket.mounted, container.privileged", LabelIgnoreReason: "Portainer"}, "x_default"))
	a.Privileged = true
	b := socket(ctr("b", "x", map[string]string{LabelIgnore: "socket.mounted"}, "x_default"))
	c := socket(ctr("c", "x", nil, "x_default"))
	objs := &protocol.StateObjects{
		Networks:   []protocol.Network{network("x_default", "x", "", false), network("spare", "", "", false), network("old", "", "", false)},
		Containers: []protocol.Container{a, b, c},
	}
	cfg := config(t, "ignore:\n  networks:\n    old: {codes: [network.empty], reason: bleibt}\n",
		"ignore:\n  containers:\n    c: {codes: [socket.mounted], reason: Updates}\n  networks:\n    spare: {codes: [network.empty], reason: Reserve}\n")
	got := run1(t, objs, cfg)
	expect(t, got,
		"warning socket.mounted container a hidden:label",
		"warning container.privileged container a hidden:label",
		"warning socket.mounted container b",
		"warning socket.mounted container c hidden:agent",
		"info network.empty network spare hidden:agent",
		"info network.empty network old hidden:global",
	)
	if f := must(t, got, CodeSocketMounted, "b"); f.Params["ignore_reason_missing"] != "true" || f.Params["source"] != "/var/run/docker.sock" {
		t.Errorf("b: %v", f.Params)
	}
	if f := must(t, got, CodeSocketMounted, "a"); f.Hidden == nil || f.Hidden.Reason != "Portainer" {
		t.Errorf("a: %+v", f.Hidden)
	}
}

const planYAML = `ip_plan:
  forbidden_cidrs: [172.17.0.0/16, "fd00:dead::/32"]
  stack_cidr: 172.20.0.0/16
  legacy_network: traefik_proxy
  purposes:
    - {name: proxy, cidr: 10.10.0.0/16, hub: traefik}
    - {name: db, cidr: 10.20.0.0/16, pattern: "{service}-db", hub: "{service}-db"}
`

// D-68: the checks of the IP plan, one finding per network and cause with the highest level.
func TestNetworks(t *testing.T) {
	nets := []protocol.Network{
		network("bridge", "", "172.17.0.0/16", false),
		network("shop_default", "shop", "172.20.1.0/24", false),
		network("shop-intern", "shop", "172.20.2.0/24", true),
		network("miniskof_intern", "mini-skof", "172.20.3.0/24", false), // separators count
		network("mini-skof_intern", "mini-skof", "172.20.4.0/24", false),
		network("wide", "wide", "172.20.8.0/22", false),               // not /24
		network("outside", "outside", "192.168.50.0/24", false),       // outside the stack range
		network("forbidden", "forbidden", "172.17.5.0/24", false),     // forbidden and outside: one error
		network("v6", "v6", "fd00:dead:1::/64", false),                // forbidden IPv6
		network("traefik_proxy", "traefik", "192.168.99.0/24", false), // the legacy network
		network("nextcloud_proxy", "nextcloud", "10.10.1.0/24", true), // hub network; other_proxy takes its number and range
		network("wiki_proxy", "wiki", "10.10.2.0/24", false),          // not internal, hub missing
		network("other_proxy", "other", "10.10.1.0/24", true),         // number 1 twice; overlaps nextcloud_proxy
		network("cloud-db", "cloud", "10.20.5.0/24", true),            // fine
		network("wrongname", "cloud", "10.20.6.0/24", true),           // in the db range, name does not fit
		network("empty", "", "", false),                               // no members
		network("crowd_proxy", "crowd", "10.10.3.0/24", true),         // three other stacks
		network("nextcloud-db", "nextcloud", "10.20.1.0/24", true),    // nextcloud has one number, 1, in both purposes
		network("wiki-db", "wiki", "10.20.9.0/24", true),              // wiki: numbers 2 and 9
		network("big", "big", "10.10.0.0/16", true),                   // holds all proxy networks
		network("shop_default2", "shop", "172.20.1.0/24", false),      // the same range as shop_default
		network("x6", "x6", "fd00:1::/32", false),                     // overlaps y6
		network("y6", "y6", "fd00:1:2::/64", false),                   // overlaps x6
	}
	var members []protocol.Container
	for _, n := range nets {
		if n.Name != "empty" && n.Name != "bridge" {
			members = append(members, ctr("m-"+n.Name, n.Labels[labelProject], nil, n.Name))
		}
	}
	traefik := ctr("traefik", "traefik", nil, "nextcloud_proxy", "other_proxy", "crowd_proxy", "big")
	members = append(members, traefik, ctr("a", "a", nil, "crowd_proxy"), ctr("b", "b", nil, "crowd_proxy"),
		ctr("cloud-db", "cloud", nil, "cloud-db"), ctr("nextcloud-db", "nextcloud", nil, "nextcloud-db"), ctr("wiki-db", "wiki", nil, "wiki-db"))
	objs := &protocol.StateObjects{Networks: nets, Containers: members}
	got := run1(t, objs, config(t, planYAML, ""))
	expect(t, got,
		"error network.forbidden network forbidden",
		"error network.forbidden network v6",
		"error hub.number-twice network nextcloud_proxy",
		"error hub.number-twice network other_proxy",
		"error network.overlap network nextcloud_proxy",
		"error network.overlap network other_proxy",
		"error network.overlap network big",
		"error network.overlap network wiki_proxy",
		"error network.overlap network crowd_proxy",
		"error network.overlap network shop_default",
		"error network.overlap network shop_default2",
		"error network.overlap network x6",
		"error network.overlap network y6",
		"error hub.number-shared network nextcloud-db", // number 1 is nextcloud's and other's; number-twice wins for the proxy networks
		"warning network.name network miniskof_intern",
		"warning network.size network wide",
		"warning network.size network big",
		"warning network.outside-stack network outside",
		"warning hub.not-internal network wiki_proxy",
		"warning hub.missing network wiki_proxy",
		"warning hub.pattern network wrongname",
		"warning hub.stacks network crowd_proxy",
		"warning hub.service-numbers network wiki_proxy",
		"warning hub.service-numbers network wiki-db",
		"info network.empty network empty",
	)
	if f := must(t, got, CodeNetworkForbidden, "forbidden"); f.Params["suggest"] != "172.20.5.0/24" || f.Params["forbidden"] != "172.17.0.0/16" {
		t.Errorf("forbidden: %v", f.Params)
	}
	if f := must(t, got, CodeHubStacks, "crowd_proxy"); f.Params["stacks"] != "a, b, crowd" {
		t.Errorf("crowd: %v", f.Params)
	}
	// Without ip_plan: only the rules that need no setting.
	got = run1(t, objs, config(t, "", ""))
	for _, f := range got {
		if f.Code != CodeNetworkEmpty && f.Code != CodeNetworkName && f.Code != CodeNetworkOverlap {
			t.Errorf("without settings: %s", lines([]Finding{f}))
		}
	}
}

// D-124: an entry of extra_hosts that leads nowhere is a warning; one to a container without a
// fixed address a hint.
func TestExtraHosts(t *testing.T) {
	proxy := ctr("traefik", "traefik", nil, "app_internal", "web")
	proxy.Networks[0].IPv4, proxy.Networks[0].FixedIPv4 = "10.30.0.2/24", "10.30.0.2"
	loose := ctr("loose", "x", nil, "app_internal")
	loose.Networks[0].IPv4 = "10.30.0.3/24"
	stoppedFixed := ctr("cache", "x", nil, "app_internal")
	stoppedFixed.State, stoppedFixed.Networks[0].FixedIPv4 = "exited", "10.30.0.4"
	app := ctr("app", "app", nil, "app_internal")
	app.ExtraHosts = []string{"sso.example.org:10.30.0.2", "cache:10.30.0.4", "loose=10.30.0.3", "gone:10.30.0.9",
		"lan:192.168.1.10", "gw:host-gateway", "broken"}
	side := ctr("side", "app", nil)
	side.NetworkMode, side.ExtraHosts = "container:app", []string{"gone2:10.30.0.10"}
	open := ctr("open", "o", nil, "web")
	open.ExtraHosts = []string{"nas:192.168.1.10", "gw:host-gateway"}
	hostnet := ctr("hostnet", "h", nil)
	hostnet.NetworkMode, hostnet.ExtraHosts = "host", []string{"x:10.30.0.99"}
	objs := &protocol.StateObjects{
		Networks:   []protocol.Network{network("app_internal", "app", "10.30.0.0/24", true), network("web", "traefik", "172.30.0.0/24", false)},
		Containers: []protocol.Container{proxy, loose, stoppedFixed, app, side, open, hostnet},
	}
	got := run1(t, objs, config(t, "", ""))
	nowhere, unfixed := find(got, CodeExtraHostNowhere, "app"), find(got, CodeExtraHostNotFixed, "app")
	if nowhere == nil || nowhere.Level != Warning || nowhere.Params["entries"] != "gone:10.30.0.9, lan:192.168.1.10, gw:host-gateway" {
		t.Fatalf("nowhere: %+v", nowhere)
	}
	if unfixed == nil || unfixed.Level != Info || unfixed.Params["entries"] != "loose=10.30.0.3" || unfixed.Params["targets"] != "loose" {
		t.Fatalf("unfixed: %+v", unfixed)
	}
	if f := find(got, CodeExtraHostNowhere, "side"); f == nil || f.Params["entries"] != "gone2:10.30.0.10" {
		t.Errorf("side: %+v", f)
	}
	for _, name := range []string{"open", "hostnet"} {
		if f := find(got, CodeExtraHostNowhere, name); f != nil {
			t.Errorf("%s: %+v", name, f)
		}
	}
}

// D-119, D-121: an open route from the internet is a warning, an error only with inbound public
// written; a known application with its own login is suggested.
func TestOpenRoutes(t *testing.T) {
	traefik := publish(ctr("traefik", "traefik", nil, "proxy"), "0.0.0.0", 443, 443)
	traefik.Image = "traefik:v3.6"
	traefik.Cmd = []string{"--providers.docker=true", "--entrypoints.websecure.address=:443"}
	vault := ctr("vault", "vault", map[string]string{"traefik.enable": "true", "traefik.http.routers.v.rule": "Host(`v.x`) && PathPrefix(`/admin`)"}, "proxy")
	vault.Image = "vaultwarden/server:1.35"
	app := ctr("app", "app", map[string]string{"traefik.enable": "true", "traefik.http.routers.a.rule": "Host(`a.x`)", "rosdock.auth": "app"}, "proxy")
	objs := &protocol.StateObjects{Networks: []protocol.Network{network("proxy", "traefik", "", false)}, Containers: []protocol.Container{traefik, vault, app}}

	got := run1(t, objs, config(t, "", ""))
	f := find(got, CodeRouteOpen, "v.x/admin")
	if f == nil || f.Level != Warning || f.Params["container"] != "vault" || f.Params["proxy"] != "traefik" || f.Params["app_login"] != "true" {
		t.Fatalf("%+v", lines(got))
	}
	if find(got, CodeRouteOpen, "a.x") != nil {
		t.Error("app-login route reported")
	}
	got = run1(t, objs, config(t, "internet: {inbound: public}\n", ""))
	if f := find(got, CodeRouteOpen, "v.x/admin"); f == nil || f.Level != Error {
		t.Errorf("explicit public: %+v", f)
	}
	got = run1(t, objs, config(t, "", "internet: {inbound: none}\n"))
	if f := find(got, CodeRouteOpen, "v.x/admin"); f != nil {
		t.Errorf("inbound none: %+v", f)
	}
	// Hidden by the label of the target.
	objs.Containers[1].Labels[LabelIgnore], objs.Containers[1].Labels[LabelIgnoreReason] = CodeRouteOpen, "Admin hinter VPN"
	got = run1(t, objs, config(t, "", ""))
	if f := find(got, CodeRouteOpen, "v.x/admin"); f == nil || f.Hidden == nil || f.Hidden.By != HiddenByLabel {
		t.Errorf("hidden: %+v", f)
	}
}

// D-190: a Traefik router that names an entry point the proxy does not have is a warning, with
// the spelling the proxy has and the entry points it is still used on.
func TestEntrypointMissing(t *testing.T) {
	traefik := publish(ctr("traefik", "traefik", nil, "proxy"), "0.0.0.0", 443, 443)
	traefik.Image = "traefik:v3.8"
	traefik.Cmd = []string{"--providers.docker=true", "--entrypoints.web.address=:80", "--entrypoints.webSecure.address=:443"}
	app := func(name, router, ep string) protocol.Container {
		return ctr(name, name, map[string]string{"traefik.enable": "true", "traefik.http.routers." + router + ".rule": "Host(`" + name + ".x`)",
			"traefik.http.routers." + router + ".entrypoints": ep, "rosdock.auth": "app"}, "proxy")
	}
	objs := &protocol.StateObjects{Networks: []protocol.Network{network("proxy", "traefik", "", false)},
		Containers: []protocol.Container{traefik, app("off", "off-r", "websecure"), app("part", "part-r", "web,nope"), app("good", "good-r", "webSecure"),
			app("pair", "pair-http", "Web"), app("pair2", "pair-https", "webSecure"), app("two", "two-a", "nope"), app("two2", "two-b", "NOPE,nope")}}
	// pair2 and two2 have the same host name as pair and two.
	for i := range objs.Containers {
		if c := &objs.Containers[i]; c.Name == "pair2" || c.Name == "two2" {
			r := strings.TrimSuffix(c.Name, "2")
			for k := range c.Labels {
				if strings.HasSuffix(k, ".rule") {
					c.Labels[k] = "Host(`" + r + ".x`)"
				}
			}
		}
	}

	got := run1(t, objs, config(t, "", ""))
	off := must(t, got, CodeRouteEntrypointMissing, "off.x")
	if off.Level != Warning || off.Kind != KindRoute || off.Params["router"] != "off-r" || off.Params["entrypoints"] != "websecure" ||
		off.Params["like"] != "webSecure" || off.Params["active"] != "" || off.Params["off"] != "true" || off.Params["spelling"] != "true" || off.Params["container"] != "off" || off.Params["proxy"] != "traefik" {
		t.Errorf("off: %+v", off)
	}
	part := must(t, got, CodeRouteEntrypointMissing, "part.x")
	if part.Params["entrypoints"] != "nope" || part.Params["like"] != "" || part.Params["active"] != "web" || part.Params["off"] != "false" || part.Params["spelling"] != "false" {
		t.Errorf("part: %+v", part)
	}
	if f := find(got, CodeRouteEntrypointMissing, "good.x"); f != nil {
		t.Errorf("good: %+v", f)
	}
	// One address, one finding: the router for http is off, but the name works over https.
	pair := must(t, got, CodeRouteEntrypointMissing, "pair.x")
	if pair.Params["router"] != "pair-http" || pair.Params["entrypoints"] != "Web" || pair.Params["like"] != "web" ||
		pair.Params["active"] != "webSecure" || pair.Params["off"] != "false" {
		t.Errorf("pair: %+v", pair)
	}
	// Two routers off at one address: both named, every name once.
	two := must(t, got, CodeRouteEntrypointMissing, "two.x")
	if two.Params["router"] != "two-a, two-b" && two.Params["router"] != "two-b, two-a" || two.Params["active"] != "" || two.Params["off"] != "true" ||
		!slices.Contains([]string{"nope, NOPE", "NOPE, nope"}, two.Params["entrypoints"]) {
		t.Errorf("two: %+v", two)
	}
}

// D-174, step 6a: what a host and its containers stay above, as findings; a container can be
// hidden through its entry like for any other code.
func TestThresholdFindings(t *testing.T) {
	over := []Over{
		{Name: rosdockyml.ThresholdHostCPU, Limit: "85", Minutes: 5},
		{Name: rosdockyml.ThresholdHostMemory, Error: true, Limit: "90", Minutes: 10},
		{Name: rosdockyml.ThresholdContainerMemory, Container: "db", Error: true, Limit: "98", Minutes: 5},
		{Name: rosdockyml.ThresholdContainerMemory, Container: "web", Limit: "90", Minutes: 5},
		{Name: rosdockyml.ThresholdDockerDisk, Limit: "200GB", Minutes: 5},
		{Name: rosdockyml.ThresholdDockerGrowth, Error: true, Limit: "20GiB"},
		{Name: "unknown", Limit: "1"},
	}
	cfg := config(t, "", "ignore:\n  containers:\n    web: {codes: [metrics.container-memory], reason: braucht so viel}\n")
	got := checkCodes(t, Host(Input{Agent: "h", Config: cfg, Over: over}))
	expect(t, got, "warning metrics.host-cpu host h", "error metrics.host-memory host h", "error metrics.container-memory container db",
		"warning metrics.container-memory container web hidden:agent", "warning metrics.docker-disk host h", "error metrics.docker-growth host h")
	if f := find(got, CodeMetricsHostMemory, "h"); f == nil || f.Params["limit"] != "90" || f.Params["minutes"] != "10" {
		t.Errorf("memory: %+v", f)
	}
	if f := find(got, CodeMetricsDockerGrowth, "h"); f == nil || f.Params["limit"] != "20GiB" || len(f.Params) != 1 {
		t.Errorf("growth: %+v", f)
	}
	if f := find(got, CodeMetricsContainerMemory, "web"); f == nil || f.Hidden == nil {
		t.Errorf("not hidden: %+v", f)
	}
	if f := find(got, CodeMetricsContainerMemory, "db"); f == nil || f.Hidden != nil {
		t.Errorf("db: %+v", f)
	}
}

// D-84 and D-94: the clock of a host and contradictions of the settings.
func TestHostAndSettings(t *testing.T) {
	got := checkCodes(t, Host(Input{Agent: "h", ClockSkew: -7 * time.Minute, Config: config(t, "", "")}))
	expect(t, got, "error host.clock-skew host h")
	if got[0].Params["seconds"] != "-420" {
		t.Errorf("%v", got[0].Params)
	}
	if _, err := rosdockyml.FromFiles(map[string]string{
		rosdockyml.GlobalPath:     "sites:\n  berlin:\n    agents: [a]\nmachines:\n  pve1: {site: zingst}\nsites2: 1\n",
		rosdockyml.AgentPath("a"): "machine: {name: pve1, kind: vm}\n",
	}); err == nil {
		t.Fatal("unknown key accepted")
	}
	cfg, err := rosdockyml.FromFiles(map[string]string{
		rosdockyml.GlobalPath:     "sites:\n  berlin:\n    agents: [a]\n    machines:\n      pve1: {}\nmachines:\n  pve1: {site: zingst}\n",
		rosdockyml.AgentPath("a"): "machine: {name: pve1, kind: vm}\n",
		rosdockyml.AgentPath("b"): "machine: {name: pve9, kind: vm}\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, checkCodes(t, Settings(cfg, nil)),
		"error machine.duplicate machine pve1",
		"error site.conflict host a",
		"warning machine.unknown host b",
	)
}

// finish keeps one finding per object and cause, the worst one.
func TestFinish(t *testing.T) {
	in := []Finding{
		{Agent: "h", Code: CodeNetworkOutsideStack, Level: Warning, Kind: KindNetwork, Object: "n", Params: map[string]string{}},
		{Agent: "h", Code: CodeNetworkForbidden, Level: Error, Kind: KindNetwork, Object: "n", Params: map[string]string{}},
		{Agent: "h", Code: CodeNetworkForbidden, Level: Error, Kind: KindNetwork, Object: "n", Params: map[string]string{}},
		{Agent: "h", Code: CodeNetworkEmpty, Level: Info, Kind: KindNetwork, Object: "n", Params: map[string]string{}},
		{Agent: "h", Code: CodeNetworkOutsideStack, Level: Warning, Kind: KindNetwork, Object: "m", Params: map[string]string{}},
	}
	expect(t, finish(in, nil),
		"error network.forbidden network n",
		"warning network.outside-stack network m",
		"info network.empty network n",
	)
}

// A tampered agent may send 2 000 networks with the same ranges: the rules stay fast.
func TestManyNetworks(t *testing.T) {
	objs := &protocol.StateObjects{}
	for i := range protocol.MaxNetworks {
		n := network(fmt.Sprintf("n%04d", i), "", "", false)
		for k := range protocol.MaxSmallList {
			n.Subnets = append(n.Subnets, protocol.Subnet{Subnet: fmt.Sprintf("10.%d.0.0/16", k)})
		}
		objs.Networks = append(objs.Networks, n)
	}
	start := time.Now()
	got := run1(t, objs, config(t, planYAML, ""))
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("took %v", d)
	}
	if f := find(got, CodeNetworkOverlap, "n0000"); f == nil || !strings.HasSuffix(f.Params["networks"], "…") {
		t.Errorf("%+v", f)
	}
}

// TB6: 2 000 networks that all hold the same 64 nested IPv6 ranges, the worst case for the
// stack of the overlap check, and a few networks of one name. The budget stops every loop.
func TestNestedOverlaps(t *testing.T) {
	objs := &protocol.StateObjects{}
	for i := range protocol.MaxNetworks {
		name := fmt.Sprintf("n%04d", i)
		if i < 20 {
			name = "same"
		}
		n := network(name, "", "", false)
		for k := range protocol.MaxSmallList {
			n.Subnets = append(n.Subnets, protocol.Subnet{Subnet: fmt.Sprintf("fd00::/%d", 8+k)})
		}
		objs.Networks = append(objs.Networks, n)
	}
	start := time.Now()
	got := run1(t, objs, config(t, "", ""))
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("took %v", d)
	}
	if f := find(got, CodeNetworkOverlap, "n0100"); f == nil || !strings.HasSuffix(f.Params["networks"], "…") {
		t.Errorf("%+v", f)
	}
}

// A list names at most maxListed networks and marks more; each side takes only what fits.
func TestOverlapLists(t *testing.T) {
	objs := &protocol.StateObjects{Networks: []protocol.Network{network("child", "", "10.0.1.0/24", false)}}
	for i := range 14 {
		objs.Networks = append(objs.Networks, network(fmt.Sprintf("p%02d", i), "", "10.0.0.0/16", false))
	}
	got := run1(t, objs, config(t, "", ""))
	f := find(got, CodeNetworkOverlap, "child")
	if f == nil || f.Params["subnet"] != "10.0.1.0/24" || f.Params["networks"] != "p00, p01, p02, p03, p04, p05, p06, p07, p08, p09, p10, p11, …" {
		t.Fatalf("%+v", f)
	}
	n := 0
	for _, f := range got {
		if f.Code == CodeNetworkOverlap {
			n++
		}
	}
	if n != 15 {
		t.Errorf("%d overlaps: %v", n, lines(got))
	}
}

// A network with an IPv4 and an IPv6 range that overlap different networks names both ranges
// in its one finding; the other networks name only their own range.
func TestOverlapDualStack(t *testing.T) {
	ds := network("ds", "", "10.0.0.0/24", false)
	ds.Subnets = append(ds.Subnets, protocol.Subnet{Subnet: "fd00::/64"})
	objs := &protocol.StateObjects{Networks: []protocol.Network{ds, network("v4", "", "10.0.0.0/16", false), network("v6", "", "fd00::/48", false)}}
	got := run1(t, objs, config(t, "", ""))
	for name, want := range map[string][2]string{
		"ds": {"10.0.0.0/24, fd00::/64", "v4, v6"},
		"v4": {"10.0.0.0/16", "ds"},
		"v6": {"fd00::/48", "ds"},
	} {
		if f := find(got, CodeNetworkOverlap, name); f == nil || f.Params["subnet"] != want[0] || f.Params["networks"] != want[1] {
			t.Errorf("%s: %+v", name, f)
		}
	}
}

// What keeps a container that Sablier stops from waking (D-148).
func TestSablierRules(t *testing.T) {
	const mw = "traefik.http.middlewares."
	labels := func(name, middleware string, more map[string]string) map[string]string {
		m := map[string]string{"traefik.http.routers." + name + ".rule": "Host(`" + name + ".example.org`) && PathPrefix(`/x`)", "traefik.http.routers." + name + ".middlewares": middleware}
		maps.Copy(m, more)
		return m
	}
	traefik := ctr("traefik", "proxy", nil, "proxy")
	traefik.Image = "traefik:v3.6"
	sablier := ctr("sablier", "proxy", map[string]string{mw + "shop.plugin.sablier.group": "shop", mw + "gone.plugin.sablier.group": "gone"}, "proxy")
	sablier.Image = "sablierapp/sablier:1.22.1"
	on := map[string]string{"sablier.enable": "true", "sablier.group": "shop"}
	objs := &protocol.StateObjects{Networks: []protocol.Network{network("proxy", "", "", false)}, Containers: []protocol.Container{traefik, sablier,
		ctr("shop", "shop", labels("shop", "shop", on), "proxy"), ctr("empty", "shop", labels("empty", "gone", nil), "proxy"),
		ctr("lonely", "shop", map[string]string{"sablier.enable": "true", "sablier.group": "lonely"}, "proxy")}}
	cfg := config(t, "", "")
	got := run1(t, objs, cfg)
	if f := must(t, got, CodeSablierGroupEmpty, "empty.example.org/x"); f.Level != Warning || f.Params["group"] != "gone" || f.Params["container"] != "empty" || f.Params["proxy"] != "traefik" {
		t.Errorf("%+v", f)
	}
	if f := must(t, got, CodeSablierRouteLost, "shop"); f.Level != Warning || f.Params["route"] != "shop.example.org/x" {
		t.Errorf("%+v", f)
	}
	if f := must(t, got, CodeSablierNeverWoken, "lonely"); f.Level != Info {
		t.Errorf("%+v", f)
	}
}

// D-159: volumes without a name or without a container, the volume of a project that is gone,
// the stacks folder that is not mounted, and labels of Sablier and dnsweaver that do nothing.
func TestHintsAsFindings(t *testing.T) {
	anon := strings.Repeat("ab", 32)
	db := ctr("db", "shop", nil)
	db.Mounts = []protocol.Mount{{Type: "volume", Name: anon, Destination: "/var/lib/db"}, {Type: "volume", Name: "shop_data", Destination: "/data"},
		{Type: "volume", Name: anon, Destination: "/var/lib/db"}}
	sleepy := ctr("sleepy", "shop", map[string]string{"sablier.enable": "true", "sablier.running-days": "someday"})
	named := ctr("named", "shop", map[string]string{"dnsweaver.hostname": "a.example.org", "dnsweaver.records.x.hostname": "b.example.org"})
	vol := func(name, project string) protocol.Volume {
		v := protocol.Volume{Name: name, Driver: "local", Labels: map[string]string{}}
		if project != "" {
			v.Labels[labelProject] = project
		}
		return v
	}
	objs := &protocol.StateObjects{Containers: []protocol.Container{db, sleepy, named},
		Volumes: []protocol.Volume{vol(anon, ""), vol("shop_data", "shop"), vol("old_data", "old"), vol("spare", ""), vol("shop_cache", "shop")}}
	cfg := config(t, "", "")
	rh := routes.Build(routes.Input{Agent: "h", Objects: objs, Config: cfg})
	got := checkCodes(t, Host(Input{Agent: "h", Objects: objs, Config: cfg, Routes: rh,
		Stacks: &protocol.StackScan{Dir: "/opt/stacks", Problem: protocol.ScanNoDir}}))
	expect(t, got,
		"warning sablier.label-invalid container sleepy",
		"info dnsweaver.no-reader container named",
		"info stacks.no-dir host h",
		"info volume.unnamed container db",
		"info volume.project-gone volume old_data",
		"info volume.orphaned volume spare",
		"info volume.orphaned volume shop_cache",
	)
	if f := must(t, got, CodeVolumeUnnamed, "db"); f.Params["destinations"] != "/var/lib/db" || f.Params["count"] != "1" {
		t.Errorf("%+v", f)
	}
	if f := must(t, got, CodeVolumeProjectGone, "old_data"); f.Params["project"] != "old" {
		t.Errorf("%+v", f)
	}
	if f := must(t, got, CodeStacksNoDir, "h"); f.Params["dir"] != "/opt/stacks" {
		t.Errorf("%+v", f)
	}
	if f := must(t, got, CodeSablierLabelInvalid, "sleepy"); f.Params["labels"] != "sablier.running-days" {
		t.Errorf("%+v", f)
	}
	if f := must(t, got, CodeDNSWeaverNoReader, "named"); f.Params["names"] != "a.example.org, b.example.org" {
		t.Errorf("%+v", f)
	}

	// With the integrations off there is nothing of Sablier and dnsweaver; a readable stacks
	// folder is no finding; a volume is hidden by ignore.volumes in the file of the host.
	cfg = config(t, "integrations:\n  sablier: false\n  dnsweaver: false\n", "ignore:\n  volumes:\n    spare:\n      codes: [volume.orphaned]\n      reason: Spare for the backup\n")
	rh = routes.Build(routes.Input{Agent: "h", Objects: objs, Config: cfg})
	got = checkCodes(t, Host(Input{Agent: "h", Objects: objs, Config: cfg, Routes: rh, Stacks: &protocol.StackScan{Dir: "/opt/stacks"}}))
	expect(t, got,
		"info volume.unnamed container db",
		"info volume.project-gone volume old_data",
		"info volume.orphaned volume spare hidden:agent",
		"info volume.orphaned volume shop_cache",
	)

	// Before the first state only the stacks folder can be said.
	got = checkCodes(t, Host(Input{Agent: "h", Config: cfg, Stacks: &protocol.StackScan{Dir: "/opt/stacks", Problem: protocol.ScanNoDir}}))
	expect(t, got, "info stacks.no-dir host h")
}

// D-169: compose_files of a stack names a file the host does not have (a warning), or the stack
// runs with other Compose files (a hint); a file in a mounted folder and a cut list say nothing.
func TestComposeFilesFindings(t *testing.T) {
	cfg, err := rosdockyml.FromFiles(map[string]string{
		"h/app/_rosdock.yml":  "compose_files: [compose.yaml, credentials.yaml]\n",
		"h/gone/_rosdock.yml": "compose_files: [compose.yaml, prod.yaml, data/x.yaml]\n",
		"h/cut/_rosdock.yml":  "compose_files: [compose.yaml, none.yaml]\n",
		"h/same/_rosdock.yml": "compose_files: [compose.yaml, credentials.yaml]\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	files := func(paths ...string) []protocol.StackFile {
		var out []protocol.StackFile
		for _, p := range paths {
			out = append(out, protocol.StackFile{Path: p, Kind: protocol.FileCompose})
		}
		return out
	}
	scan := &protocol.StackScan{Dir: "/opt/stacks", Stacks: []protocol.StackFolder{
		{Name: "app", Files: files("compose.yaml", "credentials.yaml")},
		{Name: "gone", Files: files("compose.yaml"), Data: []string{"data"}},
		{Name: "cut", Files: files("compose.yaml"), Truncated: true},
		{Name: "same", Files: files("compose.yaml", "credentials.yaml")},
		{Name: "free", Files: files("compose.yaml")},
	}}
	run := func(name, dir, configFiles string) protocol.Container {
		return ctr(name, "", map[string]string{labelProject: name, labelWorkingDir: dir, labelConfigFiles: configFiles})
	}
	objs := &protocol.StateObjects{Containers: []protocol.Container{
		run("app", "/opt/stacks/app", "/opt/stacks/app/compose.yaml"),
		run("same", "/opt/stacks/same", "compose.yaml,/opt/stacks/same/credentials.yaml"),
		run("free", "/opt/stacks/free", "/opt/stacks/free/compose.yaml"),
	}}
	got := checkCodes(t, Host(Input{Agent: "h", Objects: objs, Config: cfg, Stacks: scan}))
	expect(t, got,
		"warning stack.compose-file-missing file gone/_rosdock.yml",
		"info stack.compose-files-differ file app/_rosdock.yml",
	)
	for _, f := range got {
		if strings.HasPrefix(f.Code, "stack.") && (f.Object == "cut/_rosdock.yml" || f.Object == "same/_rosdock.yml" || f.Object == "free/_rosdock.yml") {
			t.Errorf("unexpected: %+v", f)
		}
	}
	if f := must(t, got, CodeStackComposeMissing, "gone/_rosdock.yml"); f.Params["files"] != "prod.yaml" || f.Params["stack"] != "gone" {
		t.Errorf("%+v", f)
	}
	if f := must(t, got, CodeStackComposeDiffers, "app/_rosdock.yml"); f.Params["files"] != "compose.yaml" || f.Params["listed"] != "compose.yaml, credentials.yaml" {
		t.Errorf("%+v", f)
	}
	// Hidden like any finding of a file of the host.
	cfg, err = rosdockyml.FromFiles(map[string]string{
		"h/_rosdock.yml":      "ignore:\n  files:\n    gone/_rosdock.yml: {codes: [stack.compose-file-missing], reason: Kommt bald}\n",
		"h/gone/_rosdock.yml": "compose_files: [compose.yaml, prod.yaml]\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	got = checkCodes(t, Host(Input{Agent: "h", Config: cfg, Stacks: scan}))
	expect(t, got, "warning stack.compose-file-missing file gone/_rosdock.yml hidden:agent")
}

// D-177: an entry of files that names no file the repository holds for the stack is a warning;
// without the files of the repository nothing is said.
func TestStackFilesEntryMissing(t *testing.T) {
	cfg, err := rosdockyml.FromFiles(map[string]string{
		"h/app/_rosdock.yml":     "files:\n  grafana.ini: {owner: \"472:472\"}\n  acme.json: {mode: \"0600\"}\n  old.conf: {mode: \"0640\"}\n",
		"h/only/_rosdock.yml":    "files:\n  x.conf: {mode: \"0600\"}\n",
		"h/fine/_rosdock.yml":    "files:\n  a.conf: {mode: \"0600\"}\n",
		"other/app/_rosdock.yml": "files:\n  gone.conf: {mode: \"0600\"}\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	repo := map[string]map[string]string{
		"app":  {"compose.yaml": "", "grafana.ini": "", "acme.json": ""},
		"fine": {"compose.yaml": "", "a.conf": ""},
	}
	got := checkCodes(t, Host(Input{Agent: "h", Config: cfg, RepoFiles: repo}))
	expect(t, got,
		"warning stack.files-entry-missing file app/_rosdock.yml",
		"warning stack.files-entry-missing file only/_rosdock.yml",
	)
	if f := must(t, got, CodeStackFilesMissing, "app/_rosdock.yml"); f.Params["files"] != "old.conf" || f.Params["stack"] != "app" {
		t.Errorf("%+v", f)
	}
	if got := Host(Input{Agent: "h", Config: cfg}); len(got) != 0 {
		t.Errorf("without the files of the repository: %+v", got)
	}
}

// D-161: a plaintext secret in the repository is one error per file, with the first line and
// rule; ignore.files hides it, in the file of the host or in the global file.
func TestRepoSecret(t *testing.T) {
	cfg := config(t, "ignore:\n  files:\n    h/web/app.conf: {codes: [repo.secret], reason: Testwert}\n    docs/a.md: {codes: [repo.secret], reason: Beispiel}\n",
		"ignore:\n  files:\n    shop/compose.yaml: {codes: [repo.secret], reason: Nur im LAN}\n")
	list := []leaks.Leak{
		{Path: "shop/.env.old", Line: 2, Rule: "rosdock-password-assignment"},
		{Path: "shop/.env.old", Line: 5, Rule: "github-pat"},
		{Path: "shop/compose.yaml", Line: 4, Rule: "rosdock-password-assignment"},
		{Path: "web/app.conf", Line: 1, Rule: "private-key"},
	}
	// Before the first state too.
	got := checkCodes(t, Host(Input{Agent: "h", Config: cfg, Leaks: list}))
	expect(t, got,
		"error repo.secret file shop/.env.old",
		"error repo.secret file shop/compose.yaml hidden:agent",
		"error repo.secret file web/app.conf hidden:global")
	for _, f := range got {
		if f.Object == "shop/.env.old" && (f.Params["file"] != "h/shop/.env.old" || f.Params["line"] != "2" || f.Params["rule"] != "rosdock-password-assignment" || f.Params["more"] != "1") {
			t.Errorf("params: %v", f.Params)
		}
	}
	expect(t, checkCodes(t, Host(Input{Agent: "h", Config: cfg, Leaks: list, Objects: &protocol.StateObjects{}})),
		"error repo.secret file shop/.env.old",
		"error repo.secret file shop/compose.yaml hidden:agent",
		"error repo.secret file web/app.conf hidden:global")
	outside := []leaks.Leak{{Path: "docs/a.md", Line: 3, Rule: "x"}, {Path: "docs/b.md", Line: 1, Rule: "x"}, {Path: "docs/huge.sql", Line: 1, Rule: leaks.RuleUnchecked}}
	got = checkCodes(t, Settings(cfg, outside))
	expect(t, got, "error repo.secret file docs/a.md hidden:global", "error repo.secret file docs/b.md", "warning repo.unchecked file docs/huge.sql")
	if got[0].Agent != "" || got[0].Params["file"] != got[0].Object {
		t.Errorf("outside: %+v", got[0])
	}
}

func TestDNSRules(t *testing.T) {
	web := protocol.Container{Name: "web", State: "running"}
	objs := &protocol.StateObjects{Containers: []protocol.Container{web}}
	cfg := config(t, "", "")
	res := []dnscheck.Result{
		{Container: "web", Record: dnscheck.Record{Name: "a.example.org"}, Server: "System", Outcome: dnscheck.Outcome{State: dnscheck.StateMissing}, Report: true},
		{Container: "web", Record: dnscheck.Record{Name: "b.example.org"}, Server: "System", Outcome: dnscheck.Outcome{State: dnscheck.StateMissing}},
		{Container: "web", Record: dnscheck.Record{Name: "c.example.org", Target: "10.0.0.1"}, Server: "System",
			Outcome: dnscheck.Outcome{State: dnscheck.StateOther, Answers: []string{"10.0.0.2"}}, Report: true},
		{Container: "web", Record: dnscheck.Record{Name: "d.example.org"}, Server: "System", Outcome: dnscheck.Outcome{State: dnscheck.StateFailed, Code: dnscheck.CodeTimeout}, Report: false},
		// Names entered by hand at the host have no container: their findings are at the host.
		{Record: dnscheck.Record{Name: "nas.example.org"}, Server: "System", Outcome: dnscheck.Outcome{State: dnscheck.StateMissing}, Report: true},
		{Record: dnscheck.Record{Name: "e.example.org", Target: "10.0.0.1"}, Server: "System",
			Outcome: dnscheck.Outcome{State: dnscheck.StateOther, Answers: []string{"10.0.0.3"}}, Report: true},
		// The agents of other hosts (D-171): codes of their own, with the hosts instead of DNS servers.
		{Container: "web", Record: dnscheck.Record{Name: "a.example.org"}, View: "pve", Server: "10.0.0.53:53", Outcome: dnscheck.Outcome{State: dnscheck.StateMissing}, Report: true},
		{Container: "web", Record: dnscheck.Record{Name: "a.example.org"}, View: "vps", Server: "1.1.1.1:53", Outcome: dnscheck.Outcome{State: dnscheck.StateMissing}, Report: true},
		{Container: "web", Record: dnscheck.Record{Name: "c.example.org", Target: "10.0.0.1"}, View: "pve", Server: "10.0.0.53:53",
			Outcome: dnscheck.Outcome{State: dnscheck.StateOther, Answers: []string{"203.0.113.7"}}, Report: true},
		{Container: "web", Record: dnscheck.Record{Name: "b.example.org"}, View: "pve", Outcome: dnscheck.Outcome{State: dnscheck.StateMissing}, Quiet: true},
	}
	got := checkCodes(t, Host(Input{Agent: "h", Objects: objs, Config: cfg, Routes: routes.Build(routes.Input{Agent: "h", Objects: objs, Config: cfg}), DNS: res}))
	expect(t, got, "warning dns.missing container web", "warning dns.missing host h", "warning dns.other-target container web", "warning dns.other-target host h",
		"warning dns.missing-at-agent container web", "warning dns.other-target-at-agent container web", "info container.no-compose container web")
	if f := must(t, got, CodeDNSMissingAtAgent, "web"); f.Params["names"] != "a.example.org" || f.Params["agents"] != "pve, vps" || f.Params["servers"] != "" {
		t.Errorf("%+v", f)
	}
	if f := must(t, got, CodeDNSOtherAtAgent, "web"); f.Params["agents"] != "pve" || f.Params["answers"] != "203.0.113.7" {
		t.Errorf("%+v", f)
	}
	if f := must(t, got, CodeDNSMissing, "web"); f.Params["servers"] != "System" {
		t.Errorf("the agents went into the finding of the server: %+v", f)
	}
	if f := must(t, got, CodeDNSMissing, "h"); f.Params["names"] != "nas.example.org" || f.Kind != KindHost {
		t.Errorf("%+v", f)
	}
	if f := must(t, got, CodeDNSOtherTarget, "h"); f.Params["names"] != "e.example.org" || f.Params["answers"] != "10.0.0.3" {
		t.Errorf("%+v", f)
	}
	if f := must(t, got, CodeDNSMissing, "web"); f.Params["names"] != "a.example.org" || f.Params["servers"] != "System" {
		t.Errorf("%+v", f)
	}
	if f := must(t, got, CodeDNSOtherTarget, "web"); f.Params["names"] != "c.example.org" || f.Params["answers"] != "10.0.0.2" {
		t.Errorf("%+v", f)
	}
}
