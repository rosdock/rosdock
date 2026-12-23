package dnscheck

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// viewRig is a rig whose agents look names up: each name answers as answers says, per agent
// first ("agent name").
type viewRig struct {
	*rig
	agents  []string
	code    string // the code of every lookup, such as an old agent
	lookups [][]protocol.DNSQuestion
	slow    time.Duration // how long each lookup takes on the clock of the rig
	nothing bool          // a lookup without answers and without a code
	// sites are the sites of the hosts (D-186); nil puts every host at one site, so that every
	// agent looks up every name as before D-186.
	sites map[string]string
}

func newViewRig(t *testing.T, agents ...string) *viewRig {
	v := &viewRig{rig: newRig(t), agents: agents}
	v.s.o.Views = func() []string { v.mu.Lock(); defer v.mu.Unlock(); return slices.Clone(v.agents) }
	v.s.o.Sites = func() map[string]string {
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.sites != nil {
			return v.sites
		}
		one := map[string]string{}
		for _, j := range v.jobs {
			one[j.Agent] = "home"
		}
		for _, a := range v.agents {
			one[a] = "home"
		}
		return one
	}
	v.s.o.Lookup = func(_ context.Context, agent string, qs []protocol.DNSQuestion) (*protocol.DNSLookupData, string, error) {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.lookups = append(v.lookups, qs)
		v.now = v.now.Add(v.slow) // viewRound looks up in the goroutine of the test
		if v.nothing {
			return nil, "", nil
		}
		if v.code != "" {
			return nil, v.code, fmt.Errorf("lookup: %s", v.code)
		}
		d := &protocol.DNSLookupData{Server: "10.0.0.53:53"}
		for _, q := range qs {
			a, ok := v.answers[agent+" "+q.Name]
			if !ok {
				a = v.answers[q.Name]
			}
			x := protocol.DNSAnswer{DNSQuestion: q, Exists: a.Exists, NXDomain: a.NXDomain, CNAMEs: a.CNAMEs, Code: a.Code}
			for _, ip := range a.Addrs {
				x.Addrs = append(x.Addrs, ip.String())
			}
			d.Answers = append(d.Answers, x)
		}
		return d, "", nil
	}
	return v
}

// viewRound reads the names and lets every agent whose round is due look them up.
func (v *viewRig) viewRound() {
	v.s.sync(v.now)
	for _, a := range v.s.dueViews(v.now, 100) {
		v.s.lookup(context.Background(), a)
	}
}

func (v *viewRig) viewResult(host, name, agent string) Result {
	v.t.Helper()
	for _, res := range v.s.Of(host) {
		if res.Name == name && res.View == agent {
			return res
		}
	}
	v.t.Fatalf("no result of %s for %s at %s", agent, name, host)
	return Result{}
}

// D-186: an agent looks up the names of the hosts of its site, a host without a site is a site
// of its own, and the settings give an agent more names to look up, before the others.
func TestViewsBySite(t *testing.T) {
	v := newViewRig(t, "a1", "a2", "b1", "c1")
	v.sites = map[string]string{"a1": "A", "a2": "A", "h1": "A", "b1": "B"}
	v.jobs = []Job{
		{Agent: "h1", Container: "web", Record: Record{Name: "app.example.org"}},
		{Agent: "h1", Container: "web", Record: Record{Name: "Wiki.example.org."}},
		{Agent: "b1", Container: "db", Record: Record{Name: "db.example.org"}},
		{Agent: "lone", Container: "x", Record: Record{Name: "lone.example.org"}}, // no site
		{Agent: "c1", Container: "y", Record: Record{Name: "c.example.org"}},      // no site
	}
	v.cfg.AlsoFrom = []rosdockyml.DNSAlsoFrom{{Name: "wiki.example.org", Agents: []string{"b1", "gone"}}}
	v.s.sync(v.now)
	asks := func(agent string) []string {
		var out []string
		for j := range v.s.viewJobs(fair(slices.Clone(v.jobs)), v.cfg.AlsoFrom)(agent) {
			out = append(out, j.Name)
		}
		return out
	}
	for agent, want := range map[string][]string{
		"a1": {"app.example.org", "Wiki.example.org."},
		"a2": {"app.example.org", "Wiki.example.org."},
		"b1": {"Wiki.example.org.", "db.example.org"}, // the name the settings give it first
		"c1": {"c.example.org"},                       // its own host only
	} {
		if got := asks(agent); !slices.Equal(got, want) {
			t.Errorf("%s asks %v, want %v", agent, got, want)
		}
	}
	// No agent asks the name of the host without a site and without an agent.
	for _, res := range v.s.Of("lone") {
		if res.View != "" {
			t.Errorf("lone asked by %s", res.View)
		}
	}
	if got := v.viewResult("h1", "Wiki.example.org.", "b1"); got.State != StatePending {
		t.Errorf("b1 at wiki: %+v", got)
	}
	for _, res := range v.s.Of("h1") {
		if res.View == "c1" || res.View == "b1" && res.Name == "app.example.org" {
			t.Errorf("asked by an agent of another site: %+v", res)
		}
	}
}

