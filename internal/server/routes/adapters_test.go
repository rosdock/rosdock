package routes

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

func published(c protocol.Container, ports ...int) protocol.Container {
	for _, p := range ports {
		c.Ports = append(c.Ports, protocol.Port{Port: p, Proto: "tcp", HostIP: "0.0.0.0", HostPort: p})
	}
	return c
}

func buildFiles(t *testing.T, files repoFiles, cs ...protocol.Container) *Host {
	t.Helper()
	return Build(Input{Agent: "nas", Objects: &protocol.StateObjects{Containers: cs}, Config: rosdockyml.Empty(), Files: files})
}

func byName(h *Host) map[string]Route {
	out := map[string]Route{}
	for _, r := range h.Routes {
		out[r.Name] = r
	}
	return out
}

// The DNS check asks for the host names of the routes of every proxy, also without dnsweaver
// (D-185): each name once per container, with the kind of the proxy, without IP addresses and
// without containers that are stopped.
func TestDNSNamesOfAllProxies(t *testing.T) {
	proxy := published(ctr("caddy", "lucaslorentz/caddy-docker-proxy:2.9"), 80, 443)
	app := ctr("app", "x", "caddy_0=app.example.org, www.example.org", "caddy_0.reverse_proxy={{upstreams 8080}}",
		"caddy_1=app.example.org:8443", "caddy_1.reverse_proxy={{upstreams 8081}}")
	ip := ctr("ip", "x", "caddy_0=192.168.1.5", "caddy_0.reverse_proxy={{upstreams 80}}",
		"caddy_1=10.0.0.1.", "caddy_1.reverse_proxy={{upstreams 80}}",
		"caddy_2="+strings.Repeat("a", 250)+".example.org", "caddy_2.reverse_proxy={{upstreams 80}}")
	stopped := ctr("old", "x", "caddy=old.example.org", "caddy.reverse_proxy={{upstreams 80}}")
	stopped.State = "exited"
	cs := []protocol.Container{proxy, app, ip, stopped}
	h := buildFiles(t, nil, cs...)
	if h.DNS != nil {
		t.Fatalf("no dnsweaver: %+v", h.DNS)
	}
	// IP addresses, also with a dot at the end, and names too long for DNS are left out.
	got := h.DNSNames(&protocol.StateObjects{Containers: cs})
	want := []DNSRecord{{Container: "app", Name: "app.example.org", Source: KindCaddy}, {Container: "app", Name: "www.example.org", Source: KindCaddy}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("names: %+v", got)
	}
}

func TestCaddyLabels(t *testing.T) {
	proxy := published(ctr("caddy", "lucaslorentz/caddy-docker-proxy:2.9", "caddy.email=admin@example.org"), 80, 443)
	app := ctr("app", "x", "caddy=app.example.org, www.example.org", "caddy.reverse_proxy={{upstreams 8080}}",
		"caddy.forward_auth=authelia:9091", "caddy.forward_auth.uri=/api/authz/forward-auth", "caddy.forward_auth.copy_headers=Remote-User")
	two := ctr("two", "x", "caddy_0=a.example.org", "caddy_0.reverse_proxy={{upstreams 80}}", "caddy_0.basic_auth.admin=***",
		"caddy_1=b.example.org:8443", "caddy_1.reverse_proxy={{upstreams 80}}",
		"caddy_1.@outside.not.remote_ip=private_ranges", "caddy_1.abort=@outside")
	odd := ctr("odd", "x", "caddy=odd.example.org", "caddy.reverse_proxy={{upstreams}}", "caddy.authorize=with mypolicy",
		"caddy.handle_path=/admin/*", "caddy.handle_path.0_forward_auth=authelia:9091")
	redir := ctr("redir", "x", "caddy=old.example.org", "caddy.redir=https://new.example.org{uri}")
	h := buildFiles(t, nil, proxy, app, two, odd, redir, ctr("authelia", "authelia/authelia:4"))
	var r Route
	for _, x := range h.Routes {
		if x.Target.Container == "app" {
			r = x
		}
	}
	if r.Target != (Target{Container: "app", Port: 8080, State: "running"}) || r.State != StateProtected ||
		r.Protection[0].Provider != ProviderAuthelia || !reflect.DeepEqual(r.Hosts, []string{"app.example.org", "www.example.org"}) || r.Exposure != "internet" {
		t.Errorf("app: %+v", r)
	}
	if len(h.Routes) != 5 {
		t.Fatalf("routes: %+v", h.Routes)
	}
	var a, b, o, rd Route
	for _, r := range h.Routes {
		switch r.Target.Container {
		case "two":
			if r.Name == "caddy_0" {
				a = r
			} else {
				b = r
			}
		case "odd":
			o = r
		}
		if r.Name == "caddy" && len(r.Hosts) == 1 && r.Hosts[0] == "old.example.org" {
			rd = r
		}
	}
	if a.State != StateProtected || a.Protection[0].Kind != ProtBasic {
		t.Errorf("basic: %+v", a)
	}
	if b.State != StateProtected || b.Protection[0].Kind != ProtIPAllowlist || !reflect.DeepEqual(b.Listeners, []string{"8443"}) || b.Exposure != "local" {
		t.Errorf("remote_ip on an unpublished port: %+v", b)
	}
	if o.State != StateCustom || len(o.Protection) != 2 {
		t.Errorf("unknown directive and auth only on a path: %+v", o)
	}
	if rd.State != StateRedirect {
		t.Errorf("redirect: %+v", rd)
	}
}

