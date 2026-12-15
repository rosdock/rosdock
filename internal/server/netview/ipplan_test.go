package netview

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
)

func TestIPPlanNumbers(t *testing.T) {
	cfg := config(t, plan, nil)
	m := Build("h", sample(), cfg, nil)
	p := BuildIPPlan(m, cfg)
	nrs := map[int]Row{}
	for _, r := range p.Rows {
		nrs[r.Number] = r
	}
	// 10.12.0.0/16: the number is the third octet; 10.13.16.0/20: counted from 10.13.16.0, so
	// 10.13.17.0/24 is number 1, not 17 (D-95).
	if r := nrs[1]; len(r.Cells) != 2 || r.Cells[0].Network != "wiki-db" || r.Cells[1].Network != "socketproxy_traefik" || r.Service != "traefik" && r.Service != "wiki" {
		t.Errorf("row 1 %+v", r)
	}
	if r := nrs[2]; r.Service != "nextcloud" || r.Cells[0].Purpose != "web" || r.Cells[0].Subnet != "10.12.2.0/24" {
		t.Errorf("row 2 %+v", r)
	}
	if _, ok := nrs[17]; ok {
		t.Error("number from the third octet")
	}
	if r := nrs[4]; r.Service != "oddnet" || r.Cells[0].Service != "" {
		t.Errorf("a name that does not match the pattern: %+v", r)
	}
	// The smallest range (/20) has the numbers 1 to 15; 1 to 4 are in use.
	if p.MaxNumber != 15 || p.NextNumber != 5 {
		t.Errorf("max %d next %d", p.MaxNumber, p.NextNumber)
	}
	if !slices.Equal(p.ServiceNumbers["nextcloud"], []int{2}) || !slices.Equal(p.ServiceNumbers["wiki"], []int{1, 3}) {
		t.Errorf("service numbers %v", p.ServiceNumbers)
	}
	if len(p.Networks) != len(m.Networks) {
		t.Error("network names for the planner")
	}
}

func TestStackGrid(t *testing.T) {
	cfg := config(t, plan, nil)
	g := BuildIPPlan(Build("h", sample(), cfg, nil), cfg).Stack
	if g == nil || g.Cells != 256 || g.CIDR != "172.16.0.0/16" || !slices.Equal(g.Reserved, []int{0}) {
		t.Fatalf("%+v", g)
	}
	if len(g.Used) != 2 || g.Used[0].Index != 5 || g.Used[0].Networks[0].Name != "nextcloud_default" || g.Used[1].Index != 9 {
		t.Fatalf("used %+v", g.Used)
	}
	// Counting on from the lowest /24 in use in the range: the reserved .0, then .5.
	if g.NextFree != "172.16.1.0/24" {
		t.Fatalf("next free %s", g.NextFree)
	}
	// A /20 marks all of its blocks; the next free one comes after it.
	objs := sample()
	objs.Networks = append(objs.Networks, net("big", "", "172.16.0.0/20"))
	g = BuildIPPlan(Build("h", objs, cfg, nil), cfg).Stack
	if g.NextFree != "172.16.16.0/24" || len(g.Used) != 16 {
		t.Fatalf("after a /20: %s %d", g.NextFree, len(g.Used))
	}
	// Full range wraps around and ends with none.
	cfg = config(t, "ip_plan:\n  stack_cidr: 172.16.4.0/23\n", nil)
	objs = &protocol.StateObjects{Networks: []protocol.Network{net("a", "", "172.16.5.0/24")}}
	if g := BuildIPPlan(Build("h", objs, cfg, nil), cfg).Stack; g.NextFree != "172.16.4.0/24" {
		t.Fatalf("wrap: %s", g.NextFree)
	}
	objs.Networks = append(objs.Networks, net("b", "", "172.16.4.0/24"))
	if g := BuildIPPlan(Build("h", objs, cfg, nil), cfg).Stack; g.NextFree != "" {
		t.Fatalf("full: %s", g.NextFree)
	}
	if p := BuildIPPlan(Build("h", objs, config(t, "", nil), nil), config(t, "", nil)); p.Stack != nil || p.Legacy != nil || p.NextNumber != 0 {
		t.Fatal("without settings: no grid, no progress (D-95)")
	}
}

// The subnets come from Docker of the host (TB6): huge ones and many networks with the same
// subnet cost no more than the cells of the range, and a cell names at most a few networks.
func TestStackGridHostile(t *testing.T) {
	cfg := config(t, "ip_plan:\n  stack_cidr: 10.0.0.0/14\n  stack_reserved_cidrs: [0.0.0.0/1]\n", nil)
	objs := &protocol.StateObjects{}
	for i := range protocol.MaxNetworks {
		n := net(fmt.Sprintf("n%04d", i), "", "0.0.0.0/1")
		for k := 1; k < protocol.MaxSmallList; k++ {
			n.Subnets = append(n.Subnets, protocol.Subnet{Subnet: fmt.Sprintf("%d.0.0.0/%d", k, 1+k%8)})
		}
		objs.Networks = append(objs.Networks, n)
	}
	start := time.Now()
	g := BuildIPPlan(Build("h", objs, cfg, nil), cfg).Stack
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
	if g.Cells != 1024 || len(g.Used) != 1024 || len(g.Reserved) != 1024 || g.NextFree != "" {
		t.Fatalf("cells %d, used %d, reserved %d, next %q", g.Cells, len(g.Used), len(g.Reserved), g.NextFree)
	}
	c := g.Used[0]
	if len(c.Networks) != maxCellNetworks || c.Networks[0].Name != "n0000" || c.More == 0 {
		t.Fatalf("cell %d networks, %d more", len(c.Networks), c.More)
	}
	// A /0 covers the range too.
	objs = &protocol.StateObjects{Networks: []protocol.Network{net("all", "", "0.0.0.0/0")}}
	if g := BuildIPPlan(Build("h", objs, cfg, nil), cfg).Stack; len(g.Used) != 1024 || g.Used[0].More != 0 {
		t.Fatalf("/0: used %d", len(g.Used))
	}
}

// D-96: done is who left the old network for a hub network; entries and hubs do not count.
func TestLegacy(t *testing.T) {
	cfg := config(t, plan, nil)
	l := BuildIPPlan(Build("h", sample(), cfg, nil), cfg).Legacy
	if l == nil || l.Network != "traefik_proxy" {
		t.Fatal(l)
	}
	if !slices.Equal(l.Open, []string{"wiki"}) || !slices.Equal(l.Done, []string{"nextcloud", "odd1", "odd2"}) || l.Percent != 75 {
		t.Fatalf("%+v", l)
	}
}
