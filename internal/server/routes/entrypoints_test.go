package routes

import (
	"reflect"
	"slices"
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

	// traefik.yaml is read, but the folder may hold a traefik.yml on the host that Traefik reads.
	later := spelled()
	later.Labels["com.docker.compose.project.working_dir"] = "/opt/docker/traefik"
	later.Mounts = []protocol.Mount{bind("/opt/docker/traefik/config", "/etc/traefik")}
	check("a file at a later default place", later, repoFiles{"nas/traefik/config/traefik.yaml": "entryPoints:\n  webSecure: {address: ':443'}\n"})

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