func TestCaddyfile(t *testing.T) {
	proxy := published(ctr("caddy", "caddy:2", "com.docker.compose.project.working_dir=/opt/docker/caddy"), 80, 443)
	proxy.Mounts = []protocol.Mount{bind("/opt/docker/caddy/Caddyfile", "/etc/caddy/Caddyfile")}
	src := `# global options
{
	email admin@example.org
}

(sso) {
	forward_auth authelia:9091 {
		uri /api/authz/forward-auth
		copy_headers Remote-User
	}
}

app.example.org {
	import sso
	reverse_proxy app:8080
}

"files.example.org" {
	basic_auth {
		admin $2a$14$abc
	}
	reverse_proxy files:80 # the file share
}

open.example.org, www.open.example.org {
	encode gzip
	reverse_proxy {
		to http://web:80
	}
}

part.example.org {
	handle /admin/* {
		forward_auth authelia:9091 {
			uri /api/authz/forward-auth
		}
	}
	reverse_proxy web:80
}

lan.example.org {
	@outside not remote_ip private_ranges
	abort @outside
	reverse_proxy web:80
}

ext.example.org {
	import /etc/caddy/extra/*.caddy
	reverse_proxy web:80
}

:8080 {
	respond "ok"
}
`
	h := buildFiles(t, repoFiles{"nas/caddy/Caddyfile": src}, proxy, ctr("app", "x"), ctr("files", "x"), ctr("web", "x"), ctr("authelia", "authelia/authelia:4"))
	got := map[string]Route{}
	for _, r := range h.Routes {
		if len(r.Hosts) > 0 {
			got[r.Hosts[0]] = r
		} else {
			got[""] = r
		}
	}
	for host, want := range map[string]string{
		"app.example.org": StateProtected, "files.example.org": StateProtected, "open.example.org": StateOpen,
		"part.example.org": StateCustom, "lan.example.org": StateProtected, "ext.example.org": StateCustom, "": StateCatchAll,
	} {
		if r, ok := got[host]; !ok || r.State != want || r.Source != SourceFile || r.File != "nas/caddy/Caddyfile" {
			t.Errorf("%s: %+v, want %s", host, r, want)
		}
	}
	if r := got["app.example.org"]; r.Target.Container != "app" || r.Target.Port != 8080 || r.Protection[0].Provider != ProviderAuthelia {
		t.Errorf("app: %+v", r)
	}
	if r := got["open.example.org"]; r.Target.Container != "web" || len(r.Hosts) != 2 {
		t.Errorf("open: %+v", r)
	}
	if r := got[""]; !reflect.DeepEqual(r.Listeners, []string{"8080"}) {
		t.Errorf("port only: %+v", r)
	}
}

