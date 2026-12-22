package hostrun

import (
	"context"
	"encoding/json/v2"
	"net/netip"
	"sync"

	"github.com/rosdock/rosdock/internal/dnsq"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
)

// dnsParallel is how many names an agent looks up at once (D-171).
const dnsParallel = 4

// dnsLookup looks the names of the job up at the DNS server of the agent's own system, the one
// it asks for the address of the server too (D-171). The job names no DNS server: an agent never
// asks another one. Names it had no time for before half the expiry come back as timeout.
func dnsLookup(ctx context.Context, h Host, j protocol.Job) protocol.JobResult {
	var p protocol.DNSLookupParams
	if j.DecodeParams(&p) != nil || p.Check() != nil {
		return protocol.JobResult{Job: j.ID, Status: protocol.JobRejected, Code: protocol.ResultParamsInvalid}
	}
	resolv, query := h.Resolv, h.Query
	if resolv == "" {
		resolv = "/etc/resolv.conf"
	}
	if query == nil {
		query = dnsq.Query
	}
	server := dnsq.SystemServer(resolv)
	if server == "" {
		return protocol.JobResult{Job: j.ID, Status: protocol.JobFailed, Code: protocol.ResultDNSNoServer}
	}
	lctx, cancel := context.WithTimeout(ctx, protocol.DirectJobExpiry/2)
	defer cancel()
	// The zone of a link-local address is asked with, but not sent: the server takes none.
	shown := server
	if ap, err := netip.ParseAddrPort(server); err == nil {
		shown = netip.AddrPortFrom(ap.Addr().WithZone(""), ap.Port()).String()
	}
	data := protocol.DNSLookupData{Server: shown, Answers: make([]protocol.DNSAnswer, len(p.Names))}
	sem := make(chan struct{}, dnsParallel)
	var wg sync.WaitGroup
	for i, q := range p.Names {
		data.Answers[i] = protocol.DNSAnswer{DNSQuestion: q, Code: dnsq.CodeTimeout}
		select {
		case sem <- struct{}{}:
		case <-lctx.Done():
			continue
		}
		wg.Go(func() {
			defer func() { <-sem }()
			a := dnsq.Ask(lctx, query, server, q.Name, q.Type)
			if lctx.Err() != nil && a.Code == "" {
				a = dnsq.Answer{Code: dnsq.CodeTimeout}
			}
			data.Answers[i] = answerOf(q, a)
		})
	}
	wg.Wait()
	b, err := json.Marshal(data, json.Deterministic(true))
	if err != nil {
		return protocol.JobResult{Job: j.ID, Status: protocol.JobFailed, Code: protocol.ResultDNSFailed}
	}
	h.Log.Debug("names looked up", logx.KeyArea, "jobs", "job", j.ID, "count", len(p.Names))
	return protocol.JobResult{Job: j.ID, Status: protocol.JobSucceeded, Data: b}
}

// answerOf writes an answer of dnsq in the form of the protocol.
func answerOf(q protocol.DNSQuestion, a dnsq.Answer) protocol.DNSAnswer {
	out := protocol.DNSAnswer{DNSQuestion: q, Code: a.Code}
	if a.Code != "" {
		return out
	}
	out.Exists, out.NXDomain, out.More = a.Exists, a.NXDomain, a.More
	for _, ip := range a.Addrs {
		out.Addrs = append(out.Addrs, ip.Unmap().WithZone("").String())
	}
	out.CNAMEs, out.Reach = a.CNAMEs, a.Reach
	return out
}
