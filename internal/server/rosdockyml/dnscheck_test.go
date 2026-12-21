package rosdockyml

import (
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
	// dnsweaver off: nothing to check.
	g2, err := SetIntegrations(g, Integrations{Sablier: true})
	if err != nil {
		t.Fatal(err)
	}
	if c := configOf(t, map[string]string{GlobalPath: string(g2)}); c.DNSCheckFor("pve") {
		t.Error("checked without dnsweaver")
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
		"dns_check:\n  servers: [" + strings.Repeat("{name: x, address: system}, ", 0) + "{name: A, address: system}, {name: B, address: system}, {name: C, address: system}, {name: D, address: system}, {name: E, address: system}, {name: F, address: system}]\n",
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
