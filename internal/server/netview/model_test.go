package netview

import (
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/routes"
)

// config builds settings from a global file and agent files.
func config(t *testing.T, global string, agents map[string]string) *rosdockyml.Config {
	t.Helper()
	files := map[string]string{rosdockyml.GlobalPath: global}
	for a, src := range agents {
		files[rosdockyml.AgentPath(a)] = src
	}
	c, err := rosdockyml.FromFiles(files)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

const plan = `ip_plan:
  stack_cidr: 172.16.0.0/16
  stack_reserved_cidrs: [172.16.0.0/24]
  legacy_network: traefik_proxy
  purposes:
    - {name: socket, cidr: 10.12.0.0/16, pattern: "socketproxy_{service}", hub: socketproxy}
    - {name: web, cidr: 10.12.0.0/16, hub: traefik, color: "#123456"}
    - {name: db, cidr: 10.13.16.0/20, pattern: "{service}-db", hub: "{service}-db"}
`

func net(name, project, subnet string) protocol.Network {
	n := protocol.Network{ID: name + "-id", Name: name, Driver: "bridge", Labels: map[string]string{}}
	if project != "" {
		n.Labels[LabelProject] = project
	}
	if subnet != "" {
		n.Subnets = []protocol.Subnet{{Subnet: subnet}}
	}
	return n
}

func ctr(name, project string, labels map[string]string, nets ...string) protocol.Container {
	c := protocol.Container{ID: name + "-id", Name: name, State: "running", Labels: map[string]string{}}
	if project != "" {
		c.Labels[LabelProject] = project
	}
	for k, v := range labels {
		c.Labels[k] = v
	}
	for _, n := range nets {
		c.Networks = append(c.Networks, protocol.Endpoint{Network: n})
	}
	return c
}

func sample() *protocol.StateObjects {
	return &protocol.StateObjects{
		Networks: []protocol.Network{
			net("bridge", "", "172.17.0.0/16"),
			net("host", "", ""),
			net("socketproxy_traefik", "", "10.12.1.0/24"), // strict pattern wins in the shared range
			net("nextcloud_web", "nextcloud", "10.12.2.0/24"),
			net("wiki_web", "wiki", "10.12.3.0/24"),
			net("wiki-db", "wiki", "10.13.17.0/24"),
			net("nextcloud_default", "nextcloud", "172.16.5.0/24"),
			net("traefik_proxy", "traefik", "172.16.9.0/24"),
			net("oddnet", "", "10.12.4.0/24"), // purpose web by its range, a name outside the pattern, no hub among its members
		},
		Containers: []protocol.Container{
			ctr("traefik", "traefik", nil, "nextcloud_web", "wiki_web", "traefik_proxy", "socketproxy_traefik"),
			ctr("socketproxy", "traefik", nil, "socketproxy_traefik"),
			ctr("nextcloud", "nextcloud", nil, "nextcloud_web", "nextcloud_default"),
			ctr("wiki", "wiki", nil, "wiki_web", "wiki-db", "traefik_proxy"),
			ctr("wiki-db", "wiki", nil, "wiki-db"),
			ctr("odd1", "", nil, "oddnet"),
			ctr("odd2", "", nil, "oddnet"),
			ctr("gate", "", map[string]string{LabelRole: "entry"}, "host"),
			ctr("helper", "", map[string]string{LabelHub: "TRUE"}),
			ctr("sidecar", "wiki", map[string]string{LabelRole: "boss"}),
		},
	}
}

func byName[T any](list []T, name func(T) string, want string) T {
	for _, x := range list {
		if name(x) == want {
			return x
		}
	}
	var zero T
	return zero
}

func TestBuild(t *testing.T) {
	cfg := config(t, plan+"network_colors:\n  traefik_proxy: \"#aa00aa\"\n", map[string]string{"h.example.org": "network_colors:\n  wiki-db: \"#00aaaa\"\n"})
	objs := sample()
	objs.Networks[6].Labels[LabelColor] = "#ABCDEF"   // nextcloud_default
	objs.Containers[9].NetworkMode = "container:wiki" // sidecar
	m := Build("h.example.org", objs, cfg, nil)
	nw := func(n string) Network { return byName(m.Networks, func(x Network) string { return x.Name }, n) }
	ct := func(n string) Container { return byName(m.Containers, func(x Container) string { return x.Name }, n) }

	for name, want := range map[string]string{"bridge": KindSystem, "host": KindHost, "socketproxy_traefik": "socket",
		"nextcloud_web": "web", "wiki-db": "db", "nextcloud_default": KindStack, "oddnet": "web"} {
		if got := nw(name).Purpose; got != want {
			t.Errorf("purpose of %s: %s, want %s", name, got, want)
		}
	}
	if n := nw("nextcloud_web"); n.Service != "nextcloud" || n.Hub != "traefik" || !slices.Equal(n.Members, []string{"nextcloud", "traefik"}) {
		t.Errorf("nextcloud_web %+v", n)
	}
	if n := nw("wiki-db"); n.Service != "wiki" || n.Hub != "wiki-db" {
		t.Errorf("hub with {service}: %+v", n)
	}
	if n := nw("socketproxy_traefik"); n.Service != "traefik" || n.Hub != "socketproxy" {
		t.Errorf("socket %+v", n)
	}
	if n := nw("oddnet"); n.Hub != "" {
		t.Errorf("a hub was guessed: %+v (D-67)", n)
	}
	for name, want := range map[string]string{"socketproxy": RoleHub, "gate": RoleEntry, "helper": RoleHub, "sidecar": "", "nextcloud": "", "traefik": RoleHub} {
		if got := ct(name).Role; got != want {
			t.Errorf("role of %s: %q, want %q", name, got, want)
		}
	}
	if ct("sidecar").Shares != "wiki" || ct("wiki").Project != "wiki" {
		t.Error("shares, project")
	}
	for name, want := range map[string][2]string{
		"wiki-db":           {"#00aaaa", ColorFromAgent},
		"traefik_proxy":     {"#aa00aa", ColorFromGlobal},
		"nextcloud_default": {"#abcdef", ColorFromLabel},
		"nextcloud_web":     {"#123456", ColorFromPurpose},
		"wiki_web":          {"#123456", ColorFromPurpose},
		"bridge":            {AutoColor("", "bridge"), ColorFromAuto},
	} {
		if n := nw(name); n.Color != want[0] || n.ColorSource != want[1] || n.TextColor == "" {
			t.Errorf("colour of %s: %s %s, want %v", name, n.Color, n.ColorSource, want)
		}
	}
	// Another host does not see the colour of this host.
	if n := byName(Build("other.example.org", objs, cfg, nil).Networks, func(x Network) string { return x.Name }, "wiki-db"); n.ColorSource != ColorFromAuto {
		t.Errorf("colour of another host: %+v", n)
	}
	if len(m.Purposes) != 3 || m.Purposes[1].Color != "#123456" || m.Purposes[0].Color == "" || m.Purposes[2].Pattern != "{service}-db" {
		t.Errorf("purposes %+v", m.Purposes)
	}
	if e := Build("h", nil, cfg, nil); len(e.Networks) != 0 || len(e.Containers) != 0 || len(e.Purposes) != 3 {
		t.Error("without state")
	}
}

func TestPurposeOf(t *testing.T) {
	cfg := config(t, plan, nil)
	p := func(s ...string) []netip.Prefix {
		var out []netip.Prefix
		for _, x := range s {
			out = append(out, netip.MustParsePrefix(x))
		}
		return out
	}
	for _, c := range []struct {
		name    string
		subnets []netip.Prefix
		want    string
	}{
		{"x", p("10.12.7.0/24"), "web"},
		{"socketproxy_a", p("10.12.7.0/24"), "socket"},
		{"a-db", p("fd00::/64", "10.13.20.0/24"), "db"},
		{"x", p("10.13.20.0/24"), KindStack}, // db has a pattern: the name must match it (D-67)
		{"x", p("10.13.0.0/24"), KindStack},  // outside 10.13.16.0/20
		{"x", p("10.12.0.0/15"), KindStack},  // larger than the range
		{"x", p("fd00::/64"), KindStack},
		{"none", p("10.12.7.0/24"), KindSystem},
	} {
		if got := PurposeOf(c.name, c.subnets, cfg.IPPlan()); got != c.want {
			t.Errorf("%s %v: %s, want %s", c.name, c.subnets, got, c.want)
		}
	}
}

// D-124: the names in a network are the aliases of its members, without Docker's own names,
// and the extra_hosts entries that point into it, with the protection of a proxy's route.
func TestNames(t *testing.T) {
	traefik := ctr("traefik", "traefik", nil, "app_internal")
	traefik.Image = "traefik:v3.6"
	traefik.Cmd = []string{"--providers.docker=true"}
	traefik.Networks[0].IPv4, traefik.Networks[0].FixedIPv4 = "10.30.0.2/24", "10.30.0.2"
	traefik.ID = "0123456789ab" + strings.Repeat("c", 52)
	traefik.Networks[0].Aliases = []string{"traefik", "sso.example.org", "0123456789ab"}
	site := ctr("site", "site", map[string]string{"traefik.enable": "true", "traefik.http.routers.s.rule": "Host(`sso.example.org`)"}, "app_internal")
	site.Labels[LabelService] = "web"
	site.Networks[0].Aliases = []string{"web", "site", "www"}
	app := ctr("app", "app", nil, "app_internal")
	app.ExtraHosts = []string{"sso.example.org:10.30.0.2", "gone:10.30.0.9", "outside:192.168.1.5"}
	objs := &protocol.StateObjects{
		Networks:   []protocol.Network{func() protocol.Network { n := net("app_internal", "app", "10.30.0.0/24"); n.Internal = true; return n }()},
		Containers: []protocol.Container{traefik, site, app},
	}
	cfg := config(t, "", nil)
	rh := routes.Build(routes.Input{Agent: "h", Objects: objs, Config: cfg})
	m := Build("h", objs, cfg, rh)
	got := m.Networks[0].Names
	want := []NetName{
		{Name: "gone", Source: NameExtraHost, From: "app", Address: "10.30.0.9"},
		{Name: "sso.example.org", Container: "traefik", Source: NameAlias, Protection: routes.StateOpen},
		{Name: "sso.example.org", Container: "traefik", Source: NameExtraHost, From: "app", Address: "10.30.0.2", Fixed: true, Protection: routes.StateOpen},
		{Name: "www", Container: "site", Source: NameAlias},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}
