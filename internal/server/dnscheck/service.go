package dnscheck

import (
	"cmp"
	"context"
	"errors"
	"hash/fnv"
	"iter"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// Bounds of the check (D-162).
const (
	maxNames    = 5000             // names with their DNS server checked
	MaxJobs     = 2 * maxNames     // names of containers kept, skipped and twice ones too
	parallel    = 10               // questions at once
	retryAfter  = 5 * time.Minute  // after a failure
	maxNoAnswer = 10               // questions in a row without an answer pause a DNS server
	nowEvery    = time.Minute      // Check now at most once in this time
	firstSpread = time.Minute      // new names are asked within this time
	reportAfter = 2                // failures in a row before a finding
	jobsEvery   = 10 * time.Second // the names are read again
	tick        = time.Second
)

// Codes of a result besides those of an answer.
const (
	CodeNoServer = "no_server" // the system names no DNS server
	CodeLimit    = "limit"     // over the bound of 5 000 names
	CodePaused   = "paused"    // the DNS server did not answer ten times in a row
)

// Job is a name to check for a container of a host.
type Job struct {
	Agent     string
	Container string
	Record
	// Skip names the DNS servers that the host leaves out.
	Skip []string
}

// Result is the check of a name by a DNS server, for the page of a container and the findings.
type Result struct {
	Container string `json:"container"`
	Record
	Server string `json:"server"` // the name of the DNS server in the settings
	Outcome
	At time.Time `json:"at,omitzero"` // zero before the first answer
	// Report: missing or other-target twice in a row at a DNS server that makes findings;
	// makes a finding.
	Report bool `json:"report,omitzero"`
	// Expect is the target of the DNS server, which comes before the target of the record.
	Expect string `json:"expect,omitempty"`
	// Quiet: the DNS server makes no findings, its answers are only shown.
	Quiet bool `json:"quiet,omitzero"`
	// View is the host whose agent asked the DNS server of its own system (D-171); Server is
	// then the address it asked, "" before its first answer.
	View string `json:"view,omitempty"`
}

// Options are what a Service needs.
type Options struct {
	// Settings returns the global settings.
	Settings func() rosdockyml.DNSCheck
	// Jobs returns the names to check now, of the hosts with the check on.
	Jobs func() []Job
	// OnChange is called with the hosts whose results changed.
	OnChange func(agents []string)
	// Query asks a DNS server; Query of this package if nil.
	Query QueryFunc
	// Views returns the hosts whose agents look the names up too (D-171); none if nil.
	Views func() []string
	// Lookup asks the agent of a host to look names up; needed with Views.
	Lookup LookupFunc
	// Sites returns the site of each host that has one (D-186): an agent looks up the names of
	// the hosts of its site, a host without a site counts as a site of its own. Every host is of
	// its own site if nil.
	Sites func() map[string]string
	// Resolv is the file that names the DNS server of the system; /etc/resolv.conf if "".
	Resolv string
	Now    func() time.Time
	Log    *slog.Logger
}

// ErrTooSoon is returned by Now within a minute of the last time.
var ErrTooSoon = errors.New("dns check: at most once a minute")

// ErrBusy is returned by Test while another test runs.
var ErrBusy = errors.New("dns check: a test runs already")

// qkey is one question: a name of a type to a DNS server.
type qkey struct {
	server string // its name in the settings
	name   string // normalized
	typ    string
}

type asking struct {
	next    time.Time
	at      time.Time
	answer  Answer
	asked   bool // answered once
	running bool
}

type jkey struct {
	agent, container string
	rec              Record
	server           string
}

type jobState struct {
	q        qkey
	out      Outcome
	at       time.Time
	bad      int    // missing or other-target in a row, answers without an answer between them
	badState string // of them
}

type serverState struct {
	noAnswer    int
	pausedUntil time.Time
}

// Service checks the names in the background (D-162). Results stay in memory.
type Service struct {
	o    Options
	wake chan struct{}

	mu        sync.Mutex
	questions map[qkey]*asking
	jobs      map[jkey]*jobState
	byQ       map[qkey][]jkey // the jobs that wait for a question
	servers   map[string]*serverState
	limited   map[jkey]bool
	views     map[string]*view // by host (D-171)
	lastNow   time.Time
	cfg       rosdockyml.DNSCheck
	first     time.Duration // firstSpread; 0 in tests

	testing sync.Mutex // one test at a time
}

// New returns a Service that has checked nothing yet.
func New(o Options) *Service {
	if o.Query == nil {
		o.Query = Query
	}
	if o.Resolv == "" {
		o.Resolv = "/etc/resolv.conf"
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &Service{o: o, wake: make(chan struct{}, 1), questions: map[qkey]*asking{}, jobs: map[jkey]*jobState{},
		byQ: map[qkey][]jkey{}, servers: map[string]*serverState{}, limited: map[jkey]bool{}, views: map[string]*view{}, first: firstSpread}
}

// Wake reads the names again soon, after a change of the settings or the containers.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Now asks every name again at once; at most once a minute.
func (s *Service) Now() error {
	now := s.o.Now()
	s.mu.Lock()
	if !s.lastNow.IsZero() && now.Sub(s.lastNow) < nowEvery {
		s.mu.Unlock()
		return ErrTooSoon
	}
	s.lastNow = now
	for _, q := range s.questions {
		q.next = now
	}
	for _, st := range s.servers {
		st.noAnswer, st.pausedUntil = 0, time.Time{}
	}
	for _, v := range s.views {
		v.next = now
	}
	s.mu.Unlock()
	s.Wake()
	return nil
}

// Run checks until ctx ends. It hands out at most parallel questions at a time, so that a pause,
// switching off and new settings count for the rest of a round at once.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(tick)
	defer t.Stop()
	var wg sync.WaitGroup
	defer wg.Wait()
	sem := make(chan struct{}, parallel)
	viewSem := make(chan struct{}, viewParallel)
	var lastJobs time.Time
round:
	for {
		if now := s.o.Now(); now.Sub(lastJobs) >= jobsEvery || lastJobs.IsZero() {
			s.sync(now)
			lastJobs = now
		}
		s.startViews(ctx, &wg, viewSem)
		batch := s.due(s.o.Now(), parallel)
		for i, k := range batch {
			select {
			case <-s.wake: // switched off perhaps: the rest waits for the new settings
				s.release(batch[i:])
				lastJobs = time.Time{}
				continue round
			default:
			}
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				s.release(batch[i:])
				return
			case <-s.wake: // switched off perhaps: the rest waits for the new settings
				s.release(batch[i:])
				lastJobs = time.Time{}
				continue round
			}
			wg.Go(func() {
				defer func() { <-sem }()
				s.ask(ctx, k)
			})
		}
		if len(batch) == parallel { // perhaps more due
			select {
			case <-ctx.Done():
				return
			case <-s.wake:
				lastJobs = time.Time{}
			default:
			}
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
			lastJobs = time.Time{}
		}
	}
}

