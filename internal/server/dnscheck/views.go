package dnscheck

import (
	"context"
	"hash/fnv"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// Bounds of the lookups by the agents (D-171).
const (
	maxViewNames = 500 // names an agent looks up in a round
	viewParallel = 4   // agents that look names up at once
	// viewParams is the most bytes of names in one job, with room below MaxJobParams.
	viewParams = protocol.MaxJobParams - 512
)

// CodeAgentOld: the rosdock of the host is too old to look names up; it is not asked again
// before the next round.
const CodeAgentOld = "dns.agent_old"

// CodeAgentUnreachable: the agent has no connection now; it is asked again at the next round.
const CodeAgentUnreachable = "dns.agent_unreachable"

// viewRoundMax bounds a round of an agent: one that answers each job just before it expires
// holds a place of the lookups no longer than this; the names left wait for the next round.
const viewRoundMax = 10 * time.Minute

// waitsForRound reports whether a round without answers waits for the next interval, not for a
// retry after 5 minutes: the agent is too old, has no connection, or did not answer in time.
func waitsForRound(code string) bool {
	return code == CodeAgentOld || code == CodeAgentUnreachable || code == protocol.ResultExpired
}

// LookupFunc asks the agent of a host to look names up at the DNS server of its own system; code
// says why there are no answers.
type LookupFunc func(ctx context.Context, agent string, qs []protocol.DNSQuestion) (*protocol.DNSLookupData, string, error)

// view is the lookup by the agent of one host: the names of the hosts of its site and those the
// settings give it too (D-186), as the DNS server of its own system answers them (D-171).
type view struct {
	next    time.Time
	running bool
	want    []qkey // the questions of the next round, each once, at most maxViewNames
	answers map[qkey]Answer
	at      time.Time // of the last round with answers
	server  string    // the DNS server that the agent asked
	code    string    // why the last round gave no answers
	codeAt  time.Time
}

// viewKey is the name under which the answers of the agent of a host stand among the DNS
// servers: no name in the settings starts with a zero byte.
func viewKey(agent string) string { return "\x00" + agent }

// viewOf returns the host of a view key, "" for a DNS server of the settings.
func viewOf(server string) string {
	a, ok := strings.CutPrefix(server, "\x00")
	if !ok {
		return ""
	}
	return a
}

// syncViews keeps the views of the agents that look names up now and drops the rest at once.
// Callers hold s.mu.
func (s *Service) syncViews(now time.Time, agents []string, want map[qkey]bool) {
	for a := range s.views {
		if !slices.Contains(agents, a) {
			delete(s.views, a)
		}
	}
	for _, a := range agents {
		v := s.views[a]
		if v == nil {
			v = &view{next: now.Add(spreadAgent(a, s.first)), answers: map[qkey]Answer{}}
			s.views[a] = v
		}
		v.want = v.want[:0]
		for qk := range want {
			if qk.server == viewKey(a) {
				v.want = append(v.want, qk)
			}
		}
		slices.SortFunc(v.want, func(x, y qkey) int { return strings.Compare(x.name+"\x00"+x.typ, y.name+"\x00"+y.typ) })
		for qk := range v.answers {
			if !slices.Contains(v.want, qk) {
				delete(v.answers, qk)
			}
		}
	}
}

// spreadAgent returns a fixed share of d for an agent, so that not all look up at once.
func spreadAgent(agent string, d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(agent))
	return time.Duration(h.Sum64() % uint64(d)) // #nosec G115 -- d is a positive constant
}

// dueViews returns the agents whose round is due, at most free of them, and marks them running.
func (s *Service) dueViews(now time.Time, free int) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for a, v := range s.views {
		if len(out) >= free {
			break
		}
		if !v.running && !v.next.After(now) && len(v.want) > 0 && s.o.Lookup != nil {
			v.running = true
			out = append(out, a)
		}
	}
	slices.Sort(out)
	return out
}

// startViews starts the rounds that are due, each in its own goroutine, at most viewParallel
// at once.
func (s *Service) startViews(ctx context.Context, wg *sync.WaitGroup, sem chan struct{}) {
	for _, a := range s.dueViews(s.o.Now(), cap(sem)-len(sem)) {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			s.lookup(ctx, a)
		})
	}
}

