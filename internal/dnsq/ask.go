package dnsq

import (
	"context"
	"strings"

	"golang.org/x/net/dns/dnsmessage"
)

// QueryFunc asks a DNS server about a name; Query in real life.
type QueryFunc func(ctx context.Context, server, name string, typ dnsmessage.Type) Answer

// Ask asks server about name for a record of typ (A, AAAA, CNAME or ""): with A, and for "" and
// CNAME also with AAAA when there is no A, so that a name with only an IPv6 address counts.
func Ask(ctx context.Context, q QueryFunc, server, name, typ string) Answer {
	name = Normalize(name)
	t := dnsmessage.TypeA
	if typ == "AAAA" {
		t = dnsmessage.TypeAAAA
	}
	a := q(ctx, server, name, t)
	if a.Code == "" && t == dnsmessage.TypeA && typ != "A" && !a.Exists && len(a.CNAMEs) == 0 && !a.NXDomain {
		a = q(ctx, server, name, dnsmessage.TypeAAAA)
	}
	return a
}

// ValidName reports whether n is a DNS name rosdock asks about: at most 253 characters, labels
// of 1 to 63 letters, digits, - and _, at least two of them.
func ValidName(n string) bool {
	if len(n) == 0 || len(n) > 253 || !strings.Contains(n, ".") {
		return false
	}
	for l := range strings.SplitSeq(n, ".") {
		if l == "" || len(l) > 63 {
			return false
		}
		for i := 0; i < len(l); i++ {
			c := l[i]
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}
