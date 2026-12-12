package auth

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

// Fuzz targets for everything in this package that reads input from the network (prompt 10).

// FuzzClientAddr: a peer that is not a trusted proxy always gets its own address, whatever
// X-Forwarded-For says; behind a trusted proxy the result is the peer or an address from the
// header, never one with a zone or an IPv4-mapped form.
func FuzzClientAddr(f *testing.F) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("fd00::/8")}
	f.Add("10.0.0.2:443", "198.51.100.7, 10.0.0.3")
	f.Add("10.0.0.2:443", "nonsense, 2001:db8::1")
	f.Add("[fd00::1]:80", "fe80::1%eth0")
	f.Add("[::ffff:10.0.0.2]:1", "::ffff:198.51.100.7,")
	f.Add("198.51.100.7:1", "10.0.0.9")
	f.Add("[fe80::1%eth0]:80", "")
	f.Fuzz(func(t *testing.T, remote, xff string) {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = remote
		r.Header.Set("X-Forwarded-For", xff)
		got := ClientAddr(r, trusted)
		ap, err := netip.ParseAddrPort(remote)
		if err != nil {
			if got.IsValid() {
				t.Fatalf("%q: %s from an unreadable peer", remote, got)
			}
			return
		}
		if got.Zone() != "" || got.Is4In6() {
			t.Fatalf("%q %q: %s", remote, xff, got)
		}
		peer := ap.Addr().Unmap().WithZone("")
		if !isTrusted(peer, trusted) {
			if got != peer {
				t.Fatalf("%q %q: untrusted peer became %s", remote, xff, got)
			}
			return
		}
		if got == peer {
			return
		}
		for h := range strings.SplitSeq(xff, ",") {
			if a, err := netip.ParseAddr(strings.TrimSpace(h)); err == nil && a.Unmap() == got {
				return
			}
		}
		t.Fatalf("%q %q: %s is neither the peer nor in the header", remote, xff, got)
	})
}

// TestValidProxyUserAccepts: names as login proxies send them stay usable.
func TestValidProxyUserAccepts(t *testing.T) {
	for _, u := range []string{"alice", "Alice Smith", "jürgen.müller@example.org", "名前", "o'brien", "rosdock-users", "apikey", strings.Repeat("a", 128)} {
		if got, ok := validProxyUser([]string{u}); !ok || got != u {
			t.Errorf("%q: %q %v", u, got, ok)
		}
	}
	if got, ok := validProxyUser([]string{" alice\t"}); !ok || got != "alice" {
		t.Errorf("surrounding space: %q %v", got, ok)
	}
}

// FuzzProxyUser: an accepted name is exactly one value, printable, at most 128 bytes and
// none of rosdock's own names.
func FuzzProxyUser(f *testing.F) {
	f.Add("alice", "", 1)
	f.Add("alice@example.org", "bob", 2)
	f.Add(" Rosdock-User ", "", 1)
	f.Add("API:token", "", 1)
	f.Add("a\x00b", "", 1)
	f.Add("rosdock-user\u200b", "", 1)
	f.Add("rosdoc\u212a-user", "", 1) // Kelvin sign, lower case k
	f.Fuzz(func(t *testing.T, a, b string, n int) {
		values := []string{a, b}[:min(max(n, 0), 2)]
		u, ok := validProxyUser(values)
		if !ok {
			if u != "" {
				t.Fatalf("%q: refused, but returned %q", values, u)
			}
			return
		}
		if len(values) != 1 || u != strings.TrimSpace(a) || u == "" || len(u) > 128 || !utf8.ValidString(u) {
			t.Fatalf("%q: accepted as %q", values, u)
		}
		for _, c := range u {
			if !unicode.IsPrint(c) {
				t.Fatalf("%q: accepted with %U", u, c)
			}
		}
		l := strings.ToLower(u)
		if slices.Contains(reservedActors, l) || strings.HasPrefix(l, "api:") {
			t.Fatalf("%q: a name of rosdock accepted", u)
		}
	})
}

// FuzzTOTPMatch: a code is accepted only if it is the code of a step within the window.
func FuzzTOTPMatch(f *testing.F) {
	secret := []byte("12345678901234567890") // RFC 6238, appendix B
	now := time.Unix(59, 0)
	for _, c := range []string{"287082", "287 082", " 287082 ", "２８７０８２", "-87082", "28708a", "", "0000000"} {
		f.Add(c)
	}
	f.Fuzz(func(t *testing.T, code string) {
		step, ok := totpMatch(secret, code, now)
		if !ok {
			return
		}
		cur := totpStepAt(now)
		if step < cur-totpWindow || step > cur+totpWindow || totpCode(secret, step) != strings.ReplaceAll(code, " ", "") {
			t.Fatalf("%q: accepted for step %d", code, step)
		}
	})
}

// FuzzSessionID: only the canonical form of 32 bytes is looked up.
func FuzzSessionID(f *testing.F) {
	for _, id := range []string{strings.Repeat("A", 43), strings.Repeat("_", 43), strings.Repeat("A", 42) + "B", strings.Repeat("A", 44), "", "==",
		strings.Repeat("A", 40) + "\r\n\r"} {
		f.Add(id)
	}
	f.Fuzz(func(t *testing.T, id string) {
		if !validID(id) {
			return
		}
		b, err := base64.RawURLEncoding.DecodeString(id)
		if err != nil || len(b) != sessionIDBytes || base64.RawURLEncoding.EncodeToString(b) != id {
			t.Fatalf("%q accepted: %d bytes, %v", id, len(b), err)
		}
	})
}