// lookup lets the agent of a host look up all names of its round, in jobs of at most
// MaxDNSLookupNames names that fit the params of a job, and judges the answers.
func (s *Service) lookup(ctx context.Context, agent string) {
	s.mu.Lock()
	v := s.views[agent]
	if v == nil {
		s.mu.Unlock()
		return
	}
	want := slices.Clone(v.want)
	interval := s.cfg.Interval
	s.mu.Unlock()
	if interval <= 0 {
		interval = rosdockyml.DefaultDNSInterval
	}
	server, code, failed := "", "", false
	var changed []string
	start := s.o.Now()
	for _, batch := range batches(want) {
		if s.o.Now().Sub(start) > viewRoundMax {
			break
		}
		qs := make([]protocol.DNSQuestion, len(batch))
		for i, qk := range batch {
			qs[i] = protocol.DNSQuestion{Name: qk.name, Type: qk.typ}
		}
		data, c, _ := s.o.Lookup(ctx, agent, qs)
		if ctx.Err() != nil {
			return
		}
		if data == nil && c == "" {
			c = CodeBadAnswer // no answers and no reason: the job as a whole had no answer
		}
		now := s.o.Now()
		s.mu.Lock()
		if s.views[agent] != v { // switched off meanwhile, perhaps on again
			s.mu.Unlock()
			return
		}
		for _, qk := range batch {
			var a Answer
			switch {
			case c != "":
				a = Answer{Code: c}
			default:
				a = answerFrom(data, qk)
			}
			if c == "" {
				v.answers[qk] = a
			}
			ch, f := s.judge(qk, a, now)
			changed, failed = append(changed, ch...), failed || f
		}
		if c != "" {
			code = c
			s.mu.Unlock()
			break
		}
		server = data.Server
		s.mu.Unlock()
	}
	now := s.o.Now()
	s.mu.Lock()
	if s.views[agent] == v {
		v.running = false
		if code == "" {
			v.at, v.server, v.code, v.codeAt = now, server, "", time.Time{}
		} else {
			v.code, v.codeAt = code, now
		}
		v.next = now.Add(interval)
		if failed && !waitsForRound(code) {
			v.next = now.Add(retryAfter)
		}
	}
	s.mu.Unlock()
	s.changed(changed)
}

// batches cuts the questions into jobs: at most MaxDNSLookupNames each, and names of at most
// viewParams bytes with room for the form of JSON.
func batches(qs []qkey) [][]qkey {
	var out [][]qkey
	var cur []qkey
	size := 0
	for _, q := range qs {
		n := len(q.name) + len(q.typ) + 32
		if len(cur) == protocol.MaxDNSLookupNames || len(cur) > 0 && size+n > viewParams {
			out, cur, size = append(out, cur), nil, 0
		}
		cur, size = append(cur, q), size+n
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

// answerFrom returns the answer of the agent to qk; a name it did not answer counts as an answer
// that cannot be read.
func answerFrom(d *protocol.DNSLookupData, qk qkey) Answer {
	i := slices.IndexFunc(d.Answers, func(x protocol.DNSAnswer) bool { return x.Name == qk.name && x.Type == qk.typ })
	if i < 0 {
		return Answer{Code: CodeBadAnswer}
	}
	x := d.Answers[i]
	a := Answer{Exists: x.Exists, NXDomain: x.NXDomain, CNAMEs: x.CNAMEs, Reach: x.Reach, More: x.More, Code: x.Code}
	for _, s := range x.Addrs {
		if ip, err := netip.ParseAddr(s); err == nil { // checked when the result arrived
			a.Addrs = append(a.Addrs, ip)
		}
	}
	return a
}

// ViewStatus is the state of the lookup by the agent of a host, for the page of the settings.
type ViewStatus struct {
	Agent   string    `json:"agent"`
	Address string    `json:"address,omitempty"` // the DNS server it asked the last time
	Names   int       `json:"names"`             // names it looks up
	Failed  int       `json:"failed"`            // of them without an answer the last time
	Last    time.Time `json:"last,omitzero"`     // the last round with answers
	Code    string    `json:"code,omitempty"`    // why the last round gave no answers
	CodeAt  time.Time `json:"code_at,omitzero"`  // when, only with Code
}

// Views returns the state of the lookup by each agent that looks names up.
func (s *Service) Views() []ViewStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ViewStatus, 0, len(s.views))
	for a, v := range s.views {
		st := ViewStatus{Agent: a, Address: v.server, Names: len(v.want), Last: v.at, Code: v.code, CodeAt: v.codeAt}
		for _, ans := range v.answers {
			if ans.Code != "" {
				st.Failed++
			}
		}
		out = append(out, st)
	}
	slices.SortFunc(out, func(x, y ViewStatus) int { return strings.Compare(x.Agent, y.Agent) })
	return out
}
