package netplan

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
)

// login is a way in behind the login middleware, through the entry point and the certificate
// resolver of the proxy, into a Traefik that is in the networks proxy and shop_front.
func login() *Route {
	return &Route{Router: "cloud", Address: "cloud.example.org", Port: 8080, Entrypoints: []string{"websecure"}, TLS: true,
		CertResolver: "le", Middleware: "secure@docker", Networks: []string{"proxy", "shop_front"}}
}

func codes(list []Note) []string {
	var out []string
	for _, n := range list {
		out = append(out, n.Code)
	}
	return out
}

// D-189: the labels of the router and its service go to the service, after those it has, and
// the comments stay.
func TestApplyRoute(t *testing.T) {
	in := "services:\n  app:\n    image: nginx:1.29   # the image and its version\n    labels:\n      com.example.team: web\n    networks: [proxy]\nnetworks:\n  proxy:\n    external: true\n"
	res, err := Apply([]byte(in), Choice{Stack: "cloud", Service: "app", Proxy: login()}, &Host{Networks: map[string][]netip.Prefix{"proxy": nil}})
	if err != nil {
		t.Fatal(err)
	}
	want := `    labels:
      com.example.team: web
      traefik.enable: 'true'
      traefik.http.routers.cloud.rule: Host(` + "`cloud.example.org`" + `)
      traefik.http.routers.cloud.entrypoints: websecure
      traefik.http.routers.cloud.tls: 'true'
      traefik.http.routers.cloud.tls.certresolver: le
      traefik.http.routers.cloud.middlewares: secure@docker
      traefik.http.routers.cloud.service: cloud
      traefik.http.services.cloud.loadbalancer.server.port: '8080'
`
	if !strings.Contains(res.Content, want) || !strings.Contains(res.Content, "# the image and its version") {
		t.Fatalf("content:\n%s", res.Content)
	}
	if got := codes(res.Changes); !slices.Equal(got, []string{NoteRoute, NoteLogin}) {
		t.Fatalf("changes %v", got)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("warnings %v", res.Warnings)
	}
}

