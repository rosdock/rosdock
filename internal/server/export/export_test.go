package export

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/findings"
	"github.com/rosdock/rosdock/internal/server/netview"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/routes"
	"github.com/rosdock/rosdock/internal/server/tasks"
)

// The test data hold real-looking values that an anonymised export must not show: names of
// people, firms, places and customers, private and public addresses, domains, paths, a
// private registry and free values of labels.
const global = `ip_plan:
  stack_cidr: 172.30.0.0/16
  purposes:
    - {name: web, label: Webzugang Mueller, cidr: 10.44.0.0/16, pattern: "muellerweb_{service}", hub: traefik-mueller}
    - {name: db, cidr: 10.45.16.0/20, hub: "{service}-db"}
`

const agentFile = `internet:
  inbound: public
  outbound: direct
`

// secrets are the real values that must not appear in an anonymised export, lower case.
var secrets = []string{
	"alpha-nas", "mueller", "keller", "kundenportal", "geheim", "portal.", "intern.", "/srv/", "/admin-bereich", "4711",
	"10.44.7.", "10.44.8.", "10.45.17.", "172.30.5.", "192.168.178.", "100.101.102.", "85.10.20.", "fd12:3456", "2a01:4f8",
	"registry.", "prod-2024", "kunden/", "steuer", "rosdock.home", "buero", "nextcloud-secure", "oma-fotos",
}

