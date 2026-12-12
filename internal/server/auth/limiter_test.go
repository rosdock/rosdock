package auth

import (
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func testLimiter() (*Limiter, *time.Time) {
	l := NewLimiter()
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }
	return l, &now
}

// M-AUTH-04: growing delay from 5 failures, 15-minute lock from 10.
func TestLimiterPerClient(t *testing.T) {
	l, now := testLimiter()
	a := netip.MustParseAddr("192.0.2.10")
	for i := 1; i <= 4; i++ {
		if d := l.Allow(a); !d.Allowed {
			t.Fatalf("attempt %d refused", i)
		}
		if l.Failure(a) {
			t.Fatalf("failure %d locked", i)
		}
	}
	// 5th failure: 1 second delay; 6th: 2 seconds; …
	wantDelay := time.Second
	for i := 5; i <= 9; i++ {
		if d := l.Allow(a); !d.Allowed {
			t.Fatalf("attempt %d refused: %+v", i, d)
		}
		l.Failure(a)
		d := l.Allow(a)
		if d.Allowed || d.Global || d.RetryAfter != wantDelay {
			t.Errorf("after failure %d: %+v, want delay %v", i, d, wantDelay)
		}
		*now = now.Add(wantDelay)
		wantDelay *= 2
	}
	if d := l.Allow(a); !d.Allowed {
		t.Fatal("10th attempt refused")
	}
	if !l.Failure(a) {
		t.Error("10th failure did not lock")
	}
	d := l.Allow(a)
	if d.Allowed || d.RetryAfter != 15*time.Minute {
		t.Errorf("locked: %+v", d)
	}
	// Another client is not affected.
	if d := l.Allow(netip.MustParseAddr("192.0.2.11")); !d.Allowed {
		t.Error("other client refused")
	}
	*now = now.Add(15*time.Minute - time.Second)
	if d := l.Allow(a); d.Allowed {
		t.Error("lock ended early")
	}
	*now = now.Add(time.Second)
	if d := l.Allow(a); !d.Allowed {
		t.Error("lock did not end after 15 minutes")
	}
	// After the lock the client starts at zero.
	if l.Failure(a) {
		t.Error("first failure after the lock locked again")
	}
	if d := l.Allow(a); !d.Allowed {
		t.Error("delay after one failure")
	}
}

func TestLimiterSuccessResets(t *testing.T) {
	l, _ := testLimiter()
	a := netip.MustParseAddr("192.0.2.10")
	for range 4 {
		l.Allow(a)
		l.Failure(a)
	}
	l.Success(a)
	for range 4 {
		l.Allow(a)
		l.Failure(a)
	}
	if d := l.Allow(a); !d.Allowed {
		t.Error("failures before the success still counted")
	}
}

func TestLimiterForgets(t *testing.T) {
	l, now := testLimiter()
	a := netip.MustParseAddr("192.0.2.10")
	for range 4 {
		l.Allow(a)
		l.Failure(a)
	}
	*now = now.Add(forgetAfter)
	l.Allow(a)
	l.Failure(a)
	if d := l.Allow(a); !d.Allowed {
		t.Error("old failures still counted")
	}
}

// An IPv6 attacker usually has a whole /64; it counts as one client.
func TestLimiterIPv6Prefix(t *testing.T) {
	l, _ := testLimiter()
	for i := range 10 {
		a := netip.AddrFrom16([16]byte{0x20, 0x01, 0x0d, 0xb8, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, byte(i)})
		l.Allow(a)
		l.Failure(a)
	}
	if d := l.Allow(netip.MustParseAddr("2001:db8:0:1::ff")); d.Allowed {
		t.Error("addresses of one /64 counted separately")
	}
	if d := l.Allow(netip.MustParseAddr("2001:db8:0:2::1")); !d.Allowed {
		t.Error("another /64 refused")
	}
	// IPv4 and the same IPv4 mapped into IPv6 are one client.
	v4, mapped := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("::ffff:192.0.2.1")
	if key(v4) != key(mapped) {
		t.Error("mapped IPv4 counted separately")
	}
}

