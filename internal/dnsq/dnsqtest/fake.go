// Package dnsqtest has a fake DNS server for tests.
package dnsqtest

import (
	"encoding/binary"
	"io"
	"math"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

// Zone is what the fake DNS server knows: name (lower case, without dot) → records.
type Zone map[string][]RR

// RR is a record of a Zone.
type RR struct {
	Type  dnsmessage.Type
	Value string // an address or a name
}

// Server is a fake DNS server that answers on 127.0.0.1 by UDP and TCP on the same port.
// Truncate cuts every answer by UDP short (TCPToo: by TCP as well); RCode answers every question
// with that code; BadID answers with another id; Forged sends a datagram with another id before
// the answer; Extra adds each address twice and an address of another name.
type Server struct {
	Zone     Zone
	Truncate bool
	TCPToo   bool
	RCode    dnsmessage.RCode
	BadID    bool
	Forged   bool
	Extra    bool

	mu      sync.Mutex
	queries []string // "udp A name" and so on
}

// Start starts the server until the end of the test and returns its address.
func (f *Server) Start(t testing.TB) string {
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
			if out := f.Answer(buf[:n], "udp"); out != nil {
				if f.Forged {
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
				out := f.Answer(msg, "tcp")
				if len(out) > math.MaxUint16 {
					return
				}
				head := make([]byte, 2)
				binary.BigEndian.PutUint16(head, uint16(len(out))) // #nosec G115 -- checked above
				_, _ = c.Write(append(head, out...))
			}()
		}
	}()
	return tl.Addr().String()
}

// Answer is the answer to msg, asked by network (udp, tcp, tls or https).
func (f *Server) Answer(msg []byte, network string) []byte {
	var p dnsmessage.Parser
	h, err := p.Start(msg)
	if err != nil {
		return nil
	}
	q, err := p.Question()
	if err != nil {
		return nil
	}
	name := strings.TrimSuffix(strings.ToLower(q.Name.String()), ".")
	f.mu.Lock()
	f.queries = append(f.queries, network+" "+strings.TrimPrefix(q.Type.String(), "Type")+" "+name)
	f.mu.Unlock()
	id := h.ID
	if f.BadID {
		id++
	}
	rh := dnsmessage.Header{ID: id, Response: true, RecursionAvailable: true, RCode: f.RCode}
	records, known := f.Zone[name]
	if !known && f.RCode == dnsmessage.RCodeSuccess {
		rh.RCode = dnsmessage.RCodeNameError
	}
	if f.Truncate && (network == "udp" || f.TCPToo) {
		rh.Truncated = true
		records = nil
	}
	b := dnsmessage.NewBuilder(nil, rh)
	_ = b.StartQuestions()
	_ = b.Question(q)
	_ = b.StartAnswers()
	owner := q.Name
	for _, r := range records {
		hdr := dnsmessage.ResourceHeader{Name: owner, Type: r.Type, Class: dnsmessage.ClassINET, TTL: 60}
		switch r.Type {
		case dnsmessage.TypeCNAME:
			_ = b.CNAMEResource(hdr, dnsmessage.CNAMEResource{CNAME: dnsmessage.MustNewName(r.Value + ".")})
			owner = dnsmessage.MustNewName(r.Value + ".")
		case dnsmessage.TypeA:
			if q.Type == dnsmessage.TypeA {
				_ = b.AResource(hdr, dnsmessage.AResource{A: netip.MustParseAddr(r.Value).As4()})
				if f.Extra {
					_ = b.AResource(hdr, dnsmessage.AResource{A: netip.MustParseAddr(r.Value).As4()})
				}
			}
		case dnsmessage.TypeAAAA:
			if q.Type == dnsmessage.TypeAAAA {
				_ = b.AAAAResource(hdr, dnsmessage.AAAAResource{AAAA: netip.MustParseAddr(r.Value).As16()})
			}
		}
	}
	if f.Extra && q.Type == dnsmessage.TypeA {
		hdr := dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName("unrelated.example.net."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 60}
		_ = b.AResource(hdr, dnsmessage.AResource{A: [4]byte{6, 6, 6, 6}})
	}
	out, _ := b.Finish()
	return out
}

// Asked returns the questions so far, such as "udp A app.example.org".
func (f *Server) Asked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.queries)
}

// TestZone knows names with an address, with IPv6 only, with a CNAME, without records, with a
// hostile CNAME, with a loop and with a long chain.
var TestZone = Zone{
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
