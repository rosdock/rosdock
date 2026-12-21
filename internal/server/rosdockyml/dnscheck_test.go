package rosdockyml

import (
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
		"dns_check:\n  servers: [{name: A, address: 'tls://1.1.1.1'}]\n",
		"dns_check:\n  servers: [{name: A, address: '1.1.1.1:0'}]\n",
		"dns_check:\n  servers: [{name: A, address: 'fe80::1%eth0'}]\n",
		"dns_check:\n  servers: [{name: '', address: system}]\n",
		"dns_check:\n  servers: [{name: A, address: system}, {name: B, address: 1.1.1.1}]\n",
		"dns_check:\n  enabled: maybe\n",
		"dns_check:\n  other: 1\n",
	} {
		if _, err := parseGlobal([]byte(src)); err == nil {
			t.Errorf("%q taken", src)
		}
	}
	for a, ok := range map[string]bool{"system": true, "192.168.1.1": true, "[fd00::1]:5353": true, "fd00::1": true, "1.1.1.1:53": true, "x": false, "": false,
		"127.0.0.11": true, "0.0.0.0": false, "[::]:53": false, "224.0.0.251:5353": false, "ff02::fb": false,
		"255.255.255.255": false, "::ffff:255.255.255.255": false, "::ffff:0.0.0.0": false, "1.1.1.1:0": false, "fe80::1%eth0": false} {
		if _, err := DNSServerAddr(a); (err == nil) != ok {
			t.Errorf("%q: %v", a, err)
		}
	}
	if _, err := parseAgent([]byte("dns_check:\n  enabled: false\n")); err != nil {
		t.Error(err)
	}
	if _, err := parseAgent([]byte("dns_check:\n  servers: []\n")); err == nil {
		t.Error("servers in the file of a host")
	}
}
