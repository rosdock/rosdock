package hostrun

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/rosdock/rosdock/internal/dnsq"
	"github.com/rosdock/rosdock/internal/dnsq/dnsqtest"
	"github.com/rosdock/rosdock/internal/protocol"
)

// D-171: the agent looks the names up at the DNS server its system names, never at one the job
// names, and answers in the form of the protocol.
func TestDNSLookup(t *testing.T) {
	fake := &dnsqtest.Server{Zone: dnsqtest.TestZone}
	addr := fake.Start(t)
	dir := t.TempDir()
	resolv := filepath.Join(dir, "resolv.conf")
	if err := os.WriteFile(resolv, []byte("# Docker\nnameserver 192.0.2.53\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var asked []string
	query := func(ctx context.Context, server, name string, typ dnsmessage.Type) dnsq.Answer {
		mu.Lock()
		asked = append(asked, server)
		mu.Unlock()
		return dnsq.Query(ctx, addr, name, typ) // the fake stands in for the DNS server of the system
	}
	h := Host{Log: slog.New(slog.DiscardHandler), Resolv: resolv, Query: query}
	p := protocol.DNSLookupParams{Names: []protocol.DNSQuestion{{Name: "app.example.org"}, {Name: "six.example.org"},
		{Name: "alias.example.org", Type: "CNAME"}, {Name: "none.example.org", Type: "A"}}}
	res := Run(context.Background(), h, job(t, protocol.ClassDirect, protocol.KindDNSLookup, p, time.Now().Add(time.Minute)))
	if res.Status != protocol.JobSucceeded {
		t.Fatalf("%+v", res)
	}
	var d protocol.DNSLookupData
	if err := res.DecodeData(&d); err != nil || d.Check() != nil {
		t.Fatalf("%v %v", err, d.Check())
	}
	if d.Server != "192.0.2.53:53" || len(d.Answers) != 4 {
		t.Fatalf("%+v", d)
	}
	for _, s := range asked {
		if s != "192.0.2.53:53" {
			t.Errorf("asked %s", s)
		}
	}
	want := []protocol.DNSAnswer{
		{DNSQuestion: p.Names[0], Exists: true, Addrs: []string{"192.168.1.10"}},
		{DNSQuestion: p.Names[1], Exists: true, Addrs: []string{"fd00::10"}},
		{DNSQuestion: p.Names[2], Exists: true, CNAMEs: []string{"proxy.example.org"}, Addrs: []string{"192.168.1.20"}},
		{DNSQuestion: p.Names[3], NXDomain: true},
	}
	for i, w := range want {
		g := d.Answers[i]
		if g.DNSQuestion != w.DNSQuestion || g.Exists != w.Exists || g.NXDomain != w.NXDomain || g.Code != "" ||
			!slices.Equal(g.Addrs, w.Addrs) || !slices.Equal(g.CNAMEs, w.CNAMEs) {
			t.Errorf("answer %d: %+v, want %+v", i, g, w)
		}
	}

	// A link-local DNS server is asked with its zone, and named without it.
	if err := os.WriteFile(resolv, []byte("nameserver fe80::53%eth0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	asked = nil
	mu.Unlock()
	res = Run(context.Background(), h, job(t, protocol.ClassDirect, protocol.KindDNSLookup, p, time.Now().Add(time.Minute)))
	d = protocol.DNSLookupData{}
	if err := res.DecodeData(&d); err != nil || d.Check() != nil || d.Server != "[fe80::53]:53" {
		t.Fatalf("link-local: %+v %v %v", d, err, d.Check())
	}
	mu.Lock()
	if len(asked) == 0 || asked[0] != "[fe80::53%eth0]:53" {
		t.Errorf("asked %v", asked)
	}
	mu.Unlock()

	// Without a DNS server of the system the job fails, and invalid params are refused.
	if err := os.WriteFile(resolv, []byte("search example.org\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := Run(context.Background(), h, job(t, protocol.ClassDirect, protocol.KindDNSLookup, p, time.Now().Add(time.Minute))); res.Status != protocol.JobFailed || res.Code != protocol.ResultDNSNoServer {
		t.Errorf("no DNS server: %+v", res)
	}
	bad := map[string]any{"names": []map[string]string{{"name": "app.example.org"}}, "server": "1.1.1.1:53"}
	if res := Run(context.Background(), h, job(t, protocol.ClassDirect, protocol.KindDNSLookup, bad, time.Now().Add(time.Minute))); res.Status != protocol.JobRejected || res.Code != protocol.ResultParamsInvalid {
		t.Errorf("a DNS server in the params: %+v", res)
	}
}

// Names without time left come back as timeout, not as missing.
func TestDNSLookupCancelled(t *testing.T) {
	dir := t.TempDir()
	resolv := filepath.Join(dir, "resolv.conf")
	if err := os.WriteFile(resolv, []byte("nameserver 192.0.2.53\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	query := func(ctx context.Context, server, name string, typ dnsmessage.Type) dnsq.Answer {
		<-ctx.Done()
		return dnsq.Answer{Code: dnsq.CodeTimeout}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h := Host{Log: slog.New(slog.DiscardHandler), Resolv: resolv, Query: query}
	p := protocol.DNSLookupParams{}
	for _, n := range []string{"a.example.org", "b.example.org", "c.example.org", "d.example.org", "e.example.org", "f.example.org"} {
		p.Names = append(p.Names, protocol.DNSQuestion{Name: n})
	}
	res := Run(ctx, h, job(t, protocol.ClassDirect, protocol.KindDNSLookup, p, time.Now().Add(time.Minute)))
	var d protocol.DNSLookupData
	if res.Status != protocol.JobSucceeded || res.DecodeData(&d) != nil || len(d.Answers) != 6 {
		t.Fatalf("%+v", res)
	}
	for _, a := range d.Answers {
		if a.Code != dnsq.CodeTimeout || a.Exists || a.NXDomain {
			t.Errorf("%+v", a)
		}
	}
}
