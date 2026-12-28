package routes

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// spelled is a Traefik proxy whose entry points are spelled with capitals: webSecure reaches the
// internet, lanOnly only the network of the host.
func spelled(env ...string) protocol.Container {
	c := ctr("traefik", "traefik:v3.8")
	c.Cmd = []string{"--providers.docker=true", "--entrypoints.web.address=:80", "--entryPoints.webSecure.address=:443",
		"--ENTRYPOINTS.lanOnly.ADDRESS=:8443"}
	c.Env = env
	c.Ports = []protocol.Port{
		{Port: 80, Proto: "tcp", HostIP: "0.0.0.0", HostPort: 80},
		{Port: 443, Proto: "tcp", HostIP: "0.0.0.0", HostPort: 443},
		{Port: 8443, Proto: "tcp", HostIP: "192.168.1.5", HostPort: 8443},
	}
	return c
}

func epRouter(name, entrypoints string) protocol.Container {
	return ctr(name, "traefik/whoami", "traefik.http.routers."+name+".rule=Host(`"+name+".example.org`)",
		"traefik.http.routers."+name+".entrypoints="+entrypoints)
}

func listenerExposure(t *testing.T, h *Host, name string) string {
	t.Helper()
	for _, l := range h.Proxies[0].Listeners {
		if l.Name == name {
			return l.Exposure
		}
	}
	t.Fatalf("no listener %s in %+v", name, h.Proxies[0].Listeners)
	return ""
}

// The entry points keep the spelling of the flags, and a router is compared with them exactly,
// as Traefik does (D-190): a name the proxy does not have is missing, and only the others
// count for how far the route reaches.
func TestTraefikEntrypointsExact(t *testing.T) {
	settings := map[string]string{"nas/_rosdock.yml": "proxies:\n  traefik:\n    entrypoints:\n      LANONLY: lan\n      Extra: vpn\n"}
	h := build(t, settings, spelled(), epRouter("good", "webSecure"), epRouter("off", "websecure"), epRouter("part", "web,nope"),
		epRouter("lan", "lanOnly"), epRouter("extra", "extra"), epRouter("every", ""))

	var names []string
	for _, l := range h.Proxies[0].Listeners {
		names = append(names, l.Name)
	}
	if want := []string{"Extra", "lanOnly", "web", "webSecure"}; !slices.Equal(names, want) {
		t.Fatalf("listeners %v, want %v", names, want)
	}
	// A key of the settings is written without regard to case.
	if e := listenerExposure(t, h, "lanOnly"); e != rosdockyml.ExposureLAN {
		t.Errorf("lanOnly from the settings: %s", e)
	}
	internet := listenerExposure(t, h, "webSecure")

	if r := route(t, h, "good"); len(r.MissingEntrypoints) != 0 || r.Exposure != internet {
		t.Errorf("good: %+v", r)
	}
	// Traefik turns this router off; rosdock may be wrong, so it keeps the widest of the proxy.
	if r := route(t, h, "off"); !slices.Equal(r.MissingEntrypoints, []string{"websecure"}) ||
		!slices.Equal(r.MissingLike, []string{"webSecure"}) || r.Exposure != h.Proxies[0].Exposure ||
		!slices.Equal(r.Listeners, []string{"websecure"}) {
		t.Errorf("off: %+v", r)
	}
	if r := route(t, h, "part"); !slices.Equal(r.MissingEntrypoints, []string{"nope"}) || len(r.MissingLike) != 0 ||
		r.Exposure != listenerExposure(t, h, "web") {
		t.Errorf("part: %+v", r)
	}
	if r := route(t, h, "lan"); len(r.MissingEntrypoints) != 0 || r.Exposure != rosdockyml.ExposureLAN {
		t.Errorf("lan: %+v", r)
	}
	// A name only the settings know is the person's word; compared without regard to case.
	if r := route(t, h, "extra"); len(r.MissingEntrypoints) != 0 || r.Exposure != rosdockyml.ExposureVPN {
		t.Errorf("extra: %+v", r)
	}
	if r := route(t, h, "every"); len(r.MissingEntrypoints) != 0 || len(r.Listeners) != 4 {
		t.Errorf("every entry point: %+v", r)
	}
}