// D-43: at most 60 attempts a minute across all clients, burst 30.
func TestLimiterGlobalRate(t *testing.T) {
	l, now := testLimiter()
	allowed := 0
	for i := range 100 {
		a := netip.AddrFrom4([4]byte{198, 51, 100, byte(i)})
		if d := l.Allow(a); d.Allowed {
			allowed++
		} else if !d.Global || d.RetryAfter < time.Second {
			t.Fatalf("refusal %d: %+v", i, d)
		}
	}
	if allowed != globalBurst {
		t.Errorf("burst: %d allowed, want %d", allowed, globalBurst)
	}
	// One minute later 60 more, but never more than the burst at once.
	*now = now.Add(time.Minute)
	allowed = 0
	for i := range 100 {
		if d := l.Allow(netip.AddrFrom4([4]byte{203, 0, 113, byte(i)})); d.Allowed {
			allowed++
		}
	}
	if allowed != globalBurst {
		t.Errorf("after a minute: %d allowed, want %d", allowed, globalBurst)
	}
	*now = now.Add(time.Second)
	if d := l.Allow(netip.MustParseAddr("203.0.113.200")); !d.Allowed {
		t.Error("one token per second not refilled")
	}
}

func TestLimiterMemoryBound(t *testing.T) {
	l, now := testLimiter()
	for i := range maxClients + 10 {
		*now = now.Add(time.Millisecond)
		l.Failure(netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)}))
	}
	if len(l.clients) > maxClients {
		t.Errorf("%d clients kept", len(l.clients))
	}
}

func TestClientAddr(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("172.18.0.0/16"), netip.MustParsePrefix("10.0.0.1/32")}
	cases := []struct {
		peer string
		xff  []string
		want string
	}{
		{"192.0.2.1:5000", nil, "192.0.2.1"},
		// Not from a trusted proxy: the header is ignored (forged).
		{"192.0.2.1:5000", []string{"198.51.100.7"}, "192.0.2.1"},
		{"172.18.0.5:5000", []string{"198.51.100.7"}, "198.51.100.7"},
		// The client puts something in front: the rightmost untrusted address wins.
		{"172.18.0.5:5000", []string{"1.2.3.4, 198.51.100.7"}, "198.51.100.7"},
		{"172.18.0.5:5000", []string{"1.2.3.4", "198.51.100.7, 10.0.0.1"}, "198.51.100.7"},
		// Garbage stops the walk at the last trusted hop.
		{"172.18.0.5:5000", []string{"198.51.100.7, nonsense"}, "172.18.0.5"},
		{"172.18.0.5:5000", []string{"fe80::1%eth0"}, "172.18.0.5"},
		{"172.18.0.5:5000", nil, "172.18.0.5"},
		{"[::ffff:172.18.0.5]:5000", []string{"2001:db8::7"}, "2001:db8::7"},
		{"[2001:db8::1]:443", []string{"198.51.100.7"}, "2001:db8::1"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.peer
		for _, v := range c.xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		if got := ClientAddr(r, trusted); got.String() != c.want {
			t.Errorf("%s %v: %s, want %s", c.peer, c.xff, got, c.want)
		}
	}
	// A peer with an IPv6 zone: IsTrusted and ClientAddr agree.
	zoned := httptest.NewRequest("GET", "/", nil)
	zoned.RemoteAddr = "[fe80::1%eth0]:5000"
	linkLocal := []netip.Prefix{netip.MustParsePrefix("fe80::/10")}
	if !IsTrusted(zoned, linkLocal) || ClientAddr(zoned, linkLocal) != netip.MustParseAddr("fe80::1") {
		t.Errorf("zone: trusted %v, address %s", IsTrusted(zoned, linkLocal), ClientAddr(zoned, linkLocal))
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "garbage"
	if got := ClientAddr(r, trusted); got.IsValid() {
		t.Errorf("garbage peer: %s", got)
	}
}
