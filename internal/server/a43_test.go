package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// 6.15, D-116, D-123: the routes of a host and their counts in the host list; the files of a
// proxy come from the commit of the settings, through git, without "_" folders.
func TestRoutesAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS)
	id, _ := login(t, p.handler)
	cookie := auth.CookieName + "=" + id

	w := call(p.handler, http.MethodGet, "/api/hosts/"+ownHost+"/routes", "", "Cookie", cookie)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), dockertest.Canary) ||
		!strings.Contains(w.Body.String(), `"proxies":[]`) || !strings.Contains(w.Body.String(), `"routes":[]`) {
		t.Fatalf("routes: %d %s", w.Code, w.Body)
	}
	rp := getAs[api.RoutesPage](t, p.handler, cookie, "/api/hosts/"+ownHost+"/routes?container=rosdock-sample-web-1")
	if rp.Agent != ownHost || rp.Internet != (rosdockyml.Internet{Inbound: rosdockyml.InboundPublic, Outbound: rosdockyml.OutboundDirect}) {
		t.Fatalf("routes of a container: %+v", rp)
	}
	if w := call(p.handler, http.MethodGet, "/api/hosts/missing.example.org/routes", "", "Cookie", cookie); w.Code != http.StatusNotFound {
		t.Fatalf("unknown host: %d", w.Code)
	}
	list := getAs[api.Page[api.HostRow]](t, p.handler, cookie, "/api/hosts")
	if len(list.Items) != 1 || list.Items[0].Counts.OpenRoutes != 0 || list.Items[0].Counts.Sleeping != 0 {
		t.Fatalf("host list: %+v", list)
	}

	const router = "http:\n  routers:\n    %s:\n      rule: Host(`f.x`)\n      service: s\n  services:\n    s:\n      loadBalancer:\n        servers: [{url: 'http://whoami:80'}]\n"
	commitFiles(t, p, map[string]string{
		ownHost + "/traefik/dynamic/routes.yml":   strings.Replace(router, "%s", "from-file", 1),
		ownHost + "/traefik/dynamic/_old/old.yml": strings.Replace(router, "%s", "hidden", 1),
		ownHost + "/traefik/dynamic/.env":         "X=" + dockertest.Canary + "\n",
	})
	proxy := protocol.Container{Name: "traefik", Image: "traefik:v3.6", State: "running",
		Cmd:    []string{"--providers.file.directory=/etc/traefik/dynamic", "--entrypoints.websecure.address=:443"},
		Labels: map[string]string{"com.docker.compose.project.working_dir": "/opt/docker/traefik"},
		Ports:  []protocol.Port{{Port: 443, Proto: "tcp", HostIP: "0.0.0.0", HostPort: 443}},
		Mounts: []protocol.Mount{{Type: "bind", Source: "/opt/docker/traefik/dynamic", Destination: "/etc/traefik/dynamic"}}}
	whoami := protocol.Container{Name: "whoami", Image: "traefik/whoami", State: "exited", Labels: map[string]string{"sablier.enable": "true"}}
	h := p.routeCache.Get(ownHost, &protocol.StateObjects{Containers: []protocol.Container{proxy, whoami}}, p.agents.Config())
	if len(h.Routes) != 1 || h.Routes[0].Name != "from-file" || h.Routes[0].File != ownHost+"/traefik/dynamic/routes.yml" ||
		h.Routes[0].Target.Container != "whoami" || !h.Routes[0].Sleeping || h.Counts.Open != 1 {
		t.Fatalf("routes from the repository: %+v", h)
	}
}