// When rosdock does not know every entry point, nothing is missing, and the names are compared
// without regard to case, as before: variables of the container that set entry points, a static
// file it cannot read, a folder of the repository at a default place without the file, or no
// entry point at all.
func TestTraefikEntrypointsUnsure(t *testing.T) {
	check := func(name string, proxy protocol.Container, files repoFiles) {
		t.Helper()
		h := Build(Input{Agent: "nas", Objects: &protocol.StateObjects{Containers: []protocol.Container{proxy, epRouter("off", "websecure")}},
			Config: rosdockyml.Empty(), Files: files})
		r := route(t, h, "off")
		if len(r.MissingEntrypoints) != 0 {
			t.Errorf("%s: missing %v", name, r.MissingEntrypoints)
		}
		if name != "no entry point" && r.Exposure != listenerExposure(t, h, "webSecure") {
			t.Errorf("%s: exposure %s", name, r.Exposure)
		}
	}
	check("variables", spelled("TRAEFIK_ENTRYPOINTS_METRICS_ADDRESS=***"), nil)

	toml := spelled()
	toml.Cmd = append(toml.Cmd, "--configFile=/etc/traefik/traefik.toml")
	check("a file rosdock cannot read", toml, nil)

	folder := spelled()
	folder.Labels["com.docker.compose.project.working_dir"] = "/opt/docker/traefik"
	folder.Mounts = []protocol.Mount{bind("/opt/docker/traefik/config", "/etc/traefik")}
	check("a folder without the file", folder, repoFiles{"nas/traefik/config/dynamic.yml": "http: {}\n"})

	// traefik.yaml is read, but the folder may hold a traefik.toml on the host, which Traefik
	// looks for first.
	later := spelled()
	later.Labels["com.docker.compose.project.working_dir"] = "/opt/docker/traefik"
	later.Mounts = []protocol.Mount{bind("/opt/docker/traefik/config", "/etc/traefik")}
	check("a file at a later default place", later, repoFiles{"nas/traefik/config/traefik.yaml": "entryPoints:\n  webSecure: {address: ':443'}\n"})

	// A volume at a place where Traefik looks: rosdock cannot see what it holds.
	volume := spelled()
	volume.Mounts = []protocol.Mount{{Type: "volume", Name: "traefik-config", Destination: "/etc/traefik"}}
	check("a volume at a default place", volume, nil)

	none := spelled()
	none.Cmd = []string{"--providers.docker=true"}
	h := Build(Input{Agent: "nas", Objects: &protocol.StateObjects{Containers: []protocol.Container{none, epRouter("off", "websecure")}},
		Config: rosdockyml.Empty()})
	if r := route(t, h, "off"); len(r.MissingEntrypoints) != 0 {
		t.Errorf("no entry point: missing %v", r.MissingEntrypoints)
	}
}

// A flag that is only entryPoints and address names no entry point, and does not panic.
func TestTraefikEntrypointsShortFlag(t *testing.T) {
	for _, flag := range []string{"--entryPoints.address=:80", "--entrypoints.Address", "--entrypoints..address=:81", "--entrypoints.a.b.address=:82"} {
		c := ctr("traefik", "traefik:v3")
		c.Cmd = []string{flag, "--entrypoints.web.address=:80"}
		if a := argsOf(&c); len(a.entrypoints) != 1 || a.entrypoints["web"] != 80 {
			t.Errorf("%s: %+v", flag, a.entrypoints)
		}
	}
}

// The static file keeps the spelling too, and with it rosdock knows every entry point.
func TestTraefikEntrypointsStaticFile(t *testing.T) {
	proxy := spelled()
	proxy.Cmd = nil
	proxy.Labels["com.docker.compose.project.working_dir"] = "/opt/docker/traefik"
	proxy.Mounts = []protocol.Mount{bind("/opt/docker/traefik/traefik.yml", "/etc/traefik/traefik.yml")}
	files := repoFiles{"nas/traefik/traefik.yml": "entryPoints:\n  web: {address: ':80'}\n  webSecure:\n    address: ':443'\n"}
	h := buildFiles(t, files, proxy, epRouter("good", "webSecure"), epRouter("off", "websecure"))
	if got := []string{h.Proxies[0].Listeners[0].Name, h.Proxies[0].Listeners[1].Name}; !reflect.DeepEqual(got, []string{"web", "webSecure"}) {
		t.Fatalf("listeners %+v", h.Proxies[0].Listeners)
	}
	if r := route(t, h, "good"); len(r.MissingEntrypoints) != 0 {
		t.Errorf("good: %+v", r)
	}
	if r := route(t, h, "off"); !slices.Equal(r.MissingEntrypoints, []string{"websecure"}) {
		t.Errorf("off: %+v", r)
	}
}

// at returns the route named name at the proxy proxy, and whether there is one.
func at(h *Host, proxy, name string) (Route, bool) {
	for _, r := range h.Routes {
		if r.Proxy == proxy && r.Name == name {
			return r, true
		}
	}
	return Route{}, false
}