// D-186: the jobs an agent looks up are not copied for each agent: going through them costs no
// memory, however many agents share a site.
func TestViewJobsMemory(t *testing.T) {
	v := newViewRig(t)
	jobs := make([]Job, 2000)
	for i := range jobs {
		jobs[i] = Job{Agent: fmt.Sprintf("h%d", i%5), Container: "c", Record: Record{Name: fmt.Sprintf("n%d.example.org", i)}}
	}
	agents := make([]string, 200)
	for i := range agents {
		agents[i] = fmt.Sprintf("a%d", i)
	}
	v.sites = map[string]string{}
	for _, a := range append(agents, "h0", "h1", "h2", "h3", "h4") {
		v.sites[a] = "home"
	}
	mine := v.s.viewJobs(jobs, []rosdockyml.DNSAlsoFrom{{Name: "n1.example.org", Agents: []string{"a1"}}})
	n := 0
	allocs := testing.AllocsPerRun(3, func() {
		n = 0
		for _, a := range agents {
			for range mine(a) {
				n++
			}
		}
	})
	if n != len(agents)*len(jobs) {
		t.Errorf("%d jobs looked up", n)
	}
	if allocs > float64(4*len(agents)) { // the closures of each agent, never a job
		t.Errorf("%v allocations for %d agents", allocs, len(agents))
	}
}

// D-171: the agent of each host that looks names up asks the names of all hosts at the DNS
// server of its own system; its answers stand beside those of the server and only show, unless
// their findings are switched on.
func TestViews(t *testing.T) {
	v := newViewRig(t, "h2")
	v.jobs = []Job{
		{Agent: "h1", Container: "web", Record: Record{Name: "app.example.org", Target: "192.168.1.10"}},
		{Agent: "h1", Container: "web", Record: Record{Name: "*.example.org"}},
		{Agent: "h2", Container: "db", Record: Record{Name: "db.example.org"}},
	}
	v.answers["app.example.org"] = found("192.168.1.10")
	v.answers["h2 app.example.org"] = found("203.0.113.7") // split DNS at the site of h2
	v.answers["db.example.org"] = found("192.168.1.20")
	v.s.sync(v.now)
	if got := v.viewResult("h1", "app.example.org", "h2"); got.State != StatePending || !got.Quiet || got.Server != "" {
		t.Errorf("before: %+v", got)
	}
	v.round()
	v.viewRound()
	if len(v.lookups) != 1 || len(v.lookups[0]) != 2 {
		t.Fatalf("one job with the two names, no wildcard: %+v", v.lookups)
	}
	got := v.viewResult("h1", "app.example.org", "h2")
	if got.State != StateOther || got.Server != "10.0.0.53:53" || !got.Quiet || got.Report || !slices.Equal(got.Answers, []string{"203.0.113.7"}) {
		t.Errorf("agent of h2: %+v", got)
	}
	if srv := v.result("h1", "app.example.org"); srv.View != "" || srv.State != StateOK {
		t.Errorf("the server's own answer: %+v", srv)
	}
	if got := v.viewResult("h2", "db.example.org", "h2"); got.State != StateOK {
		t.Errorf("own names too: %+v", got)
	}
	// The wildcard is skipped for the DNS servers and not asked by the agent at all.
	for _, res := range v.s.Of("h1") {
		if res.View != "" && res.Name == "*.example.org" {
			t.Errorf("wildcard for the agent: %+v", res)
		}
	}
	// Twice the same: a finding only with the findings of the agents switched on; asked again
	// after 5 minutes until then.
	v.now = v.now.Add(retryAfter)
	v.viewRound()
	if got := v.viewResult("h1", "app.example.org", "h2"); got.Report || !got.Quiet {
		t.Errorf("findings off: %+v", got)
	}
	v.mu.Lock()
	v.cfg.AgentFindings = true
	v.mu.Unlock()
	v.s.sync(v.now)
	if got := v.viewResult("h1", "app.example.org", "h2"); !got.Report || got.Quiet {
		t.Errorf("findings on: %+v", got)
	}
	// Not again before the interval.
	n := len(v.lookups)
	v.now = v.now.Add(retryAfter)
	v.viewRound()
	if len(v.lookups) != n {
		t.Errorf("asked again before the interval: %d", len(v.lookups)-n)
	}
	// Check now asks the agents too.
	if err := v.s.Now(); err != nil {
		t.Fatal(err)
	}
	v.viewRound()
	if len(v.lookups) != n+1 {
		t.Errorf("Check now: %d lookups", len(v.lookups)-n)
	}
	st := v.s.Views()
	if len(st) != 1 || st[0].Agent != "h2" || st[0].Address != "10.0.0.53:53" || st[0].Names != 2 || st[0].Failed != 0 || !st[0].Last.Equal(v.now) {
		t.Errorf("status: %+v", st)
	}
	// Switched off: its answers go at once.
	v.mu.Lock()
	v.agents = nil
	v.mu.Unlock()
	v.s.sync(v.now)
	for _, res := range v.s.Of("h1") {
		if res.View != "" {
			t.Errorf("after switching off: %+v", res)
		}
	}
	if len(v.s.Views()) != 0 {
		t.Error("status after switching off")
	}
}

