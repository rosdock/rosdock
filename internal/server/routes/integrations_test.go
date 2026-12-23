package routes

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

func problemsOf(h *Host) []string {
	var out []string
	for _, p := range h.SablierProblems {
		s := p.Kind + " " + p.Container
		if p.Group != "" {
			s += p.Group
		}
		if p.Route != nil {
			s += " " + p.Route.Name
		}
		out = append(out, s)
	}
	return out
}

func sleeperOf(h *Host, name string) Sleeper {
	for _, s := range h.Sleepers {
		if s.Container == name {
			return s
		}
	}
	return Sleeper{}
}

func TestSablier(t *testing.T) {
	const mw = "traefik.http.middlewares."
	sablier := ctr("sablier", "sablierapp/sablier:1.22.1",
		mw+"shop.plugin.sablier.group=shop", mw+"shop.plugin.sablier.sessionDuration=30m",
		mw+"names.plugin.sablier.names=wiki, wiki-db,missing",
		mw+"gone.plugin.sablier.group=gone", mw+"gone.plugin.sablier.sablierUrl=http://sablier:10000",
		mw+"far.plugin.sablier.group=far", mw+"far.plugin.sablier.sablierUrl=http://other.example.org:10000")
	app := func(name, middleware string, labels ...string) protocol.Container {
		c := ctr(name, "example/"+name, append(labels, "traefik.http.routers."+name+".rule=Host(`"+name+".example.org`)",
			"traefik.http.routers."+name+".middlewares="+middleware)...)
		c.State = "exited"
		return c
	}
	shop := app("shop", "shop", "sablier.enable=true", "sablier.group=shop, other", "Traefik.Docker.AllowNonRunning=true",
		"sablier.running-hours=22:00-06:00", "sablier.running-days=Fri, sat")
	shopDB := ctr("shop-db", "postgres:18", "sablier.enable=true", "sablier.group=shop", "sablier.running-hours=9-17", "sablier.running-days=Montag")
	wiki, wikiDB := app("wiki", "names"), ctr("wiki-db", "postgres:18")
	empty, far := app("empty", "gone"), app("far", "far")
	lonely := ctr("lonely", "example/lonely", "sablier.enable=true")
	nightly := ctr("nightly", "example/nightly", "sablier.enable=true", "sablier.running-hours=01:00-02:00")
	notMine := ctr("not-mine", "example/x", "sablier.enable=yes", "sablier.group=shop")
	all := []protocol.Container{traefikProxy(), sablier, shop, shopDB, wiki, wikiDB, empty, far, lonely, nightly, notMine}
	h := build(t, nil, all...)

	if want := []string{"far", "lonely", "nightly", "shop", "shop-db", "wiki", "wiki-db"}; !reflect.DeepEqual(h.Sablier, want) {
		t.Errorf("Sablier looks after %v, want %v", h.Sablier, want)
	}
	s := sleeperOf(h, "shop")
	if !reflect.DeepEqual(s.Groups, []string{"shop", "other"}) || s.RunningHours != "22:00-06:00" || s.RunningDays != "Fri, sat" || s.Invalid != nil ||
		len(s.Wakes) != 1 || s.Wakes[0].Session != "30m" || !reflect.DeepEqual(s.Wakes[0].Hosts, []string{"shop.example.org"}) {
		t.Errorf("shop: %+v", s)
	}
	// Its group is woken by the route of another container; labels Sablier cannot read are named.
	if s := sleeperOf(h, "shop-db"); len(s.Wakes) != 1 || s.RunningHours != "" || !reflect.DeepEqual(s.Invalid, []string{"sablier.running-hours", "sablier.running-days"}) {
		t.Errorf("shop-db: %+v", s)
	}
	if s := sleeperOf(h, "wiki-db"); len(s.Wakes) != 1 || s.Groups != nil {
		t.Errorf("wiki-db: %+v", s)
	}
	if s := sleeperOf(h, "lonely"); !reflect.DeepEqual(s.Groups, []string{"default"}) {
		t.Errorf("lonely: %+v", s)
	}
	if !route(t, h, "shop").Sleeping || route(t, h, "empty").Sleeping {
		t.Error("shop sleeps, the container of an empty group is down")
	}
	want := []string{"group-empty gone empty", "route-lost far far", "route-lost wiki wiki", "never-woken lonely"}
	if got := problemsOf(h); !reflect.DeepEqual(got, want) {
		t.Errorf("problems %v, want %v", got, want)
	}

	// What rosdock cannot see may wake a container: a proxy without these middlewares, an
	// unknown middleware, a Sablier elsewhere.
	for name, c := range map[string]protocol.Container{
		"caddy": ctr("caddy", "caddy:2"), "unknown middleware": app("a", "nowhere@file"), "other plugin": app("b", "p", mw+"p.plugin.my-sablier.group=x"),
	} {
		for _, p := range build(t, nil, append([]protocol.Container{c}, all...)...).SablierProblems {
			if p.Kind == SablierNeverWoken {
				t.Errorf("%s: never-woken reported", name)
			}
		}
	}
	if p := build(t, nil, traefikProxy(), lonely).SablierProblems; p != nil {
		t.Errorf("without a Sablier on the host: %+v", p)
	}

	// Switched off, its labels mean nothing (D-147).
	h = build(t, map[string]string{rosdockyml.GlobalPath: "integrations: {sablier: false}\n"}, all...)
	if h.Sablier != nil || h.Sleepers != nil || h.SablierProblems != nil || route(t, h, "shop").Sleeping {
		t.Errorf("switched off: %v %v", h.Sablier, h.SablierProblems)
	}
	// For one host alone (D-158): off on this host while on for all, and on while off for all.
	h = build(t, map[string]string{"nas/" + rosdockyml.FileName: "integrations: {sablier: false}\n"}, all...)
	if h.Sablier != nil || route(t, h, "shop").Sleeping {
		t.Errorf("switched off for the host: %v", h.Sablier)
	}
	h = build(t, map[string]string{rosdockyml.GlobalPath: "integrations: {sablier: false}\n", "nas/" + rosdockyml.FileName: "integrations: {sablier: true}\n"}, all...)
	if h.Sablier == nil || !route(t, h, "shop").Sleeping {
		t.Errorf("switched on for the host: %v", h.Sablier)
	}
}

