package routes

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// ctr builds a container; labels as "key=value".
func ctr(name, image string, labels ...string) protocol.Container {
	c := protocol.Container{Name: name, Image: image, State: "running", Labels: map[string]string{}}
	for _, l := range labels {
		k, v, _ := strings.Cut(l, "=")
		c.Labels[k] = v
	}
	return c
}

func traefikProxy(cmd ...string) protocol.Container {
	c := ctr("traefik", "traefik:v3.6")
	c.Cmd = append([]string{"--providers.docker=true", "--entrypoints.web.address=:80", "--entrypoints.websecure.address=:443",
		"--entrypoints.wg.address=:8443"}, cmd...)
	c.Ports = []protocol.Port{
		{Port: 80, Proto: "tcp", HostIP: "0.0.0.0", HostPort: 80},
		{Port: 443, Proto: "tcp", HostIP: "0.0.0.0", HostPort: 443},
		{Port: 443, Proto: "tcp", HostIP: "::", HostPort: 443},
		{Port: 8443, Proto: "tcp", HostIP: "10.8.0.1", HostPort: 8443},
	}
	return c
}

func build(t *testing.T, files map[string]string, cs ...protocol.Container) *Host {
	t.Helper()
	cfg := rosdockyml.Empty()
	if files != nil {
		var err error
		if cfg, err = rosdockyml.FromFiles(files); err != nil {
			t.Fatal(err)
		}
	}
	return Build(Input{Agent: "nas", Objects: &protocol.StateObjects{Containers: cs}, Config: cfg})
}