// An agent too old to look names up says so at each name, and is asked again at the next round,
// not after 5 minutes; a new name for an agent judges the answer it has.
func TestViewsOldAgent(t *testing.T) {
	v := newViewRig(t, "h2")
	v.code = CodeAgentOld
	v.jobs = []Job{{Agent: "h1", Container: "web", Record: Record{Name: "app.example.org"}}}
	v.viewRound()
	if got := v.viewResult("h1", "app.example.org", "h2"); got.State != StateFailed || got.Code != CodeAgentOld {
		t.Errorf("old agent: %+v", got)
	}
	if st := v.s.Views(); len(st) != 1 || st[0].Code != CodeAgentOld || !st[0].CodeAt.Equal(v.now) {
		t.Errorf("status: %+v", st)
	}
	n := len(v.lookups)
	v.now = v.now.Add(retryAfter)
	v.viewRound()
	if len(v.lookups) != n {
		t.Error("an old agent was asked again after 5 minutes")
	}
	v.now = v.now.Add(time.Hour)
	v.mu.Lock()
	v.code = ""
	v.mu.Unlock()
	v.answers["app.example.org"] = found("192.168.1.10")
	v.viewRound()
	if got := v.viewResult("h1", "app.example.org", "h2"); got.State != StateOK {
		t.Errorf("updated agent: %+v", got)
	}
	// With answers the time of the error goes with it.
	if st := v.s.Views(); len(st) != 1 || st[0].Code != "" || !st[0].CodeAt.IsZero() || !st[0].Last.Equal(v.now) {
		t.Errorf("status after answers: %+v", st)
	}
	// Another container with the same name: judged from the answer the agent gave.
	v.jobs = append(v.jobs, Job{Agent: "h1", Container: "web2", Record: Record{Name: "app.example.org", Target: "192.168.1.99"}})
	v.s.sync(v.now)
	for _, res := range v.s.Of("h1") {
		if res.Container == "web2" && res.View == "h2" && res.State != StateOther {
			t.Errorf("new name: %+v", res)
		}
	}
}

