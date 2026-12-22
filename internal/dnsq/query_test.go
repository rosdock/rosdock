package dnsq

import (
	"context"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/dnsq/dnsqtest"

	"golang.org/x/net/dns/dnsmessage"
)

func TestQuery(t *testing.T) {
	f := &dnsqtest.Server{Zone: dnsqtest.TestZone}
	srv := f.Start(t)
	ctx := context.Background()
	a := Query(ctx, srv, "App.Example.org.", dnsmessage.TypeA)
	if a.Code != "" || !a.Exists || !slices.Equal(a.Addrs, []netip.Addr{netip.MustParseAddr("192.168.1.10")}) {
		t.Errorf("A: %+v", a)
	}
	a = Query(ctx, srv, "alias.example.org", dnsmessage.TypeA)
	if !a.Exists || !slices.Equal(a.CNAMEs, []string{"proxy.example.org"}) || len(a.Addrs) != 1 {
		t.Errorf("CNAME: %+v", a)
	}
	if a = Query(ctx, srv, "none.example.org", dnsmessage.TypeA); !a.NXDomain || a.Exists || a.Code != "" {
		t.Errorf("NXDOMAIN: %+v", a)
	}
	if a = Query(ctx, srv, "empty.example.org", dnsmessage.TypeA); a.NXDomain || a.Exists || a.Code != "" {
		t.Errorf("no data: %+v", a)
	}
}

func TestQueryTCP(t *testing.T) {
	f := &dnsqtest.Server{Zone: dnsqtest.TestZone, Truncate: true}
	srv := f.Start(t)
	a := Query(context.Background(), srv, "app.example.org", dnsmessage.TypeA)
	if !a.Exists || len(a.Addrs) != 1 {
		t.Errorf("by TCP: %+v", a)
	}
	if got := f.Asked(); !slices.Equal(got, []string{"udp A app.example.org", "tcp A app.example.org"}) {
		t.Errorf("asked: %v", got)
	}
}

func TestQueryCodes(t *testing.T) {
	ctx := context.Background()
	for rcode, want := range map[dnsmessage.RCode]string{
		dnsmessage.RCodeServerFailure:  CodeServFail,
		dnsmessage.RCodeRefused:        CodeRefused,
		dnsmessage.RCodeNotImplemented: CodeOther,
	} {
		f := &dnsqtest.Server{Zone: dnsqtest.TestZone, RCode: rcode}
		if a := Query(ctx, f.Start(t), "app.example.org", dnsmessage.TypeA); a.Code != want {
			t.Errorf("%v: %+v", rcode, a)
		}
	}
	// Only another id: no answer until the time is up.
	f := &dnsqtest.Server{Zone: dnsqtest.TestZone, BadID: true}
	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	if a := Query(short, f.Start(t), "app.example.org", dnsmessage.TypeA); a.Code != CodeTimeout {
		t.Errorf("another id: %+v", a)
	}
	// A forged datagram first does not end the question.
	f = &dnsqtest.Server{Zone: dnsqtest.TestZone, Forged: true}
	if a := Query(ctx, f.Start(t), "app.example.org", dnsmessage.TypeA); !a.Exists || a.Code != "" {
		t.Errorf("forged first: %+v", a)
	}
	// Cut short by TCP as well.
	f = &dnsqtest.Server{Zone: dnsqtest.TestZone, Truncate: true, TCPToo: true}
	if a := Query(ctx, f.Start(t), "app.example.org", dnsmessage.TypeA); a.Code != CodeBadAnswer || a.Exists {
		t.Errorf("cut short twice: %+v", a)
	}
	// A port where nothing answers: refused by the system, or no answer.
	l, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.LocalAddr().String()
	_ = l.Close()
	if a := Query(ctx, addr, "app.example.org", dnsmessage.TypeA); a.Code != CodeUnreachable && a.Code != CodeTimeout {
		t.Errorf("nothing there: %+v", a)
	}
	if a := Query(ctx, addr, "bad name..org", dnsmessage.TypeA); a.Code != CodeBadAnswer {
		t.Errorf("bad name: %+v", a)
	}
}

func TestSystemServer(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "resolv.conf")
	for content, want := range map[string]string{
		"# x\nsearch lan\nnameserver 127.0.0.11\nnameserver 1.1.1.1\n": "127.0.0.11:53",
		"nameserver fd00::1\n":      "[fd00::1]:53",
		"nameserver fe80::1%eth0\n": "[fe80::1%eth0]:53",
		"search lan\n":              "",
	} {
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := SystemServer(p); got != want {
			t.Errorf("%q: %q", content, got)
		}
	}
	if got := SystemServer(filepath.Join(dir, "none")); got != "" {
		t.Errorf("no file: %q", got)
	}
}

// TestQueryHostile: records of other names do not count, an address counts once, and a name
// that rosdock would not ask is no answer.
func TestQueryHostile(t *testing.T) {
	f := &dnsqtest.Server{Zone: dnsqtest.TestZone, Extra: true}
	srv := f.Start(t)
	ctx := context.Background()
	a := Query(ctx, srv, "app.example.org", dnsmessage.TypeA)
	if !a.Exists || !slices.Equal(a.Addrs, []netip.Addr{netip.MustParseAddr("192.168.1.10")}) {
		t.Errorf("extra: %+v", a)
	}
	if a = Query(ctx, srv, "none.example.org", dnsmessage.TypeA); a.Exists || len(a.Addrs) != 0 {
		t.Errorf("other name only: %+v", a)
	}
	if a = Query(ctx, srv, "evil.example.org", dnsmessage.TypeA); a.Code != CodeBadAnswer || len(a.CNAMEs) != 0 {
		t.Errorf("evil CNAME: %+v", a)
	}
	if a = Query(ctx, srv, "loop.example.org", dnsmessage.TypeA); a.Code != "" || a.Exists || len(a.CNAMEs) != 0 {
		t.Errorf("loop: %+v", a)
	}
	// A long chain: the address at its end counts, the first names are kept.
	if a = Query(ctx, srv, "long.example.org", dnsmessage.TypeA); !a.Exists || len(a.CNAMEs) != maxCNAMEs || !a.More || len(a.Addrs) != 1 {
		t.Errorf("long chain: %+v", a)
	}
	// The names past those kept stay for the comparison with a target.
	if !slices.Contains(a.Reach, "c11.example.org") || slices.Contains(a.Reach, "other.example.org") {
		t.Errorf("names past the kept ones: %v", a.Reach)
	}
}
