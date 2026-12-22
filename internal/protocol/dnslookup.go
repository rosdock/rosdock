package protocol

import (
	"fmt"
	"net/netip"
	"slices"

	"github.com/rosdock/rosdock/internal/names"
)

// KindDNSLookup asks the agent to look names up at the DNS server of its own system (D-171).
// An older agent answers job.kind_unknown.
const KindDNSLookup = "dns.lookup"

// Limits of a lookup (D-171). The params of a job are at most MaxJobParams, so a round of up to
// 500 names goes out in jobs of at most MaxDNSLookupNames names that fit them.
const (
	MaxDNSLookupNames = 25 // 4 at a time, 5 seconds each, twice for A and AAAA: within half the expiry
	maxDNSAddrs       = 20 // as dnsq keeps them
	maxDNSCNAMEs      = 10
	maxDNSReach       = 20
)

// Codes of a lookup that failed as a whole.
const (
	ResultDNSNoServer = "dns.no_server" // the system of the agent names no DNS server
	ResultDNSFailed   = "dns.failed"    // the answers could not be written
)

// DNSQuestion is a name to look up with the type of its record: A, AAAA, CNAME or "".
type DNSQuestion struct {
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
}

// DNSLookupParams are the params of dns.lookup: names only, never the address of a DNS server
// (D-171).
type DNSLookupParams struct {
	Names []DNSQuestion `json:"names"`
}

// Check checks the form of the params: 1 to MaxDNSLookupNames valid names, each once.
func (p *DNSLookupParams) Check() error {
	if len(p.Names) == 0 || len(p.Names) > MaxDNSLookupNames {
		return fmt.Errorf("%w: dns.lookup names", ErrPayload)
	}
	for i, q := range p.Names {
		if !names.DNS(q.Name) || !validDNSType(q.Type) || slices.Contains(p.Names[:i], q) {
			return fmt.Errorf("%w: dns.lookup name", ErrPayload)
		}
	}
	return nil
}

func validDNSType(t string) bool {
	return t == "" || t == "A" || t == "AAAA" || t == "CNAME"
}

// DNSLookupData is the result of dns.lookup: the DNS server asked and an answer for each name.
type DNSLookupData struct {
	// Server is the DNS server of the system as host:port.
	Server  string      `json:"server"`
	Answers []DNSAnswer `json:"answers"`
}

// DNSAnswer is what the DNS server said about one name, as dnsq.Answer.
type DNSAnswer struct {
	DNSQuestion
	Exists   bool     `json:"exists,omitzero"`
	NXDomain bool     `json:"nxdomain,omitzero"`
	Addrs    []string `json:"addrs,omitzero"`
	CNAMEs   []string `json:"cnames,omitzero"`
	Reach    []string `json:"reach,omitzero"`
	More     bool     `json:"more,omitzero"`
	Code     string   `json:"code,omitempty"`
}

// DNSAnswerCodes are the codes of an answer that is no answer, as dnsq names them.
var DNSAnswerCodes = []string{"timeout", "unreachable", "refused", "servfail", "bad_answer", "rcode", "tls", "http_status"}

// Check checks the form of the data: a DNS server and at most MaxDNSLookupNames answers, each
// name once, with addresses, names and codes of the fixed forms; nothing of free text.
func (d *DNSLookupData) Check() error {
	// In its canonical form and without a zone, which netip takes as any text.
	if ap, err := netip.ParseAddrPort(d.Server); err != nil || !ap.IsValid() || ap.Addr().Zone() != "" || ap.String() != d.Server {
		return fmt.Errorf("%w: dns.lookup server", ErrPayload)
	}
	if len(d.Answers) > MaxDNSLookupNames {
		return fmt.Errorf("%w: dns.lookup answers", ErrPayload)
	}
	for i, a := range d.Answers {
		if err := a.check(); err != nil {
			return err
		}
		if slices.ContainsFunc(d.Answers[:i], func(b DNSAnswer) bool { return b.DNSQuestion == a.DNSQuestion }) {
			return fmt.Errorf("%w: dns.lookup answer twice", ErrPayload)
		}
	}
	return nil
}

func (a *DNSAnswer) check() error {
	bad := func(what string) error { return fmt.Errorf("%w: dns.lookup %s", ErrPayload, what) }
	switch {
	case !names.DNS(a.Name) || !validDNSType(a.Type):
		return bad("name")
	case a.Code != "" && (!slices.Contains(DNSAnswerCodes, a.Code) || a.Exists || a.NXDomain || len(a.Addrs) > 0 || len(a.CNAMEs) > 0 || len(a.Reach) > 0 || a.More):
		return bad("code")
	case len(a.Addrs) > maxDNSAddrs || len(a.CNAMEs) > maxDNSCNAMEs || len(a.Reach) > maxDNSReach:
		return bad("answer")
	}
	for _, s := range a.Addrs {
		if ip, err := netip.ParseAddr(s); err != nil || ip.Zone() != "" || ip.String() != s {
			return bad("address")
		}
	}
	for _, n := range append(slices.Clip(a.CNAMEs), a.Reach...) {
		if !names.DNS(n) {
			return bad("cname")
		}
	}
	return nil
}