// Two Traefik proxies on one host read the labels of every container. A router meant for the
// other one is no finding: it is left out at the proxy that turns it off, and an entry point the
// other proxy has is not missing.
func TestTraefikEntrypointsTwoProxies(t *testing.T) {
	proxy := func(name string, flags ...string) protocol.Container {
		c := ctr(name, "traefik:v3.8")
		c.Cmd = append([]string{"--providers.docker=true"}, flags...)
		return c
	}
	routers := []protocol.Container{epRouter("ext", "websecure"), epRouter("int", "lan"), epRouter("both", "lan,websecure"),
		epRouter("typo", "webSecure")}
	h := buildFiles(t, nil, append([]protocol.Container{proxy("intern", "--entrypoints.lan.address=:8443"),
		proxy("extern", "--entrypoints.websecure.address=:443")}, routers...)...)

	if _, ok := at(h, "intern", "ext"); ok {
		t.Error("ext: still at intern, which turns it off")
	}
	if r, ok := at(h, "extern", "ext"); !ok || len(r.MissingEntrypoints) != 0 {
		t.Errorf("ext at extern: %+v", r)
	}
	if _, ok := at(h, "extern", "int"); ok {
		t.Error("int: still at extern")
	}
	for _, p := range []string{"intern", "extern"} {
		if r, ok := at(h, p, "both"); !ok || len(r.MissingEntrypoints) != 0 {
			t.Errorf("both at %s: %+v", p, r)
		}
	}
	// No proxy has webSecure: missing at both, spelled like the entry point of extern only.
	if r, ok := at(h, "intern", "typo"); !ok || !slices.Equal(r.MissingEntrypoints, []string{"webSecure"}) || len(r.MissingLike) != 0 {
		t.Errorf("typo at intern: %+v", r)
	}
	if r, ok := at(h, "extern", "typo"); !ok || !slices.Equal(r.MissingEntrypoints, []string{"webSecure"}) ||
		!slices.Equal(r.MissingLike, []string{"websecure"}) {
		t.Errorf("typo at extern: %+v", r)
	}

	// A proxy whose entry points rosdock does not know may have any name.
	unsure := proxy("extern", "--entrypoints.websecure.address=:443")
	unsure.Env = []string{"TRAEFIK_ENTRYPOINTS_OTHER_ADDRESS=:9443"}
	h = buildFiles(t, nil, append([]protocol.Container{proxy("intern", "--entrypoints.lan.address=:8443"), unsure}, routers...)...)
	for _, name := range []string{"ext", "typo"} {
		if r, ok := at(h, "intern", name); ok {
			t.Errorf("%s at intern, next to a proxy rosdock does not know: %+v", name, r)
		}
	}
}

// Traefik adds its own entry point "traefik" on port 8080 for the API without TLS, the REST
// provider without TLS, and ping or the Prometheus metrics on their default entry point.
func TestTraefikInternalEntrypoint(t *testing.T) {
	missing := func(name string, flags []string, files repoFiles) []string {
		t.Helper()
		c := ctr("traefik", "traefik:v3.8")
		c.Cmd = append([]string{"--providers.docker=true", "--entrypoints.web.address=:80"}, flags...)
		if files != nil {
			c.Cmd = nil
			c.Labels["com.docker.compose.project.working_dir"] = "/opt/docker/traefik"
			c.Mounts = []protocol.Mount{bind("/opt/docker/traefik/traefik.yml", "/etc/traefik/traefik.yml")}
		}
		h := buildFiles(t, files, c, epRouter("dash", "traefik"))
		r := route(t, h, "dash")
		if len(r.MissingEntrypoints) == 0 && listenerPort(h, "traefik") != 8080 {
			t.Errorf("%s: no listener traefik on 8080 in %+v", name, h.Proxies[0].Listeners)
		}
		return r.MissingEntrypoints
	}
	for _, c := range []struct {
		name    string
		flags   []string
		missing bool
	}{
		{"api", []string{"--api.insecure=true"}, false},
		{"api with one dash", []string{"-api.insecure"}, false},
		{"api with TLS", []string{"--api.insecure=false", "--api.dashboard=true"}, true},
		{"rest", []string{"--providers.rest.insecure=true"}, false},
		{"ping", []string{"--ping=true"}, false},
		{"ping elsewhere", []string{"--ping=true", "--ping.entrypoint=web"}, true},
		{"ping on an empty entry point", []string{"--ping=true", "--ping.entrypoint="}, false},
		{"metrics on an empty entry point", []string{"--metrics.prometheus.entryPoint= "}, false},
		{"ping by hand", []string{"--ping.manualrouting=true"}, true},
		{"metrics", []string{"--metrics.prometheus=true", "--metrics.prometheus.addEntryPointsLabels=true"}, false},
		{"metrics elsewhere", []string{"--metrics.prometheus.entryPoint=web"}, true},
		{"nothing", nil, true},
	} {
		if got := missing(c.name, c.flags, nil); (len(got) > 0) != c.missing {
			t.Errorf("%s: missing %v", c.name, got)
		}
	}
	for _, c := range []struct {
		name, yml string
		missing   bool
	}{
		{"api in the file", "api:\n  insecure: true\n", false},
		{"ping in the file", "ping: {}\n", false},
		{"ping elsewhere in the file", "ping:\n  entryPoint: web\n", true},
		{"metrics in the file", "metrics:\n  prometheus: {}\n", false},
		{"ping off in the file", "ping: false\n", true},
	} {
		files := repoFiles{"nas/traefik/traefik.yml": "entryPoints:\n  web: {address: ':80'}\n" + c.yml}
		if got := missing(c.name, nil, files); (len(got) > 0) != c.missing {
			t.Errorf("%s: missing %v", c.name, got)
		}
	}
	// With no entry point of its own Traefik also adds "http": rosdock does not know them all.
	c := ctr("traefik", "traefik:v3.8")
	c.Cmd = []string{"--providers.docker=true", "--api.insecure=true"}
	if r := route(t, buildFiles(t, nil, c, epRouter("web", "http")), "web"); len(r.MissingEntrypoints) != 0 {
		t.Errorf("only the API: missing %v", r.MissingEntrypoints)
	}
}

