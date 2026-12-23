package dnscheck

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/dnsq/dnsqtest"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// rig drives a Service by hand: its clock, its names and what the DNS server answers.
type rig struct {
	t   *testing.T
	s   *Service
	now time.Time

	mu      sync.Mutex
	jobs    []Job
	answers map[string]Answer // name → answer to A; "server name" first
	asked   []string
	changes [][]string
	cfg     rosdockyml.DNSCheck
}

func newRig(t *testing.T) *rig {
	t.Helper()
	dir := t.TempDir()
	resolv := filepath.Join(dir, "resolv.conf")
	if err := os.WriteFile(resolv, []byte("nameserver 192.0.2.53\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, now: time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC), answers: map[string]Answer{},
		cfg: rosdockyml.DNSCheck{Enabled: true, Interval: time.Hour, Servers: rosdockyml.DefaultDNSServers}}
	r.s = New(Options{
		Settings: func() rosdockyml.DNSCheck { r.mu.Lock(); defer r.mu.Unlock(); return r.cfg },
		Jobs:     func() []Job { r.mu.Lock(); defer r.mu.Unlock(); return slices.Clone(r.jobs) },
		OnChange: func(a []string) { r.mu.Lock(); r.changes = append(r.changes, a); r.mu.Unlock() },
		Query: func(_ context.Context, server, name string, typ dnsmessage.Type) Answer {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.asked = append(r.asked, server+" "+typ.String()+" "+name)
			if typ != dnsmessage.TypeA {
				return Answer{}
			}
			if a, ok := r.answers[server+" "+name]; ok {
				return a
			}
			return r.answers[name]
		},
		Resolv: resolv,
		Now:    func() time.Time { return r.now },
	})
	r.s.first = 0
	return r
}

// round reads the names and asks every question that is due.
func (r *rig) round() {
	r.s.sync(r.now)
	for _, k := range r.s.due(r.now, 0) {
		r.s.ask(context.Background(), k)
	}
}

func (r *rig) result(agent, name string) Result {
	r.t.Helper()
	for _, res := range r.s.Of(agent) {
		if res.Name == name {
			return res
		}
	}
	r.t.Fatalf("no result for %s", name)
	return Result{}
}

func (r *rig) askedCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.asked)
}

func found(ip string) Answer {
	return Answer{Exists: true, Addrs: []netip.Addr{netip.MustParseAddr(ip)}}
}

func TestServiceReport(t *testing.T) {
	r := newRig(t)
	r.jobs = []Job{
		{Agent: "h1", Container: "web", Record: Record{Name: "app.example.org", Target: "192.168.1.10"}},
		{Agent: "h1", Container: "web2", Record: Record{Name: "App.example.org.", Target: "192.168.1.10"}},
		{Agent: "h1", Container: "api", Record: Record{Name: "api.example.org", Target: "192.168.1.11"}},
		{Agent: "h1", Container: "web", Record: Record{Name: "*.example.org"}},
	}
	r.answers["app.example.org"] = found("192.168.1.10")
	r.answers["api.example.org"] = found("192.168.1.10")
	r.s.sync(r.now)
	if got := r.result("h1", "app.example.org"); got.State != StatePending {
		t.Errorf("before: %+v", got)
	}
	r.round()
	if n := r.askedFor("app.example.org"); n != 1 {
		t.Errorf("one question for one name: %d", n)
	}
	res := r.s.Of("h1")
	if len(res) != 4 || res[0].Container != "api" || res[0].State != StateOther || res[0].Report ||
		res[2].State != StateOK || res[2].Server != "System" || !res[2].At.Equal(r.now) || res[3].State != StateOK ||
		res[1].State != StateSkipped || res[1].Code != SkipWildcard {
		t.Fatalf("first: %+v", res)
	}
	// Other-target once: asked again after 5 minutes, and only the second time a finding.
	r.now = r.now.Add(4 * time.Minute)
	r.round()
	if n := r.askedFor("api.example.org"); n != 1 {
		t.Errorf("before 5 minutes: %d", n)
	}
	r.now = r.now.Add(time.Minute)
	r.round()
	if got := r.s.Of("h1")[0]; got.State != StateOther || !got.Report {
		t.Errorf("twice: %+v", got)
	}
	// Reported: asked again at the interval, not every 5 minutes.
	n0 := r.askedFor("api.example.org")
	r.now = r.now.Add(30 * time.Minute)
	r.round()
	if r.askedFor("api.example.org") != n0 {
		t.Error("reported, but asked again after 30 minutes")
	}
	r.now = r.now.Add(30 * time.Minute)
	r.round()
	if r.askedFor("api.example.org") != n0+1 {
		t.Error("reported, but not asked after the interval")
	}
	// Repaired: no finding any more, and the next question after the interval.
	r.mu.Lock()
	r.answers["api.example.org"] = found("192.168.1.11")
	r.mu.Unlock()
	r.now = r.now.Add(time.Hour)
	r.round()
	if got := r.s.Of("h1")[0]; got.State != StateOK || got.Report {
		t.Errorf("repaired: %+v", got)
	}
	n := r.askedFor("api.example.org")
	r.now = r.now.Add(59 * time.Minute)
	r.round()
	if r.askedFor("api.example.org") != n {
		t.Error("asked within the interval")
	}
	r.now = r.now.Add(time.Minute)
	r.round()
	if r.askedFor("api.example.org") != n+1 {
		t.Error("not asked after the interval")
	}
	// Switched off: the results go at once.
	r.mu.Lock()
	r.jobs = nil
	r.mu.Unlock()
	r.s.sync(r.now)
	if got := r.s.Of("h1"); len(got) != 0 {
		t.Errorf("off: %+v", got)
	}
	if len(r.changes) == 0 || !slices.Equal(r.changes[len(r.changes)-1], []string{"h1"}) {
		t.Errorf("changes: %v", r.changes)
	}
}

