package rosdockyml

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

const machinesYAML = `sites:
  zingst:
    agents: [a.example.org, c.example.org]
    machines:
      pve1:
        guests:
          - {name: backup, kind: lxc, vmid: 103}
  berlin:
    agents: [d.example.org]
machines:
  pve2:
    site: berlin
  nas:
    guests: []
`

func TestMachines(t *testing.T) {
	c := configOf(t, map[string]string{
		GlobalPath:                 machinesYAML,
		AgentPath("a.example.org"): "machine:\n  name: pve1\n  kind: vm\n  vmid: 101\n",
		AgentPath("b.example.org"): "machine:\n  name: pve2\n  kind: lxc\n",       // no sites entry: site from the machine
		AgentPath("c.example.org"): "machine:\n  name: pve2\n",                    // sites says zingst, machine says berlin
		AgentPath("d.example.org"): "machine:\n  name: gone\n",                    // unknown machine
		AgentPath("e.example.org"): "machine:\n  name: pve1\n  vmid: 103\n",       // the vmid of a guest
		AgentPath("f.example.org"): "machine:\n  name: nas\n  kind: bare-metal\n", // machine without site
	})
	if len(c.Machines) != 3 || c.Machines["pve1"].Site != "zingst" || !c.Machines["pve1"].InSite || c.Machines["pve2"].Site != "berlin" ||
		c.Machines["pve1"].Guests[0].VMID != 103 {
		t.Fatalf("machines %+v", c.Machines)
	}
	for agent, want := range map[string]string{"a.example.org": "zingst", "b.example.org": "berlin", "c.example.org": "berlin",
		"d.example.org": "berlin", "f.example.org": ""} {
		if c.SiteOf[agent] != want {
			t.Errorf("site of %s: %q, want %q", agent, c.SiteOf[agent], want)
		}
	}
	if c.ScopeSite("c.example.org") != "" || c.ScopeSite("b.example.org") != "berlin" || c.ScopeSite("a.example.org") != "zingst" {
		t.Fatal("scope site: a contradiction must not count for any token (D-98)")
	}
	if m := c.MachineOf["a.example.org"]; m.Name != "pve1" || m.Kind != KindVM || m.VMID != 101 {
		t.Fatalf("machine of a %+v", m)
	}
	if got := c.AgentsOfMachine("pve2"); !slices.Equal(got, []string{"b.example.org", "c.example.org"}) {
		t.Fatalf("agents of pve2: %v", got)
	}
	codes := map[string]map[string]string{}
	for _, n := range c.Notes {
		codes[n.Code] = n.Params
	}
	if p := codes[NoteSiteConflict]; p["agent"] != "c.example.org" || p["site"] != "zingst" || p["machine_site"] != "berlin" {
		t.Errorf("site conflict %v", p)
	}
	if p := codes[NoteMachineUnknown]; p["agent"] != "d.example.org" || p["machine"] != "gone" {
		t.Errorf("unknown machine %v", p)
	}
	if p := codes[NoteVMIDTwice]; p["vmid"] != "103" || p["first"] != "backup" || p["second"] != "e.example.org" {
		t.Errorf("vmid twice %v", p)
	}
	if len(c.Notes) != 3 {
		t.Errorf("notes %+v", c.Notes)
	}
	if !slices.Equal(c.Sites, []string{"berlin", "zingst"}) {
		t.Fatalf("sites %v", c.Sites)
	}

	// A machine in two places: the global entry counts, the other is a note (D-81).
	twice := configOf(t, map[string]string{GlobalPath: "machines:\n  pve1:\n    site: x\nsites:\n  y:\n    machines:\n      pve1: {}\n"})
	if twice.Machines["pve1"].Site != "x" || len(twice.Notes) != 1 || twice.Notes[0].Code != NoteMachineTwice ||
		twice.Notes[0].Params["second"] != "sites.y.machines" {
		t.Fatalf("%+v %+v", twice.Machines, twice.Notes)
	}
	// The site of a machine is a site even without a sites entry.
	if c := configOf(t, map[string]string{GlobalPath: "machines:\n  pve1:\n    site: x\n"}); !slices.Equal(c.Sites, []string{"x"}) {
		t.Fatalf("sites %v", c.Sites)
	}
}