func listenerPort(h *Host, name string) int {
	for _, l := range h.Proxies[0].Listeners {
		if l.Name == name {
			return l.Port
		}
	}
	return 0
}

// Flags with one dash count, as Traefik reads them; a name with letters that change their length
// in lowercase stays; a name listed twice is missing once.
func TestTraefikEntrypointsFlags(t *testing.T) {
	c := ctr("traefik", "traefik:v3")
	c.Cmd = []string{"-entrypoints.web.address=:80", "--entryPoints.İnt.address=:90", "-", "--"}
	a := argsOf(&c)
	if a.entrypoints["web"] != 80 || a.entrypoints["İnt"] != 90 || len(a.entrypoints) != 2 {
		t.Errorf("entry points %+v", a.entrypoints)
	}
	h := buildFiles(t, nil, c, epRouter("twice", "nope,web,nope"))
	if r := route(t, h, "twice"); !slices.Equal(r.MissingEntrypoints, []string{"nope"}) || !slices.Equal(r.Listeners, []string{"nope", "web"}) {
		t.Errorf("twice: %+v", r)
	}
}

// Traefik looks for its static file in more places than /etc/traefik: here the working directory,
// as many guides mount it. A traefik.toml there comes first, and rosdock does not read it.
func TestTraefikStaticPlaces(t *testing.T) {
	c := ctr("traefik", "traefik:v3")
	c.Labels["com.docker.compose.project.working_dir"] = "/opt/docker/traefik"
	c.Mounts = []protocol.Mount{bind("/opt/docker/traefik/traefik.yml", "/traefik.yml")}
	files := repoFiles{"nas/traefik/traefik.yml": "entryPoints:\n  webSecure: {address: ':443'}\n"}
	h := buildFiles(t, files, c, epRouter("off", "websecure"))
	if r := route(t, h, "off"); !slices.Equal(r.MissingEntrypoints, []string{"websecure"}) {
		t.Errorf("off with /traefik.yml: %+v", r)
	}

	got := staticPlaces(&protocol.Container{WorkingDir: "/app", Env: []string{"HOME=/home/t", "XDG_CONFIG_HOME=/cfg"}}, "")
	want := []string{"/etc/traefik/traefik.toml", "/etc/traefik/traefik.yaml", "/etc/traefik/traefik.yml", "/cfg/traefik.toml",
		"/cfg/traefik.yaml", "/cfg/traefik.yml", "/home/t/.config/traefik.toml", "/home/t/.config/traefik.yaml",
		"/home/t/.config/traefik.yml", "/app/traefik.toml", "/app/traefik.yaml", "/app/traefik.yml"}
	if !slices.Equal(got, want) {
		t.Errorf("places %v", got)
	}
	// Another user without HOME: rosdock does not know the home.
	if got := staticPlaces(&protocol.Container{User: "1000"}, ""); slices.ContainsFunc(got, func(p string) bool { return strings.Contains(p, ".config") }) {
		t.Errorf("places of user 1000: %v", got)
	}
	if got := staticPlaces(&protocol.Container{WorkingDir: "/app"}, "conf/t.yml"); !slices.Equal(got, []string{"/app/conf/t.yml"}) {
		t.Errorf("configFile: %v", got)
	}
}
