package dnscheck

import (
	"cmp"
	"context"
	"errors"
	"hash/fnv"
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
}

// Result is the check of a name by a DNS server, for the page of a container and the findings.
type Result struct {
	Container string `json:"container"`
	Record
	Server string `json:"server"` // the name of the DNS server in the settings
	Outcome
	At time.Time `json:"at,omitzero"` // zero before the first answer
	// Report: missing or other-target twice in a row; makes a finding.
	Report bool `json:"report,omitzero"`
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
	// Resolv is the file that names the DNS server of the system; /etc/resolv.conf if "".
	Resolv string
	Now    func() time.Time
	Log    *slog.Logger
}

// ErrTooSoon is returned by Now within a minute of the last time.
var ErrTooSoon = errors.New("dns check: at most once a minute")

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
	q   qkey
	out Outcome
	at  time.Time
	bad int // missing or other-target in a row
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
	servers   map[string]*serverState
	limited   map[jkey]bool
	lastNow   time.Time
	cfg       rosdockyml.DNSCheck
	first     time.Duration // firstSpread; 0 in tests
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
		servers: map[string]*serverState{}, limited: map[jkey]bool{}, first: firstSpread}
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
	s.mu.Unlock()
	s.Wake()
	return nil
}

// Run checks until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(tick)
	defer t.Stop()
	var wg sync.WaitGroup
	defer wg.Wait()
	sem := make(chan struct{}, parallel)
	var lastJobs time.Time
	for {
		if now := s.o.Now(); now.Sub(lastJobs) >= jobsEvery || lastJobs.IsZero() {
			s.sync(now)
			lastJobs = now
		}
		for _, k := range s.due(s.o.Now()) {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			wg.Go(func() {
				defer func() { <-sem }()
				s.ask(ctx, k)
			})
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

// sync reads the settings and the names, keeps what is still wanted and drops the rest at once.
func (s *Service) sync(now time.Time) {
	cfg := s.o.Settings()
	var jobs []Job
	if len(cfg.Servers) > 0 {
		jobs = s.o.Jobs()
	}
	want := map[jkey]qkey{}
	limited := map[jkey]bool{}
	questions := map[qkey]bool{}
	slices.SortFunc(jobs, func(a, b Job) int {
		return cmp.Or(cmp.Compare(a.Agent, b.Agent), cmp.Compare(a.Container, b.Container), cmp.Compare(a.Name, b.Name),
			cmp.Compare(a.Type, b.Type), cmp.Compare(a.Target, b.Target))
	})
	for _, j := range jobs {
		for _, srv := range cfg.Servers {
			jk := jkey{j.Agent, j.Container, j.Record, srv.Name}
			qk := qkey{srv.Name, Normalize(j.Name), j.Type}
			if Skip(j.Record) == "" && !questions[qk] && len(questions) >= maxNames {
				limited[jk] = true
				continue
			}
			want[jk] = qk
			if Skip(j.Record) == "" {
				questions[qk] = true
			}
		}
	}
	var changed []string
	s.mu.Lock()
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
				st.out, st.at = Judge(q.answer, jk.rec.Target), q.at
			}
			s.jobs[jk] = st
			changed = append(changed, jk.agent)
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

// spread returns a fixed share of d for k, so that names are not asked all at once.
func spread(k qkey, d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(k.server + "\x00" + k.name + "\x00" + k.typ))
	return time.Duration(h.Sum64() % uint64(d)) // #nosec G115 -- d is a positive constant
}

// due returns the questions to ask now and marks them running.
func (s *Service) due(now time.Time) []qkey {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []qkey
	for k, q := range s.questions {
		if q.running || q.next.After(now) {
			continue
		}
		if st := s.servers[k.server]; st != nil && st.pausedUntil.After(now) {
			continue
		}
		q.running = true
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b qkey) int { return s.questions[a].next.Compare(s.questions[b].next) })
	return out
}

// ask asks one question and judges the answer for every name that waits for it.
func (s *Service) ask(ctx context.Context, k qkey) {
	s.mu.Lock()
	addr := ""
	for _, d := range s.cfg.Servers {
		if d.Name == k.server {
			addr = d.Address
		}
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
	q := s.questions[k]
	if q == nil { // dropped meanwhile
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
	failed := false
	var changed []string
	for jk, js := range s.jobs {
		if js.q != k || js.out.State == StateSkipped {
			continue
		}
		out := Judge(a, jk.rec.Target)
		before, beforeReport := js.out, js.report()
		switch out.State {
		case StateMissing, StateOther:
			if out.State == before.State {
				js.bad++
			} else {
				js.bad = 1
			}
			failed = true
		case StateFailed:
			failed = true // the count of missing and other-target stays
		default:
			js.bad = 0
		}
		js.out, js.at = out, now
		if before.State != out.State || before.Code != out.Code || beforeReport != js.report() || !slices.Equal(before.Answers, out.Answers) {
			changed = append(changed, jk.agent)
		}
	}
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

func (j *jobState) report() bool {
	return (j.out.State == StateMissing || j.out.State == StateOther) && j.bad >= reportAfter
}

// address returns host:port of a DNS server of the settings, "" if the system names none.
func (s *Service) address(a string) string {
	if a == rosdockyml.DNSSystem {
		return SystemServer(s.o.Resolv)
	}
	ap, err := rosdockyml.DNSServerAddr(a)
	if err != nil {
		return ""
	}
	return ap.String()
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
func (s *Service) Of(agent string) []Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Result
	for jk, js := range s.jobs {
		if jk.agent != agent {
			continue
		}
		r := Result{Container: jk.container, Record: jk.rec, Server: jk.server, Outcome: js.out, At: js.at, Report: js.report()}
		if r.State == "" {
			r.State = StatePending
			if st := s.servers[jk.server]; st != nil && st.pausedUntil.After(s.o.Now()) {
				r.Outcome = Outcome{State: StateFailed, Code: CodePaused}
			}
		}
		out = append(out, r)
	}
	for jk := range s.limited {
		if jk.agent == agent {
			out = append(out, Result{Container: jk.container, Record: jk.rec, Server: jk.server, Outcome: Outcome{State: StateSkipped, Code: CodeLimit}})
		}
	}
	slices.SortFunc(out, func(a, b Result) int {
		return cmp.Or(cmp.Compare(a.Container, b.Container), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Type, b.Type),
			cmp.Compare(a.Target, b.Target), cmp.Compare(a.Server, b.Server))
	})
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