func TestMachinesRefused(t *testing.T) {
	for name, src := range map[string]string{
		"machine name":     "machines:\n  PVE1: {}\n",
		"site name":        "machines:\n  pve1:\n    site: Zingst\n",
		"other site":       "sites:\n  a:\n    machines:\n      pve1:\n        site: b\n",
		"guest name":       "machines:\n  pve1:\n    guests:\n      - {name: \"a b\"}\n",
		"guest kind":       "machines:\n  pve1:\n    guests:\n      - {name: a, kind: docker}\n",
		"guest bare metal": "machines:\n  pve1:\n    guests:\n      - {name: a, kind: bare-metal}\n",
		"vmid low":         "machines:\n  pve1:\n    guests:\n      - {name: a, vmid: 99}\n",
		"vmid twice":       "machines:\n  pve1:\n    guests:\n      - {name: a, vmid: 101}\n      - {name: b, vmid: 101}\n",
		"guest twice":      "machines:\n  pve1:\n    guests:\n      - {name: a}\n      - {name: a}\n",
		"prometheus":       "machines:\n  pve1:\n    prometheus:\n      match: x\n", // A5
		"unknown":          "machines:\n  pve1:\n    owner: me\n",
	} {
		if _, err := parseGlobal([]byte(src)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for name, src := range map[string]string{
		"no name":         "machine:\n  kind: vm\n",
		"bad name":        "machine:\n  name: Pve1\n",
		"kind":            "machine:\n  name: pve1\n  kind: kvm\n",
		"bare metal vmid": "machine:\n  name: pve1\n  kind: bare-metal\n  vmid: 101\n",
		"vmid":            "machine:\n  name: pve1\n  vmid: 1000000000\n",
	} {
		if _, err := parseAgent([]byte(src)); err == nil {
			t.Errorf("agent %s: accepted", name)
		}
	}
}

// TestMachineNames: a host name with dots fits as the name of a machine and of a site (issue
// #28); capitals stay refused, the UI writes them in lowercase.
func TestMachineNames(t *testing.T) {
	src := "sites:\n  zuhause.lan:\n    machines:\n      henry.example.org:\n        guests:\n          - {name: web, kind: vm, vmid: 101}\n"
	c := configOf(t, map[string]string{GlobalPath: src})
	if m, ok := c.Machines["henry.example.org"]; !ok || m.Site != "zuhause.lan" {
		t.Fatalf("%+v", c.Machines)
	}
	for _, name := range []string{"henry.example.org", "pve-01.lan", "a.b_c-d", "0.1"} {
		if !SitePattern.MatchString(name) {
			t.Errorf("%s: refused", name)
		}
	}
	for _, name := range []string{"Henry.example.org", ".lan", "-a", "_a", "a b", "a/b", strings.Repeat("a", 64)} {
		if SitePattern.MatchString(name) {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := parseAgent([]byte("machine:\n  name: henry.example.org\n  kind: bare-metal\n")); err != nil {
		t.Fatal(err)
	}
}

func TestEditMachines(t *testing.T) {
	src := []byte("# Machines\n" + machinesYAML)
	// A new machine goes into machines.
	out, err := SetMachine(src, "pve3", MachineSettings{Site: "zingst", Guests: []Guest{{Name: "web", Kind: KindVM, VMID: 120}}})
	if err != nil {
		t.Fatal(err)
	}
	c := configOf(t, map[string]string{GlobalPath: string(out)})
	if m := c.Machines["pve3"]; m.Site != "zingst" || m.InSite || len(m.Guests) != 1 || !strings.HasPrefix(string(out), "# Machines") {
		t.Fatalf("%s", out)
	}
	// A machine under a site stays there while its site stays.
	out, err = SetMachine(out, "pve1", MachineSettings{Site: "zingst"})
	if err != nil {
		t.Fatal(err)
	}
	c = configOf(t, map[string]string{GlobalPath: string(out)})
	if m := c.Machines["pve1"]; !m.InSite || m.Site != "zingst" || len(m.Guests) != 0 || !strings.Contains(string(out), "pve1: {}") {
		t.Fatalf("in place: %+v\n%s", m, out)
	}
	// Without a site it leaves the block too (A4.2 review: it kept the site of the block).
	if none, err := SetMachine(out, "pve1", MachineSettings{}); err != nil {
		t.Fatal(err)
	} else if m := configOf(t, map[string]string{GlobalPath: string(none)}).Machines["pve1"]; m.InSite || m.Site != "" {
		t.Fatalf("without site: %+v\n%s", m, none)
	}
	// A machine written in three places keeps one copy (A4.2 review: the others stayed,
	// and which one changed hung on the order of a map).
	twice := "sites:\n  berlin:\n    machines:\n      pve5: {}\n  zingst:\n    machines:\n      pve5: {}\nmachines:\n  pve5: {}\n"
	if c := configOf(t, map[string]string{GlobalPath: twice}); len(c.Notes) != 2 {
		t.Fatalf("notes before: %+v", c.Notes)
	}
	for _, site := range []string{"zingst", "berlin", "", "rostock"} {
		one, err := SetMachine([]byte(twice), "pve5", MachineSettings{Site: site})
		if err != nil {
			t.Fatal(err)
		}
		c := configOf(t, map[string]string{GlobalPath: string(one)})
		m := c.Machines["pve5"]
		if len(c.Notes) != 0 || m.Site != site || m.InSite != (site == "zingst" || site == "berlin") || strings.Count(string(one), "pve5") != 1 {
			t.Fatalf("%q: %+v %+v\n%s", site, m, c.Notes, one)
		}
	}
	// With another site it moves to machines.
	out, err = SetMachine(out, "pve1", MachineSettings{Site: "berlin"})
	if err != nil {
		t.Fatal(err)
	}
	c = configOf(t, map[string]string{GlobalPath: string(out)})
	if m := c.Machines["pve1"]; m.InSite || m.Site != "berlin" || len(c.Notes) != 0 {
		t.Fatalf("moved: %+v %+v\n%s", m, c.Notes, out)
	}
	if _, err := SetMachine(out, "Bad", MachineSettings{}); err == nil {
		t.Fatal("bad name")
	}
	if _, err := SetMachine(out, "pve4", MachineSettings{Guests: []Guest{{Name: "a"}, {Name: "a"}}}); err == nil {
		t.Fatal("guest twice")
	}
	if _, err := DeleteMachine(out, "pve1", []string{"a.example.org"}); !errors.Is(err, ErrMachineInUse) {
		t.Fatalf("deleted a machine in use: %v", err)
	}
	out, err = DeleteMachine(out, "pve1", nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err = DeleteMachine(out, "pve2", nil)
	if err != nil {
		t.Fatal(err)
	}
	c = configOf(t, map[string]string{GlobalPath: string(out)})
	if _, ok := c.Machines["pve1"]; ok || len(c.Machines) != 2 {
		t.Fatalf("%s", out)
	}
	// A machine under a site can be deleted too.
	out, err = DeleteMachine([]byte(machinesYAML), "pve1", nil)
	if err != nil || strings.Contains(string(out), "pve1") || strings.Contains(string(out), "backup") {
		t.Fatalf("%s %v", out, err)
	}

	agent := NewAgentFile("a.example.org")
	out, err = SetAgentMachine(agent, AgentMachine{Name: "pve1", Kind: KindLXC, VMID: 102})
	if err != nil {
		t.Fatal(err)
	}
	if a, err := parseAgent(out); err != nil || a.Machine == nil || a.Machine.VMID != 102 || !strings.HasPrefix(string(out), "# rosdock") {
		t.Fatalf("%s %v", out, err)
	}
	if _, err := SetAgentMachine(agent, AgentMachine{Name: "pve1", Kind: KindBareMetal, VMID: 102}); err == nil {
		t.Fatal("vmid for bare metal")
	}
	back, err := ClearAgentMachine(out)
	if err != nil || strings.Contains(string(back), "machine") || !strings.HasPrefix(string(back), "# rosdock") {
		t.Fatalf("%q %v", back, err)
	}
}
