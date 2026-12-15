package netview

import (
	"slices"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/routes"
)

func internalNet(name, project string) protocol.Network {
	n := net(name, project, "")
	n.Internal = true
	return n
}

func published(c protocol.Container, hostIP string, port int) protocol.Container {
	c.Ports = append(c.Ports, protocol.Port{Port: port, Proto: "tcp", HostIP: hostIP, HostPort: port})
	return c
}

func internetSample() *protocol.StateObjects {
	traefik := ctr("traefik", "traefik", nil, "proxy")
	traefik.Image = "traefik:v3.6"
	traefik.Cmd = []string{"--providers.docker=true", "--entrypoints.web.address=:80", "--entrypoints.lan.address=:8080"}
	traefik = published(published(traefik, "0.0.0.0", 80), "192.168.1.5", 8080)
	open := ctr("open", "shop", map[string]string{"traefik.enable": "true", "traefik.http.routers.open.rule": "Host(`a.x`)",
		"traefik.http.routers.open.entrypoints": "web", "traefik.http.routers.lan.rule": "Host(`l.x`)",
		"traefik.http.routers.lan.entrypoints": "lan", "traefik.http.routers.lan.middlewares": "ip@docker",
		"traefik.http.middlewares.ip.ipallowlist.sourcerange": "192.168.0.0/16"}, "proxy", "shop_internal")
	lanOnly := ctr("lanonly", "", map[string]string{"traefik.enable": "true", "traefik.http.routers.lanonly.rule": "Host(`b.x`)",
		"traefik.http.routers.lanonly.entrypoints": "lan"}, "proxy")
	app := ctr("app", "", map[string]string{"traefik.enable": "true", "traefik.http.routers.app.rule": "Host(`c.x`)",
		"traefik.http.routers.app.entrypoints": "web", "rosdock.auth": "app", "sablier.enable": "true"}, "proxy")
	app.State = "exited"
	worker := ctr("worker", "shop", nil, "shop_internal")
	worker.Env = []string{"HTTPS_PROXY=***", "https_proxy=***", "TZ=Europe/Berlin"}
	egress := ctr("squid", "egress", map[string]string{LabelRole: RoleEgress}, "shop_internal", "egress_out")
	helper := ctr("egress-dns", "egress", nil, "shop_internal")
	both := ctr("both", "", nil, "shop_internal", "proxy")
	offline := ctr("offline", "", nil, "lonely_internal")
	nonet := ctr("nonet", "", nil)
	nonet.NetworkMode = "none"
	sharer := ctr("sharer", "", nil)
	sharer.NetworkMode = "container:worker"
	web := published(ctr("web", "", nil, "proxy"), "0.0.0.0", 8443)
	local := published(ctr("local", "", nil, "proxy"), "127.0.0.1", 9000)
	hostnet := ctr("hostnet", "", nil)
	hostnet.NetworkMode = "host"
	return &protocol.StateObjects{
		Networks: []protocol.Network{net("proxy", "traefik", ""), internalNet("shop_internal", "shop"), net("egress_out", "egress", ""),
			internalNet("lonely_internal", "")},
		Containers: []protocol.Container{traefik, open, lanOnly, app, worker, egress, helper, both, offline, nonet, sharer, web, local, hostnet},
	}
}

func container(m *Model, name string) Container {
	return byName(m.Containers, func(c Container) string { return c.Name }, name)
}