func (r *rig) askedFor(name string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, a := range r.asked {
		if strings.HasSuffix(a, " "+name) {
			n++
		}
	}
	return n
}

// OfAll gives the same as Of for every host, in one pass (D-186).
func TestServiceOfAll(t *testing.T) {
	r := newRig(t)
	r.jobs = []Job{
		{Agent: "h1", Container: "web", Record: Record{Name: "app.example.org", Target: "192.168.1.10"}},
		{Agent: "h1", Container: "api", Record: Record{Name: "api.example.org"}},
		{Agent: "h2", Container: "db", Record: Record{Name: "db.example.org"}},
	}
	r.answers["app.example.org"] = found("192.168.1.10")
	r.s.sync(r.now)
	r.round()
	all := r.s.OfAll()
	if len(all) != 2 {
		t.Fatalf("hosts: %v", all)
	}
	for _, h := range []string{"h1", "h2"} {
		if !reflect.DeepEqual(all[h], r.s.Of(h)) {
			t.Errorf("%s: %+v, Of: %+v", h, all[h], r.s.Of(h))
		}
	}
	if len(all["h1"]) != 2 || all["h1"][0].Container != "api" {
		t.Errorf("h1 sorted: %+v", all["h1"])
	}
}

func TestServiceNoAnswer(t *testing.T) {
	r := newRig(t)
	for i := range 12 {
		name := string(rune('a'+i)) + ".example.org"
		r.jobs = append(r.jobs, Job{Agent: "h1", Container: "c", Record: Record{Name: name}})
		r.answers[name] = Answer{Code: CodeTimeout}
	}
	r.round()
	// Ten without an answer pause the DNS server until the next round: the rest of the round,
	// handed out already, is not asked.
	if n := r.askedCount(); n != maxNoAnswer {
		t.Errorf("asked: %d", n)
	}
	st := r.s.Servers()
	if len(st) != 1 || !st[0].Paused || st[0].Address != "192.0.2.53:53" || st[0].Code != CodeTimeout || st[0].Names != 12 {
		t.Errorf("status: %+v", st)
	}
	for _, res := range r.s.Of("h1") {
		if res.Report || (res.State != StateFailed) || (res.Code != CodeTimeout && res.Code != CodePaused) {
			t.Errorf("%+v", res)
		}
	}
	n := r.askedCount()
	r.now = r.now.Add(30 * time.Minute)
	r.round()
	if r.askedCount() != n {
		t.Error("asked while paused")
	}
	// Check now asks again at once, but at most once a minute.
	if err := r.s.Now(); err != nil {
		t.Fatal(err)
	}
	if err := r.s.Now(); err != ErrTooSoon {
		t.Errorf("twice: %v", err)
	}
	r.round()
	if r.askedCount() == n {
		t.Error("check now did not ask")
	}
}