func config(t *testing.T) *rosdockyml.Config {
	t.Helper()
	c, err := rosdockyml.FromFiles(map[string]string{
		rosdockyml.GlobalPath:                         global,
		rosdockyml.AgentPath("alpha-nas.mueller.lan"): agentFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func netw(name, project, subnet string, internal bool) protocol.Network {
	n := protocol.Network{ID: strings.Repeat("ab", 32), Name: name, Driver: "bridge", Internal: internal, Labels: map[string]string{}}
	if project != "" {
		n.Labels[netview.LabelProject] = project
	}
	if subnet != "" {
		n.Subnets = []protocol.Subnet{{Subnet: subnet, Gateway: strings.TrimSuffix(subnet, "0/24") + "1"}}
	}
	return n
}

func sample() *protocol.StateObjects {
	web := map[string]string{
		netview.LabelProject: "kundenportal", netview.LabelService: "web",
		"traefik.enable": "true",
		"traefik.http.routers.nextcloud-secure.rule":                      "Host(`portal.mueller-gmbh.de`) && PathPrefix(`/admin-bereich`)",
		"traefik.http.routers.nextcloud-secure.entrypoints":               "websecure",
		"traefik.http.routers.nextcloud-secure.middlewares":               "buero-auth@docker",
		"traefik.http.middlewares.buero-auth.basicauth.users":             "***",
		"traefik.http.services.nextcloud-secure.loadbalancer.server.port": "8080",
		"de.mueller.kundennummer":                                         "Kundennummer 4711",
		"com.docker.compose.project.working_dir":                          "/srv/mueller/kundenportal",
		"rosdock.role":                                                    "",
	}
	return &protocol.StateObjects{
		Networks: []protocol.Network{
			netw("bridge", "", "172.17.0.0/16", false),
			netw("host", "", "", false),
			netw("muellerweb_kundenportal", "", "10.44.7.0/24", true),
			netw("muellerweb_geheimapp", "", "10.44.8.0/24", true),
			netw("kundenportal-db", "kundenportal", "10.45.17.0/24", true),
			netw("kundenportal_default", "kundenportal", "172.30.5.0/24", false),
			netw("geheimnetz-leer", "", "172.30.6.0/24", false),
			{ID: strings.Repeat("cd", 32), Name: "oma-fotos_v6", Driver: "bridge", IPv6: true,
				Subnets: []protocol.Subnet{{Subnet: "fd12:3456:789a:1::/64"}}},
		},
		Containers: []protocol.Container{
			{ID: strings.Repeat("01", 32), Name: "traefik-mueller", Image: "traefik:v3.5", ImageID: "sha256:" + strings.Repeat("1", 64), State: "running",
				Labels: map[string]string{netview.LabelProject: "kundenportal", netview.LabelService: "traefik"},
				Ports: []protocol.Port{{Port: 443, Proto: "tcp", HostIP: "0.0.0.0", HostPort: 443}, {Port: 8080, Proto: "tcp", HostIP: "192.168.178.20", HostPort: 8081},
					{Port: 9000, Proto: "tcp", HostIP: "100.101.102.103", HostPort: 9000}, {Port: 9100, Proto: "tcp", HostIP: "127.0.0.1", HostPort: 9100},
					{Port: 9200, Proto: "tcp", HostIP: "85.10.20.30", HostPort: 9200}, {Port: 9300, Proto: "tcp", HostIP: "2a01:4f8:1:2::5", HostPort: 9300}},
				Mounts: []protocol.Mount{{Type: "bind", Source: "/var/run/docker.sock", Destination: "/var/run/docker.sock"}},
				Networks: []protocol.Endpoint{{Network: "muellerweb_kundenportal", IPv4: "10.44.7.2/24"}, {Network: "muellerweb_geheimapp", IPv4: "10.44.8.2/24"},
					{Network: "kundenportal_default", IPv4: "172.30.5.2/24"}}},
			{ID: strings.Repeat("02", 32), Name: "kundenportal-web-1", Image: "registry.mueller.lan:5000/kunden/portal:prod-2024", ImageID: "sha256:" + strings.Repeat("2", 64),
				State: "running", Labels: web,
				Mounts: []protocol.Mount{{Type: "bind", Source: "/srv/mueller/steuer", Destination: "/data/steuer", RW: true},
					{Type: "volume", Name: "kundenportal_dbdaten", Source: "/var/lib/docker/volumes/kundenportal_dbdaten/_data", Destination: "/var/lib/data", RW: true}},
				ExtraHosts: []string{"buero-drucker.mueller.lan:192.168.178.50"},
				Networks: []protocol.Endpoint{{Network: "muellerweb_kundenportal", IPv4: "10.44.7.3/24", Aliases: []string{"intern.mueller-gmbh.de"}},
					{Network: "kundenportal_default", IPv4: "172.30.5.3/24"}, {Network: "kundenportal-db", IPv4: "10.45.17.3/24"}}},
			{ID: strings.Repeat("03", 32), Name: "kundenportal-db", Image: "postgres:17", ImageID: "sha256:" + strings.Repeat("3", 64), State: "exited", ExitCode: 1,
				Labels:   map[string]string{netview.LabelProject: "kundenportal", netview.LabelService: "db"},
				Networks: []protocol.Endpoint{{Network: "kundenportal-db", IPv4: "10.45.17.2/24"}}},
			{ID: strings.Repeat("04", 32), Name: "geheim-app", Image: "ghcr.io/example/app:1.2", ImageID: "sha256:" + strings.Repeat("4", 64), State: "running",
				Labels: map[string]string{netview.LabelProject: "geheimprojekt", netview.LabelService: "app",
					"traefik.http.routers.oma-fotos.rule": "Host(`fotos.oma-fotos.de`)"},
				Networks: []protocol.Endpoint{{Network: "muellerweb_geheimapp", IPv4: "10.44.8.3/24"}, {Network: "oma-fotos_v6", IPv6: "fd12:3456:789a:1::3/64"}}},
		},
		Volumes: []protocol.Volume{{Name: "kundenportal_dbdaten", Driver: "local", SizeBytes: 1 << 30}, {Name: "geheim-leer", Driver: "local", SizeBytes: -1}},
		Images: []protocol.Image{
			{ID: "sha256:" + strings.Repeat("1", 64), Tags: []string{"traefik:v3.5"}, SizeBytes: 100, Created: "2026-11-01T10:00:00+01:00"},
			{ID: "sha256:" + strings.Repeat("2", 64), Tags: []string{"registry.mueller.lan:5000/kunden/portal:prod-2024"}, SizeBytes: 200},
		},
	}
}

// settingsFindings are the findings of settings with every contradiction there is (D-94).
func settingsFindings(t *testing.T) []findings.Finding {
	t.Helper()
	cfg, err := rosdockyml.FromFiles(map[string]string{
		rosdockyml.GlobalPath: `machines: {pve-mueller: {site: keller}}
sites:
  keller: {}
  buero: {agents: [alpha-nas.mueller.lan], machines: {pve-mueller: {}}}
`,
		rosdockyml.AgentPath("alpha-nas.mueller.lan"): "machine: {name: pve-mueller, vmid: 101}\n",
		rosdockyml.AgentPath("buero-pi.mueller.lan"):  "machine: {name: pve-mueller, vmid: 101}\n",
		rosdockyml.AgentPath("oma-fotos.mueller.lan"): "machine: {name: pve-geheim}\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	out := findings.Settings(cfg, nil)
	codes := map[string]bool{}
	for _, f := range out {
		codes[f.Code] = true
	}
	for c := range rosdockyml.NoteCodes {
		if !codes[c] {
			t.Fatalf("no finding %s: %v, problems %v", c, codes, cfg.Problems)
		}
	}
	return out
}

func input(t *testing.T) Input {
	t.Helper()
	cfg := config(t)
	objs := sample()
	const name = "alpha-nas.mueller.lan"
	rh := routes.Build(routes.Input{Agent: name, Objects: objs, Config: cfg})
	fs := findings.Host(findings.Input{Agent: name, Objects: objs, Config: cfg, Routes: rh})
	other := &protocol.StateObjects{Containers: []protocol.Container{{ID: strings.Repeat("05", 32), Name: "buero-scanner", Image: "alpine:3", State: "running",
		Labels: map[string]string{netview.LabelProject: "kundenportal"}}}}
	return Input{Instance: "rosdock.home.mueller.lan", Scope: ScopeSelection, Now: time.Date(2026, 12, 18, 9, 30, 0, 0, time.FixedZone("CET", 3600)),
		Config: cfg, Findings: settingsFindings(t), Hosts: []HostInput{
			{Name: name, Site: "keller", Collected: time.Date(2026, 12, 18, 10, 0, 0, 0, time.FixedZone("CET", 3600)), Objects: objs, Routes: rh, Findings: fs,
				Reach: "connected", Own: true, Machine: &Machine{Name: "keller-pve", Kind: "lxc", VMID: 4711}, Updates: &Updates{Update: 2, Newer: 1}},
			{Name: "buero-pi.mueller.lan", Site: "buero", Objects: other, Reach: "unreachable", Muted: true},
		},
		Tasks: []*tasks.Task{{ID: "backup", Fields: tasks.Fields{Title: "Backup von alpha-nas.mueller.lan prüfen", Priority: "high", Tags: []string{"Wartung"},
			Due: "2027-01-31", Repeat: "monthly", Links: []tasks.Link{{Host: name, Container: "buero-scanner"}}}, Status: "open",
			Created: tasks.Stamp{At: time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC), By: "admin"}, Body: "- [ ] Snapshot von keller-pve"},
			// without tags and links: both are arrays in the export, never null (schema)
			{ID: "idee", Fields: tasks.Fields{Title: "Idee", Priority: "low"}, Status: "open",
				Created: tasks.Stamp{At: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC), By: "admin"}}}}
}

func seeded(n uint64) *rand.Rand { return rand.New(rand.NewPCG(n, n+1)) }

func encode(t *testing.T, e *Export) string {
	t.Helper()
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPlainExportKeepsTheData(t *testing.T) {
	in := input(t)
	e := Make(in, Options{}, seeded(1))
	if e.Format != Format || e.Anonymized || !e.StackNames || e.Instance != in.Instance || e.Created.Location() != time.UTC {
		t.Fatalf("head: %+v", e)
	}
	h := e.Hosts[0]
	if h.Name != "alpha-nas.mueller.lan" || h.Collected.Location() != time.UTC || len(h.Networks) != 8 || len(h.Containers) != 4 {
		t.Fatalf("host: %s %v %d %d", h.Name, h.Collected, len(h.Networks), len(h.Containers))
	}
	var leer *Network
	for i := range h.Networks {
		if h.Networks[i].Name == "geheimnetz-leer" {
			leer = &h.Networks[i]
		}
	}
	if leer == nil || len(leer.Members) != 0 {
		t.Error("an empty network belongs in the export")
	}
	web := h.Containers[slices.IndexFunc(h.Containers, func(c Container) bool { return c.Name == "kundenportal-web-1" })]
	if web.Labels["traefik.http.middlewares.buero-auth.basicauth.users"] != "***" || len(web.Mounts) != 2 {
		t.Errorf("labels and mounts: %v %v", web.Labels, web.Mounts)
	}
	if len(h.Routes) == 0 || len(h.Proxies) == 0 || len(h.Findings) == 0 || len(h.Volumes) != 2 || len(h.Images) != 2 {
		t.Errorf("routes %d proxies %d findings %d volumes %d images %d", len(h.Routes), len(h.Proxies), len(h.Findings), len(h.Volumes), len(h.Images))
	}
	if !h.Images[slices.IndexFunc(h.Images, func(i Image) bool { return len(i.Tags) > 0 && i.Tags[0] == "traefik:v3.5" })].Created.Equal(time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)) {
		t.Error("times are in UTC")
	}
	// Every published port has its exposure.
	tr := h.Containers[slices.IndexFunc(h.Containers, func(c Container) bool { return c.Name == "traefik-mueller" })]
	want := map[int]string{443: "internet", 8081: "lan", 9000: "vpn", 9100: "local", 9200: "internet", 9300: "internet"}
	for _, p := range tr.Ports {
		if p.Exposure != want[p.HostPort] {
			t.Errorf("port %d: exposure %q, want %q", p.HostPort, p.Exposure, want[p.HostPort])
		}
	}
}

// No export holds a secret, also not the plain one: no environment, no commands, no
// compose files.
func TestNoSecretsInAnyExport(t *testing.T) {
	in := input(t)
	in.Hosts[0].Objects.Containers[1].Env = []string{"DB_PASSWORD=***", "API_URL=https://geheim.example"}
	in.Hosts[0].Objects.Containers[1].Cmd = []string{"--token", "abc-geheimes-token"}
	for _, o := range []Options{{}, {Anonymize: true}, {Anonymize: true, StackNames: true}} {
		s := encode(t, Make(in, o, seeded(2)))
		for _, bad := range []string{"DB_PASSWORD", "API_URL", "geheimes-token", `"env"`, `"cmd"`} {
			if strings.Contains(s, bad) {
				t.Errorf("%+v: export holds %q", o, bad)
			}
		}
	}
}

func TestAnonymisedExportHoldsNoRealValue(t *testing.T) {
	in := input(t)
	// Many seeds: a network that lands on itself by chance (1 in 256 for a /24) must show.
	for seed := range uint64(1000) {
		e := Make(in, Options{Anonymize: true}, seeded(seed))
		s := strings.ToLower(encode(t, e))
		for _, v := range secrets {
			if strings.Contains(s, v) {
				i := strings.Index(s, v)
				t.Fatalf("seed %d: %q in the export: …%s…", seed, v, s[max(0, i-80):min(len(s), i+80)])
			}
		}
		if !e.Anonymized || e.Instance != AnonInstance || e.StackNames {
			t.Fatalf("head: %+v", e)
		}
		for _, h := range e.Hosts {
			for _, c := range h.Containers {
				if c.ID != "" {
					t.Fatal("container IDs join exports")
				}
			}
			for _, f := range h.Findings {
				if !f.FirstSeen.IsZero() || f.Hidden != nil && f.Hidden.Reason != "" {
					t.Fatal("finding times and reasons join exports or name things")
				}
			}
		}
	}
}

// What the host list shows travels along for the table of the hosts; anonymised, the
// machine gets a pseudonym and loses its VMID, the states and numbers stay.
func TestHostListValues(t *testing.T) {
	in := input(t)
	plain := anonymize(in, Options{}, seeded(1))
	anon := anonymize(in, Options{Anonymize: true}, seeded(1))
	p, a := plain.Hosts[0], anon.Hosts[0]
	if p.Reach != "connected" || !p.Own || p.Muted || *p.Machine != (Machine{Name: "keller-pve", Kind: "lxc", VMID: 4711}) || *p.Updates != (Updates{Update: 2, Newer: 1}) {
		t.Fatalf("plain: %+v %+v %+v", p, p.Machine, p.Updates)
	}
	if a.Reach != "connected" || !a.Own || a.Machine == nil || !strings.HasPrefix(a.Machine.Name, "machine-") || a.Machine.Kind != "lxc" || a.Machine.VMID != 0 || a.Updates == nil || *a.Updates != *p.Updates {
		t.Fatalf("anonymised: %+v %+v", a, a.Machine)
	}
	if b := anon.Hosts[1]; b.Reach != "unreachable" || !b.Muted || b.Machine != nil || b.Updates != nil {
		t.Fatalf("second host: %+v", b)
	}
	if in.Hosts[0].Machine.Name != "keller-pve" {
		t.Fatal("anonymising changed the input")
	}
}

// The findings of the settings name the same hosts and sites as the hosts do, and what is
// written twice stays two places.
func TestFindingsOfTheSettings(t *testing.T) {
	in := input(t)
	plain, anon := Build(in), anonymize(in, Options{Anonymize: true}, seeded(3))
	if len(anon.Findings) != len(plain.Findings) || len(plain.Findings) != len(in.Findings) {
		t.Fatalf("%d, %d of %d findings", len(anon.Findings), len(plain.Findings), len(in.Findings))
	}
	names := map[string]string{"machines": "machines"}
	for i, h := range plain.Hosts {
		names[h.Name], names[h.Site] = anon.Hosts[i].Name, anon.Hosts[i].Site
		names["sites."+h.Site+".machines"] = "sites." + anon.Hosts[i].Site + ".machines"
	}
	for i, f := range plain.Findings {
		a := anon.Findings[i]
		if a.Code != f.Code || a.Level != f.Level || a.Params["vmid"] != f.Params["vmid"] {
			t.Errorf("%+v became %+v", f, a)
		}
		for k, v := range f.Params {
			if want := names[v]; want != "" && a.Params[k] != want || v != "" && a.Params[k] == "" {
				t.Errorf("%s: %s %q became %q, want %q", f.Code, k, v, a.Params[k], want)
			}
		}
		if m := f.Params["machine"]; m != "" && !strings.HasPrefix(a.Params["machine"], "machine-") {
			t.Errorf("%s: machine %q became %q", f.Code, m, a.Params["machine"])
		}
	}
}

func TestStackNamesStayWhenAsked(t *testing.T) {
	e := Make(input(t), Options{Anonymize: true, StackNames: true}, seeded(3))
	s := encode(t, e)
	if !strings.Contains(s, `"project":"kundenportal"`) || !e.StackNames {
		t.Fatal("the stack names stay")
	}
	// Only the stack names: the rest is anonymised as before.
	for _, v := range []string{"mueller", "alpha-nas", "geheim-app", "10.44.7."} {
		if strings.Contains(strings.ToLower(s), v) {
			t.Errorf("%q in the export", v)
		}
	}
	e = Make(input(t), Options{Anonymize: true}, seeded(3))
	if strings.Contains(encode(t, e), "kundenportal") {
		t.Fatal("without the box the stack names are replaced")
	}
}

// An anonymised export is ordered by the pseudonyms, not by the real names.
func TestAnonymisedOrder(t *testing.T) {
	e := Make(input(t), Options{Anonymize: true}, seeded(8))
	h := e.Hosts[0]
	if len(h.Networks) == 0 { // only one of the hosts has networks, and its place is random
		h = e.Hosts[1]
	}
	// Not 1 and 2 for sure: the findings of the settings name a third host.
	if natural(e.Hosts[0].Name, e.Hosts[1].Name) >= 0 {
		t.Errorf("hosts: %s %s", e.Hosts[0].Name, e.Hosts[1].Name)
	}
	var names []string
	for _, n := range h.Networks {
		names = append(names, n.Name)
	}
	if !slices.IsSortedFunc(names, natural) {
		t.Errorf("networks: %v", names)
	}
	for _, n := range h.Networks {
		if !slices.IsSortedFunc(n.Members, natural) {
			t.Errorf("members: %v", n.Members)
		}
	}
	if natural("container-2", "container-10") >= 0 || natural("zone-3.example", "zone-12.example") >= 0 {
		t.Error("natural order")
	}
}

func TestPublicImagesStay(t *testing.T) {
	s := encode(t, Make(input(t), Options{Anonymize: true}, seeded(4)))
	for _, img := range []string{`"traefik:v3.5"`, `"postgres:17"`, `"ghcr.io/example/app:1.2"`} {
		if !strings.Contains(s, img) {
			t.Errorf("public image %s is missing", img)
		}
	}
}

// Two exports of the same data cannot be joined: the numbers of the pseudonyms and the
// networks of the addresses are drawn anew.
func TestTwoExportsDiffer(t *testing.T) {
	in := input(t)
	// In the order of the real values: after sorting the names are always container-1 … n.
	a := anonymize(in, Options{Anonymize: true}, seeded(5))
	b := anonymize(in, Options{Anonymize: true}, seeded(6))
	names := func(e *Export) []string {
		var out []string
		for _, c := range e.Hosts[0].Containers {
			out = append(out, c.Name)
		}
		for _, n := range e.Hosts[0].Networks {
			out = append(out, strings.Join(n.Subnets, ","))
		}
		return out
	}
	if reflect.DeepEqual(names(a), names(b)) {
		t.Fatal("two exports name the containers and networks alike")
	}
}

// The graph and the reach are the same before and after: every relation of containers,
// networks, stacks and routes maps one to one, and every state and every class of address
// stays.
func TestGraphAndReachStay(t *testing.T) {
	in := input(t)
	for seed := range uint64(20) {
		real := Make(in, Options{}, seeded(seed))
		anon := anonymize(in, Options{Anonymize: true}, seeded(seed))
		for i := range real.Hosts {
			sameHost(t, &real.Hosts[i], &anon.Hosts[i])
		}
		for i, p := range real.Purposes {
			q := anon.Purposes[i]
			if p.Name != q.Name || p.Color != q.Color || prefixBits(p.CIDR) != prefixBits(q.CIDR) {
				t.Errorf("purpose %v → %v", p, q)
			}
		}
	}
}

// bijection records a mapping and fails when it is not one to one.
type bijection struct {
	t        *testing.T
	what     string
	fwd, rev map[string]string
}

func newBijection(t *testing.T, what string) *bijection {
	return &bijection{t: t, what: what, fwd: map[string]string{}, rev: map[string]string{}}
}

func (b *bijection) is(real, anon string) {
	b.t.Helper()
	if real == "" || anon == "" {
		if real != anon {
			b.t.Errorf("%s: %q → %q", b.what, real, anon)
		}
		return
	}
	if v, ok := b.fwd[real]; ok && v != anon {
		b.t.Errorf("%s %q became %q and %q", b.what, real, v, anon)
	}
	if v, ok := b.rev[anon]; ok && v != real {
		b.t.Errorf("%s %q and %q both became %q", b.what, real, v, anon)
	}
	b.fwd[real], b.rev[anon] = anon, real
}

func sameHost(t *testing.T, r, a *Host) {
	t.Helper()
	ctrs, nets, stacks := newBijection(t, "container"), newBijection(t, "network"), newBijection(t, "stack")
	addrs := newBijection(t, "address")
	if r.Internet != a.Internet || len(r.Containers) != len(a.Containers) || len(r.Networks) != len(a.Networks) || len(r.Routes) != len(a.Routes) {
		t.Fatal("counts or internet differ")
	}
	for i, rn := range r.Networks {
		an := a.Networks[i]
		nets.is(rn.Name, an.Name)
		stacks.is(rn.Project, an.Project)
		// A palette colour follows the pseudonyms (TestAutoColorFollowsPseudonyms).
		if rn.Purpose != an.Purpose || rn.Internal != an.Internal || rn.ColorSource != an.ColorSource ||
			rn.ColorSource != netview.ColorFromAuto && rn.Color != an.Color || len(rn.Subnets) != len(an.Subnets) {
			t.Errorf("network %s: %+v → %+v", rn.Name, rn, an)
		}
		for j, s := range rn.Subnets {
			if prefixBits(s) != prefixBits(an.Subnets[j]) || classOf(s) != classOf(an.Subnets[j]) {
				t.Errorf("subnet %s → %s", s, an.Subnets[j])
			}
		}
		ctrs.is(rn.Hub, an.Hub)
		for j, m := range rn.Members {
			ctrs.is(m, an.Members[j])
		}
	}
	for i, rc := range r.Containers {
		ac := a.Containers[i]
		ctrs.is(rc.Name, ac.Name)
		stacks.is(rc.Project, ac.Project)
		if rc.State != ac.State || rc.Role != ac.Role || !reflect.DeepEqual(rc.Reach, ac.Reach) || rc.Outbound.Mode != ac.Outbound.Mode || rc.Sleeping != ac.Sleeping {
			t.Errorf("container %s: state, role, reach or outbound changed", rc.Name)
		}
		for j, e := range rc.Networks {
			ae := ac.Networks[j]
			nets.is(e.Network, ae.Network)
			for _, pair := range [][2]string{{e.IPv4, ae.IPv4}, {e.IPv6, ae.IPv6}} {
				if pair[0] == "" {
					continue
				}
				addrs.is(pair[0], pair[1])
				rp, ap := netip.MustParsePrefix(pair[0]), netip.MustParsePrefix(pair[1])
				if rp.Bits() != ap.Bits() || routes.Classify(rp.Addr().String(), nil) != routes.Classify(ap.Addr().String(), nil) {
					t.Errorf("address %s → %s", pair[0], pair[1])
				}
				// The address stays in its network.
				subnet := func(h *Host, net string) string {
					return h.Networks[slices.IndexFunc(h.Networks, func(n Network) bool { return n.Name == net })].Subnets[0]
				}
				if !netip.MustParsePrefix(subnet(a, ae.Network)).Contains(ap.Addr()) || !netip.MustParsePrefix(subnet(r, e.Network)).Contains(rp.Addr()) {
					t.Errorf("address %s left its network: %s in %s", pair[0], pair[1], subnet(a, ae.Network))
				}
			}
		}
		for j, p := range rc.Ports {
			ap := ac.Ports[j]
			if p.Port != ap.Port || p.HostPort != ap.HostPort || p.Exposure != ap.Exposure ||
				routes.Classify(p.HostIP, nil) != routes.Classify(ap.HostIP, nil) {
				t.Errorf("port %+v → %+v", p, ap)
			}
		}
	}
	for i, rr := range r.Routes {
		ar := a.Routes[i]
		ctrs.is(rr.Proxy, ar.Proxy)
		ctrs.is(rr.Target.Container, ar.Target.Container)
		if rr.Exposure != ar.Exposure || rr.State != ar.State || rr.Kind != ar.Kind || len(rr.Protection) != len(ar.Protection) || len(rr.Hosts) != len(ar.Hosts) {
			t.Errorf("route %v → %v", rr, ar)
		}
		for j, p := range rr.Protection {
			if p.Kind != ar.Protection[j].Kind || p.Limit != ar.Protection[j].Limit || p.Note != ar.Protection[j].Note {
				t.Errorf("protection %v → %v", p, ar.Protection[j])
			}
		}
	}
	for i, rf := range r.Findings {
		af := a.Findings[i]
		if rf.Code != af.Code || rf.Level != af.Level || rf.Kind != af.Kind {
			t.Errorf("finding %v → %v", rf, af)
		}
	}
}

func prefixBits(s string) int {
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return -1
	}
	return p.Bits()
}

func classOf(s string) string {
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return "?"
	}
	return routes.Classify(p.Addr().String(), nil)
}

// Every parameter of every finding is either mapped or left out on purpose: a new parameter
// must be added to one of the two lists before it can leak.
func TestEveryFindingParameterIsKnown(t *testing.T) {
	for code, params := range findings.Codes {
		for _, p := range params {
			if findingParams[p] == nil && !slices.Contains(dropParams, p) {
				t.Errorf("%s: parameter %s is neither mapped nor dropped", code, p)
			}
		}
	}
}

func TestLabelsKeepTheirWords(t *testing.T) {
	a := &anon{rnd: seeded(7), ip: newIPMap(seeded(7)), seen: map[string][]string{}, names: map[string]map[string]string{}}
	in := map[string]string{
		"traefik.http.routers.nextcloud-secure.rule":        "Host(`portal.mueller-gmbh.de`) || Host(`10.44.7.3`)",
		"traefik.http.routers.nextcloud-secure.entrypoints": "websecure,intern-ep",
		"traefik.http.services.x.loadbalancer.server.port":  "8080",
		"rosdock.role":               "entry",
		"de.mueller.notiz":           "Schluessel liegt bei Frau Keller",
		"traefik.enable":             "true",
		"rosdock.auth.reason":        "Weil Herr Mueller es so will",
		"com.docker.compose.project": "kundenportal",
		// A word with a list index stays; a name with one does not.
		"traefik.http.routers.nextcloud-secure.tls.domains[0].main": "portal.mueller-gmbh.de",
		"de.mueller[0].notiz": "x",
	}
	a.collect = true
	a.labels(in)
	a.assign()
	a.collect = false
	out := a.labels(in)
	text := fmt.Sprint(out)
	for _, v := range []string{"mueller", "nextcloud", "intern-ep", "keller", "10.44.7", "kundenportal"} {
		if strings.Contains(strings.ToLower(text), v) {
			t.Errorf("%q in %v", v, out)
		}
	}
	for _, want := range []string{"traefik.enable:true", "rosdock.role:entry", ".loadbalancer.server.port:8080", "websecure,name-", ".tls.domains[0].main:"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q missing in %v", want, out)
		}
	}
	for k, v := range out {
		if strings.HasSuffix(k, ".rule") && !strings.HasPrefix(v, "Host(`svc-") {
			t.Errorf("rule %s", v)
		}
	}
}