// viewJobs returns the jobs each agent looks up (D-186): the names the settings give it too
// first, then those of the hosts of its site, each in the order of jobs and without names that
// are not asked about. It holds every job once, by its place in jobs, not once per agent.
func (s *Service) viewJobs(jobs []Job, also []rosdockyml.DNSAlsoFrom) func(agent string) iter.Seq[Job] {
	var sites map[string]string
	if s.o.Sites != nil {
		sites = s.o.Sites()
	}
	site := func(host string) string {
		if st := sites[host]; st != "" {
			return "site:" + st
		}
		return "host:" + host
	}
	extra := map[string][]string{} // the agents that look a name up too, by name
	for _, a := range also {
		extra[a.Name] = a.Agents
	}
	more := make([][]string, len(jobs)) // the agents of extra for each job
	byAgent := map[string][]int{}       // the jobs that the settings give an agent
	bySite := map[string][]int{}        // the jobs of the hosts of each site
	for i, j := range jobs {
		if Skip(j.Record) != "" {
			continue
		}
		more[i] = extra[Normalize(j.Name)]
		for _, a := range more[i] {
			byAgent[a] = append(byAgent[a], i)
		}
		bySite[site(j.Agent)] = append(bySite[site(j.Agent)], i)
	}
	return func(agent string) iter.Seq[Job] {
		return func(yield func(Job) bool) {
			for _, i := range byAgent[agent] {
				if !yield(jobs[i]) {
					return
				}
			}
			for _, i := range bySite[site(agent)] {
				if !slices.Contains(more[i], agent) && !yield(jobs[i]) {
					return
				}
			}
		}
	}
}