func route(t *testing.T, h *Host, name string) Route {
	t.Helper()
	for _, r := range h.Routes {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("no route %s in %+v", name, h.Routes)
	return Route{}
}

func TestTraefikLabels(t *testing.T) {
	outpost := ctr("authentik-proxy", "ghcr.io/goauthentik/proxy:2026.2",
		"traefik.http.middlewares.authentik.forwardauth.address=http://authentik-proxy:9000/outpost.goauthentik.io/auth/traefik",
		"traefik.http.middlewares.redirect-https.redirectscheme.scheme=https",
		"traefik.http.middlewares.users.basicauth.users=***",
		"traefik.http.middlewares.secure.chain.middlewares=headers,authentik",
		"traefik.http.middlewares.headers.headers.stsSeconds=31536000")
	whoami := ctr("whoami", "traefik/whoami",
		"traefik.http.routers.whoami.rule=Host(`who.example.org`)",
		"traefik.http.routers.whoami.entrypoints=websecure",
		"traefik.http.routers.whoami.middlewares=authentik@docker",
		"traefik.http.services.whoami.loadbalancer.server.port=8080",
		"traefik.http.routers.whoami-http.rule=Host(`who.example.org`)",
		"traefik.http.routers.whoami-http.entrypoints=web",
		"traefik.http.routers.whoami-http.middlewares=redirect-https")
	blog := ctr("blog", "ghost:6",
		"traefik.http.routers.blog.rule=Host(`blog.example.org`) || Host(`www.example.org`)",
		"traefik.http.routers.blog.entrypoints=websecure",
		"traefik.http.routers.admin.rule=Host(`blog.example.org`) && PathPrefix(`/ghost`)",
		"traefik.http.routers.admin.middlewares=users",
		"traefik.http.routers.chained.rule=Host(`c.example.org`)",
		"traefik.http.routers.chained.middlewares=secure",
		"traefik.http.routers.jwt.rule=Host(`j.example.org`)",
		"traefik.http.routers.jwt.middlewares=authentik_auth_jwt@file")
	blog.Ports = []protocol.Port{{Port: 2368, Proto: "tcp"}}
	h := build(t, nil, traefikProxy(), outpost, whoami, blog)

	if len(h.Proxies) != 1 || h.Proxies[0].Kind != KindTraefik || h.Proxies[0].Exposure != rosdockyml.ExposureInternet {
		t.Fatalf("proxies: %+v", h.Proxies)
	}
	want := []Listener{{Name: "web", Port: 80, Exposure: "internet"}, {Name: "websecure", Port: 443, Exposure: "internet"}, {Name: "wg", Port: 8443, Exposure: "lan"}}
	if !reflect.DeepEqual(h.Proxies[0].Listeners, want) {
		t.Errorf("listeners: %+v", h.Proxies[0].Listeners)
	}

	r := route(t, h, "whoami")
	if r.State != StateProtected || r.Protection[0] != (Protection{Kind: ProtLogin, Provider: ProviderAuthentik}) {
		t.Errorf("whoami: %+v", r)
	}
	if r.Exposure != "internet" || r.Target != (Target{Container: "whoami", Port: 8080, State: "running"}) || !reflect.DeepEqual(r.Hosts, []string{"who.example.org"}) {
		t.Errorf("whoami: %+v", r)
	}
	if r := route(t, h, "whoami-http"); r.Kind != KindRedirect || r.State != StateRedirect {
		t.Errorf("redirect: %+v", r)
	}
	b := route(t, h, "blog")
	if b.State != StateOpen || b.Target.Port != 2368 || len(b.Hosts) != 2 {
		t.Errorf("blog: %+v", b)
	}
	if r := route(t, h, "admin"); r.State != StateProtected || r.Protection[0].Kind != ProtBasic || len(r.Listeners) != 3 {
		t.Errorf("admin (basic, every entry point): %+v", r)
	}
	if r := route(t, h, "chained"); r.State != StateProtected || r.Protection[0].Provider != ProviderAuthentik {
		t.Errorf("chain: %+v", r)
	}
	if r := route(t, h, "jwt"); r.State != StateCustom || r.Protection[0] != (Protection{Kind: ProtCustom, Provider: "authentik_auth_jwt@file"}) {
		t.Errorf("not evaluated: %+v", r)
	}
	if h.Counts != (Counts{Open: 1, Protected: 3, Custom: 1}) {
		t.Errorf("counts: %+v", h.Counts)
	}
}

func TestHealthAndLabels(t *testing.T) {
	api := ctr("api", "example/api",
		"rosdock.health=/api/health,/healthz",
		"traefik.http.routers.ok.rule=Host(`api.x`) && PathPrefix(`/api/health/`)",
		"traefik.http.routers.trap.rule=Host(`api.x`) && PathPrefix(`/api/health`)", // also /api/healthcheck
		"traefik.http.routers.exact.rule=Host(`api.x`) && (Path(`/healthz`) || Path(`/api/health`))",
		"traefik.http.routers.alt.rule=Host(`api.x`) && Path(`/healthz`) || Host(`b.x`)",
		"traefik.http.routers.re.rule=Host(`api.x`) && PathRegexp(`^/healthz$`)")
	vault := ctr("vaultwarden", "vaultwarden/server:1.35", "rosdock.auth=app",
		"traefik.http.routers.vault.rule=Host(`vault.x`)")
	status := ctr("status", "louislam/uptime-kuma:2", "rosdock.auth=public", "rosdock.auth.reason=Statusseite für Kunden",
		"traefik.http.routers.status.rule=Host(`status.x`)", "traefik.http.routers.admin.rule=Host(`kuma.x`)", "rosdock.auth.admin=app")
	noReason := ctr("hook", "example/hook", "rosdock.auth=public", "traefik.http.routers.hook.rule=Host(`hook.x`)")
	nextcloud := ctr("nextcloud", "lscr.io/linuxserver/nextcloud:31", "traefik.http.routers.cloud.rule=Host(`cloud.x`)")
	h := build(t, nil, traefikProxy(), api, vault, status, noReason, nextcloud)
	for name, health := range map[string]bool{"ok": true, "trap": false, "exact": true, "alt": false, "re": false} {
		r := route(t, h, name)
		if r.HealthOnly != health || (health && r.State != StatePublic) || (!health && r.State != StateOpen) {
			t.Errorf("%s: %+v", name, r)
		}
	}
	if r := route(t, h, "vault"); r.State != StateAppLogin || !r.AppLoginKnown {
		t.Errorf("vault: %+v", r)
	}
	if r := route(t, h, "status"); r.State != StatePublic || r.Protection[0].Reason != "Statusseite für Kunden" {
		t.Errorf("status: %+v", r)
	}
	if r := route(t, h, "admin"); r.State != StateAppLogin {
		t.Errorf("label per router: %+v", r)
	}
	if r := route(t, h, "hook"); r.State != StateOpen {
		t.Errorf("public without reason must stay open: %+v", r)
	}
	// The reason is cut at 200 characters, not bytes, as a new stack bounds it (D-189).
	long := ctr("long", "example/page", "rosdock.auth=public", "rosdock.auth.reason="+strings.Repeat("ä", 201),
		"traefik.http.routers.long.rule=Host(`long.x`)")
	if r := route(t, build(t, nil, traefikProxy(), long), "long"); r.Protection[0].Reason != strings.Repeat("ä", 200) {
		t.Errorf("a long reason: %d bytes", len(r.Protection[0].Reason))
	}
	if r := route(t, h, "cloud"); r.State != StateOpen || !r.AppLoginKnown {
		t.Errorf("suggestion only, never set (D-121): %+v", r)
	}
}

func TestEnableAndCatchAll(t *testing.T) {
	off := ctr("off", "x", "traefik.enable=false", "traefik.http.routers.off.rule=Host(`off.x`)")
	on := ctr("on", "x", "traefik.enable=true", "traefik.http.routers.on.rule=Host(`on.x`)")
	quiet := ctr("quiet", "x", "traefik.http.routers.quiet.rule=Host(`q.x`)")
	errors := ctr("errors", "x", "traefik.http.routers.rest.rule=HostRegexp(`.+`)", "traefik.http.routers.rest.priority=1")
	h := build(t, nil, traefikProxy(), off, on, quiet, errors)
	if len(h.Routes) != 3 || route(t, h, "rest").State != StateCatchAll {
		t.Errorf("default: %+v", h.Routes)
	}
	h = build(t, nil, traefikProxy("--providers.docker.exposedByDefault=false"), off, on, quiet, errors)
	if len(h.Routes) != 1 || h.Routes[0].Name != "on" {
		t.Errorf("exposedByDefault=false: %+v", h.Routes)
	}
}

func TestExposure(t *testing.T) {
	app := ctr("app", "x", "traefik.http.routers.app.rule=Host(`a.x`)", "traefik.http.routers.app.entrypoints=wg",
		"traefik.http.routers.lan.rule=Host(`l.x`)", "traefik.http.routers.lan.entrypoints=lanonly")
	proxy := traefikProxy("--entrypoints.lanonly.address=:9443")
	proxy.Ports = append(proxy.Ports, protocol.Port{Port: 9443, Proto: "tcp", HostIP: "192.168.1.10", HostPort: 9443})
	cases := []struct {
		name     string
		files    map[string]string
		wg, lan  string
		listener string // of web
	}{
		{"default", nil, "lan", "lan", "internet"},
		{"vpn range", map[string]string{rosdockyml.GlobalPath: "vpn_cidrs: [10.8.0.0/24]\n"}, "vpn", "lan", "internet"},
		{"no internet", map[string]string{rosdockyml.AgentPath("nas"): "internet: {inbound: none}\n"}, "lan", "lan", "lan"},
		{"forwarded", map[string]string{rosdockyml.AgentPath("nas"): "internet: {inbound: forwarded}\nvpn_cidrs: [10.8.0.0/24]\n"}, "vpn", "internet", "internet"},
		{"settings", map[string]string{rosdockyml.AgentPath("nas"): "proxies:\n  traefik:\n    entrypoints: {wg: vpn, web: local}\n"}, "vpn", "lan", "local"},
	}
	for _, tc := range cases {
		h := build(t, tc.files, proxy, app)
		if r := route(t, h, "app"); r.Exposure != tc.wg {
			t.Errorf("%s: app %s", tc.name, r.Exposure)
		}
		if r := route(t, h, "lan"); r.Exposure != tc.lan {
			t.Errorf("%s: lan %s", tc.name, r.Exposure)
		}
		if got := h.Proxies[0].Listeners; got[1].Name != "web" || got[1].Exposure != tc.listener {
			t.Errorf("%s: listeners %+v", tc.name, got)
		}
	}
	hostNet := ctr("traefik", "traefik:v3.6")
	hostNet.NetworkMode = "host"
	hostNet.Cmd = []string{"--entrypoints.web.address=:80"}
	if h := build(t, nil, hostNet, app); h.Proxies[0].Exposure != "internet" {
		t.Errorf("network host: %+v", h.Proxies)
	}
	inner := ctr("traefik", "traefik:v3.6") // publishes nothing: only from its Docker networks
	if h := build(t, nil, inner, app); h.Proxies[0].Exposure != "local" || route(t, h, "app").Exposure != "local" {
		t.Errorf("unpublished: %+v %+v", h.Proxies, h.Routes)
	}
}

func TestClassify(t *testing.T) {
	vpn := []netip.Prefix{netip.MustParsePrefix("10.8.0.0/24")}
	for ip, want := range map[string]string{
		"": ClassAll, "0.0.0.0": ClassAll, "::": ClassAll, "127.0.0.1": ClassLocal, "::1": ClassLocal,
		"100.101.102.103": ClassVPN, "fd7a:115c:a1e0::5": ClassVPN, "10.8.0.1": ClassVPN, "10.9.0.1": ClassLAN,
		"192.168.1.5": ClassLAN, "fd00::1": ClassLAN, "fe80::1": ClassLAN, "203.0.113.7": ClassInternet, "2001:db8::1": ClassInternet,
		"::ffff:127.0.0.1": ClassLocal, "x": ClassAll,
	} {
		if got := Classify(ip, vpn); got != want {
			t.Errorf("%q: %s, want %s", ip, got, want)
		}
	}
}

func TestForwardAuth(t *testing.T) {
	mw := func(name, addr string) string {
		return "traefik.http.middlewares." + name + ".forwardauth.address=" + addr
	}
	defs := ctr("defs", "x",
		mw("authelia", "http://authelia:9091/api/authz/forward-auth"),
		mw("external", "https://auth.example.org/api/authz/forward-auth"),
		mw("fake", "http://web:80/api/verify"),
		mw("mine", "http://sso:9000/verify"),
		mw("unknown", "http://gate:4180/check"),
		"traefik.http.middlewares.sablier.plugin.sablier.group=apps")
	app := ctr("app", "x",
		"traefik.http.routers.a.rule=Host(`a.x`)", "traefik.http.routers.a.middlewares=authelia",
		"traefik.http.routers.b.rule=Host(`b.x`)", "traefik.http.routers.b.middlewares=external",
		"traefik.http.routers.c.rule=Host(`c.x`)", "traefik.http.routers.c.middlewares=fake",
		"traefik.http.routers.d.rule=Host(`d.x`)", "traefik.http.routers.d.middlewares=mine",
		"traefik.http.routers.e.rule=Host(`e.x`)", "traefik.http.routers.e.middlewares=unknown",
		"traefik.http.routers.f.rule=Host(`f.x`)", "traefik.http.routers.f.middlewares=sso@file",
		"traefik.http.routers.g.rule=Host(`g.x`)", "traefik.http.routers.g.middlewares=sablier@docker")
	app.State = "exited"
	files := map[string]string{rosdockyml.GlobalPath: "auth_providers:\n  my-sso:\n    kind: login\n    match:\n      forward_auth_urls: ['http://sso:9000/verify']\n" +
		"  lan:\n    kind: ip-allowlist\n    match: {traefik_middlewares: [sso@file]}\n"}
	h := build(t, files, traefikProxy(), defs, app, ctr("authelia", "authelia/authelia:4.39"), ctr("web", "nginx:1.31"), ctr("gate", "example/gate"))
	for name, want := range map[string]Protection{
		"a": {Kind: ProtLogin, Provider: ProviderAuthelia},
		"b": {Kind: ProtLogin, Provider: ProviderAuthelia}, // a server elsewhere, known by its path
		"c": {Kind: ProtCustom, Provider: "fake@docker"},   // the path of Authelia, but the container is nginx
		"d": {Kind: ProtLogin, Provider: "my-sso"},
		"e": {Kind: ProtCustom, Provider: "unknown@docker"},
		"f": {Kind: ProtIPAllowlist, Provider: "lan"},
	} {
		if r := route(t, h, name); len(r.Protection) == 0 || r.Protection[0] != want {
			t.Errorf("%s: %+v", name, r.Protection)
		}
	}
	g := route(t, h, "g")
	if g.State != StateOpen || !g.Sleeping || !reflect.DeepEqual(h.Sablier, []string{"app"}) {
		t.Errorf("sablier: %+v %v", g, h.Sablier)
	}
	if r := route(t, h, "a"); r.Target.State != "exited" || r.Sleeping != true {
		t.Errorf("stopped target counts like a running one: %+v", r)
	}
}

func TestProxyKinds(t *testing.T) {
	for img, want := range map[string]string{
		"traefik:v3.6": KindTraefik, "docker.io/library/traefik@sha256:abc": KindTraefik, "lucaslorentz/caddy-docker-proxy:2.9": KindCaddy,
		"caddy:2": KindCaddy, "nginxproxy/nginx-proxy:1.7": KindNginxProxy, "lscr.io/linuxserver/swag:latest": KindSWAG,
		"cloudflare/cloudflared:2026.1.0": KindCloudflared, "jc21/nginx-proxy-manager:2": KindNPM, "nginx:1.31": "",
		"registry.example.org:5000/traefik:v3": "", "example/traefik-certs-dumper": "",
	} {
		if got := ProxyKindOf(img); got != want {
			t.Errorf("%s: %q, want %q", img, got, want)
		}
	}
	custom := ctr("edge", "registry.example.org:5000/edge:1", "x=y")
	custom.Cmd = []string{"--entrypoints.web.address=:80"}
	app := ctr("app", "x", "traefik.http.routers.app.rule=Host(`a.x`)")
	h := build(t, map[string]string{rosdockyml.AgentPath("nas"): "proxies:\n  edge: {kind: traefik}\n  traefik: {kind: none}\n"}, custom, traefikProxy(), app)
	if len(h.Proxies) != 1 || h.Proxies[0].Container != "edge" || !h.Proxies[0].FromSettings || len(h.Routes) != 1 {
		t.Errorf("settings: %+v %+v", h.Proxies, h.Routes)
	}
	npm := build(t, nil, ctr("npm", "jc21/nginx-proxy-manager:2"))
	if npm.Proxies[0].NotEvaluated != "proxy.npm" {
		t.Errorf("npm: %+v", npm.Proxies)
	}
}

func TestRuleParts(t *testing.T) {
	rule := "(Host(`A.example.org`) || Host(`b.example.org`, `c.example.org`)) && PathPrefix(`/api`) && !ClientIP(`10.0.0.0/8`)"
	if got := RuleHosts(rule); !reflect.DeepEqual(got, []string{"a.example.org", "b.example.org", "c.example.org"}) {
		t.Errorf("hosts: %v", got)
	}
	// a negated ClientIP refuses the listed addresses; it is no allowlist (found in review)
	if got := RulePaths(rule); !reflect.DeepEqual(got, []string{"/api"}) || HasClientIP(rule) {
		t.Errorf("paths: %v", got)
	}
	for rule, want := range map[string]bool{
		"HostRegexp(`.+`)": true, "HostRegexp(`{host:.+}`)": true, "PathPrefix(`/`)": true,
		"Host(`a.x`)": false, "HostRegexp(`^.+\\.example\\.org$`)": false, "PathPrefix(`/`) || Host(`a`)": false, "": false,
	} {
		if IsCatchAll(rule) != want {
			t.Errorf("catch-all %q: %v", rule, !want)
		}
	}
	if Repository("ghcr.io/goauthentik/server:2026.2.1@sha256:ab") != "ghcr.io/goauthentik/server" || Repository("localhost:5000/x") != "localhost:5000/x" {
		t.Error("repository")
	}
}
