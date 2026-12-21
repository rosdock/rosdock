package dnscheck

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// zone is what the fake DNS server knows: name (lower case, without dot) → records.
type zone map[string][]rr

type rr struct {
	typ   dnsmessage.Type
	value string // an address or a name
}

// fakeServer answers on 127.0.0.1 by UDP and TCP on the same port. truncate cuts every answer by
// UDP short (tcpToo: by TCP as well); rcode answers every question with that code; badID answers
// with another id; forged sends a datagram with another id before the answer; extra adds each
// address twice and an address of another name.
type fakeServer struct {
	zone     zone
	truncate bool
	tcpToo   bool
	rcode    dnsmessage.RCode
	badID    bool
	forged   bool
	extra    bool

	mu      sync.Mutex
	queries []string // "udp A name" and so on
}

func (f *fakeServer) start(t *testing.T) string {
	t.Helper()
	tl, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ul, err := net.ListenPacket("udp", tl.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tl.Close(); _ = ul.Close() })
	go func() {
		buf := make([]byte, 4096)
		for {
			n, addr, err := ul.ReadFrom(buf)
			if err != nil {
				return
			}
			if out := f.answer(buf[:n], "udp"); out != nil {
				if f.forged {
					bad := slices.Clone(out)
					bad[1]++
					_, _ = ul.WriteTo(bad, addr)
				}
				_, _ = ul.WriteTo(out, addr)
			}
		}
	}()
	go func() {
		for {
			c, err := tl.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				var size [2]byte
				if _, err := io.ReadFull(c, size[:]); err != nil {
					return
				}
				msg := make([]byte, binary.BigEndian.Uint16(size[:]))
				if _, err := io.ReadFull(c, msg); err != nil {
					return
				}
				out := f.answer(msg, "tcp")
				head := make([]byte, 2)
				binary.BigEndian.PutUint16(head, uint16(len(out)))
				_, _ = c.Write(append(head, out...))
			}()
		}
	}()
	return tl.Addr().String()
}

func (f *fakeServer) answer(msg []byte, network string) []byte {
	var p dnsmessage.Parser
	h, err := p.Start(msg)
	if err != nil {
		return nil
	}
	q, err := p.Question()
	if err != nil {
		return nil
	}
	name := Normalize(q.Name.String())
	f.mu.Lock()
	f.queries = append(f.queries, network+" "+strings.TrimPrefix(q.Type.String(), "Type")+" "+name)
	f.mu.Unlock()
	id := h.ID
	if f.badID {
		id++
	}
	rh := dnsmessage.Header{ID: id, Response: true, RecursionAvailable: true, RCode: f.rcode}
	records, known := f.zone[name]
	if !known && f.rcode == dnsmessage.RCodeSuccess {
		rh.RCode = dnsmessage.RCodeNameError
	}
	if f.truncate && (network == "udp" || f.tcpToo) {
		rh.Truncated = true
		records = nil
	}
	b := dnsmessage.NewBuilder(nil, rh)
	_ = b.StartQuestions()
	_ = b.Question(q)
	_ = b.StartAnswers()
	owner := q.Name
	for _, r := range records {
		hdr := dnsmessage.ResourceHeader{Name: owner, Type: r.typ, Class: dnsmessage.ClassINET, TTL: 60}
		switch r.typ {
		case dnsmessage.TypeCNAME:
			_ = b.CNAMEResource(hdr, dnsmessage.CNAMEResource{CNAME: dnsmessage.MustNewName(r.value + ".")})
			owner = dnsmessage.MustNewName(r.value + ".")
		case dnsmessage.TypeA:
			if q.Type == dnsmessage.TypeA {
				_ = b.AResource(hdr, dnsmessage.AResource{A: netip.MustParseAddr(r.value).As4()})
				if f.extra {
					_ = b.AResource(hdr, dnsmessage.AResource{A: netip.MustParseAddr(r.value).As4()})
				}
			}
		case dnsmessage.TypeAAAA:
			if q.Type == dnsmessage.TypeAAAA {
				_ = b.AAAAResource(hdr, dnsmessage.AAAAResource{AAAA: netip.MustParseAddr(r.value).As16()})
			}
		}
	}
	if f.extra && q.Type == dnsmessage.TypeA {
		hdr := dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName("unrelated.example.net."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 60}
		_ = b.AResource(hdr, dnsmessage.AResource{A: [4]byte{6, 6, 6, 6}})
	}
	out, _ := b.Finish()
	return out
}

