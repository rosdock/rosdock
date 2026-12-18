package export

import (
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/server/routes"
)

func built(seed uint64, prefixes, addrs []string) *ipMap {
	x := newIPMap(seeded(seed))
	for _, p := range prefixes {
		x.addPrefix(netip.MustParsePrefix(p))
	}
	for _, a := range addrs {
		x.addAddr(netip.MustParseAddr(a))
	}
	x.build()
	return x
}

var (
	testPrefixes = []string{"10.44.0.0/16", "10.44.7.0/24", "10.44.8.0/24", "10.45.16.0/20", "172.17.0.0/16", "172.30.5.0/24",
		"192.168.178.0/24", "100.101.0.0/16", "85.10.20.0/24", "85.10.21.0/28", "62.0.0.0/12", "fd12:3456:789a:1::/64",
		"fd7a:115c:a1e0:ab12::/64", "2a01:4f8:1:2::/64", "10.0.0.0/8", "0.0.0.0/0", "::/0", "127.0.0.0/8"}
	testAddrs = []string{"10.44.7.3", "192.168.178.20", "100.101.102.103", "85.10.20.30", "85.10.22.1", "8.8.8.8", "1.1.1.1",
		"2a01:4f8:1:2::5", "fd12:3456:789a:1::3", "127.0.0.1", "0.0.0.0", "::", "::1", "169.254.1.1", "fe80::1", "100.64.0.1"}
)

func TestIPClassesStay(t *testing.T) {
	for seed := range uint64(50) {
		x := built(seed, testPrefixes, testAddrs)
		for _, s := range testAddrs {
			a := netip.MustParseAddr(s)
			b := x.Addr(a)
			if routes.Classify(a.String(), nil) != routes.Classify(b.String(), nil) || a.Is4() != b.Is4() {
				t.Fatalf("seed %d: %s (%s) → %s (%s)", seed, a, routes.Classify(a.String(), nil), b, routes.Classify(b.String(), nil))
			}
		}
		for _, s := range testPrefixes {
			p := netip.MustParsePrefix(s)
			q := x.Prefix(p)
			if p.Bits() != q.Bits() && !(p.Addr().Is4() && p.Bits() < 15) {
				t.Fatalf("seed %d: %s → %s changed its size", seed, p, q)
			}
			if routes.Classify(p.Addr().String(), nil) != routes.Classify(q.Addr().String(), nil) {
				t.Fatalf("seed %d: %s → %s changed its kind", seed, p, q)
			}
		}
	}
}

func TestIPKeepsUnspecifiedAndLoopback(t *testing.T) {
	x := built(1, testPrefixes, testAddrs)
	for _, s := range []string{"0.0.0.0", "::", "127.0.0.1", "::1", "fe80::1", "169.254.1.1", "224.0.0.1"} {
		if got := x.Addr(netip.MustParseAddr(s)).String(); got != s {
			t.Errorf("%s → %s", s, got)
		}
	}
	for _, s := range []string{"0.0.0.0/0", "::/0", "10.0.0.0/8", "127.0.0.0/8"} {
		if got := x.Prefix(netip.MustParsePrefix(s)).String(); got != s {
			t.Errorf("%s → %s", s, got)
		}
	}
}

func TestIPPublicGoesToDocumentation(t *testing.T) {
	doc := append(docs4, bench4, doc6)
	in := func(a netip.Addr) bool {
		for _, d := range doc {
			if d.Contains(a) {
				return true
			}
		}
		return false
	}
	for seed := range uint64(20) {
		x := built(seed, testPrefixes, testAddrs)
		for _, s := range []string{"85.10.20.30", "85.10.22.1", "8.8.8.8", "2a01:4f8:1:2::5", "62.1.2.3"} {
			if b := x.Addr(netip.MustParseAddr(s)); !in(b) {
				t.Fatalf("seed %d: %s → %s", seed, s, b)
			}
		}
		// The first three public /24 networks get the three documentation networks; the
		// others get networks of their own in the benchmarking range.
		y := built(seed, nil, []string{"85.10.20.30", "85.10.22.30", "8.8.8.30"})
		got := map[netip.Prefix]bool{}
		for _, s := range []string{"85.10.20.30", "85.10.22.30", "8.8.8.30"} {
			b := y.Addr(netip.MustParseAddr(s))
			got[netip.PrefixFrom(b, 24).Masked()] = true
			if !slices.Contains(docs4, netip.PrefixFrom(b, 24).Masked()) {
				t.Fatalf("seed %d: %s → %s", seed, s, b)
			}
		}
		if len(got) != 3 {
			t.Fatalf("seed %d: %v", seed, got)
		}
		seen := map[netip.Addr]string{}
		for _, s := range []string{"85.10.20.30", "85.10.22.30", "8.8.8.30", "1.1.1.30", "9.9.9.30", "85.10.21.30"} {
			b := x.Addr(netip.MustParseAddr(s))
			if o, ok := seen[b]; ok {
				t.Fatalf("seed %d: %s and %s both became %s", seed, o, s, b)
			}
			seen[b] = s
		}
	}
}

