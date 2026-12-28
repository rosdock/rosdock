package netplan

import (
	"maps"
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
	// Without networks asked for, the file gets no networks: of its own.
	if !strings.Contains(res.Content, want) || strings.Contains(res.Content, "networks") {
		t.Fatalf("content:\n%s", res.Content)
	}
	if got := codes(res.Changes); !slices.Equal(got, []string{NoteRoute, NotePublic}) {
		t.Fatalf("changes %v", got)
	}
	// Traefik reaches the service only through the default network of the stack: a warning.
	if got := codes(res.Warnings); !slices.Equal(got, []string{NoteNoNetwork}) {
		t.Fatalf("warnings %v", got)
	}

	// A rosdock.auth or a reason of its own stays, with a warning, and neither is written.
	for _, own := range []string{"rosdock.auth: app", "rosdock.auth.reason: an old reason"} {
		in = "services:\n  app:\n    image: nginx:1.29\n    labels:\n      " + own + "\n"
		res, err = Apply([]byte(in), Choice{Stack: "cloud", Service: "app", Proxy: r}, &Host{})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(res.Content, "public") || strings.Contains(res.Content, "everyone") || !slices.Contains(codes(res.Warnings), NoteAuthKept) ||
			!slices.Equal(codes(res.Changes), []string{NoteRoute}) {
			t.Fatalf("%s:\n%s\nchanges %v warnings %v", own, res.Content, res.Changes, res.Warnings)
		}
	}

	// Behind the login a rosdock.auth of its own decides too: a warning.
	res, err = Apply([]byte("services:\n  app:\n    image: nginx:1.29\n    labels:\n      rosdock.auth: public\n"), Choice{Stack: "cloud", Service: "app", Proxy: login()}, &Host{})
	if err != nil || !slices.Contains(codes(res.Warnings), NoteAuthKept) || !strings.Contains(res.Content, "middlewares: secure@docker") {
		t.Fatalf("behind the login: %v %v\n%s", err, res.Warnings, res.Content)
	}

	// Compose fills in variables in labels: a $ of the reason is written as $$.
	r.Reason = "costs $HOME ${X"
	res, err = Apply([]byte("services:\n  app:\n    image: nginx:1.29\n"), Choice{Stack: "cloud", Service: "app", Proxy: r}, &Host{})
	if err != nil || !strings.Contains(res.Content, "rosdock.auth.reason: costs $$HOME $${X\n") {
		t.Fatalf("a $ in the reason: %v\n%s", err, res.Content)
	}

	// With the way in alone a service in the network of another gets no warning of it.
	res, err = Apply([]byte("services:\n  app:\n    image: nginx:1.29\n    network_mode: service:vpn\n"), Choice{Stack: "cloud", Service: "app", Proxy: r}, &Host{})
	if err != nil || len(res.Warnings) != 0 {
		t.Fatalf("network_mode: %v %v", err, res.Warnings)
	}
}