func TestSablierFromFile(t *testing.T) {
	conf := &traefikConf{middlewares: map[string]*middleware{}, services: map[string]*service{}, tlsOptions: map[string]bool{}}
	if !parseDynamic([]byte("http:\n  middlewares:\n    s:\n      plugin:\n        sablier: {names: 'a, b', sessionDuration: 5m, sablierUrl: 'http://x:1', dynamic: {theme: ghost}}\n    e:\n      plugin: {sablier: }\n"), "f", conf) {
		t.Fatal("not read")
	}
	if u := conf.middlewares["s@file"].sablier; u == nil || !reflect.DeepEqual(u.names, []string{"a", "b"}) || u.session != "5m" || u.url != "http://x:1" {
		t.Errorf("%+v", u)
	}
	if conf.middlewares["e@file"].sablier == nil {
		t.Error("a plugin without options is still Sablier")
	}
}

func TestSablierWindows(t *testing.T) {
	for s, want := range map[string]bool{"09:00-18:00": true, "22:00-06:00": true, " 9:5 - 10:00 ": true, "09:00": false, "09:00-09:00": false,
		"24:00-01:00": false, "08:60-09:00": false, "a-b": false, "08:00-09:00-10:00": false, "": false} {
		if validHours(s) != want {
			t.Errorf("hours %q: want %v", s, want)
		}
	}
	for s, want := range map[string]bool{"Mon,Tue": true, "monday, SUN": true, "Mo": false, "": false, ",": false} {
		if validDays(s) != want {
			t.Errorf("days %q: want %v", s, want)
		}
	}
}

