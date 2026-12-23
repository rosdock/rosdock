// Package dnscheck checks whether the records that dnsweaver should create exist, and where
// they lead (architecture D-162), asked by the server and by agents (D-171). It asks; it never
// changes a record.
package dnscheck

import (
	"context"
	"net/netip"
	"slices"
	"strings"

	"github.com/rosdock/rosdock/internal/dnsq"
)

// What the questions of dnsq are called here.
type (
	Answer    = dnsq.Answer
	QueryFunc = dnsq.QueryFunc
)

var (
	Query        = dnsq.Query
	Querier      = dnsq.Querier
	Normalize    = dnsq.Normalize
	SystemServer = dnsq.SystemServer
	Ask          = dnsq.Ask
)

// Codes of an answer that is no answer to the question (dnsq).
const (
	CodeTimeout     = dnsq.CodeTimeout
	CodeUnreachable = dnsq.CodeUnreachable
	CodeRefused     = dnsq.CodeRefused
	CodeServFail    = dnsq.CodeServFail
	CodeBadAnswer   = dnsq.CodeBadAnswer
	CodeOther       = dnsq.CodeOther
	CodeTLS         = dnsq.CodeTLS
	CodeHTTP        = dnsq.CodeHTTP
)

const maxAddrs = dnsq.MaxAddrs

// Record is a name to check: from the labels of dnsweaver, a host name of a route (D-149,
// D-185) or a name entered by hand at a host (D-162).
type Record struct {
	Name string `json:"name"`
	// Source is where the name comes from: "dnsweaver" for its labels and the routes it makes
	// records for, the kind of the proxy for the other routes (traefik, caddy, …), "" by hand.
	Source string `json:"source,omitempty"`
	// Type is A, AAAA, CNAME or "" (the default of dnsweaver).
	Type string `json:"type,omitempty"`
	// Target is what the record should lead to: an IP address or a name; "" for any.
	Target string `json:"target,omitempty"`
}

// SourceDNSWeaver is the source of the names of dnsweaver (D-185).
const SourceDNSWeaver = "dnsweaver"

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

// Skip reports why a record is not checked, "" if it is.
func Skip(r Record) string {
	n := Normalize(r.Name)
	switch {
	case strings.Contains(n, "*"):
		return SkipWildcard
	case r.Type != "" && r.Type != "A" && r.Type != "AAAA" && r.Type != "CNAME":
		return SkipType
	case !dnsq.ValidName(n):
		return SkipName
	}
	return ""
}

// Check asks server about r and compares the answer with what it should lead to.
func Check(ctx context.Context, q QueryFunc, server string, r Record) Outcome {
	if why := Skip(r); why != "" {
		return Outcome{State: StateSkipped, Code: why}
	}
	return Judge(Ask(ctx, q, server, r.Name, r.Type), r.Target)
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
	return slices.Contains(a.CNAMEs, Normalize(t)) || slices.Contains(a.Reach, Normalize(t))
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