// A tag of a private image stays only when every part of it is a version or a known word.
func TestTagsStayOnlyWhenKnown(t *testing.T) {
	for _, s := range []string{"latest", "1.27", "v2.3.1", "1.27-alpine", "2025.12.0-rc1", "3.13-slim-bookworm", "v1.2-rc.1", "5.0.1-ls212", "8.3-fpm-alpine"} {
		if !knownTag(s) {
			t.Errorf("%q is replaced", s)
		}
	}
	for _, s := range []string{"1.4-mueller", "mueller", "feature-login", "v1.2-kunde", "a1b2c3d", "1.0_shop", "prod"} {
		if knownTag(s) {
			t.Errorf("%q stays", s)
		}
	}
}

// Labels of Sablier and the usual words of Traefik stay readable; their names do not.
func TestSablierLabels(t *testing.T) {
	a := &anon{rnd: seeded(3), ip: newIPMap(seeded(3)), seen: map[string][]string{}, names: map[string]map[string]string{}}
	in := map[string]string{
		"traefik.http.routers.nextcloud.tls.certresolver":                           "letsencrypt",
		"traefik.http.routers.nextcloud.middlewares":                                "sablier-nextcloud@docker",
		"traefik.http.middlewares.sablier-nextcloud.plugin.sablier.group":           "nextcloud",
		"traefik.http.middlewares.sablier-nextcloud.plugin.sablier.sessionDuration": "30m",
		"traefik.http.middlewares.sablier-nextcloud.plugin.sablier.sablierUrl":      "http://sablier-mueller:10000",
		"sablier.enable":     "true",
		"sablier.group":      "nextcloud",
		"de.mueller.release": "1.4-mueller",
		"traefik.http.middlewares.lan.ipallowlist.sourcerange": "192.168.178.30",
		"de.mueller.gateway":     "10.44.7.1",
		"de.mueller.v6":          "fd12:3456:789a::1",
		"rosdock.role":           "entry",
		"rosdock.auth":           "mueller-sso",
		"rosdock.ignore":         "port.bypass, mueller-code",
		"rosdock.auth.nextcloud": "public",
	}
	a.collect = true
	a.labels(in)
	a.assign()
	a.collect = false
	out := a.labels(in)
	text := strings.ToLower(fmt.Sprint(out))
	for _, v := range []string{"mueller", "nextcloud", "192.168.178.30", "10.44.7.1", "fd12:3456:789a::1"} {
		if strings.Contains(text, v) {
			t.Errorf("%q in %v", v, out)
		}
	}
	for _, want := range []string{".tls.certresolver:letsencrypt", ".plugin.sablier.sessionduration:30m", "sablier.enable:true", ".plugin.sablier.sablierurl:http://", ":10000",
		"rosdock.role:entry", "rosdock.ignore:port.bypass, value-", "rosdock.auth.name-"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q missing in %v", want, out)
		}
	}
	var groups []string
	for k, v := range out {
		if strings.HasSuffix(k, "sablier.group") {
			groups = append(groups, v)
		}
	}
	if len(groups) != 2 || groups[0] != groups[1] {
		t.Errorf("the group is not the same in both labels: %v", groups)
	}
}