func TestServiceNoServer(t *testing.T) {
	r := newRig(t)
	r.s.o.Resolv = filepath.Join(t.TempDir(), "none")
	r.jobs = []Job{{Agent: "h1", Container: "c", Record: Record{Name: "app.example.org"}}}
	r.round()
	if got := r.result("h1", "app.example.org"); got.State != StateFailed || got.Code != CodeNoServer {
		t.Errorf("%+v", got)
	}
	if r.askedCount() != 0 {
		t.Error("asked without a server")
	}
}

func TestServiceLimit(t *testing.T) {
	r := newRig(t)
	for i := range maxNames + 2 {
		r.jobs = append(r.jobs, Job{Agent: "h1", Container: "c", Record: Record{Name: "n" + strconv.Itoa(i) + ".example.org"}})
	}
	r.s.sync(r.now)
	limited := 0
	for _, res := range r.s.Of("h1") {
		if res.Code == CodeLimit {
			limited++
		}
	}
	if limited != 2 {
		t.Errorf("over the limit: %d", limited)
	}
}

// D-185: over the limit, the routes of other proxies are left out before the names of dnsweaver,
// though they sort before them by container.
func TestServiceLimitRank(t *testing.T) {
	r := newRig(t)
	for i := range maxNames {
		r.jobs = append(r.jobs, Job{Agent: "h1", Container: "a", Record: Record{Name: "n" + strconv.Itoa(i) + ".example.org", Source: "caddy"}})
	}
	r.jobs = append(r.jobs, Job{Agent: "h1", Container: "z", Record: Record{Name: "weaver.example.org", Source: SourceDNSWeaver}})
	r.s.sync(r.now)
	for _, res := range r.s.Of("h1") {
		if res.Name == "weaver.example.org" && res.Code == CodeLimit {
			t.Error("a name of dnsweaver left out for a route")
		}
	}
}

