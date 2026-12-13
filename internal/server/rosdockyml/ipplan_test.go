package rosdockyml

import (
	"net/netip"
	"strings"
	"testing"
)

// configOf builds the configuration of files without a repository.
func configOf(t *testing.T, files map[string]string) *Config {
	t.Helper()
	c := Empty()
	for p, src := range files {
		if p == GlobalPath {
			g, err := parseGlobal([]byte(src))
			if err != nil {
				t.Fatalf("%s: %v", p, err)
			}
			c.files[p] = g
			continue
		}
		a, err := parseAgent([]byte(src))
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		c.files[p] = a
	}
	c.derive()
	return c
}

const planYAML = `ip_plan:
  forbidden_cidrs: [172.17.0.0/16, "fd00::/8"]
  legacy_network: traefik_proxy
  stack_cidr: 172.16.0.0/16
  stack_reserved_cidrs: [172.16.0.0/24]
  purposes:
    - name: proxy
      cidr: 10.12.0.0/16
      hub: traefik
      label: Reverse proxy
      color: "#9B40C8"
    - name: db
      cidr: 10.13.16.0/20
      pattern: "{service}-db"
      hub: "{service}-db"
graph:
  collapse_networks_at: 6
network_colors:
  web: "#2F6FDF"
`

func TestIPPlan(t *testing.T) {
	c := configOf(t, map[string]string{GlobalPath: planYAML, AgentPath("a.example.org"): "network_colors:\n  web: \"#112233\"\n"})
	p := c.IPPlan()
	if len(p.ForbiddenCIDRs) != 2 || p.LegacyNetwork != "traefik_proxy" || p.StackCIDR != netip.MustParsePrefix("172.16.0.0/16") ||
		len(p.StackReservedCIDRs) != 1 || len(p.Purposes) != 2 {
		t.Fatalf("%+v", p)
	}
	proxy, db := p.Purposes[0], p.Purposes[1]
	if proxy.Pattern != "{service}_proxy" || proxy.Strict || proxy.Label != "Reverse proxy" || proxy.Color != "#9b40c8" {
		t.Fatalf("proxy %+v", proxy)
	}
	if db.Pattern != "{service}-db" || !db.Strict || db.Label != "db" || db.Color != "" {
		t.Fatalf("db %+v", db)
	}
	if proxy.ServiceOf("nextcloud_proxy") != "nextcloud" || proxy.ServiceOf("_proxy") != "" || proxy.ServiceOf("nextcloud_db") != "" {
		t.Fatal("ServiceOf")
	}
	if db.NetworkOf("wiki") != "wiki-db" || db.HubOf("wiki") != "wiki-db" || proxy.HubOf("wiki") != "traefik" {
		t.Fatal("NetworkOf, HubOf")
	}
	if g := c.Graph(); g.CollapseNetworksAt != 6 || g.LinesMaxMembers != 0 {
		t.Fatalf("graph %+v", g)
	}
	if col, s := c.NetworkColor("a.example.org", "web"); col != "#112233" || s != ColorAgent {
		t.Fatalf("agent colour %q %q", col, s)
	}
	if col, s := c.NetworkColor("b.example.org", "web"); col != "#2f6fdf" || s != ColorGlobal {
		t.Fatalf("global colour %q %q", col, s)
	}
	if col, _ := c.NetworkColor("b.example.org", "db"); col != "" {
		t.Fatal("colour without setting")
	}
	if s := c.IPPlanSettings(); s.StackCIDR != "172.16.0.0/16" || len(s.Purposes) != 2 || s.Purposes[1].Pattern != "{service}-db" {
		t.Fatalf("settings as written %+v", s)
	}

	empty := configOf(t, map[string]string{GlobalPath: "sites: {}\n"})
	if p := empty.IPPlan(); p.StackCIDR.IsValid() || len(p.Purposes) != 0 || empty.Graph() != DefaultGraph {
		t.Fatal("defaults")
	}
}