// sync reads the settings and the names, keeps what is still wanted and drops the rest at once.
func (s *Service) sync(now time.Time) {
	cfg := s.o.Settings()
	var agents []string
	if s.o.Views != nil && s.o.Lookup != nil {
		agents = slices.Sorted(slices.Values(s.o.Views()))
		agents = slices.Compact(agents)
	}
	var jobs []Job
	if len(cfg.Servers) > 0 || len(agents) > 0 {
		jobs = s.o.Jobs()
	}
	want := map[jkey]qkey{}
	limited := map[jkey]bool{}
	questions := map[qkey]bool{}
	slices.SortFunc(jobs, func(a, b Job) int {
		return cmp.Or(cmp.Compare(a.Agent, b.Agent), cmp.Compare(rank(a.Source), rank(b.Source)), cmp.Compare(a.Container, b.Container),
			cmp.Compare(a.Name, b.Name), cmp.Compare(a.Type, b.Type), cmp.Compare(a.Target, b.Target), cmp.Compare(a.Source, b.Source))
	})
	for _, j := range fair(jobs) {
		for _, srv := range cfg.Servers {
			if slices.Contains(j.Skip, srv.Name) {
				continue
			}
			jk := jkey{j.Agent, j.Container, j.Record, srv.Name}
			qk := qkey{srv.Name, Normalize(j.Name), j.Type}
			if len(want) >= MaxJobs || Skip(j.Record) == "" && !questions[qk] && len(questions) >= maxNames {
				if len(limited) < MaxJobs {
					limited[jk] = true
				}
				continue
			}
			want[jk] = qk
			if Skip(j.Record) == "" {
				questions[qk] = true
			}
		}
	}
	mine := s.viewJobs(fair(jobs), cfg.AlsoFrom)
	// Every agent that looks names up asks the names of the hosts of its site, and the names
	// that the settings give it too (D-186): those first, then by turns of the hosts, at most
	// maxViewNames (D-171).
	viewQs := map[qkey]bool{}
	for _, a := range agents {
		n, m := 0, 0 // names and entries of the agent: as many entries as the server has at most
		for j := range mine(a) {
			jk := jkey{j.Agent, j.Container, j.Record, viewKey(a)}
			qk := qkey{viewKey(a), Normalize(j.Name), j.Type}
			if (!viewQs[qk] && n >= maxViewNames) || m >= MaxJobs {
				if len(limited) < MaxJobs {
					limited[jk] = true
				}
				continue
			}
			if !viewQs[qk] {
				viewQs[qk] = true
				n++
			}
			m++
			want[jk] = qk
		}
	}
	var changed []string
	s.mu.Lock()
	s.syncViews(now, agents, viewQs)
	// A DNS server with another address under the same name starts again: its answers are of
	// the old address. With another target or switch of findings its names are judged again,
	// from the answers they have, and count from the start.
	for _, srv := range cfg.Servers {
		for _, old := range s.cfg.Servers {
			if old.Name != srv.Name || old == srv {
				continue
			}
			for jk := range s.jobs {
				if jk.server == srv.Name {
					delete(s.jobs, jk)
					changed = append(changed, jk.agent)
				}
			}
			if old.Address == srv.Address {
				continue
			}
			for qk := range s.questions {
				if qk.server == srv.Name {
					delete(s.questions, qk)
				}
			}
			delete(s.servers, srv.Name)
		}
	}
	s.cfg = cfg
	if !maps.Equal(s.limited, limited) {
		for k := range s.limited {
			changed = append(changed, k.agent)
		}
		for k := range limited {
			changed = append(changed, k.agent)
		}
	}
	s.limited = limited
	for jk := range s.jobs {
		if _, ok := want[jk]; !ok {
			delete(s.jobs, jk)
			changed = append(changed, jk.agent)
		}
	}
	for jk, qk := range want {
		if s.jobs[jk] == nil {
			st := &jobState{q: qk}
			if why := Skip(jk.rec); why != "" {
				st.out = Outcome{State: StateSkipped, Code: why}
			} else if q := s.questions[qk]; q != nil && q.asked {
				st.out, st.at = Judge(q.answer, targetOf(cfg, jk)), q.at
			} else if v := s.views[viewOf(jk.server)]; v != nil {
				if a, ok := v.answers[qk]; ok {
					st.out, st.at = Judge(a, targetOf(cfg, jk)), v.at
				}
			}
			s.jobs[jk] = st
			changed = append(changed, jk.agent)
		}
	}
	clear(s.byQ)
	for jk, js := range s.jobs {
		if js.out.State != StateSkipped {
			s.byQ[js.q] = append(s.byQ[js.q], jk)
		}
	}
	for qk := range s.questions {
		if !questions[qk] {
			delete(s.questions, qk)
		}
	}
	for qk := range questions {
		if s.questions[qk] == nil {
			s.questions[qk] = &asking{next: now.Add(spread(qk, s.first))}
		}
	}
	for name := range s.servers {
		if !slices.ContainsFunc(cfg.Servers, func(d rosdockyml.DNSServer) bool { return d.Name == name }) {
			delete(s.servers, name)
		}
	}
	s.mu.Unlock()
	s.changed(changed)
}

