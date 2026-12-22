package export

import (
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// ipMap replaces IP addresses and ranges in an anonymised export (6.17, D-140): every network
// goes to a random network of the same size and the same kind, and an address keeps its place
// in its network. Private stays private (in the same RFC 1918 block), the shared range of
// Tailscale stays there, unique local IPv6 stays unique local, public addresses go to the
// documentation ranges. Unspecified, loopback, link-local and multicast addresses stay as they
// are: they name no network of anyone.
//
// The mapping is built in two steps, like the names: the first pass of the export registers
// every range and address, build then maps the ranges from the widest to the narrowest, so
// that a network inside a range stays inside the range it is mapped to.
type ipMap struct {
	rnd  Rand
	seen map[netip.Prefix]bool
	m    map[netip.Prefix]netip.Prefix
	used map[netip.Prefix]bool // the images in m
	// tops are the images of ranges without a known range around them, to keep them apart.
	tops []netip.Prefix
	// docs are the documentation /24 networks given out so far, in the order of use.
	docs []netip.Prefix
}

func newIPMap(rnd Rand) *ipMap {
	return &ipMap{rnd: rnd, seen: map[netip.Prefix]bool{}, m: map[netip.Prefix]netip.Prefix{}, used: map[netip.Prefix]bool{}}
}

// Kinds of address blocks.
var (
	keepBlocks = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("224.0.0.0/3"), // multicast and reserved
		netip.MustParsePrefix("::/128"),
		netip.MustParsePrefix("::1/128"),
		netip.MustParsePrefix("fe80::/10"),
		netip.MustParsePrefix("ff00::/8"),
	}
	// sameBlocks are mapped within themselves. Tailscale's IPv6 range comes before the unique
	// local range it lies in.
	sameBlocks = []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("fd7a:115c:a1e0::/48"),
	}
	ula      = netip.MustParsePrefix("fc00::/7")
	ulaImage = netip.MustParsePrefix("fd00::/8")
	ts6      = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
	// The documentation ranges (RFC 5737, RFC 3849). Public IPv4 ranges wider than /24, and
	// public /24 networks beyond the three of the documentation, go to the benchmarking range
	// (RFC 2544), which is no more on the internet than they are; a range wider than /15
	// becomes that range.
	docs4 = []netip.Prefix{
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
	}
	bench4 = netip.MustParsePrefix("198.18.0.0/15")
	doc6   = netip.MustParsePrefix("2001:db8::/32")
)

// kindOf returns how a range is mapped: kept (keep), within a block (block), or public.
func kindOf(p netip.Prefix) (keep bool, block netip.Prefix, public bool) {
	for _, b := range keepBlocks {
		if within(p, b) {
			return true, netip.Prefix{}, false
		}
	}
	for _, b := range sameBlocks {
		if within(p, b) {
			return false, b, false
		}
	}
	if within(p, ula) {
		return false, ulaImage, false
	}
	// A range that holds a whole block or more (0.0.0.0/0, 10.0.0.0/7) is no network of anyone.
	for _, b := range append(slices.Clone(keepBlocks), append(sameBlocks, ula)...) {
		if overlaps(p, b) {
			return true, netip.Prefix{}, false
		}
	}
	return false, netip.Prefix{}, true
}

func within(p, q netip.Prefix) bool {
	return p.Addr().Is4() == q.Addr().Is4() && q.Bits() <= p.Bits() && q.Contains(p.Addr())
}

func overlaps(p, q netip.Prefix) bool {
	return p.Addr().Is4() == q.Addr().Is4() && p.Overlaps(q)
}

// implicitBits is the size of the network assumed around an address no known range holds.
func implicitBits(a netip.Addr) int {
	if a.Is4() {
		return 24
	}
	return 64
}

// addPrefix registers a range.
func (x *ipMap) addPrefix(p netip.Prefix) {
	p = norm(p)
	if p.IsValid() {
		x.seen[p] = true
	}
}

// addAddr registers an address: the network around it, if no range holds it.
func (x *ipMap) addAddr(a netip.Addr) {
	a = a.Unmap().WithZone("")
	if a.IsValid() {
		x.addPrefix(netip.PrefixFrom(a, implicitBits(a)))
	}
}

func norm(p netip.Prefix) netip.Prefix {
	if !p.IsValid() {
		return p
	}
	a := p.Addr().Unmap()
	bits := p.Bits()
	if p.Addr().Is4In6() {
		bits -= 96
	}
	if bits < 0 {
		return netip.Prefix{}
	}
	return netip.PrefixFrom(a.WithZone(""), bits).Masked()
}