func TestServiceRun(t *testing.T) {
	f := &dnsqtest.Server{Zone: dnsqtest.TestZone}
	srv := f.Start(t)
	ap := netip.MustParseAddrPort(srv)
	s := New(Options{
		Settings: func() rosdockyml.DNSCheck {
			return rosdockyml.DNSCheck{Enabled: true, Interval: time.Hour, Servers: []rosdockyml.DNSServer{{Name: "Test", Address: ap.String(), Findings: true}}}
		},
		Jobs: func() []Job {
			return []Job{{Agent: "h1", Container: "web", Record: Record{Name: "app.example.org", Target: "192.168.1.10"}}}
		},
	})
	s.first = 0
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if res := s.Of("h1"); len(res) == 1 && res[0].State == StateOK {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no result: %+v", s.Of("h1"))
}

// TestServiceDue: a round is handed out a few at a time, the longest waiting first.
func TestServiceDue(t *testing.T) {
	r := newRig(t)
	for i := range parallel + 5 {
		r.jobs = append(r.jobs, Job{Agent: "h1", Container: "c", Record: Record{Name: "n" + strconv.Itoa(i) + ".example.org"}})
	}
	r.s.sync(r.now)
	first := r.s.due(r.now, parallel)
	if len(first) != parallel {
		t.Fatalf("first: %d", len(first))
	}
	if rest := r.s.due(r.now, parallel); len(rest) != 5 {
		t.Errorf("rest: %d", len(rest))
	}
	if again := r.s.due(r.now, parallel); len(again) != 0 {
		t.Errorf("running ones again: %d", len(again))
	}
	r.s.release(first)
	if back := r.s.due(r.now, 0); len(back) != parallel {
		t.Errorf("released: %d", len(back))
	}
	// Switched off while handed out: nothing is asked.
	r.mu.Lock()
	r.cfg.Servers = nil
	r.mu.Unlock()
	r.s.sync(r.now)
	for _, k := range first {
		r.s.ask(context.Background(), k)
	}
	if n := r.askedCount(); n != 0 {
		t.Errorf("asked after switching off: %d", n)
	}
}

// TestServiceManyJobs: names over the bound of jobs are shown as over the limit, and at most
// MaxJobs of them.
func TestServiceManyJobs(t *testing.T) {
	r := newRig(t)
	for i := range 3 * MaxJobs {
		r.jobs = append(r.jobs, Job{Agent: "h1", Container: "c" + strconv.Itoa(i), Record: Record{Name: "*.example.org"}})
	}
	r.s.sync(r.now)
	res := r.s.Of("h1")
	limited := 0
	for _, x := range res {
		if x.Code == CodeLimit {
			limited++
		}
	}
	if len(r.s.jobs) != MaxJobs || limited != MaxJobs {
		t.Errorf("jobs %d, over the limit %d", len(r.s.jobs), limited)
	}
}

// TestServiceFair: one host with very many names does not push those of another over the limit.
func TestServiceFair(t *testing.T) {
	r := newRig(t)
	for i := range maxNames + 10 {
		r.jobs = append(r.jobs, Job{Agent: "a-big", Container: "c", Record: Record{Name: "n" + strconv.Itoa(i) + ".example.org"}})
	}
	r.jobs = append(r.jobs, Job{Agent: "b-small", Container: "c", Record: Record{Name: "small.example.org"}})
	r.s.sync(r.now)
	if got := r.result("b-small", "small.example.org"); got.Code == CodeLimit {
		t.Errorf("small host over the limit: %+v", got)
	}
}

// TestServiceFailedKeepsFinding: one round without an answer does not take back a finding.
func TestServiceFailedKeepsFinding(t *testing.T) {
	r := newRig(t)
	r.jobs = []Job{{Agent: "h1", Container: "web", Record: Record{Name: "app.example.org"}}}
	r.answers["app.example.org"] = Answer{NXDomain: true}
	r.round()
	r.now = r.now.Add(retryAfter)
	r.round()
	if got := r.result("h1", "app.example.org"); got.State != StateMissing || !got.Report {
		t.Fatalf("twice: %+v", got)
	}
	r.mu.Lock()
	r.answers["app.example.org"] = Answer{Code: CodeServFail}
	r.mu.Unlock()
	r.now = r.now.Add(time.Hour)
	r.round()
	if got := r.result("h1", "app.example.org"); got.State != StateMissing || !got.Report {
		t.Errorf("no answer: %+v", got)
	}
	r.mu.Lock()
	r.answers["app.example.org"] = Answer{NXDomain: true}
	r.mu.Unlock()
	r.now = r.now.Add(retryAfter)
	r.round()
	if got := r.result("h1", "app.example.org"); got.State != StateMissing || !got.Report {
		t.Errorf("missing again: %+v", got)
	}
}

// TestServiceAddressChanged: another address under the same name asks again, and the answers
// of the old address go.
func TestServiceAddressChanged(t *testing.T) {
	r := newRig(t)
	r.cfg.Servers = []rosdockyml.DNSServer{{Name: "Router", Address: "192.0.2.1", Findings: true}}
	r.jobs = []Job{{Agent: "h1", Container: "web", Record: Record{Name: "app.example.org"}}}
	r.answers["app.example.org"] = Answer{NXDomain: true}
	r.round()
	r.now = r.now.Add(retryAfter)
	r.round()
	if got := r.result("h1", "app.example.org"); !got.Report {
		t.Fatalf("before: %+v", got)
	}
	r.mu.Lock()
	r.cfg.Servers = []rosdockyml.DNSServer{{Name: "Router", Address: "192.0.2.2", Findings: true}}
	r.answers["app.example.org"] = found("192.168.1.10")
	r.mu.Unlock()
	r.s.sync(r.now)
	if got := r.result("h1", "app.example.org"); got.State != StatePending || got.Report {
		t.Errorf("after the change: %+v", got)
	}
	r.round()
	if got := r.result("h1", "app.example.org"); got.State != StateOK {
		t.Errorf("asked the new address: %+v", got)
	}
	if !strings.HasPrefix(r.lastAsked(), "192.0.2.2:53 ") {
		t.Errorf("asked: %s", r.lastAsked())
	}
}

func (r *rig) lastAsked() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.asked) == 0 {
		return ""
	}
	return r.asked[len(r.asked)-1]
}