// rank puts, within a host, the names by hand (source "") and those of dnsweaver before the
// other routes, so that over the limits the other routes are left out first (D-185).
func rank(source string) int {
	if source == "" || source == SourceDNSWeaver {
		return 0
	}
	return 1
}

// fair takes the jobs, sorted by host, by turns of the hosts: one host with very many names
// cannot push those of the others over the limit.
func fair(jobs []Job) []Job {
	var hosts [][]Job
	for i := 0; i < len(jobs); {
		j := i
		for j < len(jobs) && jobs[j].Agent == jobs[i].Agent {
			j++
		}
		hosts = append(hosts, jobs[i:j])
		i = j
	}
	out := make([]Job, 0, len(jobs))
	for len(hosts) > 0 {
		rest := hosts[:0]
		for _, h := range hosts {
			out = append(out, h[0])
			if len(h) > 1 {
				rest = append(rest, h[1:])
			}
		}
		hosts = rest
	}
	return out
}

// spread returns a fixed share of d for k, so that names are not asked all at once.
func spread(k qkey, d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(k.server + "\x00" + k.name + "\x00" + k.typ))
	return time.Duration(h.Sum64() % uint64(d)) // #nosec G115 -- d is a positive constant
}

// due returns the questions to ask now, the longest waiting first, at most max of them (all for
// 0), and marks them running.
func (s *Service) due(now time.Time, max int) []qkey {
	s.mu.Lock()
	defer s.mu.Unlock()
	type cand struct {
		next time.Time
		k    qkey
	}
	var all []cand
	for k, q := range s.questions {
		if q.running || q.next.After(now) {
			continue
		}
		if st := s.servers[k.server]; st != nil && st.pausedUntil.After(now) {
			continue
		}
		all = append(all, cand{q.next, k})
	}
	slices.SortFunc(all, func(a, b cand) int {
		return cmp.Or(a.next.Compare(b.next), cmp.Compare(a.k.server, b.k.server), cmp.Compare(a.k.name, b.k.name),
			cmp.Compare(a.k.typ, b.k.typ))
	})
	if max > 0 && len(all) > max {
		all = all[:max]
	}
	out := make([]qkey, 0, len(all))
	for _, d := range all {
		s.questions[d.k].running = true
		out = append(out, d.k)
	}
	return out
}

// release gives back questions that were handed out but not asked.
func (s *Service) release(ks []qkey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range ks {
		if q := s.questions[k]; q != nil {
			q.running = false
		}
	}
}