// A network inside a range stays inside its image; an address keeps its place; different
// networks stay different.
func TestIPStructureStays(t *testing.T) {
	for seed := range uint64(50) {
		x := built(seed, testPrefixes, testAddrs)
		outer, inner := x.Prefix(netip.MustParsePrefix("10.44.0.0/16")), x.Prefix(netip.MustParsePrefix("10.44.7.0/24"))
		if !outer.Contains(inner.Addr()) || inner.Bits() != 24 {
			t.Fatalf("seed %d: %s not in %s", seed, inner, outer)
		}
		if a := x.Addr(netip.MustParseAddr("10.44.7.3")); !inner.Contains(a) || a.As4()[3] != 3 {
			t.Fatalf("seed %d: 10.44.7.3 → %s, network %s", seed, a, inner)
		}
		if x.Prefix(netip.MustParsePrefix("10.44.8.0/24")) == inner {
			t.Fatalf("seed %d: two networks became one", seed)
		}
		if p := x.Prefix(netip.MustParsePrefix("85.10.21.0/28")); p.Bits() != 28 {
			t.Fatalf("seed %d: %s", seed, p)
		}
		// Unique local addresses never become Tailscale ones.
		if p := x.Prefix(netip.MustParsePrefix("fd12:3456:789a:1::/64")); ts6.Overlaps(p) || !ula.Contains(p.Addr()) {
			t.Fatalf("seed %d: %s", seed, p)
		}
		if p := x.Prefix(netip.MustParsePrefix("fd7a:115c:a1e0:ab12::/64")); !ts6.Contains(p.Addr()) {
			t.Fatalf("seed %d: Tailscale left: %s", seed, p)
		}
	}
}

func TestIPText(t *testing.T) {
	x := newIPMap(seeded(3))
	in := "0.0.0.0:443 → 443/tcp, 85.10.20.30:9200 → 9200/tcp, [2a01:4f8:1:2::5]:9300 → 9300/tcp, 10.44.7.3/24, 192.168.178.0/24"
	x.note(in)
	x.build()
	out := x.Text(in)
	for _, v := range []string{"85.10.20", "2a01:4f8", "10.44.7", "192.168.178"} {
		if strings.Contains(out, v) {
			t.Errorf("%q in %s", v, out)
		}
	}
	for _, v := range []string{"0.0.0.0:443 → 443/tcp", "/24, 192.168.", " → 9300/tcp", "]:9300"} {
		if !strings.Contains(out, v) {
			t.Errorf("%q missing in %s", v, out)
		}
	}
	// Seen again, the same address gives the same answer.
	if x.Text(in) != out {
		t.Error("not stable")
	}
	// An address the first pass did not see is still mapped.
	if got := x.Text("8.8.4.4"); got == "8.8.4.4" {
		t.Error("unseen address kept")
	}
}

// A network never lands on itself, so its real addresses cannot show by chance.
func TestIPNeverItself(t *testing.T) {
	for _, s := range []string{"192.168.178.0/24", "10.44.7.0/24", "172.20.0.0/16", "100.101.102.0/24", "fd12:3456:789a::/48"} {
		p := netip.MustParsePrefix(s)
		for seed := range uint64(2000) {
			m := newIPMap(seeded(seed))
			m.addPrefix(p)
			m.build()
			if got := m.Prefix(p); got == p {
				t.Fatalf("seed %d: %s maps onto itself", seed, p)
			}
		}
	}
}