func TestDNSWeaver(t *testing.T) {
	weaver := ctr("dns", "ghcr.io/maxfield-allison/dnsweaver:v3")
	app := ctr("app", "x", "traefik.http.routers.app.rule=Host(`app.example.org`)", "traefik.http.routers.all.rule=PathPrefix(`/x`)",
		"dnsweaver.hostname=a.example.org", "dnsweaver.hostnames= b.example.org, ,a.example.org",
		"dnsweaver.records.mc.hostname=mc.example.org", "dnsweaver.records.mc.type=srv", "dnsweaver.records.mc.target=10.0.0.5",
		"dnsweaver.records.off.hostname=off.example.org", "dnsweaver.records.off.enabled=False",
		"dnsweaver.records.half.target=10.0.0.6", "dnsweaver.ttl=60")
	out := ctr("out", "x", "dnsweaver.enabled= FALSE ", "dnsweaver.hostname=out.example.org", "traefik.http.routers.out.rule=Host(`out.example.org`)")
	h := build(t, nil, traefikProxy(), weaver, app, out)
	want := []DNSRecord{{Container: "app", Name: "a.example.org"}, {Container: "app", Name: "b.example.org"},
		{Container: "app", Name: "mc.example.org", Type: "SRV", Target: "10.0.0.5"}}
	if h.DNS == nil || h.DNS.Container != "dns" || !reflect.DeepEqual(h.DNS.Records, want) {
		t.Fatalf("records: %+v", h.DNS)
	}
	if route(t, h, "app").DNS != "dns" || route(t, h, "all").DNS != "" || route(t, h, "out").DNS != "" {
		t.Error("only a route with a host name of a container that takes part gets a record")
	}
	if f := h.ForContainer("app"); f.DNS == nil || len(f.DNS.Records) != 3 || f.DNS.Container != "dns" {
		t.Errorf("app: %+v", f.DNS)
	}
	if o := h.Overview(); o.DNS == nil || o.DNS.Container != "dns" || o.DNS.Records != nil || o.Sleepers != nil || len(h.DNS.Records) == 0 {
		t.Errorf("overview: %+v", o.DNS)
	}
	if f := h.ForContainer("out"); f.DNS != nil {
		t.Errorf("out: %+v", f.DNS)
	}
	// The names to check: the labels and the host names of the routes, those with a record from
	// dnsweaver, the others from the proxy (D-185).
	objs := &protocol.StateObjects{Containers: []protocol.Container{traefikProxy(), weaver, app, out}}
	names := h.DNSNames(objs)
	wantNames := slices.Clone(want)
	for i := range wantNames {
		wantNames[i].Source = SourceDNSWeaver
	}
	wantNames = append(wantNames, DNSRecord{Container: "app", Name: "app.example.org", Source: SourceDNSWeaver},
		DNSRecord{Container: "out", Name: "out.example.org", Source: KindTraefik})
	if !reflect.DeepEqual(names, wantNames) {
		t.Errorf("names: %+v", names)
	}
	// A label of dnsweaver with a target of its own comes before a route of the same name, so the
	// name is not asked about twice with two targets.
	twice := ctr("twice", "x", "traefik.http.routers.twice.rule=Host(`Two.example.org`)",
		"dnsweaver.records.t.hostname=two.example.org", "dnsweaver.records.t.target=10.0.0.7")
	h2 := build(t, nil, traefikProxy(), weaver, twice)
	if got := h2.DNSNames(&protocol.StateObjects{Containers: []protocol.Container{traefikProxy(), weaver, twice}}); !reflect.DeepEqual(got,
		[]DNSRecord{{Container: "twice", Name: "two.example.org", Target: "10.0.0.7", Source: SourceDNSWeaver}}) {
		t.Errorf("label and route of one name: %+v", got)
	}
	stopped := app
	stopped.State = "exited"
	if got := h.DNSNames(&protocol.StateObjects{Containers: []protocol.Container{weaver, stopped}}); len(got) != 0 {
		t.Errorf("a stopped container: %+v", got)
	}
	h.Sablier = []string{"app"}
	if got := h.DNSNames(&protocol.StateObjects{Containers: []protocol.Container{weaver, stopped}}); len(got) != 4 {
		t.Errorf("a container Sablier wakes: %+v", got)
	}

	// Without a running dnsweaver the labels still show, the routes get no mark.
	weaver.State = "exited"
	h = build(t, nil, traefikProxy(), weaver, app)
	if h.DNS == nil || h.DNS.Container != "" || len(h.DNS.Records) != 3 || route(t, h, "app").DNS != "" {
		t.Errorf("stopped: %+v", h.DNS)
	}
	weaver.State = "running"
	h = build(t, map[string]string{rosdockyml.GlobalPath: "integrations: {dnsweaver: false}\n"}, traefikProxy(), weaver, app)
	if h.DNS != nil || route(t, h, "app").DNS != "" {
		t.Errorf("switched off: %+v", h.DNS)
	}
	h = build(t, map[string]string{"pi/" + rosdockyml.FileName: "integrations: {dnsweaver: false}\n"}, traefikProxy(), weaver, app)
	if h.DNS == nil {
		t.Error("switched off for another host only")
	}
	h = build(t, map[string]string{"nas/" + rosdockyml.FileName: "integrations: {dnsweaver: false}\n"}, traefikProxy(), weaver, app)
	if h.DNS != nil {
		t.Errorf("switched off for the host: %+v", h.DNS)
	}
}

// Many routes that each wake many containers do not multiply: labels are input of others.
func TestSablierIsBounded(t *testing.T) {
	cs := []protocol.Container{traefikProxy(), ctr("sablier", "sablierapp/sablier", "traefik.http.middlewares.s.plugin.sablier.group=g")}
	for i := range 2000 {
		n := "c" + strconv.Itoa(i)
		cs = append(cs, ctr(n, "x", "sablier.enable=true", "sablier.group=g", "traefik.http.routers."+n+".rule=Host(`"+n+".x`)", "traefik.http.routers."+n+".middlewares=s"))
	}
	h := build(t, nil, cs...)
	total := 0
	for _, s := range h.Sleepers {
		total += len(s.Wakes)
	}
	if len(h.Sleepers) != 2000 || total > maxWakeLinks || len(h.SablierProblems) > len(h.Routes) {
		t.Errorf("%d sleepers, %d wakes, %d problems", len(h.Sleepers), total, len(h.SablierProblems))
	}
	for _, p := range h.SablierProblems {
		if p.Kind == SablierNeverWoken {
			t.Fatal("never-woken reported although not every route was followed")
		}
	}
}