// An agent without a connection, or one that did not answer in time, is asked again at the next
// round, not after 5 minutes: it would only hold a place of the lookups.
func TestViewsUnreachable(t *testing.T) {
	for _, code := range []string{CodeAgentUnreachable, protocol.ResultExpired} {
		v := newViewRig(t, "h2")
		v.code = code
		v.jobs = []Job{{Agent: "h1", Container: "web", Record: Record{Name: "app.example.org"}}}
		v.viewRound()
		if got := v.viewResult("h1", "app.example.org", "h2"); got.State != StateFailed || got.Code != code {
			t.Errorf("%s: %+v", code, got)
		}
		n := len(v.lookups)
		v.now = v.now.Add(retryAfter)
		v.viewRound()
		if len(v.lookups) != n {
			t.Errorf("%s: asked again after 5 minutes", code)
		}
		v.now = v.now.Add(time.Hour)
		v.viewRound()
		if len(v.lookups) == n {
			t.Errorf("%s: not asked at the next round", code)
		}
	}
}

// A lookup without answers and without a reason counts as a bad answer, without a panic.
func TestViewsNoData(t *testing.T) {
	v := newViewRig(t, "h2")
	v.nothing = true
	v.jobs = []Job{{Agent: "h1", Container: "web", Record: Record{Name: "app.example.org"}}}
	v.viewRound()
	if got := v.viewResult("h1", "app.example.org", "h2"); got.State != StateFailed || got.Code != CodeBadAnswer {
		t.Errorf("no data: %+v", got)
	}
}

// An agent that answers each job late holds a place of the lookups no longer than viewRoundMax;
// the names left wait for the next round.
func TestViewsRoundMax(t *testing.T) {
	v := newViewRig(t, "h2")
	v.slow = 3 * time.Minute
	for i := range 500 {
		v.jobs = append(v.jobs, Job{Agent: "h1", Container: fmt.Sprintf("c%03d", i), Record: Record{Name: fmt.Sprintf("n%03d.example.org", i)}})
	}
	v.viewRound()
	if got := len(v.lookups); got != 4 { // 0, 3, 6 and 9 minutes in; at 12 it stops
		t.Errorf("%d jobs in a round", got)
	}
}

// The names go out in jobs of at most 25 that fit the params of a job, each name once, and
// at most 500 names per agent; the rest is marked as over the limit.
func TestViewsBatches(t *testing.T) {
	v := newViewRig(t, "h2")
	for i := range 520 {
		v.jobs = append(v.jobs, Job{Agent: "h1", Container: fmt.Sprintf("c%03d", i), Record: Record{Name: fmt.Sprintf("n%03d.example.org", i)}})
	}
	v.jobs = append(v.jobs, Job{Agent: "h1", Container: "twice", Record: Record{Name: "n000.example.org"}})
	v.viewRound()
	total := 0
	seen := map[protocol.DNSQuestion]bool{}
	for _, qs := range v.lookups {
		p := protocol.DNSLookupParams{Names: qs}
		if err := p.Check(); err != nil {
			t.Fatalf("job of %d names: %v", len(qs), err)
		}
		if b, err := protocol.EncodeParams(p); err != nil || len(b) > protocol.MaxJobParams {
			t.Fatalf("params: %d %v", len(b), err)
		}
		for _, q := range qs {
			if seen[q] {
				t.Errorf("asked twice: %v", q)
			}
			seen[q] = true
		}
		total += len(qs)
	}
	if total != maxViewNames || len(v.lookups) != maxViewNames/protocol.MaxDNSLookupNames {
		t.Errorf("%d names in %d jobs", total, len(v.lookups))
	}
	limit := 0
	for _, res := range v.s.Of("h1") {
		if res.View == "h2" && res.Code == CodeLimit {
			limit++
		}
	}
	if limit != 20 {
		t.Errorf("over the limit: %d", limit)
	}
	// Long names: fewer of them in a job.
	long := make([]qkey, 25)
	for i := range long {
		long[i] = qkey{name: fmt.Sprintf("%s.%s.%s.n%02d.example.org", rep('a', 63), rep('b', 63), rep('c', 50), i)}
	}
	for _, b := range batches(long) {
		qs := make([]protocol.DNSQuestion, len(b))
		for i, q := range b {
			qs[i] = protocol.DNSQuestion{Name: q.name}
		}
		if raw, err := protocol.EncodeParams(protocol.DNSLookupParams{Names: qs}); err != nil || len(raw) > protocol.MaxJobParams {
			t.Errorf("long names: %d bytes, %v", len(raw), err)
		}
	}
}

func rep(c byte, n int) string { return string(slices.Repeat([]byte{c}, n)) }