// The findings about Sablier name a group and a route: pseudonyms, the group the same as in labels.
func TestSablierFindings(t *testing.T) {
	in := input(t)
	in.Findings = []findings.Finding{
		{Code: findings.CodeSablierGroupEmpty, Level: findings.Warning, Kind: findings.KindRoute, Object: "portal.mueller-gmbh.de/admin-bereich",
			Params: map[string]string{"proxy": "traefik-mueller", "container": "geheim-app", "group": "geheimgruppe"}},
		{Code: findings.CodeSablierRouteLost, Level: findings.Warning, Kind: findings.KindContainer, Object: "geheim-app",
			Params: map[string]string{"proxy": "traefik-mueller", "route": "portal.mueller-gmbh.de/admin-bereich"}},
	}
	in.Hosts[0].Objects.Containers[3].Labels["sablier.group"] = "oma-fotos, geheimgruppe"
	in.Hosts[0].Objects.Containers[3].Labels["dnsweaver.records.mueller.hostname"] = "fotos.oma-fotos.de"
	in.Hosts[0].Objects.Containers[3].Labels["traefik.docker.allownonrunning"] = "true"
	e := Make(in, Options{Anonymize: true}, seeded(4))
	s := encode(t, e)
	for _, v := range secrets {
		if strings.Contains(strings.ToLower(s), v) {
			t.Errorf("%q in the export", v)
		}
	}
	var group, object, route string
	for _, f := range e.Findings {
		if f.Code == findings.CodeSablierGroupEmpty {
			group, object = f.Params["group"], f.Object
		} else {
			route = f.Params["route"]
		}
	}
	if group == "" || object == "" || object != route || !regexp.MustCompile(`"sablier.group":"value-\d+, `+group+`"`).MatchString(s) ||
		!strings.Contains(s, `"traefik.docker.allownonrunning":"true"`) {
		t.Errorf("group %q, object %q, route %q in %s", group, object, route, s)
	}
}

