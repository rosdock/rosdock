package routes

import (
	"fmt"
	"strings"
	"testing"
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
	if got := withoutBasic(serverProt); len(got) != 0 {
		t.Errorf("the location with auth_basic off keeps %+v", got)
	}
}
