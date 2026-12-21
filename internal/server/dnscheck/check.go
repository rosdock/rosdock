package dnscheck

import (
	"context"
	"net/netip"
	"slices"
	"strings"

	"golang.org/x/net/dns/dnsmessage"
)

// Record is a name to check: from the labels of dnsweaver or a host name with the mark DNS via
// dnsweaver (D-149).
type Record struct {
	Name string `json:"name"`
	// Type is A, AAAA, CNAME or "" (the default of dnsweaver).
	Type string `json:"type,omitempty"`
	// Target is what the record should lead to: an IP address or a name; "" for any.
	Target string `json:"target,omitempty"`
}

// States of a result.
const (
	StateOK      = "ok"           // there is a record, and it leads where it should
	StateMissing = "missing"      // there is none
	StateOther   = "other-target" // it leads elsewhere
	StateFailed  = "failed"       // the DNS server gave no answer (Code)
	StateSkipped = "skipped"      // not checked (Code)
	StatePending = "pending"      // not asked yet
)

// Why a name is not checked.
const (
	SkipWildcard = "wildcard" // such as *.example.org
	SkipType     = "type"     // a type other than A, AAAA and CNAME
	SkipName     = "name"     // no valid DNS name
)

// Outcome is what one check found.
type Outcome struct {
	State string `json:"state"`
	Code  string `json:"code,omitempty"`
	// Answers are the addresses and names of the answer, as text, at most 20.
	Answers []string `json:"answers,omitzero"`
	More    bool     `json:"more,omitzero"`
}

// QueryFunc asks a DNS server about a name; Query in real life.
type QueryFunc func(ctx context.Context, server, name string, typ dnsmessage.Type) Answer

// Skip reports why a record is not checked, "" if it is.
func Skip(r Record) string {
	n := Normalize(r.Name)
	switch {
	case strings.Contains(n, "*"):
		return SkipWildcard
	case r.Type != "" && r.Type != "A" && r.Type != "AAAA" && r.Type != "CNAME":
		return SkipType
	case !validName(n):
		return SkipName
	}
	return ""
}

// validName reports whether n is a DNS name rosdock asks about: at most 253 characters, labels
// of 1 to 63 letters, digits, - and _, at least two of them.
func validName(n string) bool {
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

// Check asks server about r and compares the answer with what it should lead to.
func Check(ctx context.Context, q QueryFunc, server string, r Record) Outcome {
	if why := Skip(r); why != "" {
		return Outcome{State: StateSkipped, Code: why}
	}
	return Judge(Ask(ctx, q, server, r.Name, r.Type), r.Target)
}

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

// Judge compares an answer with the target a record should lead to.
func Judge(a Answer, target string) Outcome {
	if a.Code != "" {
		return Outcome{State: StateFailed, Code: a.Code}
	}
	out := Outcome{Answers: answers(a), More: a.More}
	switch {
	case !a.Exists && len(a.CNAMEs) == 0:
		out.State = StateMissing
	case leadsTo(a, target):
		out.State = StateOK
	default:
		out.State = StateOther
	}
	return out
}

// leadsTo reports whether the answer leads to target: one of its addresses, or a name of its
// chain. An empty target is any.
func leadsTo(a Answer, target string) bool {
	t := strings.TrimSpace(target)
	if t == "" {
		return true
	}
	if ip, err := netip.ParseAddr(t); err == nil {
		return slices.Contains(a.Addrs, ip.Unmap())
	}
	return slices.Contains(a.CNAMEs, Normalize(t)) || slices.Contains(a.reach, Normalize(t))
}

func answers(a Answer) []string {
	out := make([]string, 0, len(a.CNAMEs)+len(a.Addrs))
	out = append(out, a.CNAMEs...)
	for _, ip := range a.Addrs {
		out = append(out, ip.String())
	}
	if len(out) > maxAddrs {
		out = out[:maxAddrs]
	}
	return out
}