// TestSablierDoesNotMultiply: few labels must not become a huge answer or much memory.
func TestSablierDoesNotMultiply(t *testing.T) {
	// One route with many addresses wakes many containers.
	rule := make([]string, 2000)
	for i := range rule {
		rule[i] = "Host(`h" + strconv.Itoa(i) + ".x`)"
	}
	cs := []protocol.Container{traefikProxy(), ctr("app", "x", "traefik.http.middlewares.s.plugin.sablier.group=g",
		"traefik.http.routers.r.rule="+strings.Join(rule, "||"), "traefik.http.routers.r.middlewares=s")}
	for i := range 100 {
		cs = append(cs, ctr("c"+strconv.Itoa(i), "x", "sablier.enable=true", "sablier.group=g"))
	}
	h := build(t, nil, cs...)
	if len(h.Sleepers) != 100 || len(h.Sleepers[0].Wakes) != 1 || len(h.Sleepers[0].Wakes[0].Hosts) != maxWakeAddresses {
		t.Fatalf("%d sleepers, first %+v", len(h.Sleepers), h.Sleepers[0])
	}

	// Many routers share a chain of many middlewares, each with an empty group.
	const n = 1000
	labels, names := []string{}, []string{}
	for i := range n {
		m, r := "m"+strconv.Itoa(i), "traefik.http.routers.r"+strconv.Itoa(i)
		names = append(names, m)
		labels = append(labels, "traefik.http.middlewares."+m+".plugin.sablier.group=none", r+".rule=Host(`"+m+".x`)", r+".middlewares=all")
	}
	labels = append(labels, "traefik.http.middlewares.all.chain.middlewares="+strings.Join(names, ","))
	h = build(t, nil, traefikProxy(), ctr("sablier", "sablierapp/sablier"), ctr("app", "x", labels...))
	if len(h.Routes) != n || len(h.SablierProblems) == 0 || len(h.SablierProblems) > maxWakeLinks {
		t.Fatalf("%d routes, %d problems", len(h.Routes), len(h.SablierProblems))
	}
	if r := h.Routes[0]; len(r.sablier) > maxMiddlewares || r.Kind != KindService {
		t.Fatalf("%d middlewares followed, kind %s", len(r.sablier), r.Kind)
	}
}

// FuzzIntegrations feeds the labels of Sablier and dnsweaver with anything: they come from the
// stacks of others.
func FuzzIntegrations(f *testing.F) {
	f.Add("shop,other", "22:00-06:00", "Mon,Tue", "http://sablier:10000", "a.example.org, b", "mc")
	f.Add("", "-", ",", "::", ",,", "x.y")
	f.Fuzz(func(t *testing.T, group, hours, days, url, names, record string) {
		app := ctr("app", "x", "traefik.http.routers.a.rule=Host(`a`)", "traefik.http.routers.a.middlewares=s",
			"traefik.http.middlewares.s.plugin.sablier.group="+group, "traefik.http.middlewares.s.plugin.sablier.names="+names,
			"traefik.http.middlewares.s.plugin.sablier.sablierUrl="+url, "traefik.http.middlewares.s.plugin.sablier.sessionDuration="+hours,
			"sablier.enable=true", "sablier.group="+names, "sablier.running-hours="+hours, "sablier.running-days="+days,
			"dnsweaver.hostname="+url, "dnsweaver.hostnames="+names, "dnsweaver.records."+strings.ReplaceAll(record, "=", "")+".hostname="+group,
			"dnsweaver.records.r.hostname="+group, "dnsweaver.records.r.type="+days, "dnsweaver.records.r.target="+url)
		h := Build(Input{Agent: "nas", Objects: &protocol.StateObjects{Containers: []protocol.Container{traefikProxy(),
			ctr("sablier", "sablierapp/sablier"), ctr("dns", "maxamill/dnsweaver"), app}}, Config: rosdockyml.Empty()})
		if len(h.Sleepers) == 0 || len(h.Sleepers[0].Groups) == 0 || len(h.Sleepers[0].Groups) > maxSablierGroups {
			t.Fatalf("sleepers: %+v", h.Sleepers)
		}
		if h.DNS == nil || len(h.DNS.Records) > maxDNSRecords {
			t.Fatalf("dns: %+v", h.DNS)
		}
		for _, r := range h.DNS.Records {
			if r.Name == "" || len(r.Name) > 253 || len(r.Type) > 16 || len(r.Target) > 300 {
				t.Fatalf("record: %+v", r)
			}
		}
	})
}
