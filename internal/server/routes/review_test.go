package routes

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
)

// Regression tests for the findings of the AI review of PR #64 (A4.3.1).

// A plain remote_ip refuses the listed ranges; it is no allowlist, so the route stays open.
func TestCaddyRemoteIPNotAllowlist(t *testing.T) {
	proxy := published(ctr("caddy", "caddy:2", "com.docker.compose.project.working_dir=/opt/docker/caddy"), 80, 443)
	app := ctr("inner", "x", "caddy_0=i.example.org", "caddy_0.reverse_proxy={{upstreams 80}}",
		"caddy_0.@inside.remote_ip=10.0.0.0/8", "caddy_0.abort=@inside")
	h := buildFiles(t, nil, proxy, app)
	if r := byName(h)["caddy_0"]; r.State != StateOpen || len(r.Protection) != 0 {
		t.Errorf("abort on remote_ip refuses the listed ranges, the route is open: %+v", r)
	}
}

// A snippet that imports itself inside a handle block must end, not recurse without end.
func TestCaddySnippetImportsItself(t *testing.T) {
	src := "(a) {\n\thandle {\n\t\timport a\n\t}\n}\n:80 {\n\timport a\n}\n"
	sites := parseCaddyfile(src, "Caddyfile")
	if len(sites) != 1 || len(sites[0].unknown) == 0 {
		t.Errorf("a self-importing snippet is not evaluated: %+v", sites)
	}
}

// A negated call names what a route does not serve: it is neither a host, a health path, a
// catch-all nor a client address limit.
func TestRuleNegation(t *testing.T) {
	if hosts := RuleHosts("!Host(`x.example.org`) && PathPrefix(`/a`)"); len(hosts) != 0 {
		t.Errorf("negated host: %v", hosts)
	}
	if hosts := RuleHosts("Host(`a.example.org`) && !Host(`b.example.org`)"); len(hosts) != 1 || hosts[0] != "a.example.org" {
		t.Errorf("host beside a negated host: %v", hosts)
	}
	if IsHealthRule("!Path(`/api/health`)", "/api/health") {
		t.Errorf("a negated path is not a health path")
	}
	if IsCatchAll("!Host(`a.example.org`) && HostRegexp(`{host:.+}`)") {
		t.Errorf("a rule with a negation is not a catch-all")
	}
	if HasClientIP("ClientIP(`10.0.0.0/8`) || Host(`x.example.org`)") {
		t.Errorf("an alternative without an address limit is open")
	}
	if HasClientIP("!ClientIP(`10.0.0.0/8`)") || !HasClientIP("ClientIP(`10.0.0.0/8`)") {
		t.Errorf("a negated ClientIP is no address limit")
	}
}

// Each middleware of a chain is read once: a chain that names one middleware many times must
// not multiply its protections.
func TestTraefikChainRepeats(t *testing.T) {
	var labels []string
	labels = append(labels, "traefik.http.routers.rep.rule=Host(`rep.example.org`)", "traefik.http.routers.rep.middlewares=c1")
	for i := 1; i <= 5; i++ {
		next := fmt.Sprintf("c%d", i+1)
		list := strings.TrimSuffix(strings.Repeat(next+",", 6), ",")
		labels = append(labels, fmt.Sprintf("traefik.http.middlewares.c%d.chain.middlewares=%s", i, list))
	}
	labels = append(labels, "traefik.http.middlewares.c6.basicauth.users=***")
	h := build(t, nil, traefikProxy(), ctr("svc", "traefik/whoami", labels...))
	if r := route(t, h, "rep"); len(r.Protection) != 1 || r.Protection[0].Kind != ProtBasic {
		t.Errorf("repeated middlewares: %d protections: %+v", len(r.Protection), r.Protection)
	}
}

// auth_basic off in a location ends the login the server block sets for it.
func TestNginxBasicOffInLocation(t *testing.T) {
	srv := nginxParse("server {\n auth_basic \"x\";\n location /open {\n  auth_basic off;\n }\n location /closed {\n }\n}\n")[0]
	serverProt := nginxProtections(srv.children)
	if len(serverProt) != 1 || serverProt[0].Kind != ProtBasic {
		t.Fatalf("server login: %+v", serverProt)
	}
	open, closed := srv.children[1], srv.children[2]
	if !basicOff(open.children) || basicOff(closed.children) {
		t.Fatalf("auth_basic off not found in the location")
	}
	// The routes of the two locations, built from a SWAG configuration.
	swag := published(ctr("swag", "lscr.io/linuxserver/swag:latest", "com.docker.compose.project.working_dir=/opt/docker/swag"), 443)
	swag.Mounts = []protocol.Mount{bind("/opt/docker/swag/config", "/config")}
	conf := "server {\n listen 443 ssl;\n server_name app.*;\n auth_basic \"x\";\n" +
		" location /open {\n  auth_basic off;\n  proxy_pass http://app:80;\n }\n" +
		" location /closed {\n  proxy_pass http://app:80;\n }\n}\n"
	repo := repoFiles{"nas/swag/config/nginx/proxy-confs/app.subdomain.conf": conf}
	rs := byName(buildFiles(t, repo, swag, ctr("app", "x")))
	if r, ok := rs["app.subdomain.conf /open"]; !ok || len(r.Protection) != 0 {
		t.Errorf("the location with auth_basic off keeps the login: %v %+v", ok, r.Protection)
	}
	if r, ok := rs["app.subdomain.conf /closed"]; !ok || len(r.Protection) != 1 || r.Protection[0].Kind != ProtBasic {
		t.Errorf("the location without auth_basic off loses the login: %v %+v", ok, r.Protection)
	}
}

