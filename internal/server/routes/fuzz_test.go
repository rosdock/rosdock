package routes

import (
	"slices"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// FuzzTraefikArgs feeds the command line of a Traefik container and the entry points of a
// router with anything (D-190): no panic, and an entry point named missing is always one the
// router names.
func FuzzTraefikArgs(f *testing.F) {
	f.Add("--entryPoints.webSecure.address=:443 --entrypoints.web.address :80", "websecure,web")
	f.Add("--entryPoints.address=:80 --ENTRYPOINTS.a.ADDRESS=:1 --configFile=/x.toml", "a,A,")
	f.Add("--entrypoints..address --entrypoints.İ.address=:2 --", "İ,i̇")
	f.Fuzz(func(t *testing.T, cmd, entrypoints string) {
		proxy := ctr("traefik", "traefik:v3")
		proxy.Cmd = strings.Fields(cmd)
		app := ctr("app", "x", "traefik.http.routers.a.rule=Host(`a.x`)", "traefik.http.routers.a.entrypoints="+entrypoints)
		cfg, err := rosdockyml.FromFiles(map[string]string{"nas/_rosdock.yml": "proxies:\n  traefik:\n    entrypoints: {WEB: lan}\n"})
		if err != nil {
			t.Fatal(err)
		}
		h := Build(Input{Agent: "nas", Objects: &protocol.StateObjects{Containers: []protocol.Container{proxy, app}}, Config: cfg})
		for _, r := range h.Routes {
			for _, m := range r.MissingEntrypoints {
				if !slices.Contains(r.Listeners, m) {
					t.Fatalf("missing %q is not among the entry points %q of the router", m, r.Listeners)
				}
			}
		}
	})
}

// FuzzParsers feeds the readers of proxy files and Traefik rules with anything: files come
// from the repository and labels from the agent, so none of them may panic or loop.
func FuzzParsers(f *testing.F) {
	f.Add("app.example.org {\n\timport sso\n\treverse_proxy app:80\n}\n(sso) {\n forward_auth a:1 {\n uri /x\n }\n}\n",
		"Host(`a`) && PathPrefix(`/api/health/`) || Path(`/x`)")
	f.Add("server { server_name a.*; location / { include /config/nginx/authelia-location.conf; set $upstream_app a; } }",
		"HostRegexp(`.+`)")
	f.Add("http:\n  routers:\n    a: {rule: 'Host(`x`)', middlewares: [b], tls: {options: m}}\ntls:\n  options:\n    m: {clientAuth: {clientAuthType: RequireAndVerifyClientCert}}\n",
		"ClientIP(`10.0.0.0/8`)")
	f.Add("ingress:\n  - hostname: a\n    service: http://traefik:80\n  - service: http_status:404\n", "Path(")
	f.Fuzz(func(t *testing.T, file, rule string) {
		parseCaddyfile(file, "f")
		nginxParse(file)
		parseStatic([]byte(file))
		parseDynamic([]byte(file), "f", &traefikConf{middlewares: map[string]*middleware{}, services: map[string]*service{}, tlsOptions: map[string]bool{}})
		RuleHosts(rule)
		RulePaths(rule)
		IsCatchAll(rule)
		IsHealthRule(rule, "/api/health,/x")
		proxy := ctr("traefik", "traefik:v3", "com.docker.compose.project.working_dir=/opt/docker/p")
		proxy.Cmd = []string{"--providers.file.directory=/d", "--entrypoints.web.address=" + rule}
		proxy.Mounts = []protocol.Mount{bind("/opt/docker/p", "/d"), bind("/opt/docker/p/Caddyfile", "/etc/caddy/Caddyfile"),
			bind("/opt/docker/p/config.yml", "/etc/cloudflared/config.yml"), bind("/opt/docker/p", "/config/nginx/proxy-confs")}
		app := ctr("app", "x", "traefik.http.routers.a.rule="+rule, "caddy="+rule, "caddy.reverse_proxy="+file, "swag=enable", "swag_auth_bypass="+rule)
		files := repoFiles{"nas/p/a.yml": file, "nas/p/Caddyfile": file, "nas/p/config.yml": file, "nas/p/x.conf": file}
		for _, img := range []string{"traefik:v3", "caddy:2", "cloudflare/cloudflared", "lscr.io/linuxserver/swag", "nginxproxy/nginx-proxy"} {
			proxy.Image = img
			Build(Input{Agent: "nas", Objects: &protocol.StateObjects{Containers: []protocol.Container{proxy, app}}, Config: rosdockyml.Empty(), Files: files})
		}
	})
}
