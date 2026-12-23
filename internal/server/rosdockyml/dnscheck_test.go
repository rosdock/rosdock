package rosdockyml

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// D-162: dns_check is off unless switched on; a host can follow, switch on or switch off; with
// dnsweaver off for a host there is nothing to check.
func TestDNSCheck(t *testing.T) {
	c := configOf(t, map[string]string{})
	if d := c.DNSCheck(); d.Enabled || d.Interval != time.Hour || len(d.Servers) != 1 || d.Servers[0].Address != DNSSystem || c.DNSCheckFor("nas") {
		t.Fatalf("default: %+v", d)
	}
	g, err := SetDNSCheck([]byte("# global\n"), DNSCheck{Enabled: true, Interval: 2*time.Hour + 10*time.Minute, Servers: []DNSServer{{Name: "Heimnetz", Address: "192.168.1.1"}}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(g), "interval: 2h10m") || !strings.HasPrefix(string(g), "# global") {
		t.Errorf("%s", g)
	}
	off := false
	h, err := SetHostDNSCheck([]byte("timezone: UTC\n"), &off)
	if err != nil {
		t.Fatal(err)
	}
	c = configOf(t, map[string]string{GlobalPath: string(g), AgentPath("nas"): string(h)})
	if d := c.DNSCheck(); !d.Enabled || d.Interval != 130*time.Minute || d.Servers[0].Name != "Heimnetz" {
		t.Errorf("%+v", d)
	}
	if c.DNSCheckFor("nas") || !c.DNSCheckFor("pve") {
		t.Error("host switch")
	}
	if h, err = SetHostDNSCheck(h, nil); err != nil || strings.Contains(string(h), "dns_check") {
		t.Errorf("follow again: %v\n%s", err, h)
	}
	// dnsweaver off: the host names of the routes are still checked (D-185).
	g2, err := SetIntegrations(g, Integrations{Sablier: true})
	if err != nil {
		t.Fatal(err)
	}
	if c := configOf(t, map[string]string{GlobalPath: string(g2)}); !c.DNSCheckFor("pve") {
		t.Error("not checked without dnsweaver")
	}
	// Back to the defaults: the key goes.
	if g, err = SetDNSCheck(g, DNSCheck{Interval: time.Hour}); err != nil || strings.Contains(string(g), "dns_check") {
		t.Errorf("defaults: %v\n%s", err, g)
	}
	for _, f := range []string{"5m", "24h", "90m"} {
		if _, err := parseGlobal([]byte("dns_check:\n  interval: " + f + "\n")); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}

// D-171: the lookup by the agents is off unless switched on, with its findings off too; a host
// can follow, switch on or switch off.
func TestDNSCheckAgents(t *testing.T) {
	c := configOf(t, map[string]string{})
	if d := c.DNSCheck(); d.Agents || d.AgentFindings || c.DNSAgentFor("nas") || c.HostDNSAgent("nas") != nil {
		t.Fatalf("default: %+v", d)
	}
	g, err := SetDNSCheck([]byte("# global\n"), DNSCheck{Enabled: true, Interval: time.Hour, Servers: DefaultDNSServers, Agents: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(g), "agents:\n    enabled: true\n") || strings.Contains(string(g), "findings") {
		t.Errorf("%s", g)
	}
	off := false
	h, err := SetHostDNSAgent([]byte("timezone: UTC\n"), &off)
	if err != nil || !strings.Contains(string(h), "agent: false") {
		t.Fatalf("%v\n%s", err, h)
	}
	c = configOf(t, map[string]string{GlobalPath: string(g), AgentPath("nas"): string(h)})
	if d := c.DNSCheck(); !d.Agents || d.AgentFindings {
		t.Errorf("%+v", d)
	}
	if c.DNSAgentFor("nas") || !c.DNSAgentFor("pve") || c.DNSCheckFor("nas") != true {
		t.Error("host switch of the agent")
	}
	// The switch of the agent leaves the other keys of the host as they are.
	if h, err = SetHostDNSCheck(h, &off); err != nil || !strings.Contains(string(h), "agent: false") || !strings.Contains(string(h), "enabled: false") {
		t.Errorf("both: %v\n%s", err, h)
	}
	if h, err = SetHostDNSAgent(h, nil); err != nil || strings.Contains(string(h), "agent:") || !strings.Contains(string(h), "enabled: false") {
		t.Errorf("follow again: %v\n%s", err, h)
	}
	if g, err = SetDNSCheck(g, DNSCheck{Interval: time.Hour, Servers: DefaultDNSServers, AgentFindings: true}); err != nil || !strings.Contains(string(g), "findings: true") {
		t.Errorf("findings: %v\n%s", err, g)
	}
	if g, err = SetDNSCheck(g, DNSCheck{Interval: time.Hour, Servers: DefaultDNSServers}); err != nil || strings.Contains(string(g), "dns_check") {
		t.Errorf("defaults: %v\n%s", err, g)
	}
	if _, err := parseGlobal([]byte("dns_check:\n  agents:\n    enabled: true\n    server: 1.1.1.1\n")); err == nil {
		t.Error("an unknown key under agents was taken")
	}
}

// D-186: the names that agents of other sites look up too stand in the global file, and the
// form of the settings keeps them.
func TestDNSAlsoFrom(t *testing.T) {
	g, err := SetDNSAlsoFrom([]byte("# global\n"), "Wiki.Example.org.", []string{"pve", "nas"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(g), "also_from:\n  - name: wiki.example.org\n    agents:\n    - nas\n    - pve\n") {
		t.Errorf("%s", g)
	}
	if g, err = SetDNSAlsoFrom(g, "app.example.org", []string{"nas"}); err != nil {
		t.Fatal(err)
	}
	c := configOf(t, map[string]string{GlobalPath: string(g)})
	if d := c.DNSCheck(); d.Enabled || len(d.AlsoFrom) != 2 || d.AlsoFrom[0].Name != "app.example.org" || !slices.Equal(d.AlsoFrom[1].Agents, []string{"nas", "pve"}) {
		t.Errorf("%+v", d)
	}
	// Saving the settings of the check keeps them; so does the same list again.
	if g, err = SetDNSCheck(g, DNSCheck{Enabled: true, Interval: time.Hour, Servers: DefaultDNSServers}); err != nil || !strings.Contains(string(g), "wiki.example.org") || !strings.Contains(string(g), "enabled: true") {
		t.Fatalf("%v\n%s", err, g)
	}
	if same, err := SetDNSAlsoFrom(g, "app.example.org", []string{"nas"}); err != nil || string(same) != string(g) {
		t.Errorf("same: %v\n%s", err, same)
	}
	// None removes the name, and with the defaults the key goes.
	if g, err = SetDNSCheck(g, DNSCheck{Interval: time.Hour, Servers: DefaultDNSServers}); err != nil || !strings.Contains(string(g), "also_from") {
		t.Fatalf("off keeps them: %v\n%s", err, g)
	}
	for _, n := range []string{"wiki.example.org", "app.example.org"} {
		if g, err = SetDNSAlsoFrom(g, n, []string{}); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Contains(string(g), "dns_check") {
		t.Errorf("empty: %s", g)
	}
	// What the server refuses.
	many := make([]string, MaxDNSAlsoAgents+1)
	for i := range many {
		many[i] = fmt.Sprintf("a%02d", i)
	}
	for _, bad := range []struct {
		name   string
		agents []string
	}{{"*.example.org", []string{"nas"}}, {"nas", []string{"nas"}}, {"app.example.org", []string{"nas", "nas"}}, {"app.example.org", []string{"-x"}}, {"app.example.org", many}} {
		if _, err := SetDNSAlsoFrom([]byte(""), bad.name, bad.agents); err == nil {
			t.Errorf("taken: %+v", bad)
		}
	}
	// Written by hand, case and order are free; it reads in the form the check compares.
	c = configOf(t, map[string]string{GlobalPath: "dns_check:\n  also_from:\n    - name: App.Example.org.\n      agents: [pve, nas, pve]\n"})
	if d := c.DNSCheck(); len(d.AlsoFrom) != 1 || d.AlsoFrom[0].Name != "app.example.org" || !slices.Equal(d.AlsoFrom[0].Agents, []string{"nas", "pve"}) {
		t.Errorf("by hand: %+v", d.AlsoFrom)
	}
	for _, y := range []string{
		"dns_check:\n  also_from:\n    - name: '*.example.org'\n      agents: [nas]\n",
		"dns_check:\n  also_from:\n    - name: app.example.org\n      agents: []\n",
		"dns_check:\n  also_from:\n    - name: app.example.org\n      agents: [-nas]\n",
		"dns_check:\n  also_from:\n    - name: app.example.org\n      agents: [nas]\n    - name: App.example.org\n      agents: [pve]\n",
	} {
		if _, err := parseGlobal([]byte(y)); err == nil {
			t.Errorf("taken:\n%s", y)
		}
	}
}

func TestDNSCheckRefuses(t *testing.T) {
	for _, src := range []string{
		"dns_check:\n  interval: 4m\n",
		"dns_check:\n  interval: 25h\n",
		"dns_check:\n  interval: soon\n",
		"dns_check:\n  servers: [{name: A, address: dns.example.org}]\n",
		"dns_check:\n  servers: [{name: A, address: '1.1.1.1:0'}]\n",
		"dns_check:\n  servers: [{name: A, address: 'fe80::1%eth0'}]\n",
		"dns_check:\n  servers: [{name: '', address: system}]\n",
		"dns_check:\n  servers: [{name: A, address: system}, {name: a, address: 1.1.1.1}]\n",
		"dns_check:\n  servers: [{name: A, address: system, target: 'a b'}]\n",
		"dns_check:\n  servers: [{name: A, address: system, findings: maybe}]\n",
		"dns_check:\n  servers: [{name: A, address: system, other: 1}]\n",
		"dns_check:\n  servers: [{name: A, address: system}, {name: B, address: system}, {name: C, address: system}, {name: D, address: system}, {name: E, address: system}, {name: F, address: system}]\n",
		"dns_check:\n  enabled: maybe\n",
		"dns_check:\n  other: 1\n",
	} {
		if _, err := parseGlobal([]byte(src)); err == nil {
			t.Errorf("%q taken", src)
		}
	}
	for a, ok := range map[string]bool{"system": true, "192.168.1.1": true, "[fd00::1]:5353": true, "fd00::1": true, "1.1.1.1:53": true, "x": false, "": false,
		"127.0.0.11": true, "0.0.0.0": false, "[::]:53": false, "224.0.0.251:5353": false, "ff02::fb": false,
		"255.255.255.255": false, "::ffff:255.255.255.255": false, "::ffff:0.0.0.0": false, "1.1.1.1:0": false, "fe80::1%eth0": false,
		// DNS over TLS and HTTPS.
		"tls://1.1.1.1": true, "tls://dns.quad9.net": true, "tls://dns.quad9.net:8853": true, "tls://[fd00::1]:853": true, "tls://fd00::1": true,
		"tls://": false, "tls://0.0.0.0": false, "tls://dns.quad9.net:0": false, "tls://-bad.example": false, "tls://a b": false, "tls://[1.1.1.1]": false,
		"tls://dns.example.org:853/x": false, "tls://1.2.3": false,
		"https://dns.quad9.net/dns-query": true, "https://cloudflare-dns.com": true, "https://192.168.1.1:8443/dns-query": true, "https://[fd00::1]/q": true,
		"http://dns.quad9.net/dns-query": false, "https://user:pw@dns.quad9.net/": false, "https://dns.quad9.net/dns-query?dns=x": false,
		"https://dns.quad9.net/dns-query#x": false, "https://dns.quad9.net/{?dns}": false, "https://0.0.0.0/": false, "https://": false,
		"https://dns.quad9.net/a/../b": false, "https://dns.quad9.net/a%2fb": false} {
		if _, err := ParseDNSServer(a); (err == nil) != ok {
			t.Errorf("%q: %v", a, err)
		}
	}
	for a, want := range map[string]string{"1.1.1.1": "1.1.1.1:53", "[fd00::1]:5353": "[fd00::1]:5353", "tls://1.1.1.1": "tls://1.1.1.1:853",
		"tls://DNS.Quad9.net": "tls://dns.quad9.net:853", "tls://[fd00::1]:8853": "tls://[fd00::1]:8853", "https://cloudflare-dns.com": "https://cloudflare-dns.com/dns-query",
		"https://dns.quad9.net:443/dns-query": "https://dns.quad9.net/dns-query", "https://[fd00::1]:8443/q": "https://[fd00::1]:8443/q", "system": ""} {
		if e, err := ParseDNSServer(a); err != nil || e.String() != want {
			t.Errorf("%q: %q %v, want %q", a, e.String(), err, want)
		}
	}
	for tg, ok := range map[string]bool{"": true, "192.168.1.10": true, "fd00::10": true, "proxy.example.org": true, "proxy.example.org.": true,
		"_dmarc.example.org": true, "0.0.0.0": false, "a b": false, "*.example.org": false, "x..y": false} {
		if ValidDNSTarget(tg) != ok {
			t.Errorf("target %q", tg)
		}
	}
	if _, err := parseAgent([]byte("dns_check:\n  enabled: false\n")); err != nil {
		t.Error(err)
	}
	if _, err := parseAgent([]byte("dns_check:\n  servers: []\n")); err == nil {
		t.Error("servers in the file of a host")
	}
}

// D-162: up to five DNS servers, each with a target and a switch of findings, on for the first
// one and off for the others unless the file says; a host leaves some of them out.
func TestDNSCheckServers(t *testing.T) {
	list := []DNSServer{
		{Name: "Heimnetz", Address: "192.168.1.1", Findings: true},
		{Name: "Öffentlich", Address: "https://dns.quad9.net/dns-query", Target: "203.0.113.9"},
		{Name: "Router", Address: "tls://dns.example.org", Findings: true},
	}
	g, err := SetDNSCheck([]byte("# global\n"), DNSCheck{Enabled: true, Interval: time.Hour, Servers: list})
	if err != nil {
		t.Fatal(err)
	}
	// Only what differs from the defaults is written: the first finds by default, the others not.
	if strings.Count(string(g), "findings:") != 1 || !strings.Contains(string(g), "target: 203.0.113.9") {
		t.Errorf("%s", g)
	}
	c := configOf(t, map[string]string{GlobalPath: string(g)})
	if d := c.DNSCheck(); !slices.Equal(d.Servers, list) {
		t.Errorf("%+v", d.Servers)
	}
	h, err := SetHostDNSSkip([]byte("timezone: UTC\n"), []string{"Öffentlich"})
	if err != nil {
		t.Fatal(err)
	}
	on := true
	if h, err = SetHostDNSCheck(h, &on); err != nil {
		t.Fatal(err)
	}
	c = configOf(t, map[string]string{GlobalPath: string(g), AgentPath("nas"): string(h)})
	if !slices.Equal(c.HostDNSSkip("nas"), []string{"Öffentlich"}) || c.HostDNSCheck("nas") == nil || !c.DNSCheckFor("nas") {
		t.Errorf("host: %s", h)
	}
	// The switch back to global keeps the list, the empty list keeps the switch; both gone, the key goes.
	if h, err = SetHostDNSCheck(h, nil); err != nil || !strings.Contains(string(h), "skip:") {
		t.Errorf("%v\n%s", err, h)
	}
	if h, err = SetHostDNSSkip(h, nil); err != nil || strings.Contains(string(h), "dns_check") {
		t.Errorf("%v\n%s", err, h)
	}
	for _, skip := range [][]string{{""}, {"a", "A"}, {" x"}, {"1", "2", "3", "4", "5", "6"}} {
		if _, err := SetHostDNSSkip([]byte("timezone: UTC\n"), skip); err == nil {
			t.Errorf("skip %q taken", skip)
		}
	}
	if _, err := parseAgent([]byte("dns_check:\n  skip: [Öffentlich, Router]\n")); err != nil {
		t.Error(err)
	}
}

// D-162: a host has a target for its names and names entered by hand, each with a target of its
// own or none; the other keys of dns_check stay, without anything the key goes.
func TestDNSCheckNames(t *testing.T) {
	off := false
	h, err := SetHostDNSCheck([]byte("timezone: UTC\n"), &off)
	if err != nil {
		t.Fatal(err)
	}
	names := []DNSName{{Name: "nas.home.example"}, {Name: "Fotos.Example.org.", Target: "proxy.home.example"}, {Name: "_dmarc.example.org", Target: "fd00::1"}}
	if h, err = SetHostDNSNames(h, "192.168.1.20", names); err != nil {
		t.Fatal(err)
	}
	c := configOf(t, map[string]string{AgentPath("nas"): string(h)})
	if c.HostDNSTarget("nas") != "192.168.1.20" || !slices.Equal(c.HostDNSNames("nas"), names) || c.HostDNSCheck("nas") == nil || *c.HostDNSCheck("nas") {
		t.Errorf("host: %s", h)
	}
	if c.HostDNSTarget("pve") != "" || c.HostDNSNames("pve") != nil {
		t.Error("a host without the key")
	}
	// The same again changes nothing.
	if h2, err := SetHostDNSNames(h, "192.168.1.20", names); err != nil || string(h2) != string(h) {
		t.Errorf("again: %v\n%s", err, h2)
	}
	// Without target and names the switch stays; without the switch too the key goes.
	if h, err = SetHostDNSNames(h, "", []DNSName{}); err != nil || !strings.Contains(string(h), "enabled: false") || strings.Contains(string(h), "names") {
		t.Errorf("%v\n%s", err, h)
	}
	if h, err = SetHostDNSCheck(h, nil); err != nil || strings.Contains(string(h), "dns_check") {
		t.Errorf("%v\n%s", err, h)
	}
	if _, err := parseAgent([]byte("dns_check:\n  target: 10.0.0.2\n  names:\n    - name: a.example\n    - {name: b.example, target: c.example}\n")); err != nil {
		t.Error(err)
	}
}

func TestDNSCheckNamesRefused(t *testing.T) {
	many := make([]DNSName, MaxDNSNames+1)
	for i := range many {
		many[i].Name = fmt.Sprintf("n%d.example", i)
	}
	for _, c := range []struct {
		target string
		names  []DNSName
	}{
		{"", many},
		{"not a target!", nil},
		{"", []DNSName{{Name: "nas"}}},
		{"", []DNSName{{Name: "*.example.org"}}},
		{"", []DNSName{{Name: ""}}},
		{"", []DNSName{{Name: "a b.example"}}},
		{"", []DNSName{{Name: "a.example"}, {Name: "A.example."}}},
		{"", []DNSName{{Name: "a.example", Target: "http://x"}}},
	} {
		if _, err := SetHostDNSNames([]byte("timezone: UTC\n"), c.target, c.names); err == nil {
			t.Errorf("%q %v taken", c.target, c.names)
		}
	}
	for _, src := range []string{
		"dns_check:\n  names:\n    - name: nas\n",
		"dns_check:\n  target: 'a b'\n",
		"dns_check:\n  names:\n    - name: a.example\n      color: red\n",
	} {
		if _, err := parseAgent([]byte(src)); err == nil {
			t.Errorf("taken: %s", src)
		}
	}
	if _, err := SetHostDNSNames([]byte("timezone: UTC\n"), "", many[:MaxDNSNames]); err != nil {
		t.Errorf("%d names: %v", MaxDNSNames, err)
	}
}