// build maps the registered ranges, the widest first.
func (x *ipMap) build() {
	ps := make([]netip.Prefix, 0, len(x.seen))
	for p := range x.seen {
		ps = append(ps, p)
	}
	slices.SortFunc(ps, func(a, b netip.Prefix) int {
		if a.Bits() != b.Bits() {
			return a.Bits() - b.Bits()
		}
		return a.Addr().Compare(b.Addr())
	})
	for _, p := range ps {
		x.mapNew(p)
	}
}

// parent returns the narrowest mapped range that holds p, is wider than it and of the same
// kind: in the same block, or public like it. A range that is kept as it is, such as
// 0.0.0.0/0, is nobody's network and no parent.
func (x *ipMap) parent(p netip.Prefix) (netip.Prefix, bool) {
	_, block, public := kindOf(p)
	floor := 0
	if !public {
		floor = block.Bits()
	}
	for b := p.Bits() - 1; b >= floor; b-- {
		q := netip.PrefixFrom(p.Addr(), b).Masked()
		if _, ok := x.m[q]; !ok {
			continue
		}
		if keep, qb, qp := kindOf(q); !keep && qb == block && qp == public {
			return q, true
		}
	}
	return netip.Prefix{}, false
}

// mapNew maps a range that is not mapped yet.
func (x *ipMap) mapNew(p netip.Prefix) netip.Prefix {
	if img, ok := x.m[p]; ok {
		return img
	}
	keep, block, public := kindOf(p)
	var img netip.Prefix
	switch {
	case keep:
		img = p
	default:
		if q, ok := x.parent(p); ok {
			img = x.inside(p, q.Bits(), x.m[q])
			break
		}
		if public {
			img = x.public(p)
		} else {
			img = x.top(p, block)
		}
	}
	x.set(p, img)
	return img
}

func (x *ipMap) set(p, img netip.Prefix) {
	x.m[p] = img
	x.used[img] = true
}

// inside maps p into img, the image of its parent with from bits: the bits of p below the
// parent are drawn at random, a sibling's image is avoided where there is room.
func (x *ipMap) inside(p netip.Prefix, from int, img netip.Prefix) netip.Prefix {
	from = max(from, img.Bits()) // the parent may have been made narrower (a public range wider than /15)
	bits := max(p.Bits(), img.Bits())
	return x.draw(func() (netip.Prefix, bool) {
		out := randomIn(x.rnd, img.Addr(), from, bits)
		// A network that lands on itself would show its real addresses: drawn again, unless
		// there is no other place (from == bits).
		return out, !x.taken(out) && (out != p || from >= bits)
	})
}

// draw draws ranges until one is good and no real range of the export, so that no real address
// shows by chance. Where the real ranges fill the block a good one must do.
func (x *ipMap) draw(next func() (netip.Prefix, bool)) netip.Prefix {
	var out netip.Prefix
	found := false
	for range 64 {
		p, good := next()
		if good || !found {
			out, found = p, found || good
		}
		if good && !x.seen[p] {
			break
		}
	}
	return out
}

// taken reports whether another range already maps onto out.
func (x *ipMap) taken(out netip.Prefix) bool { return x.used[out] }

// top maps a range in a private, Tailscale or unique local block that no known range holds.
func (x *ipMap) top(p netip.Prefix, block netip.Prefix) netip.Prefix {
	if p.Bits() <= block.Bits() {
		return p
	}
	out := x.draw(func() (netip.Prefix, bool) {
		out := randomIn(x.rnd, block.Addr(), block.Bits(), p.Bits())
		// Unique local addresses must not become Tailscale ones: the reach would change.
		return out, (block != ulaImage || !overlaps(out, ts6)) && out != p &&
			!slices.ContainsFunc(x.tops, func(t netip.Prefix) bool { return overlaps(t, out) })
	})
	x.tops = append(x.tops, out)
	return out
}

// public maps a public range into the documentation ranges.
func (x *ipMap) public(p netip.Prefix) netip.Prefix {
	if p.Addr().Is6() {
		if p.Bits() <= doc6.Bits() {
			return doc6
		}
		return x.top(p, doc6)
	}
	if p.Bits() < 24 {
		if p.Bits() <= bench4.Bits() {
			return bench4
		}
		return x.top(p, bench4)
	}
	// A /24 of its own for each public /24 network: the three documentation networks at random,
	// then networks of the benchmarking range, so that different addresses stay different.
	net24 := netip.PrefixFrom(p.Addr(), 24).Masked()
	img24, ok := x.m[net24]
	if !ok {
		free := slices.DeleteFunc(slices.Clone(docs4), func(d netip.Prefix) bool { return slices.Contains(x.docs, d) })
		if len(free) > 0 {
			img24 = free[x.rnd.IntN(len(free))]
			x.docs = append(x.docs, img24)
		} else {
			img24 = x.inside(net24, bench4.Bits(), bench4)
		}
		x.set(net24, img24)
	}
	if p.Bits() == 24 {
		return img24
	}
	return x.inside(p, 24, img24)
}