// ask asks one question and judges the answer for every name that waits for it. It asks
// nothing when the question was dropped meanwhile or its DNS server paused.
func (s *Service) ask(ctx context.Context, k qkey) {
	s.mu.Lock()
	q := s.questions[k]
	if q == nil {
		s.mu.Unlock()
		return
	}
	addr, found := "", false
	for _, d := range s.cfg.Servers {
		if d.Name == k.server {
			addr, found = d.Address, true
		}
	}
	if st := s.servers[k.server]; !found || st != nil && st.pausedUntil.After(s.o.Now()) {
		q.running = false
		if !found {
			q.next = s.o.Now().Add(retryAfter)
		} else if st.pausedUntil.After(q.next) {
			q.next = st.pausedUntil
		}
		s.mu.Unlock()
		return
	}
	interval := s.cfg.Interval
	s.mu.Unlock()
	var a Answer
	switch server := s.address(addr); server {
	case "":
		a = Answer{Code: CodeNoServer}
	default:
		a = Ask(ctx, s.o.Query, server, k.name, k.typ)
	}
	if ctx.Err() != nil {
		return
	}
	now := s.o.Now()
	if interval <= 0 {
		interval = rosdockyml.DefaultDNSInterval
	}
	s.mu.Lock()
	if s.questions[k] != q { // dropped meanwhile, perhaps added again
		s.mu.Unlock()
		return
	}
	q.running, q.asked, q.answer, q.at = false, true, a, now
	st := s.servers[k.server]
	if st == nil {
		st = &serverState{}
		s.servers[k.server] = st
	}
	if a.Code == CodeTimeout || a.Code == CodeUnreachable {
		if st.noAnswer++; st.noAnswer >= maxNoAnswer {
			st.pausedUntil = now.Add(interval)
		}
	} else {
		st.noAnswer, st.pausedUntil = 0, time.Time{}
	}
	changed, failed := s.judge(k, a, now)
	q.next = now.Add(interval) // the spread of the first time stays
	if failed {
		q.next = now.Add(retryAfter)
	}
	if st.pausedUntil.After(q.next) {
		q.next = st.pausedUntil
	}
	s.mu.Unlock()
	s.changed(changed)
}

// judge judges the answer to the question k for every name that waits for it, and reports the
// hosts whose results changed and whether one should be asked again soon. Callers hold s.mu.
func (s *Service) judge(k qkey, a Answer, now time.Time) (changed []string, failed bool) {
	for _, jk := range s.byQ[k] {
		js := s.jobs[jk]
		if js == nil || js.q != k || js.out.State == StateSkipped {
			continue
		}
		out := Judge(a, targetOf(s.cfg, jk))
		before, beforeReport := js.out, js.report()
		switch out.State {
		case StateMissing, StateOther:
			if out.State == js.badState {
				js.bad++
			} else {
				js.bad, js.badState = 1, out.State
			}
			// Asked again soon until it is reported; then at the interval like the rest.
			failed = failed || js.bad < reportAfter
		case StateFailed:
			failed = true // the count of missing and other-target stays
			if beforeReport {
				continue // without an answer the finding stays, with the answer that made it
			}
		default:
			js.bad, js.badState = 0, ""
		}
		js.out, js.at = out, now
		if before.State != out.State || before.Code != out.Code || beforeReport != js.report() || !slices.Equal(before.Answers, out.Answers) {
			changed = append(changed, jk.agent)
		}
	}
	return changed, failed
}

func (j *jobState) report() bool {
	return (j.out.State == StateMissing || j.out.State == StateOther) && j.bad >= reportAfter
}

// targetOf is where the name of a job should lead: the target of its DNS server comes before its
// own (D-162).
func targetOf(cfg rosdockyml.DNSCheck, jk jkey) string {
	if srv := serverOf(cfg, jk.server); srv != nil && srv.Target != "" {
		return srv.Target
	}
	return jk.rec.Target
}

func serverOf(cfg rosdockyml.DNSCheck, name string) *rosdockyml.DNSServer {
	if i := slices.IndexFunc(cfg.Servers, func(d rosdockyml.DNSServer) bool { return d.Name == name }); i >= 0 {
		return &cfg.Servers[i]
	}
	return nil
}

// address returns how a DNS server of the settings is asked: host:port, tls://host:port or the
// URL of DoH; "" if the system names none.
func (s *Service) address(a string) string {
	e, err := rosdockyml.ParseDNSServer(a)
	if err != nil {
		return ""
	}
	if e.Kind == rosdockyml.DNSSystem {
		return SystemServer(s.o.Resolv)
	}
	return e.String()
}

// Test asks the DNS server at address about name once, for the button Test (D-162): one test
// at a time, and nothing it finds stays.
func (s *Service) Test(ctx context.Context, address, name, target string) (Outcome, error) {
	if !s.testing.TryLock() {
		return Outcome{}, ErrBusy
	}
	defer s.testing.Unlock()
	server := s.address(address)
	if server == "" {
		return Outcome{State: StateFailed, Code: CodeNoServer}, nil
	}
	return Check(ctx, s.o.Query, server, Record{Name: name, Target: target}), nil
}

// System returns the DNS server of the system as host:port, "" if none is named.
func (s *Service) System() string { return SystemServer(s.o.Resolv) }