// A Caddy address with an IPv6 address: only one in brackets can carry a port.
func TestCaddyAddressParts(t *testing.T) {
	for _, c := range []struct {
		in   string
		host string
		port int
	}{
		{"a.example.org", "a.example.org", 0},
		{"a.example.org:8080", "a.example.org", 8080},
		{":8080", "", 8080},
		{"https://a.example.org/x", "a.example.org", 443},
		{"[::1]:8443", "[::1]", 8443},
		{"[::1]", "[::1]", 0},
		{"::1", "::1", 0},
		{"2001:db8::1", "2001:db8::1", 0},
		{"http://2001:db8::1", "2001:db8::1", 80},
	} {
		if host, port := addressParts(c.in); host != c.host || port != c.port {
			t.Errorf("addressParts(%q) = %q, %d; want %q, %d", c.in, host, port, c.host, c.port)
		}
	}
}

// Two reads of the same path at the same time count its bytes once.
func TestCacheSamePathOnce(t *testing.T) {
	const name = "nas/traefik/dynamic/routes.yml"
	var c *Cache
	nested := false
	read := func(_ context.Context, commit string, match func(string) bool) (map[string][]byte, error) {
		if !nested { // the second call starts while the first one still reads
			nested = true
			commitFiles{c: c, agent: "nas", commit: commit}.Below("nas/traefik/dynamic")
		}
		out := map[string][]byte{}
		if match(name) {
			out[name] = []byte(fileRouter)
		}
		return out, nil
	}
	c = NewCache(read, slog.New(slog.DiscardHandler))
	got := commitFiles{c: c, agent: "nas", commit: strings.Repeat("a", 40)}.Below("nas/traefik/dynamic")
	if len(got) != 1 || c.bytes != len(fileRouter) {
		t.Errorf("%d files, %d bytes counted, want 1 and %d", len(got), c.bytes, len(fileRouter))
	}
}

// A forward-auth address counts as the configured one only at its own host and path boundary.
func TestAddressUnder(t *testing.T) {
	for _, c := range []struct {
		address, base string
		want          bool
	}{
		{"http://sso:9000/verify", "http://sso:9000/verify", true},
		{"http://sso:9000/verify/x", "http://sso:9000/verify", true},
		{"http://sso:9000/verifyx", "http://sso:9000/verify", false},
		{"http://sso:90000", "http://sso:9000", false},
		{"http://sso:9000@evil.example/verify", "http://sso:9000", false},
		{"http://sso:9000/anything", "http://sso:9000", true},
		{"", "http://sso:9000", false},
	} {
		if got := addressUnder(c.address, c.base); got != c.want {
			t.Errorf("addressUnder(%q, %q) = %v", c.address, c.base, got)
		}
	}
}

// A Caddyfile with Windows line ends: a backslash at the end of a line still continues it.
func TestCaddyCRLFContinuation(t *testing.T) {
	src := "app.example.org {\r\n\treverse_proxy \\\r\n\t\tapp:8080\r\n}\r\n"
	sites := parseCaddyfile(src, "Caddyfile")
	if len(sites) != 1 || sites[0].upstream != "app:8080" {
		t.Errorf("continued line: %+v", sites)
	}
}

// IsCatchAll: every host with a path restriction other than "/" is no catch-all, like the path alone.
func TestCatchAllPaths(t *testing.T) {
	for rule, want := range map[string]bool{
		"HostRegexp(`{host:.+}`)":                       true,
		"HostRegexp(`{host:.+}`) && PathPrefix(`/`)":    true,
		"HostRegexp(`{host:.+}`) && PathPrefix(`/api`)": false,
		"HostRegexp(`{host:.+}`) && Path(`/api`)":       false,
		"PathPrefix(`/api`)":                            false,
	} {
		if IsCatchAll(rule) != want {
			t.Errorf("catch-all %q: %v", rule, !want)
		}
	}
	if hosts := RuleHosts("Host(`example.com`, `Example.com`)"); len(hosts) != 1 {
		t.Errorf("a host in two spellings: %v", hosts)
	}
}

