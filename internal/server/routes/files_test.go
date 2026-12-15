package routes

import (
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// repoFiles is a repository in memory.
type repoFiles map[string]string

func (r repoFiles) Below(p string) map[string][]byte {
	out := map[string][]byte{}
	for k, v := range r {
		if k == p || strings.HasPrefix(k, p+"/") {
			out[k] = []byte(v)
		}
	}
	return out
}

func bind(src, dst string) protocol.Mount {
	return protocol.Mount{Type: "bind", Source: src, Destination: dst}
}

func TestTraefikFiles(t *testing.T) {
	proxy := traefikProxy()
	proxy.Cmd = nil // everything from the static file
	proxy.Labels["com.docker.compose.project.working_dir"] = "/opt/docker/traefik"
	proxy.Mounts = []protocol.Mount{
		bind("/opt/docker/traefik/traefik.yml", "/etc/traefik/traefik.yml"),
		bind("/opt/docker/traefik/dynamic", "/etc/traefik/dynamic"),
		{Type: "volume", Name: "certs", Destination: "/certs"},
	}
	repo := repoFiles{
		"nas/traefik/traefik.yml": "entryPoints:\n  web: {address: ':80'}\n  websecure:\n    address: ':443'\n  wg: {address: ':8443'}\n" +
			"providers:\n  docker: {exposedByDefault: false}\n  file: {directory: /etc/traefik/dynamic}\n",
		"nas/traefik/dynamic/routes.yml": `http:
  routers:
    nas-ui:
      rule: Host(` + "`nas.x`" + `)
      entryPoints: [websecure]
      service: nas
      middlewares: [sso]
    certs:
      rule: Host(` + "`c.x`" + `)
      tls: {options: mtls}
      service: whoami-file
  middlewares:
    sso:
      forwardAuth: {address: 'http://authelia:9091/api/authz/forward-auth'}
  services:
    nas:
      loadBalancer:
        servers: [{url: 'http://192.168.1.5:5000'}]
    whoami-file:
      loadBalancer:
        servers: [{url: 'http://whoami:80'}]
tls:
  options:
    mtls:
      clientAuth: {clientAuthType: RequireAndVerifyClientCert}
`,
		"nas/traefik/dynamic/old.toml":       "[http.routers]\n",
		"nas/traefik/dynamic/tmpl.yml":       "http:\n  routers:\n{{ range $i := until 3 }}\n    r{{ $i }}: {}\n{{ end }}\n",
		"nas/traefik/dynamic/certs/site.pem": "-----BEGIN CERTIFICATE-----\n",
	}
	app := ctr("app", "x", "traefik.enable=true", "traefik.http.routers.app.rule=Host(`a.x`)", "traefik.http.routers.app.middlewares=sso@file")
	skipped := ctr("skipped", "x", "traefik.http.routers.skipped.rule=Host(`s.x`)") // exposedByDefault: false in the file
	cs := []protocol.Container{proxy, app, skipped, ctr("authelia", "authelia/authelia:4.39"), ctr("whoami", "traefik/whoami")}
	h := Build(Input{Agent: "nas", Objects: &protocol.StateObjects{Containers: cs}, Config: rosdockyml.Empty(), Files: repo})

	if len(h.Proxies[0].Listeners) != 3 || h.Proxies[0].Listeners[1].Port != 443 {
		t.Errorf("listeners from the static file: %+v", h.Proxies[0].Listeners)
	}
	if r := route(t, h, "nas-ui"); r.Source != SourceFile || r.File != "nas/traefik/dynamic/routes.yml" || r.State != StateProtected ||
		r.Protection[0].Provider != ProviderAuthelia || r.Target.Address != "http://192.168.1.5:5000" || r.Exposure != "internet" {
		t.Errorf("nas-ui: %+v", r)
	}
	if r := route(t, h, "certs"); r.State != StateProtected || r.Protection[0].Kind != ProtMTLS || r.Target.Container != "whoami" || r.Target.Port != 80 {
		t.Errorf("mtls: %+v", r)
	}
	if r := route(t, h, "app"); r.State != StateProtected || r.Protection[0].Provider != ProviderAuthelia {
		t.Errorf("label router with a middleware from a file: %+v", r)
	}
	for _, r := range h.Routes {
		if r.Name == "skipped" {
			t.Error("exposedByDefault from the static file was not used")
		}
	}
	notes := map[string]string{}
	for _, f := range h.Proxies[0].Files {
		notes[f.Path] = f.Note
	}
	want := map[string]string{"nas/traefik/traefik.yml": "", "nas/traefik/dynamic/routes.yml": "", "nas/traefik/dynamic/old.toml": NoteUnsupported, "nas/traefik/dynamic/tmpl.yml": NoteInvalid}
	for p, n := range want {
		if got, ok := notes[p]; !ok || got != n {
			t.Errorf("file %s: %q (%v), want %q; all %+v", p, got, ok, n, h.Proxies[0].Files)
		}
	}
	if _, ok := notes["nas/traefik/dynamic/certs/site.pem"]; ok {
		t.Error("a certificate was listed as configuration")
	}
}

func TestRepoPath(t *testing.T) {
	c := ctr("traefik", "traefik:v3", "com.docker.compose.project.working_dir=/opt/docker/traefik")
	c.Mounts = []protocol.Mount{
		bind("/opt/docker/traefik", "/etc/traefik"),
		bind("/opt/docker/traefik/dynamic", "/etc/traefik/dynamic"),
		bind("/opt/docker/shared/certs", "/certs"),
		bind("/srv/traefik", "/srv"),
		bind("/opt/docker/_secrets", "/secrets"),
		bind("/opt/docker/app/.env", "/app.env"),
		bind("/opt/docker/../etc", "/up"),
	}
	h := &host{in: Input{Agent: "nas"}}
	for p, want := range map[string][2]string{
		"/etc/traefik/traefik.yml":       {"nas/traefik/traefik.yml", ""},
		"/etc/traefik/dynamic/a.yml":     {"nas/traefik/dynamic/a.yml", ""}, // the longer mount wins
		"/etc/traefik/dynamic/../x.yml":  {"nas/traefik/x.yml", ""},
		"/certs/site.pem":                {"nas/shared/certs/site.pem", ""}, // another stack of the same host
		"/srv/x.yml":                     {"", NoteOutside},
		"/secrets/a.yml":                 {"", NoteOutside},
		"/app.env":                       {"", NoteOutside},
		"/up/passwd":                     {"", NoteOutside},
		"/etc/caddy/Caddyfile":           {"", NoteMissing},
		"/etc/traefik/../traefik/a.yaml": {"nas/traefik/a.yaml", ""},
	} {
		got, note := h.repoPath(&c, p)
		if got != want[0] || note != want[1] {
			t.Errorf("%s: %q %q, want %q %q", p, got, note, want[0], want[1])
		}
	}
	plain := ctr("traefik", "traefik:v3") // docker run: no working_dir
	plain.Mounts = []protocol.Mount{bind("/opt/docker/traefik", "/etc/traefik")}
	if got, note := h.repoPath(&plain, "/etc/traefik/traefik.yml"); got != "" || note != NoteOutside {
		t.Errorf("without Compose: %q %q", got, note)
	}
}