func (f *fakeServer) asked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.queries)
}

var testZone = zone{
	"app.example.org":   {{dnsmessage.TypeA, "192.168.1.10"}},
	"six.example.org":   {{dnsmessage.TypeAAAA, "fd00::10"}},
	"alias.example.org": {{dnsmessage.TypeCNAME, "proxy.example.org"}, {dnsmessage.TypeA, "192.168.1.20"}},
	"empty.example.org": {},
	"evil.example.org":  {{dnsmessage.TypeCNAME, "<img src=x>.evil"}, {dnsmessage.TypeA, "192.168.1.30"}},
	"loop.example.org":  {{dnsmessage.TypeCNAME, "loop.example.org"}},
	"long.example.org": {
		{dnsmessage.TypeCNAME, "c1.example.org"}, {dnsmessage.TypeCNAME, "c2.example.org"}, {dnsmessage.TypeCNAME, "c3.example.org"},
		{dnsmessage.TypeCNAME, "c4.example.org"}, {dnsmessage.TypeCNAME, "c5.example.org"}, {dnsmessage.TypeCNAME, "c6.example.org"},
		{dnsmessage.TypeCNAME, "c7.example.org"}, {dnsmessage.TypeCNAME, "c8.example.org"}, {dnsmessage.TypeCNAME, "c9.example.org"},
		{dnsmessage.TypeCNAME, "c10.example.org"}, {dnsmessage.TypeCNAME, "c11.example.org"}, {dnsmessage.TypeA, "192.168.1.40"},
	},
}

func TestQuery(t *testing.T) {
	f := &fakeServer{zone: testZone}
	srv := f.start(t)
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
	f := &fakeServer{zone: testZone, truncate: true}
	srv := f.start(t)
	a := Query(context.Background(), srv, "app.example.org", dnsmessage.TypeA)
	if !a.Exists || len(a.Addrs) != 1 {
		t.Errorf("by TCP: %+v", a)
	}
	if got := f.asked(); !slices.Equal(got, []string{"udp A app.example.org", "tcp A app.example.org"}) {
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
		f := &fakeServer{zone: testZone, rcode: rcode}
		if a := Query(ctx, f.start(t), "app.example.org", dnsmessage.TypeA); a.Code != want {
			t.Errorf("%v: %+v", rcode, a)
		}
	}
	// Only another id: no answer until the time is up.
	f := &fakeServer{zone: testZone, badID: true}
	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	if a := Query(short, f.start(t), "app.example.org", dnsmessage.TypeA); a.Code != CodeTimeout {
		t.Errorf("another id: %+v", a)
	}
	// A forged datagram first does not end the question.
	f = &fakeServer{zone: testZone, forged: true}
	if a := Query(ctx, f.start(t), "app.example.org", dnsmessage.TypeA); !a.Exists || a.Code != "" {
		t.Errorf("forged first: %+v", a)
	}
	// Cut short by TCP as well.
	f = &fakeServer{zone: testZone, truncate: true, tcpToo: true}
	if a := Query(ctx, f.start(t), "app.example.org", dnsmessage.TypeA); a.Code != CodeBadAnswer || a.Exists {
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
	f := &fakeServer{zone: testZone, extra: true}
	srv := f.start(t)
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
	// A target that the chain reaches only past the names kept still counts.
	if got := Judge(a, "c11.example.org"); got.State != StateOK {
		t.Errorf("target past the kept names: %+v", got)
	}
	if got := Judge(a, "other.example.org"); got.State != StateOther {
		t.Errorf("target not in the chain: %+v", got)
	}
}
