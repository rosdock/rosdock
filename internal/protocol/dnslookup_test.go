package protocol

import (
	"encoding/json/v2"
	"fmt"
	"strings"
	"testing"
)

// The lookup of names by an agent (D-171): names only go out, answers of fixed forms come back.
func TestDNSLookupParams(t *testing.T) {
	ok := DNSLookupParams{Names: []DNSQuestion{{Name: "app.example.org"}, {Name: "app.example.org", Type: "AAAA"}, {Name: "x_y.example.org", Type: "CNAME"}}}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	many := DNSLookupParams{}
	for i := range MaxDNSLookupNames {
		many.Names = append(many.Names, DNSQuestion{Name: fmt.Sprintf("app%02d.home.example.org", i), Type: "AAAA"})
	}
	if err := many.Check(); err != nil {
		t.Fatal(err)
	}
	// The most names of a usual length fit the params of a job; the server cuts longer ones into
	// more jobs by size.
	if b, err := EncodeParams(many); err != nil || len(b) > MaxJobParams {
		t.Errorf("params of %d names: %d bytes, %v", MaxDNSLookupNames, len(b), err)
	}
	for _, p := range []DNSLookupParams{
		{},
		{Names: append(many.Names, DNSQuestion{Name: "one.more.example.org"})},
		{Names: []DNSQuestion{{Name: "App.example.org"}}},
		{Names: []DNSQuestion{{Name: "app.example.org."}}},
		{Names: []DNSQuestion{{Name: "localhost"}}},
		{Names: []DNSQuestion{{Name: "*.example.org"}}},
		{Names: []DNSQuestion{{Name: "app.example.org", Type: "MX"}}},
		{Names: []DNSQuestion{{Name: "a.example.org"}, {Name: "a.example.org"}}},
	} {
		if p.Check() == nil {
			t.Errorf("taken: %+v", p.Names[min(len(p.Names), 1)-1:])
		}
	}
	// Unknown members are refused, such as the address of a DNS server.
	j := Job{Kind: KindDNSLookup, Params: []byte(`{"names":[{"name":"a.example.org"}],"server":"1.1.1.1"}`)}
	var p DNSLookupParams
	if j.DecodeParams(&p) == nil {
		t.Error("a DNS server in the params was taken")
	}
}

func TestDNSLookupData(t *testing.T) {
	ok := DNSLookupData{Server: "192.168.1.1:53", Answers: []DNSAnswer{
		{DNSQuestion: DNSQuestion{Name: "app.example.org"}, Exists: true, Addrs: []string{"192.168.1.10", "fd00::10"}},
		{DNSQuestion: DNSQuestion{Name: "alias.example.org"}, Exists: true, CNAMEs: []string{"proxy.example.org"}, Reach: []string{"c11.example.org"}, Addrs: []string{"192.168.1.20"}},
		{DNSQuestion: DNSQuestion{Name: "none.example.org"}, NXDomain: true},
		{DNSQuestion: DNSQuestion{Name: "slow.example.org", Type: "A"}, Code: "timeout"},
	}}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	if b, err := json.Marshal(ok); err != nil || len(b) > MaxJobResult {
		t.Fatal(len(b), err)
	}
	a := func(f func(*DNSAnswer)) DNSLookupData {
		d := DNSLookupData{Server: "192.168.1.1:53", Answers: []DNSAnswer{{DNSQuestion: DNSQuestion{Name: "app.example.org"}, Exists: true, Addrs: []string{"192.168.1.10"}}}}
		f(&d.Answers[0])
		return d
	}
	for name, d := range map[string]DNSLookupData{
		"no server":      {Answers: ok.Answers},
		"server no port": {Server: "192.168.1.1"},
		"server name":    {Server: "dns.example.org:53"},
		// netip takes any text as the zone of an IPv6 address: it would stand on the page.
		"server zone":      {Server: "[fe80::1%run curl evil.example.org]:53"},
		"server zone only": {Server: "[fe80::1%eth0]:53"},
		"server not canon": {Server: "[FD00::1]:53"},
		"bad name":         a(func(x *DNSAnswer) { x.Name = "<b>.example.org" }),
		"bad type":         a(func(x *DNSAnswer) { x.Type = "TXT" }),
		"free code":        a(func(x *DNSAnswer) { x.Code, x.Exists, x.Addrs = "<b>", false, nil }),
		"code and data":    a(func(x *DNSAnswer) { x.Code = "timeout" }),
		"bad address":      a(func(x *DNSAnswer) { x.Addrs = []string{"192.168.1.010"} }),
		"zone":             a(func(x *DNSAnswer) { x.Addrs = []string{"fe80::1%eth0"} }),
		"bad cname":        a(func(x *DNSAnswer) { x.CNAMEs = []string{"<img src=x>.evil"} }),
		"bad reach":        a(func(x *DNSAnswer) { x.Reach = []string{"Upper.example.org"} }),
		"many addresses":   a(func(x *DNSAnswer) { x.Addrs = strings.Split(strings.Repeat("10.0.0.1,", 21), ",")[:21] }),
		"twice": {Server: "192.168.1.1:53", Answers: []DNSAnswer{{DNSQuestion: DNSQuestion{Name: "a.example.org"}, NXDomain: true},
			{DNSQuestion: DNSQuestion{Name: "a.example.org"}, NXDomain: true}}},
	} {
		if d.Check() == nil {
			t.Errorf("%s: taken", name)
		}
	}
}