func (s *Service) changed(agents []string) {
	if len(agents) == 0 || s.o.OnChange == nil {
		return
	}
	slices.Sort(agents)
	s.o.OnChange(slices.Compact(agents))
}

// Of returns the results of a host, sorted by container, name and DNS server.
func (s *Service) Of(agent string) []Result { return s.results(agent, false)[agent] }

// OfAll returns the results of all hosts by host, each sorted as Of sorts them: one pass over
// the results for a list of every host (D-186), not one per host.
func (s *Service) OfAll() map[string][]Result { return s.results("", true) }

func (s *Service) results(agent string, all bool) map[string][]Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string][]Result{}
	for jk, js := range s.jobs {
		if !all && jk.agent != agent {
			continue
		}
		if a := viewOf(jk.server); a != "" {
			r := Result{Container: jk.container, Record: jk.rec, View: a, Outcome: js.out, At: js.at,
				Report: js.report() && s.cfg.AgentFindings, Quiet: !s.cfg.AgentFindings}
			if v := s.views[a]; v != nil {
				r.Server = v.server
				if r.State == "" && v.code != "" {
					r.Outcome = Outcome{State: StateFailed, Code: v.code}
				}
			}
			if r.State == "" {
				r.State = StatePending
			}
			out[jk.agent] = append(out[jk.agent], r)
			continue
		}
		srv := serverOf(s.cfg, jk.server)
		r := Result{Container: jk.container, Record: jk.rec, Server: jk.server, Outcome: js.out, At: js.at,
			Report: js.report() && srv != nil && srv.Findings, Quiet: srv == nil || !srv.Findings}
		if srv != nil {
			r.Expect = srv.Target
		}
		if r.State == "" {
			r.State = StatePending
			if st := s.servers[jk.server]; st != nil && st.pausedUntil.After(s.o.Now()) {
				r.Outcome = Outcome{State: StateFailed, Code: CodePaused}
			}
		}
		out[jk.agent] = append(out[jk.agent], r)
	}
	for jk := range s.limited {
		if all || jk.agent == agent {
			r := Result{Container: jk.container, Record: jk.rec, Server: jk.server, Outcome: Outcome{State: StateSkipped, Code: CodeLimit}}
			if a := viewOf(jk.server); a != "" {
				r.Server, r.View, r.Quiet = "", a, true
			}
			out[jk.agent] = append(out[jk.agent], r)
		}
	}
	// The DNS servers of the settings first, then the agents.
	for _, rs := range out {
		slices.SortFunc(rs, func(a, b Result) int {
			return cmp.Or(cmp.Compare(a.Container, b.Container), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Type, b.Type),
				cmp.Compare(a.Target, b.Target), cmp.Compare(a.View, b.View), cmp.Compare(a.Server, b.Server))
		})
	}
	return out
}

// Status is the state of a DNS server for the page of the settings.
type Status struct {
	Name    string    `json:"name"`
	Address string    `json:"address"` // host:port asked; "" if the system names none
	Paused  bool      `json:"paused,omitzero"`
	Names   int       `json:"names"`           // names asked
	Failed  int       `json:"failed"`          // of them without an answer the last time
	Last    time.Time `json:"last,omitzero"`   // the last answer
	Code    string    `json:"code,omitempty"`  // of the last question without an answer
	NowAt   time.Time `json:"now_at,omitzero"` // the last Check now
}

// Servers returns the state of each DNS server of the settings.
func (s *Service) Servers() []Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.o.Now()
	out := make([]Status, 0, len(s.cfg.Servers))
	for _, d := range s.cfg.Servers {
		st := Status{Name: d.Name, Address: s.address(d.Address), NowAt: s.lastNow}
		if ss := s.servers[d.Name]; ss != nil {
			st.Paused = ss.pausedUntil.After(now)
		}
		var lastFail time.Time
		for k, q := range s.questions {
			if k.server != d.Name {
				continue
			}
			st.Names++
			if !q.asked {
				continue
			}
			if q.answer.Code != "" {
				st.Failed++
				if q.at.After(lastFail) {
					lastFail, st.Code = q.at, q.answer.Code
				}
			}
			if q.at.After(st.Last) {
				st.Last = q.at
			}
		}
		out = append(out, st)
	}
	return out
}