func TestNginxProxyAndSWAG(t *testing.T) {
	np := published(ctr("nginx-proxy", "nginxproxy/nginx-proxy:1.7", "com.docker.compose.project.working_dir=/opt/docker/proxy"), 80, 443)
	np.Mounts = []protocol.Mount{bind("/opt/docker/proxy/htpasswd", "/etc/nginx/htpasswd"), bind("/opt/docker/proxy/vhost.d", "/etc/nginx/vhost.d")}
	app := ctr("app", "x")
	app.Env = []string{"VIRTUAL_HOST=app.example.org,www.app.example.org", "VIRTUAL_PORT=3000", "DB_PASSWORD=***"}
	priv := ctr("priv", "x")
	priv.Env = []string{"VIRTUAL_HOST=priv.example.org", "NETWORK_ACCESS=***"}
	custom := ctr("custom", "x")
	custom.Env = []string{"VIRTUAL_HOST=custom.example.org"}
	repo := repoFiles{"nas/proxy/htpasswd/app.example.org": "admin:$apr1$x\n", "nas/proxy/vhost.d/custom.example.org": "allow 10.0.0.0/8;\n"}
	h := buildFiles(t, repo, np, app, priv, custom)
	rs := byName(h)
	if r := rs["app"]; r.State != StateProtected || r.Target.Port != 3000 || len(r.Hosts) != 2 {
		t.Errorf("htpasswd: %+v", r)
	}
	if rs["priv"].State != StateCustom || rs["custom"].State != StateCustom {
		t.Errorf("NETWORK_ACCESS and vhost.d: %+v %+v", rs["priv"], rs["custom"])
	}

	swag := published(ctr("swag", "lscr.io/linuxserver/swag:latest", "com.docker.compose.project.working_dir=/opt/docker/swag"), 443)
	swag.Mounts = []protocol.Mount{bind("/opt/docker/swag/config", "/config")}
	labelled := ctr("sonarr", "lscr.io/linuxserver/sonarr", "swag=enable", "swag_auth=authelia", "swag_auth_bypass=/api,/feed", "swag_port=8989")
	plain := ctr("radarr", "lscr.io/linuxserver/radarr", "swag=enable", "swag_url=movies.example.org")
	conf := `## Version 2024/07/16
server {
    listen 443 ssl;
    listen [::]:443 ssl;
    server_name jelly.*;
    include /config/nginx/ssl.conf;
    client_max_body_size 0;
    include /config/nginx/authelia-server.conf;

    location / {
        include /config/nginx/authelia-location.conf;
        #include /config/nginx/authentik-location.conf;
        include /config/nginx/proxy.conf;
        set $upstream_app jellyfin;
        set $upstream_port 8096;
        set $upstream_proto http;
        proxy_pass $upstream_proto://$upstream_app:$upstream_port;
    }

    location ~ (/jellyfin)?/socket {
        include /config/nginx/proxy.conf;
        set $upstream_app jellyfin;
        set $upstream_port 8096;
        set $upstream_proto http;
        proxy_pass $upstream_proto://$upstream_app:$upstream_port;
    }
}
`
	repo = repoFiles{"nas/swag/config/nginx/proxy-confs/jellyfin.subdomain.conf": conf, "nas/swag/config/nginx/proxy-confs/plex.subdomain.conf.sample": conf}
	h = buildFiles(t, repo, swag, labelled, plain, ctr("jellyfin", "jellyfin/jellyfin"))
	rs = byName(h)
	if r := rs["sonarr"]; r.State != StateProtected || r.Target.Port != 8989 || r.Hosts[0] != "sonarr.*" {
		t.Errorf("swag label: %+v", r)
	}
	if r := rs["sonarr-bypass"]; r.State != StateOpen || !reflect.DeepEqual(r.Paths, []string{"/api", "/feed"}) {
		t.Errorf("bypass: %+v", r)
	}
	if r := rs["radarr"]; r.State != StateOpen || r.Hosts[0] != "movies.example.org" {
		t.Errorf("no auth: %+v", r)
	}
	if r := rs["jellyfin.subdomain.conf"]; r.State != StateProtected || r.Protection[0].Provider != ProviderAuthelia || r.Target.Container != "jellyfin" || r.Target.Port != 8096 {
		t.Errorf("conf: %+v", r)
	}
	if r := rs["jellyfin.subdomain.conf ~ (/jellyfin)?/socket"]; r.State != StateOpen || !r.AppLoginKnown {
		t.Errorf("location without auth: %+v", r)
	}
	if len(h.Routes) != 5 {
		t.Errorf("the sample file was read: %+v", h.Routes)
	}
}