func TestIPPlanRefused(t *testing.T) {
	for name, src := range map[string]string{
		"not canonical":   "ip_plan:\n  stack_cidr: 172.16.1.0/16\n",
		"stack v6":        "ip_plan:\n  stack_cidr: fd00::/64\n",
		"stack too big":   "ip_plan:\n  stack_cidr: 172.0.0.0/12\n",
		"bad forbidden":   "ip_plan:\n  forbidden_cidrs: [nothing]\n",
		"reserved v6":     "ip_plan:\n  stack_reserved_cidrs: [\"fd00::/64\"]\n",
		"legacy name":     "ip_plan:\n  legacy_network: \"a b\"\n",
		"purpose name":    "ip_plan:\n  purposes:\n    - {name: Proxy, cidr: 10.12.0.0/16}\n",
		"reserved name":   "ip_plan:\n  purposes:\n    - {name: stack, cidr: 10.12.0.0/16}\n",
		"twice":           "ip_plan:\n  purposes:\n    - {name: a, cidr: 10.12.0.0/16}\n    - {name: a, cidr: 10.13.0.0/16}\n",
		"purpose /15":     "ip_plan:\n  purposes:\n    - {name: a, cidr: 10.12.0.0/15}\n",
		"purpose /24":     "ip_plan:\n  purposes:\n    - {name: a, cidr: 10.12.0.0/24}\n",
		"no cidr":         "ip_plan:\n  purposes:\n    - {name: a}\n",
		"no service":      "ip_plan:\n  purposes:\n    - {name: a, cidr: 10.12.0.0/16, pattern: \"proxy_{hub}\"}\n",
		"service twice":   "ip_plan:\n  purposes:\n    - {name: a, cidr: 10.12.0.0/16, pattern: \"{service}{service}\"}\n",
		"pattern chars":   "ip_plan:\n  purposes:\n    - {name: a, cidr: 10.12.0.0/16, pattern: \"{service} x\"}\n",
		"other braces":    "ip_plan:\n  purposes:\n    - {name: a, cidr: 10.12.0.0/16, pattern: \"{service}_{x}\"}\n",
		"hub chars":       "ip_plan:\n  purposes:\n    - {name: a, cidr: 10.12.0.0/16, hub: \"a b\"}\n",
		"label newline":   "ip_plan:\n  purposes:\n    - {name: a, cidr: 10.12.0.0/16, label: \"a\\nb\"}\n",
		"label long":      "ip_plan:\n  purposes:\n    - {name: a, cidr: 10.12.0.0/16, label: \"" + strings.Repeat("x", 41) + "\"}\n",
		"colour":          "ip_plan:\n  purposes:\n    - {name: a, cidr: 10.12.0.0/16, color: red}\n",
		"unknown key":     "ip_plan:\n  order: [a]\n",
		"collapse 0":      "graph:\n  collapse_networks_at: 0\n",
		"lines negative":  "graph:\n  lines_max_members: -1\n",
		"graph unknown":   "graph:\n  lines: 3\n",
		"colour name":     "network_colors:\n  \"a b\": \"#000000\"\n",
		"colour value":    "network_colors:\n  web: blue\n",
		"colour unquoted": "network_colors:\n  web: #000000\n", // a comment: the value is empty
	} {
		if _, err := parseGlobal([]byte(src)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := parseAgent([]byte("ip_plan: {}\n")); err == nil {
		t.Error("ip_plan in the file of an agent")
	}
}

func TestEditIPPlan(t *testing.T) {
	src := []byte("# Settings\nsites:\n  zingst:\n    agents: [a.example.org]\n")
	s := IPPlanSettings{StackCIDR: "172.16.0.0/16", Purposes: []PurposeSettings{{Name: "proxy", CIDR: "10.12.0.0/16", Color: "#9b40c8"}}}
	out, err := SetIPPlan(src, s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(out), "# Settings") || !strings.Contains(string(out), `color: "#9b40c8"`) {
		t.Fatalf("%s", out)
	}
	c := configOf(t, map[string]string{GlobalPath: string(out)})
	if c.IPPlan().Purposes[0].Name != "proxy" || c.SiteOf["a.example.org"] != "zingst" {
		t.Fatalf("%s", out)
	}
	s.Purposes = nil
	out, err = SetIPPlan(out, s)
	if err != nil || strings.Contains(string(out), "purposes") || !strings.Contains(string(out), "stack_cidr") {
		t.Fatalf("%s %v", out, err)
	}
	out, err = SetIPPlan(out, IPPlanSettings{})
	if err != nil || strings.Contains(string(out), "ip_plan") {
		t.Fatalf("empty settings keep the key: %s %v", out, err)
	}
	if _, err := SetIPPlan(out, IPPlanSettings{StackCIDR: "x"}); err == nil {
		t.Fatal("invalid settings written")
	}
	if _, err := SetIPPlan([]byte("deploy: x\n"), s); err == nil {
		t.Fatal("edited an invalid file")
	}

	out, err = SetGraph(src, GraphSettings{CollapseNetworksAt: 4, LinesMaxMembers: 20})
	if err != nil || !strings.Contains(string(out), "collapse_networks_at: 4") {
		t.Fatalf("%s %v", out, err)
	}
	if c := configOf(t, map[string]string{GlobalPath: string(out)}); c.Graph().LinesMaxMembers != 20 {
		t.Fatal("graph not read back")
	}
	if out, err = SetGraph(out, DefaultGraph); err != nil || strings.Contains(string(out), "graph") {
		t.Fatalf("defaults keep the key: %s", out)
	}
	if _, err := SetGraph(src, GraphSettings{}); err == nil {
		t.Fatal("invalid graph settings")
	}

	out, err = SetGlobalNetworkColor(src, "web", "#AABBCC")
	if err != nil || !strings.Contains(string(out), `web: "#aabbcc"`) {
		t.Fatalf("%s %v", out, err)
	}
	out, _ = SetGlobalNetworkColor(out, "web", "#000000")
	if strings.Count(string(out), "web:") != 1 || !strings.Contains(string(out), `"#000000"`) {
		t.Fatalf("not replaced: %s", out)
	}
	out, err = SetGlobalNetworkColor(out, "web", "")
	if err != nil || strings.Contains(string(out), "network_colors") || !strings.Contains(string(out), "zingst") {
		t.Fatalf("not removed: %s %v", out, err)
	}
	agent := NewAgentFile("a.example.org")
	out, err = SetAgentNetworkColor(agent, "db_net", "#123456")
	if err != nil {
		t.Fatal(err)
	}
	if back, err := SetAgentNetworkColor(out, "db_net", ""); err != nil || strings.TrimSpace(string(back)) != strings.TrimSpace(string(agent)) {
		t.Fatalf("back to the header only: %q %v", back, err)
	}
	for _, bad := range [][2]string{{"a b", "#000000"}, {"web", "red"}} {
		if _, err := SetAgentNetworkColor(agent, bad[0], bad[1]); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