// randomIn returns a range of bits under base whose bits from from to bits are random.
func randomIn(rnd Rand, base netip.Addr, from, bits int) netip.Prefix {
	b := base.AsSlice()
	for i := from; i < bits; i++ {
		mask := byte(0x80 >> (i % 8))
		if rnd.IntN(2) == 1 {
			b[i/8] |= mask
		} else {
			b[i/8] &^= mask
		}
	}
	a, _ := netip.AddrFromSlice(b)
	return netip.PrefixFrom(a, bits).Masked()
}

// image returns the narrowest mapped range that holds p, or p itself, and its image. A network
// the first pass did not see is mapped on the fly.
func (x *ipMap) image(p netip.Prefix) (netip.Prefix, netip.Prefix) {
	if img, ok := x.m[p]; ok {
		return p, img
	}
	if q, ok := x.parent(p); ok {
		return q, x.m[q]
	}
	q := netip.PrefixFrom(p.Addr(), min(p.Bits(), implicitBits(p.Addr()))).Masked()
	return q, x.mapNew(q)
}

// Addr maps an address; it keeps its place in its network.
func (x *ipMap) Addr(a netip.Addr) netip.Addr {
	a = a.Unmap().WithZone("")
	if !a.IsValid() {
		return a
	}
	if keep, _, _ := kindOf(netip.PrefixFrom(a, a.BitLen())); keep {
		return a
	}
	_, img := x.image(netip.PrefixFrom(a, a.BitLen()))
	return splice(img.Addr(), a, img.Bits())
}

// Prefix maps a range.
func (x *ipMap) Prefix(p netip.Prefix) netip.Prefix {
	p = norm(p)
	if !p.IsValid() {
		return p
	}
	if img, ok := x.m[p]; ok {
		return img
	}
	if keep, _, _ := kindOf(p); keep {
		return p
	}
	_, img := x.image(p)
	return netip.PrefixFrom(splice(img.Addr(), p.Addr(), img.Bits()), max(p.Bits(), img.Bits())).Masked()
}

// splice takes the first n bits from hi and the rest from lo.
func splice(hi, lo netip.Addr, n int) netip.Addr {
	h, l := hi.AsSlice(), lo.AsSlice()
	for i := range h {
		switch {
		case (i+1)*8 <= n:
		case i*8 >= n:
			h[i] = l[i]
		default:
			mask := byte(0xff << (8 - n%8))
			h[i] = h[i]&mask | l[i]&^mask
		}
	}
	a, _ := netip.AddrFromSlice(h)
	return a
}

// ipText matches what may be an IPv4 or IPv6 address, with a length after a slash.
var ipText = regexp.MustCompile(`(?i)\b(?:\d{1,3}\.){3}\d{1,3}(?:/\d{1,2})?\b|[0-9a-f]{0,4}(?::[0-9a-f]{0,4}){2,7}(?:/\d{1,3})?`)

// visitText calls fn for each address or range in s and puts in its answer.
func visitText(s string, fn func(string) string) string {
	return ipText.ReplaceAllStringFunc(s, fn)
}

// note registers what text holds; Text maps it.
func (x *ipMap) note(s string) {
	visitText(s, func(t string) string {
		if p, err := netip.ParsePrefix(t); err == nil {
			x.addPrefix(p)
		} else if a, err := netip.ParseAddr(t); err == nil {
			x.addAddr(a)
		}
		return t
	})
}

// Text maps every address and range in a text such as "0.0.0.0:8080->80/tcp".
func (x *ipMap) Text(s string) string {
	return visitText(s, func(t string) string {
		if p, err := netip.ParsePrefix(t); err == nil {
			if p.Masked() == p {
				return x.Prefix(p).String()
			}
			// An address with the length of its network, as Docker writes an endpoint.
			return netip.PrefixFrom(x.Addr(p.Addr()), p.Bits()).String()
		}
		if a, err := netip.ParseAddr(t); err == nil {
			return x.Addr(a).String()
		}
		return t
	})
}

// isIP reports whether s is an address or range alone.
func isIP(s string) bool {
	s = strings.Trim(s, "[]")
	// An address with a zone ("fe80::1%eth0") is none: the mapping would keep the zone.
	if ip, err := netip.ParseAddr(s); err == nil {
		return ip.Zone() == ""
	}
	_, err := netip.ParsePrefix(s)
	return err == nil
}