// D-66, D-73, D-74: proxies are entries; the globe follows the networks and outbound of the
// host; an internal network reaches the internet only through an egress proxy; the reach of a
// container comes from its routes and its published ports.
func TestInternet(t *testing.T) {
	objs := internetSample()
	cfg := config(t, "", nil)
	rh := routes.Build(routes.Input{Agent: "h", Objects: objs, Config: cfg})
	m := Build("h", objs, cfg, rh)

	if c := container(m, "traefik"); c.Role != RoleEntry || c.Reach == nil || !c.Reach.Proxy || !c.Reach.Cloud ||
		c.Reach.Exposure != rosdockyml.ExposureInternet || c.Reach.State != "" {
		t.Errorf("traefik: %+v %+v", c, c.Reach)
	}
	// The weakest route at the widest exposure: open from the internet, the LAN route protected.
	if c := container(m, "open"); c.Reach == nil || c.Reach.Exposure != rosdockyml.ExposureInternet || c.Reach.State != routes.StateOpen ||
		c.Reach.Routes != 2 || c.Reach.Cloud || c.Reach.Direct {
		t.Errorf("open: %+v", c.Reach)
	}
	if c := container(m, "lanonly"); c.Reach == nil || c.Reach.Exposure != rosdockyml.ExposureLAN || c.Reach.State != routes.StateOpen {
		t.Errorf("lanonly: %+v", c.Reach)
	}
	if c := container(m, "app"); c.Reach == nil || c.Reach.State != routes.StateAppLogin || !c.Sleeping {
		t.Errorf("app: %+v %v", c.Reach, c.Sleeping)
	}
	if c := container(m, "web"); c.Reach == nil || !c.Reach.Direct || !c.Reach.Cloud || c.Reach.State != routes.StateOpen {
		t.Errorf("web: %+v", c.Reach)
	}
	if c := container(m, "local"); c.Reach != nil {
		t.Errorf("a port on 127.0.0.1 reaches only the host: %+v", c.Reach)
	}
	if !m.Internet.Cloud || m.Internet.Inbound != rosdockyml.InboundPublic {
		t.Errorf("internet: %+v", m.Internet)
	}

	for name, want := range map[string]Outbound{
		"traefik":    {Mode: OutDirect},
		"worker":     {Mode: OutProxy, Via: []EgressVia{{Proxy: "squid", Network: "shop_internal", Online: true}}, ProxyVars: []string{"HTTPS_PROXY", "https_proxy"}},
		"squid":      {Mode: OutDirect},
		"egress-dns": {Mode: OutNone}, // a helper of the proxy's own stack is no customer
		"both":       {Mode: OutDirect, Via: []EgressVia{{Proxy: "squid", Network: "shop_internal", Online: true}}, Bypass: true},
		"offline":    {Mode: OutNone},
		"nonet":      {Mode: OutNone},
		"sharer":     {Mode: OutProxy, Via: []EgressVia{{Proxy: "squid", Network: "shop_internal", Online: true}}},
		"hostnet":    {Mode: OutDirect},
	} {
		got := container(m, name).Outbound
		if got.Mode != want.Mode || got.Bypass != want.Bypass || !slices.Equal(got.Via, want.Via) || !slices.Equal(got.ProxyVars, want.ProxyVars) {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}

	// outbound proxy: direct access goes through the host's proxy; none: no access at all.
	m = Build("h", objs, config(t, "internet: {outbound: proxy}\n", nil), rh)
	if c := container(m, "traefik"); c.Outbound.Mode != OutProxy || len(c.Outbound.Via) != 0 {
		t.Errorf("outbound proxy: %+v", c.Outbound)
	}
	m = Build("h", objs, config(t, "internet: {outbound: none}\n", nil), rh)
	if c, w := container(m, "squid"), container(m, "worker"); c.Outbound.Mode != OutNone || w.Outbound.Mode != OutNone || w.Outbound.Via[0].Online {
		t.Errorf("outbound none: %+v %+v", c.Outbound, w.Outbound)
	}

	// inbound none: nothing is reached from the internet, no cloud.
	cfg = config(t, "internet: {inbound: none}\n", nil)
	rh = routes.Build(routes.Input{Agent: "h", Objects: objs, Config: cfg})
	m = Build("h", objs, cfg, rh)
	if c := container(m, "web"); m.Internet.Cloud || c.Reach == nil || c.Reach.Exposure != rosdockyml.ExposureLAN || c.Reach.Cloud {
		t.Errorf("inbound none: %+v %+v", m.Internet, c.Reach)
	}

	// Without routes no container is an entry by being a proxy, and there is no reach through routes.
	m = Build("h", objs, config(t, "", nil), nil)
	if c := container(m, "traefik"); c.Role != "" || container(m, "open").Reach != nil {
		t.Errorf("without routes: %+v", c)
	}
	if e := Build("h", nil, config(t, "", nil), nil); e.Internet.Inbound != rosdockyml.InboundPublic || e.Internet.Cloud {
		t.Errorf("no state: %+v", e.Internet)
	}
}