// A list of labels gets key=value; a public route has rosdock.auth and its reason, and neither
// middlewares nor TLS when the proxy's routes have none.
func TestApplyRoutePublic(t *testing.T) {
	in := "services:\n  app:\n    image: nginx:1.29\n    labels:\n      - com.example.team=web\n"
	r := &Route{Router: "cloud", Address: "cloud.example.org", Port: 80, Public: true, Reason: "a page for everyone"}
	res, err := Apply([]byte(in), Choice{Stack: "cloud", Service: "app", Proxy: r}, &Host{})
	if err != nil {
		t.Fatal(err)
	}
	want := "      - com.example.team=web\n      - traefik.enable=true\n      - traefik.http.routers.cloud.rule=Host(`cloud.example.org`)\n" +
		"      - traefik.http.routers.cloud.service=cloud\n      - traefik.http.services.cloud.loadbalancer.server.port=80\n" +
		"      - rosdock.auth=public\n      - rosdock.auth.reason=a page for everyone\n"
	if !strings.Contains(res.Content, want) {
		t.Fatalf("content:\n%s", res.Content)
	}
	if got := codes(res.Changes); !slices.Equal(got, []string{NoteRoute, NotePublic}) {
		t.Fatalf("changes %v", got)
	}
	// Traefik reaches the service only through the default network of the stack: a warning.
	if got := codes(res.Warnings); !slices.Equal(got, []string{NoteNoNetwork}) {
		t.Fatalf("warnings %v", got)
	}

	// A rosdock.auth of its own stays, with a warning; its reason is not written over.
	in = "services:\n  app:\n    image: nginx:1.29\n    labels:\n      rosdock.auth: app\n"
	res, err = Apply([]byte(in), Choice{Stack: "cloud", Service: "app", Proxy: r}, &Host{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Content, "public") || !slices.Contains(codes(res.Warnings), NoteAuthKept) {
		t.Fatalf("content:\n%s\nwarnings %v", res.Content, res.Warnings)
	}
}

// A service with routers of its own keeps them, and nothing is added; one shared through an
// anchor is left as it is, with one warning also when the networks are planned.
func TestApplyRouteLeft(t *testing.T) {
	in := "services:\n  app:\n    image: nginx:1.29\n    labels:\n      traefik.http.routers.old.rule: Host(`old.example.org`)\n"
	res, err := Apply([]byte(in), Choice{Stack: "cloud", Service: "app", Proxy: login()}, &Host{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "" || !slices.Equal(codes(res.Warnings), []string{NoteHasRoutes}) {
		t.Fatalf("content %q warnings %v", res.Content, res.Warnings)
	}

	in = "x-base: &base\n  image: nginx:1.29\nservices:\n  app:\n    <<: *base\n"
	res, err = Apply([]byte(in), Choice{Stack: "cloud", Service: "app", Purposes: []string{"proxy"}, Proxy: login()}, host())
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "" || !slices.Equal(codes(res.Warnings), []string{NoteAnchorService}) {
		t.Fatalf("content %q warnings %v", res.Content, res.Warnings)
	}
}

// Traefik reaches the service through a network they share, under its name or its key, and
// through the hub network that the plan gives the label traefik.docker.network.
func TestApplyRouteReaches(t *testing.T) {
	for _, c := range []struct {
		name, file string
		purposes   []string
		warn       bool
	}{
		{"default network", "services:\n  app:\n    image: nginx:1.29\n", nil, true},
		{"by name", "services:\n  app:\n    image: nginx:1.29\n    networks: [front]\nnetworks:\n  front:\n    name: proxy\n", nil, false},
		{"external by key", "services:\n  app:\n    image: nginx:1.29\n    networks:\n      proxy: {}\nnetworks:\n  proxy:\n    external: true\n", nil, false},
		{"of the stack", "services:\n  app:\n    image: nginx:1.29\n    networks: [proxy]\nnetworks:\n  proxy: {}\n", nil, true},
		{"hub of the plan", "services:\n  app:\n    image: nginx:1.29\n", []string{"proxy"}, false},
		{"network_mode", "services:\n  app:\n    image: nginx:1.29\n    network_mode: host\n", nil, false},
		{"of the project", "name: shop\nservices:\n  app:\n    image: nginx:1.29\n    networks: [front]\nnetworks:\n  front: {}\n", nil, false},
		{"of the stack, not the project", "services:\n  app:\n    image: nginx:1.29\n    networks: [front]\nnetworks:\n  front: {}\n", nil, true},
	} {
		res, err := Apply([]byte(c.file), Choice{Stack: "cloud", Service: "app", Purposes: c.purposes, Proxy: login()}, host())
		if err != nil {
			t.Fatal(c.name, err)
		}
		if got := slices.Contains(codes(res.Warnings), NoteNoNetwork); got != c.warn {
			t.Errorf("%s: warning %v, want %v\n%s", c.name, got, c.warn, res.Content)
		}
	}
}

// A copy that brings routers whose names the host uses gets a warning for each, once.
func TestApplyRouterTaken(t *testing.T) {
	in := "services:\n  app:\n    image: nginx:1.29\n    labels:\n      traefik.http.routers.Shop.rule: Host(`shop.example.org`)\n      traefik.http.routers.shop.entrypoints: web\n" +
		"  worker:\n    image: nginx:1.29\n    labels: [traefik.http.routers.free.rule=Host(`x.example.org`)]\n"
	res, err := Apply([]byte(in), Choice{Stack: "cloud"}, &Host{Routers: map[string]bool{"shop": true}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) != 1 || res.Warnings[0].Code != NoteRouterTaken || res.Warnings[0].Params["router"] != "shop" {
		t.Fatalf("warnings %v", res.Warnings)
	}
}

func TestRouterName(t *testing.T) {
	for _, c := range []struct {
		stack, service string
		taken          []string
		want           string
	}{
		{"cloud", "app", nil, "cloud"},
		{"cloud", "app", []string{"cloud"}, "cloud-app"},
		{"cloud", "Web.UI", []string{"cloud"}, "cloud-web-ui"},
		{"cloud", "app", []string{"cloud", "cloud-app", "cloud-app-2"}, "cloud-app-3"},
	} {
		taken := map[string]bool{}
		for _, n := range c.taken {
			taken[n] = true
		}
		if got := RouterName(c.stack, c.service, taken); got != c.want {
			t.Errorf("%v: %q, want %q", c, got, c.want)
		}
	}
	got := map[string]bool{}
	RouterNames(map[string]string{"traefik.http.routers.Shop.rule": "x", "traefik.tcp.routers.db.rule": "x", "traefik.http.routers.rule": "x"}, got)
	FileRouters([]byte("services:\n  a:\n    labels: [traefik.http.routers.blog.rule=x]\n"), got)
	if len(got) != 2 || !got["shop"] || !got["blog"] {
		t.Fatalf("router names %v", got)
	}
}

// A key labels without a value gets the labels, also the one for the hub network of Traefik.
func TestApplyRouteEmptyLabels(t *testing.T) {
	in := "services:\n  app:\n    image: nginx:1.29\n    labels:\n"
	res, err := Apply([]byte(in), Choice{Stack: "cloud", Service: "app", Purposes: []string{"proxy"}, Proxy: login()}, host())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, "      traefik.docker.network: cloud_proxy\n      traefik.enable: 'true'\n") || len(res.Warnings) != 0 {
		t.Fatalf("content:\n%s\nwarnings %v", res.Content, res.Warnings)
	}
}