// A bind mount onto "/" keeps the separator between the host folder and the file.
func TestRepoPathRootMount(t *testing.T) {
	h := &host{in: Input{Agent: "nas"}}
	c := protocol.Container{
		Labels: map[string]string{"com.docker.compose.project.working_dir": "/opt/docker/traefik"},
		Mounts: []protocol.Mount{{Type: "bind", Source: "/opt/docker", Destination: "/"}},
	}
	if rp, note := h.repoPath(&c, "/traefik/dynamic/a.yml"); rp != "nas/traefik/dynamic/a.yml" || note != "" {
		t.Errorf("root mount: %q %q", rp, note)
	}
}

// The expansion budget is shared by a whole site: a snippet with many handle blocks that import
// it again would otherwise grow with the product of the depth, 100 blocks at four levels.
func TestCaddyExpansionBudget(t *testing.T) {
	var b strings.Builder
	b.WriteString("(a) {\n")
	for range 100 {
		b.WriteString("\thandle {\n\t\timport a\n\t}\n")
	}
	b.WriteString("}\n:80 {\n\timport a\n}\n")
	sites := parseCaddyfile(b.String(), "Caddyfile")
	if len(sites) != 1 || len(sites[0].unknown) == 0 {
		t.Errorf("a shared budget ends the expansion: %+v", sites)
	}
}

// A negated group "!(Host(…))" negates its calls, as "!Host(…)" does.
func TestNegatedGroup(t *testing.T) {
	if hosts := RuleHosts("!(Host(`a.example.org`)) && PathPrefix(`/x`)"); len(hosts) != 0 {
		t.Errorf("negated group: %v", hosts)
	}
	if hosts := RuleHosts("(Host(`b.example.org`)) && PathPrefix(`/x`)"); len(hosts) != 1 {
		t.Errorf("a plain group: %v", hosts)
	}
}

// traefik.enable reads like Traefik: ParseBool, so "1" enables and "0" disables.
func TestTraefikEnableBool(t *testing.T) {
	one := ctr("one", "traefik/whoami",
		"traefik.enable=1", "traefik.http.routers.one.rule=Host(`one.example.org`)")
	zero := ctr("zero", "traefik/whoami",
		"traefik.enable=0", "traefik.http.routers.zero.rule=Host(`zero.example.org`)")
	h := build(t, nil, traefikProxy("--providers.docker.exposedbydefault=false"), one, zero)
	if r := route(t, h, "one"); r.Name != "one" {
		t.Errorf("enable=1 is on: %+v", r)
	}
	for _, r := range h.Routes {
		if r.Name == "zero" {
			t.Errorf("enable=0 is off: %+v", r)
		}
	}
}

// A forward-auth address with another case of the host is the same service.
func TestAddressUnderCase(t *testing.T) {
	if !addressUnder("http://AUTH:9091/verify", "http://auth:9091") {
		t.Error("host names ignore the case")
	}
}

// auth_basic and auth_request in one location both count.
func TestNginxBothProtections(t *testing.T) {
	srv := nginxParse("server {\n location /x {\n  auth_basic \"x\";\n  auth_request /a;\n }\n}\n")[0]
	if got := nginxProtections(srv.children[0].children); len(got) != 2 {
		t.Errorf("both protections: %+v", got)
	}
}

// A "!" before a group negates every call in it, not only the first one.
func TestNegatedGroupAllCalls(t *testing.T) {
	if HasClientIP("!(Host(`a`) && ClientIP(`1.2.3.4`))") {
		t.Error("a negated ClientIP in a group is no address limit")
	}
	if got := RuleHosts("!(Host(`a`) || Host(`b`))"); len(got) != 0 {
		t.Errorf("negated hosts are not served: %v", got)
	}
	if got := RuleHosts("Host(`c`) && !(Path(`/x`) || Host(`d`))"); len(got) != 1 || got[0] != "c" {
		t.Errorf("only c is served: %v", got)
	}
	if got := RuleHosts("PathRegexp(`^/(a|b)`) && Host(`e`)"); len(got) != 1 || got[0] != "e" {
		t.Errorf("a parenthesis in a pattern is no group: %v", got)
	}
}

// HostSNI names a host: such a rule is no catch-all.
func TestCatchAllHostSNI(t *testing.T) {
	if IsCatchAll("HostSNI(`example.com`) && PathPrefix(`/`)") {
		t.Error("HostSNI with a name is no catch-all")
	}
}

// providers.docker.exposedbydefault is read as Traefik reads a bool: "0" is false.
func TestTraefikExposedByDefaultBool(t *testing.T) {
	c := ctr("plain", "traefik/whoami", "traefik.http.routers.plain.rule=Host(`plain.example.org`)")
	h := build(t, nil, traefikProxy("--providers.docker.exposedbydefault=0"), c)
	for _, r := range h.Routes {
		if r.Name == "plain" {
			t.Errorf("exposedbydefault=0 hides containers without traefik.enable: %+v", r)
		}
	}
}

