package agents

import (
	"context"
	"errors"
	"slices"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/audit"
)

// Codes of a lookup by an agent that gave no answers (D-171), besides those of the job.
const (
	CodeDNSAgentOld         = "dns.agent_old"         // the rosdock of the host is too old to look names up
	CodeDNSAgentUnreachable = "dns.agent_unreachable" // the agent has no connection now
	codeDNSFailed           = "dns.ask_failed"
)

// DNSLookup asks the agent of a host to look the names up at the DNS server of its own system
// (D-171): one direct job, names only. code says why there are no answers. An agent without a
// connection gets no job: it would only hold a place of the lookups until the job expires.
func (r *Registry) DNSLookup(ctx context.Context, agent string, qs []protocol.DNSQuestion) (*protocol.DNSLookupData, string, error) {
	r.mu.Lock()
	a := r.host(agent)
	reachable := a != nil && r.connected(a, r.o.Now())
	local := a != nil && a == r.local
	r.mu.Unlock()
	if a == nil || local { // the own host asks as the server does, never by a job
		return nil, codeDNSFailed, ErrNotFound
	}
	if !reachable {
		return nil, CodeDNSAgentUnreachable, ErrUnreachable
	}
	j, err := r.newJob(ctx, agent, protocol.KindDNSLookup, audit.ActorBot, protocol.DNSLookupParams{Names: qs})
	if err != nil {
		return nil, codeDNSFailed, err
	}
	res, err := r.wait(ctx, j)
	var je *JobError
	switch {
	case errors.As(err, &je) && je.Code == protocol.ResultKindUnknown:
		return nil, CodeDNSAgentOld, err
	case errors.As(err, &je):
		return nil, je.Code, err
	case errors.Is(err, ErrJobExpired):
		return nil, protocol.ResultExpired, err
	case err != nil:
		return nil, codeDNSFailed, err
	}
	var d protocol.DNSLookupData
	if err := res.DecodeData(&d); err != nil { // checked when it arrived
		return nil, CodeResultInvalid, err
	}
	return &d, "", nil
}

// validLookup reports whether data is a result of the lookup with params: each answer to a
// name it asked, so that an agent cannot add names of its own.
func validLookup(params []byte, d protocol.DNSLookupData) bool {
	j := protocol.Job{Kind: protocol.KindDNSLookup, Params: params}
	var p protocol.DNSLookupParams
	if j.DecodeParams(&p) != nil || p.Check() != nil || d.Check() != nil {
		return false
	}
	for _, a := range d.Answers {
		if !slices.Contains(p.Names, a.DNSQuestion) {
			return false
		}
	}
	return true
}