// A router that names an entry point the proxy does not have (D-190): its name and the names of
// entry points of their own are pseudonyms; the usual ones, in any case, stay.
func TestEntrypointFindings(t *testing.T) {
	in := input(t)
	in.Findings = []findings.Finding{
		{Code: findings.CodeRouteEntrypointMissing, Level: findings.Warning, Kind: findings.KindRoute, Object: "portal.mueller-gmbh.de",
			Params: map[string]string{"proxy": "traefik-mueller", "container": "geheim-app", "router": "geheim-router, geheim-zwei",
				"entrypoints": "geheim-ep, websecure", "like": "webSecure", "active": "mueller-lan"}},
	}
	e := Make(in, Options{Anonymize: true}, seeded(4))
	s := encode(t, e)
	for _, v := range []string{"geheim-router", "geheim-zwei", "geheim-ep", "mueller-lan", "mueller-gmbh", "geheim-app"} {
		if strings.Contains(s, v) {
			t.Errorf("%q in the export", v)
		}
	}
	p := e.Findings[0].Params
	if !strings.HasSuffix(p["entrypoints"], ", websecure") || p["like"] != "webSecure" || p["active"] == "" || strings.Count(p["router"], ", ") != 1 {
		t.Errorf("params: %v", p)
	}
}

// The findings of the DNS check (D-162) name their DNS servers and answers by pseudonyms, a name
// entered by hand at the host is the host's pseudonym.
func TestDNSFindings(t *testing.T) {
	in := input(t)
	in.Findings = []findings.Finding{
		{Code: findings.CodeDNSOtherTarget, Level: findings.Warning, Kind: findings.KindHost, Object: in.Hosts[0].Name,
			Params: map[string]string{"names": "fotos.oma-fotos.de", "servers": "fritzbox-mueller, pihole-mueller",
				"answers": "192.168.178.77, cname.oma-fotos.de, fe80::1%my-nas-anna (+2)"}},
		{Code: findings.CodeDNSMissing, Level: findings.Warning, Kind: findings.KindContainer, Object: "geheim-app",
			Params: map[string]string{"names": "portal.mueller-gmbh.de", "servers": "pihole-mueller"}},
	}
	e := Make(in, Options{Anonymize: true}, seeded(5))
	s := encode(t, e)
	for _, v := range append(secrets, "fritzbox", "pihole", "192.168.178.77", "cname", "my-nas-anna", "%") {
		if strings.Contains(strings.ToLower(s), v) {
			t.Errorf("%q in the export", v)
		}
	}
	var other, missing Finding
	for _, f := range e.Findings {
		if f.Code == findings.CodeDNSOtherTarget {
			other = f
		} else {
			missing = f
		}
	}
	if !regexp.MustCompile(`^dns-server-\d+, dns-server-\d+$`).MatchString(other.Params["servers"]) ||
		!strings.HasSuffix(other.Params["answers"], " (+2)") || strings.Count(other.Params["answers"], ",") != 2 ||
		!strings.Contains(other.Params["servers"], missing.Params["servers"]) || !strings.HasPrefix(other.Object, "host-") {
		t.Errorf("other target %v at %q, missing %v", other.Params, other.Object, missing.Params)
	}
}