func TestCloudflared(t *testing.T) {
	cf := ctr("cloudflared", "cloudflare/cloudflared:2026.1.0", "com.docker.compose.project.working_dir=/opt/docker/tunnel")
	cf.Cmd = []string{"tunnel", "--config", "/etc/cloudflared/config.yml", "run"}
	cf.Mounts = []protocol.Mount{bind("/opt/docker/tunnel/config.yml", "/etc/cloudflared/config.yml")}
	tr := ctr("traefik", "traefik:v3.6") // publishes nothing; the tunnel leads to port 80
	tr.Cmd = []string{"--entrypoints.web.address=:80", "--entrypoints.admin.address=:9000"}
	app := ctr("app", "x", "traefik.http.routers.app.rule=Host(`a.example.org`)", "traefik.http.routers.app.entrypoints=web",
		"traefik.http.routers.adm.rule=Host(`adm.example.org`)", "traefik.http.routers.adm.entrypoints=admin")
	conf := `tunnel: 6ff42ae2-765d-4adf-8112-31c55c1551ef
credentials-file: /etc/cloudflared/creds.json
ingress:
  - hostname: grafana.example.org
    service: http://grafana:3000
    originRequest:
      access:
        required: true
        teamName: home
  - hostname: wiki.example.org
    service: http://wiki:8080
  - hostname: "*.example.org"
    service: http://traefik:80
  - service: http_status:404
`
	h := buildFiles(t, repoFiles{"nas/tunnel/config.yml": conf}, cf, tr, app, ctr("grafana", "grafana/grafana:12"), ctr("wiki", "x"))
	rs := byName(h)
	if r := rs["1"]; r.State != StateProtected || r.Exposure != "internet" || r.Target.Container != "grafana" {
		t.Errorf("access: %+v", r)
	}
	if r := rs["2"]; r.State != StateCustom || r.Exposure != "internet" {
		t.Errorf("without access: %+v", r)
	}
	if _, ok := rs["3"]; ok {
		t.Error("the rule to Traefik should carry on in Traefik's routes")
	}
	if rs["4"].State != StateCatchAll {
		t.Errorf("catch-all: %+v", rs["4"])
	}
	if r := rs["app"]; r.Exposure != "internet" {
		t.Errorf("Traefik behind the tunnel: %+v", r)
	}
	if r := rs["adm"]; r.Exposure != "local" {
		t.Errorf("a port the tunnel does not reach: %+v", r)
	}
	remote := ctr("cloudflared", "cloudflare/cloudflared:2026.1.0")
	remote.Cmd = []string{"tunnel", "run"}
	remote.Env = []string{"TUNNEL_TOKEN=***"}
	if h := buildFiles(t, nil, remote); h.Proxies[0].NotEvaluated != "proxy.tunnel_remote" || h.Proxies[0].Exposure != "internet" {
		t.Errorf("remote tunnel: %+v", h.Proxies)
	}
}

func TestCaddyImportBomb(t *testing.T) {
	var b strings.Builder
	b.WriteString("(a) {\n")
	for range 200 {
		b.WriteString("\timport a\n")
	}
	b.WriteString("}\nx.example.org {\n\timport a\n\treverse_proxy web:80\n}\n")
	start := time.Now()
	sites := parseCaddyfile(b.String(), "f")
	if time.Since(start) > 2*time.Second || len(sites) != 1 || len(sites[0].unknown) == 0 {
		t.Errorf("%v %+v", time.Since(start), sites)
	}
}