// D-162: several DNS servers. Each one's target comes before the target of the name; only those
// that make findings report; a host can leave some out; another target judges again from the
// answers without asking.
func TestServiceServers(t *testing.T) {
	r := newRig(t)
	r.cfg.Servers = []rosdockyml.DNSServer{
		{Name: "Heim", Address: "192.0.2.1", Findings: true},
		{Name: "Öffentlich", Address: "tls://dns.example.net", Target: "203.0.113.9"},
		{Name: "Quad9", Address: "https://dns.example.net/dns-query"},
	}
	r.jobs = []Job{
		{Agent: "h1", Container: "web", Record: Record{Name: "app.example.org", Target: "192.168.1.10"}},
		{Agent: "h2", Container: "db", Record: Record{Name: "db.example.org"}, Skip: []string{"Öffentlich", "Quad9"}},
	}
	r.answers["192.0.2.1:53 app.example.org"] = found("192.168.1.10")
	r.answers["tls://dns.example.net:853 app.example.org"] = found("192.168.1.10")
	r.answers["https://dns.example.net/dns-query app.example.org"] = Answer{NXDomain: true}
	r.answers["db.example.org"] = Answer{NXDomain: true}
	r.round()
	r.now = r.now.Add(retryAfter)
	r.round()
	byServer := map[string]Result{}
	for _, res := range r.s.Of("h1") {
		byServer[res.Server] = res
	}
	if h := byServer["Heim"]; h.State != StateOK || h.Quiet || h.Expect != "" {
		t.Errorf("Heim: %+v", h)
	}
	// The public one leads elsewhere than its own target, and only shows.
	if o := byServer["Öffentlich"]; o.State != StateOther || o.Report || !o.Quiet || o.Expect != "203.0.113.9" {
		t.Errorf("Öffentlich: %+v", o)
	}
	if q := byServer["Quad9"]; q.State != StateMissing || q.Report || !q.Quiet {
		t.Errorf("Quad9: %+v", q)
	}
	if res := r.s.Of("h2"); len(res) != 1 || res[0].Server != "Heim" || !res[0].Report {
		t.Errorf("h2 leaves two out: %+v", res)
	}
	// Another target: judged again from the answer, without a question.
	before := r.askedCount()
	r.mu.Lock()
	r.cfg.Servers = slices.Clone(r.cfg.Servers) // the settings come new each time
	r.cfg.Servers[1].Target = "192.168.1.10"
	r.mu.Unlock()
	r.s.sync(r.now)
	for _, res := range r.s.Of("h1") {
		if res.Server == "Öffentlich" && res.State != StateOK {
			t.Errorf("after the new target: %+v", res)
		}
	}
	if r.askedCount() != before {
		t.Error("asked again for a new target")
	}
	// Findings switched on: the count starts again, two answers make a finding.
	r.mu.Lock()
	r.cfg.Servers = slices.Clone(r.cfg.Servers) // the settings come new each time
	r.cfg.Servers[2].Findings = true
	r.mu.Unlock()
	r.s.sync(r.now)
	r.now = r.now.Add(time.Hour)
	r.round()
	r.now = r.now.Add(retryAfter)
	r.round()
	for _, res := range r.s.Of("h1") {
		if res.Server == "Quad9" && (!res.Report || res.Quiet) {
			t.Errorf("Quad9 with findings: %+v", res)
		}
	}
}

// TestServiceTest: the button asks once and keeps nothing; a second test meanwhile is refused.
func TestServiceTest(t *testing.T) {
	r := newRig(t)
	r.answers["192.0.2.7:53 app.example.org"] = found("192.168.1.10")
	out, err := r.s.Test(context.Background(), "192.0.2.7", "app.example.org", "192.168.1.11")
	if err != nil || out.State != StateOther || !slices.Equal(out.Answers, []string{"192.168.1.10"}) {
		t.Errorf("%+v %v", out, err)
	}
	if out, _ = r.s.Test(context.Background(), "system", "app.example.org", ""); out.State != StateMissing {
		t.Errorf("system: %+v", out) // the system's server is 192.0.2.53 here, which knows nothing
	}
	if len(r.s.Of("")) != 0 || len(r.s.questions) != 0 {
		t.Error("a test left something")
	}
	r.s.testing.Lock()
	if _, err := r.s.Test(context.Background(), "192.0.2.7", "app.example.org", ""); !errors.Is(err, ErrBusy) {
		t.Errorf("second test: %v", err)
	}
	r.s.testing.Unlock()
}