// The keys are compared as Traefik and rosdock read them, exactly; a traefik.enable of false
// stays, with a warning.
func TestApplyRouteOwnKeys(t *testing.T) {
	for _, c := range []struct {
		name, labels string
		warn         []string
	}{
		{"disabled", "traefik.enable: 'false'", []string{NoteDisabled}},
		{"disabled in a list", "[traefik.enable=no]", []string{NoteDisabled}},
		{"enabled", "traefik.enable: 'true'", nil},
		// Traefik reads traefik.enable only: rosdock writes it.
		{"another case", "Traefik.Enable: 'true'", nil},
	} {
		in := "services:\n  app:\n    image: nginx:1.29\n    networks: [proxy]\n    labels:\n      " + c.labels + "\n"
		if strings.HasPrefix(c.labels, "[") {
			in = "services:\n  app:\n    image: nginx:1.29\n    networks: [proxy]\n    labels: " + c.labels + "\n"
		}
		in += "networks:\n  proxy:\n    external: true\n"
		res, err := Apply([]byte(in), Choice{Stack: "cloud", Service: "app", Proxy: login()}, &Host{Networks: map[string][]netip.Prefix{"proxy": nil}})
		if err != nil {
			t.Fatal(c.name, err)
		}
		// traefik.enable once: the one of the file, else the one rosdock wrote.
		if strings.Count(res.Content, "traefik.enable") != 1 || !slices.Equal(codes(res.Warnings), c.warn) || !strings.Contains(res.Content, "traefik.http.routers.cloud.rule") {
			t.Errorf("%s: warnings %v\n%s", c.name, res.Warnings, res.Content)
		}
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
		{"network_mode none", "services:\n  app:\n    image: nginx:1.29\n    network_mode: none\n", nil, true},
		{"of the project", "name: shop\nservices:\n  app:\n    image: nginx:1.29\n    networks: [front]\nnetworks:\n  front: {}\n", nil, false},
		{"of the stack, not the project", "services:\n  app:\n    image: nginx:1.29\n    networks: [front]\nnetworks:\n  front: {}\n", nil, true},
		// networks: without a value is the default network only.
		{"networks without a value", "services:\n  app:\n    image: nginx:1.29\n    networks:\n", nil, true},
		// Traefik in the network of the host reaches every container.
		{"Traefik in the host network", "services:\n  app:\n    image: nginx:1.29\n", nil, false},
	} {
		r := login()
		if c.name == "Traefik in the host network" {
			r.Networks = []string{"host"}
		}
		res, err := Apply([]byte(c.file), Choice{Stack: "cloud", Service: "app", Purposes: c.purposes, Proxy: r}, host())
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
	if len(got) != 1 || !got["shop"] {
		t.Fatalf("router names %v", got)
	}
	// A new router names its service too: the services of the host and the files are taken,
	// and the name Traefik gives a container that names no router or service.
	got = map[string]bool{}
	TraefikNames("nextcloud", map[string]string{"traefik.http.routers.nc.rule": "x", "traefik.http.services.Cloud.loadbalancer.server.port": "80"}, got)
	TraefikNames("web", map[string]string{"traefik.enable": "true"}, got)
	TraefikNames("shop-app-1", map[string]string{"com.docker.compose.service": "app", "com.docker.compose.project": "shop"}, got)
	FileNames([]byte("services:\n  a:\n    labels: [traefik.http.routers.blog.rule=x, traefik.http.services.blog-svc.loadbalancer.server.port=80]\n"), got)
	want := []string{"app-shop", "blog", "blog-svc", "cloud", "nc", "nextcloud", "web"}
	if names := slices.Sorted(maps.Keys(got)); !slices.Equal(names, want) {
		t.Fatalf("names %v, want %v", names, want)
	}
	if got := RouterName("cloud", "app", map[string]bool{"cloud": true}); got != "cloud-app" {
		t.Fatalf("a service of the host named like the stack: %q", got)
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
	// It is filled where it is, with its comment, for the way in alone and for the hub label.
	for _, purposes := range [][]string{nil, {"proxy"}} {
		in = "services:\n  app:\n    labels: # filled in later\n    image: nginx:1.29\n    networks: [proxy]\nnetworks:\n  proxy:\n    external: true\n"
		res, err = Apply([]byte(in), Choice{Stack: "cloud", Service: "app", Purposes: purposes, Proxy: login()}, host())
		if err != nil {
			t.Fatal(err)
		}
		labels, image := strings.Index(res.Content, "    labels:"), strings.Index(res.Content, "    image:")
		if labels < 0 || labels > image || !strings.Contains(res.Content, "# filled in later") {
			t.Fatalf("%v:\n%s", purposes, res.Content)
		}
	}
}

// An address that Let's Encrypt gives no certificate is a warning when the route asks for one:
// it rejects _, - at the edge of a label, ab-- but for punycode, more than 10 labels, an ending
// not in the public suffix list or an ending itself, and private IP addresses; Traefik shows its
// own certificate for an IP address anyway (tested with Traefik 3.8 and Pebble).
func TestApplyRouteNoCertificate(t *testing.T) {
	in := "services:\n  app:\n    image: nginx:1.29\n    networks: [proxy]\nnetworks:\n  proxy:\n    external: true\n"
	for addr, warn := range map[string]bool{
		"cloud.example.org": false, "a-b.example.org": false, "a_b.example.org": true, "-a.example.org": true,
		"a-.example.org": true, "192.168.1.10": true, "app.lan": true, "nas.local": true, "co.uk": true, "app.co.uk": false,
		"ab--c.example.org": true, "xn--bcher-kva.example.org": false, "a.b.c.d.e.f.g.h.i.example.org": true,
		"app.duckdns.org": false,
	} {
		r := login()
		r.Address = addr
		res, err := Apply([]byte(in), Choice{Stack: "cloud", Service: "app", Proxy: r}, &Host{Networks: map[string][]netip.Prefix{"proxy": nil}})
		if err != nil {
			t.Fatal(addr, err)
		}
		if got := slices.Contains(codes(res.Warnings), NoteNoCert); got != warn || warn && res.Warnings[0].Params["address"] != addr {
			t.Errorf("%s: warning %v, want %v: %v", addr, got, warn, res.Warnings)
		}
		// Without a certificate resolver nothing is asked of Let's Encrypt.
		r.CertResolver = ""
		if res, _ = Apply([]byte(in), Choice{Stack: "cloud", Service: "app", Proxy: r}, &Host{Networks: map[string][]netip.Prefix{"proxy": nil}}); len(res.Warnings) != 0 {
			t.Errorf("%s without a resolver: %v", addr, res.Warnings)
		}
	}
}