// The generator of a real export spreads its numbers evenly, and perm gives every number once.
func TestRandom(t *testing.T) {
	r := Random()
	counts := make([]int, 6)
	for range 6000 {
		counts[r.IntN(6)]++
	}
	for i, c := range counts {
		if c < 800 || c > 1200 {
			t.Errorf("%d drawn %d times of 6000", i, c)
		}
	}
	p := perm(r, 50)
	seen := map[int]bool{}
	for _, v := range p {
		seen[v] = true
	}
	if len(seen) != 50 || slices.Equal(p, perm(r, 50)) {
		t.Errorf("perm: %v", p)
	}
}

// A palette colour follows the pseudonyms, not the real names; a chosen colour stays.
func TestAutoColorFollowsPseudonyms(t *testing.T) {
	in := input(t)
	plain := Make(in, Options{}, seeded(1))
	auto := 0
	for seed := range uint64(5) {
		e := Make(in, Options{Anonymize: true}, seeded(seed))
		// The networks are all on one host; which place it has follows from its pseudonym.
		for _, n := range slices.Concat(e.Hosts[0].Networks, e.Hosts[1].Networks) {
			switch n.ColorSource {
			case netview.ColorFromAuto:
				auto++
				if n.Color != netview.AutoColor(n.Project, n.Name) || n.TextColor != netview.TextOn(n.Color) {
					t.Errorf("seed %d: %s has %s", seed, n.Name, n.Color)
				}
			default:
				if !slices.ContainsFunc(plain.Hosts[0].Networks, func(p Network) bool { return p.Color == n.Color && p.ColorSource == n.ColorSource }) {
					t.Errorf("seed %d: the chosen colour of %s changed to %s", seed, n.Name, n.Color)
				}
			}
		}
	}
	if auto == 0 {
		t.Fatal("the test data has no network with a palette colour")
	}
}

// A stack or a service is a name even when it looks like a plain word or a year.
func TestNamesThatLookPlain(t *testing.T) {
	a := &anon{rnd: seeded(4), ip: newIPMap(seeded(4)), seen: map[string][]string{}, names: map[string]map[string]string{}}
	in := map[string]string{
		netview.LabelProject:            "off",
		netview.LabelService:            "2025",
		"com.docker.compose.depends_on": "2025:service_started:false",
	}
	a.collect = true
	a.labels(in)
	a.assign()
	a.collect = false
	out := a.labels(in)
	if out[netview.LabelProject] == "off" || out[netview.LabelService] == "2025" || strings.HasPrefix(out["com.docker.compose.depends_on"], "2025:") {
		t.Errorf("a name stayed real: %v", out)
	}
}