// ".." in a forward-auth address is resolved before the path is compared.
func TestAddressUnderDotDot(t *testing.T) {
	if addressUnder("http://auth:9091/auth/../evil", "http://auth:9091/auth") {
		t.Error("/auth/../evil is /evil, not under /auth")
	}
	if !addressUnder("http://auth:9091/auth/./verify", "http://auth:9091/auth/") {
		t.Error("/auth/./verify is under /auth")
	}
}

// "{{upstreams 9091}}" in caddy.forward_auth names the container that carries the label, as in
// reverse_proxy: the path of Authelia on a container that is no Authelia is no Authelia login.
func TestCaddyForwardAuthUpstreams(t *testing.T) {
	proxy := published(ctr("caddy", "lucaslorentz/caddy-docker-proxy:2.9"), 80, 443)
	web := ctr("web", "nginx:1.31", "caddy=web.example.org", "caddy.reverse_proxy={{upstreams 80}}",
		"caddy.forward_auth={{upstreams 9091}}", "caddy.forward_auth.uri=/api/authz/forward-auth")
	auth := ctr("authelia", "authelia/authelia:4", "caddy=login.example.org", "caddy.reverse_proxy={{upstreams 9091}}",
		"caddy.forward_auth={{upstreams 9091}}", "caddy.forward_auth.uri=/api/authz/forward-auth")
	h := buildFiles(t, nil, proxy, web, auth)
	if len(h.Routes) != 2 {
		t.Fatalf("routes: %+v", h.Routes)
	}
	for _, r := range h.Routes {
		want := Protection{Kind: ProtLogin, Provider: ProviderAuthelia}
		if r.Target.Container == "web" {
			want = Protection{Kind: ProtCustom, Provider: "forward_auth"}
		}
		if len(r.Protection) == 0 || r.Protection[0] != want {
			t.Errorf("%s: forward_auth to {{upstreams}}: %+v", r.Target.Container, r.Protection)
		}
	}
}

// A template rosdock cannot resolve leaves forward_auth not evaluated, whatever its path says.
func TestForwardUpstreamsUnresolved(t *testing.T) {
	h := &host{}
	if got := h.forwardUpstreams("{{upstreams 9091}} /api/authz/forward-auth", nil); got != "" {
		t.Errorf("unresolved template: %q", got)
	}
	if got := h.forwardUpstreams("authelia:9091 /x", nil); got != "authelia:9091 /x" {
		t.Errorf("plain address: %q", got)
	}
}

// A matcher with more than "not remote_ip" holds only where every condition does: abort on
// "not remote_ip" and "path /admin/*" protects /admin, not the site. Neither labels (in any map
// order) nor a Caddyfile make that an allowlist for the route.
func TestCaddyAllowlistOnlyAlone(t *testing.T) {
	for _, s := range []string{"not remote_ip 10.0.0.0/8 path /admin/*", "path /admin/* not remote_ip 10.0.0.0/8",
		"not remote_ip 10.0.0.0/8 header X-A b", "not remote_ip"} {
		if isAllowlist(s) {
			t.Errorf("%q is no allowlist for the site", s)
		}
	}
	for _, s := range []string{"not remote_ip 10.0.0.0/8", " not remote_ip private_ranges ", "not remote_ip 192.168.1.5 fd00::/8"} {
		if !isAllowlist(s) {
			t.Errorf("%q is an allowlist", s)
		}
	}
	proxy := published(ctr("caddy", "caddy:2", "com.docker.compose.project.working_dir=/opt/docker/caddy"), 80, 443)
	app := ctr("app", "x", "caddy_0=a.example.org", "caddy_0.reverse_proxy={{upstreams 80}}",
		"caddy_0.@admin.not.remote_ip=10.0.0.0/8", "caddy_0.@admin.path=/admin/*", "caddy_0.abort=@admin")
	for i := 0; i < 20; i++ { // map order differs between runs
		if r, ok := byName(buildFiles(t, nil, proxy, app))["caddy_0"]; !ok || len(r.Protection) != 0 {
			t.Fatalf("labels: a path matcher with remote_ip protects only that path: %+v", r)
		}
	}
	src := "a.example.org {\n\t@admin {\n\t\tnot remote_ip 10.0.0.0/8\n\t\tpath /admin/*\n\t}\n\tabort @admin\n\treverse_proxy app:80\n}\n"
	if sites := parseCaddyfile(src, "Caddyfile"); len(sites) != 1 || sites[0].ipFilter {
		t.Errorf("Caddyfile: %+v", sites)
	}
}
