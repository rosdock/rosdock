package rosdockyml

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/server/repo"
)

func TestParse(t *testing.T) {
	good := map[string]string{
		"empty":    "",
		"comments": "# nothing yet\n\n# more\n",
		"sites":    "sites:\n  zingst:\n    agents: [nas.zingst.example.org, pi.zingst.example.org]\n  berlin:\n    agents: []\n",
	}
	for name, src := range good {
		if _, err := parseGlobal([]byte(src)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := map[string]string{
		"later key":        "deploy:\n  repo: manual\n",            // a key of a later stage (D-35)
		"unknown in site":  "sites:\n  zingst:\n    parallel: 1\n", // B4
		"site name":        "sites:\n  Zingst:\n    agents: []\n",  // upper case
		"agent name":       "sites:\n  a:\n    agents: [NAS]\n",    // not a DNS name
		"two sites":        "sites:\n  a:\n    agents: [x]\n  b:\n    agents: [x]\n",
		"duplicate key":    "sites: {}\nsites: {}\n",
		"billion laughs":   "a: &a [x,x,x,x,x,x,x,x,x,x]\nb: &b [*a,*a,*a,*a,*a,*a,*a,*a,*a,*a]\nc: &c [*b,*b,*b,*b,*b,*b,*b,*b,*b,*b]\nd: &d [*c,*c,*c,*c,*c,*c,*c,*c,*c,*c]\ne: [*d,*d,*d,*d,*d,*d,*d,*d,*d,*d]\n",
		"not a mapping":    "- a\n",
		"two documents":    "sites: {}\n---\nsites: {}\n",
		"anchor":           "sites:\n  a: &x\n    agents: [a.example.org]\n",
		"null key":         ":\n",
		"control char":     "# a\bb\nsites: {}\n",
		"agents no list":   "sites:\n  a:\n    agents: x\n",
		"agents of agents": "sites:\n  a:\n    agents: [[x]]\n",
	}
	for name, src := range bad {
		if _, err := parseGlobal([]byte(src)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := parseGlobal([]byte("deploy:\n  repo: manual\n")); err == nil || !strings.Contains(err.Error(), "line 1") {
		t.Errorf("no line number: %v", err)
	}
	for name, src := range map[string]string{
		"mute":       "mute:\n  until: 2026-12-20T06:00:00Z\n  reason: move\n",
		"mute local": "mute:\n  until: 2026-12-20T07:00:00+01:00\n",
	} {
		if _, err := parseAgent([]byte(src)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, src := range map[string]string{
		"no until":    "mute:\n  reason: x\n",
		"bad until":   "mute:\n  until: tomorrow\n",
		"date only":   "mute:\n  until: 2026-12-20\n",
		"unknown key": "deploy:\n  repo: manual\n", // B4
		"extra":       "mute:\n  until: 2026-12-20T06:00:00Z\n  by: me\n",
	} {
		if _, err := parseAgent([]byte(src)); err == nil {
			t.Errorf("agent %s: accepted", name)
		}
	}
}

func TestRedactPatterns(t *testing.T) {
	g, err := parseGlobal([]byte("redact_patterns: ['*apikey*', dsn]\n"))
	if err != nil {
		t.Fatal(err)
	}
	a, err := parseAgent([]byte("redact_patterns: [dsn, '*pin*']\n"))
	if err != nil {
		t.Fatal(err)
	}
	c := Empty()
	c.files[GlobalPath], c.files[AgentPath("nas.example.org")] = g, a
	c.derive()
	if got := c.RedactPatterns("nas.example.org"); !slices.Equal(got, []string{"*apikey*", "dsn", "*pin*"}) {
		t.Errorf("agent: %v", got)
	}
	if got := c.RedactPatterns("pi.example.org"); !slices.Equal(got, []string{"*apikey*", "dsn"}) {
		t.Errorf("other agent: %v", got)
	}
	if got := Empty().RedactPatterns("x"); got != nil {
		t.Errorf("empty: %v", got)
	}
	for _, src := range []string{"redact_patterns: ['a b']\n", "redact_patterns: ['*']\n", "redact_patterns: x\n",
		"redact_patterns: [[a]]\n", "redact_patterns: ['" + strings.Repeat("a", 129) + "']\n"} {
		if _, err := parseGlobal([]byte(src)); err == nil {
			t.Errorf("global %q: accepted", src)
		}
		if _, err := parseAgent([]byte(src)); err == nil {
			t.Errorf("agent %q: accepted", src)
		}
	}
}

// Prompt 8.1, D-84: timezone is an IANA name, of a site or of an agent; the agent's wins.
func TestTimezone(t *testing.T) {
	g, err := parseGlobal([]byte("sites:\n  zingst:\n    agents: [nas.example.org, pi.example.org]\n    timezone: Europe/Berlin\n"))
	if err != nil {
		t.Fatal(err)
	}
	a, err := parseAgent([]byte("timezone: America/New_York\n"))
	if err != nil {
		t.Fatal(err)
	}
	c := Empty()
	c.files[GlobalPath], c.files[AgentPath("pi.example.org")] = g, a
	c.derive()
	for agent, want := range map[string]string{"nas.example.org": "Europe/Berlin", "pi.example.org": "America/New_York", "other.example.org": ""} {
		if got := c.Timezone(agent); got != want {
			t.Errorf("%s: %q, want %q", agent, got, want)
		}
	}
	if c.SiteTimezone("zingst") != "Europe/Berlin" || c.SiteTimezone("berlin") != "" {
		t.Errorf("site zones: %q %q", c.SiteTimezone("zingst"), c.SiteTimezone("berlin"))
	}
	for _, bad := range []string{"Local", "Mars/Olympus", "../../etc/passwd", "/etc/localtime", "CET-1CEST", "Europe/Berlin\nx", "UTC+1"} {
		if CheckTimezone(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
		if _, err := parseAgent([]byte("timezone: '" + bad + "'\n")); err == nil {
			t.Errorf("agent file with %q accepted", bad)
		}
	}
	for _, good := range []string{"UTC", "Europe/Berlin", "Asia/Kolkata", "America/Argentina/Buenos_Aires"} {
		if err := CheckTimezone(good); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
	if _, err := parseGlobal([]byte("sites:\n  zingst:\n    timezone: Berlin\n")); err == nil {
		t.Error("site with an invalid timezone accepted")
	}
}

func TestEdit(t *testing.T) {
	src := []byte("# Sites of the company\nsites:\n    zingst: # the coast\n        agents: [a.example.org]\n")
	out, err := AddToSite(src, "zingst", "b.example.org")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "# Sites of the company") || !strings.Contains(string(out), "# the coast") {
		t.Fatalf("comments lost:\n%s", out)
	}
	g, err := parseGlobal(out)
	if err != nil || len(g.Sites["zingst"].Agents) != 2 {
		t.Fatalf("%v %+v", err, g)
	}
	out, err = AddToSite(out, "berlin", "c.example.org")
	if err != nil {
		t.Fatal(err)
	}
	if g, err = parseGlobal(out); err != nil {
		t.Fatal(err)
	}
	if len(g.Sites) != 2 || g.Sites["berlin"].Agents[0] != "c.example.org" {
		t.Fatalf("%s", out)
	}
	if again, err := AddToSite(out, "berlin", "c.example.org"); err != nil || string(again) != string(out) {
		t.Fatal("adding twice changed the file")
	}
	if _, err := AddToSite(out, "zingst", "c.example.org"); err == nil {
		t.Fatal("agent put into a second site")
	}
	if _, err := AddToSite(out, "Bad", "d.example.org"); err == nil {
		t.Fatal("bad site name")
	}
	if _, err := AddToSite([]byte("deploy: x\n"), "a", "b"); err == nil {
		t.Fatal("edited a file that is invalid")
	}
	if out, err := AddToSite(nil, "a", "b.example.org"); err != nil || !strings.Contains(string(out), "b.example.org") {
		t.Fatalf("new file: %s %v", out, err)
	}
	if out, err := AddToSite([]byte("sites:\n"), "a", "b.example.org"); err != nil || !strings.Contains(string(out), "b.example.org") {
		t.Fatalf("null sites: %s %v", out, err)
	}

	// D-93: the UI moves an agent between sites; a site left empty goes.
	moved, err := SetSite(out, "zingst", "c.example.org")
	if err != nil {
		t.Fatal(err)
	}
	if g, err = parseGlobal(moved); err != nil {
		t.Fatal(err)
	}
	if len(g.Sites) != 1 || !slices.Equal(g.Sites["zingst"].Agents, []string{"a.example.org", "b.example.org", "c.example.org"}) ||
		!strings.Contains(string(moved), "# the coast") {
		t.Fatalf("moved:\n%s", moved)
	}
	if again, err := SetSite(moved, "zingst", "c.example.org"); err != nil || string(again) != string(moved) {
		t.Fatalf("moving twice changed the file:\n%s", again)
	}
	kept, err := SetSite([]byte("sites:\n  berlin:\n    agents: [c.example.org]\n    timezone: Europe/Berlin\n"), "", "c.example.org")
	if err != nil {
		t.Fatal(err)
	}
	if g, err := parseGlobal(kept); err != nil || g.Sites["berlin"].Timezone != "Europe/Berlin" || len(g.Sites["berlin"].Agents) != 0 {
		t.Fatalf("a site with other keys stays:\n%s %v", kept, err)
	}
	if out, err := SetSite([]byte("# head\nsites:\n  berlin:\n    agents: [c.example.org]\n"), "", "c.example.org"); err != nil || string(out) != "# head\n" {
		t.Fatalf("last site: %q %v", out, err)
	}
	for _, c := range [][2]string{{"Bad", "c.example.org"}, {"a", "Bad Name"}} {
		if _, err := SetSite(moved, c[0], c[1]); err == nil {
			t.Fatalf("SetSite(%q, %q) accepted", c[0], c[1])
		}
	}

	until := time.Date(2026, 12, 20, 6, 0, 0, 0, time.UTC)
	file := NewAgentFile("a.example.org")
	muted, err := SetMute(file, Mute{Until: until, Reason: "move: to the new rack"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := parseAgent(muted)
	if err != nil || a.Mute == nil || a.Mute.Until != "2026-12-20T06:00:00Z" || a.Mute.Reason != "move: to the new rack" {
		t.Fatalf("%s %v", muted, err)
	}
	if !strings.HasPrefix(string(muted), "# rosdock: settings of the agent a.example.org") {
		t.Fatalf("header lost:\n%s", muted)
	}
	later, _ := SetMute(muted, Mute{Until: until.Add(time.Hour)})
	if a, _ := parseAgent(later); a.Mute.Until != "2026-12-20T07:00:00Z" || a.Mute.Reason != "" {
		t.Fatalf("mute not replaced: %s", later)
	}
	cleared, err := ClearMute(later)
	if err != nil || strings.Contains(string(cleared), "mute") || !strings.HasPrefix(string(cleared), "# rosdock") {
		t.Fatalf("cleared: %q %v", cleared, err)
	}
	if _, err := SetMute(file, Mute{Until: until, Reason: "a\nb"}); err == nil {
		t.Fatal("reason with a line break")
	}
	if !(&Mute{Until: until}).Active(until.Add(-time.Second)) || (&Mute{Until: until}).Active(until) || (*Mute)(nil).Active(until) {
		t.Fatal("Active")
	}
}

func gitBin(t *testing.T) string {
	p, err := exec.LookPath("git")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("git is required in CI")
		}
		t.Skip("git not found")
	}
	return p
}

// Load reads every file of a commit; an invalid file keeps its last valid content (D-48).
func TestLoad(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "d")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	r, err := repo.Open(context.Background(), repo.Options{GitPath: gitBin(t), DataDir: dir, Branch: "main", Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	commit := func(files map[string]string) {
		t.Helper()
		_, err := r.Commit(context.Background(), repo.Change{Action: "test", Author: "t", Trigger: "t",
			Build: func(context.Context, *repo.Snapshot) (repo.Edit, error) {
				e := repo.Edit{Write: map[string]repo.File{}, Subject: "test"}
				for p, c := range files {
					e.Write[p] = repo.File{Data: []byte(c)}
				}
				return e, nil
			}})
		if err != nil {
			t.Fatal(err)
		}
	}
	commit(map[string]string{
		GlobalPath:                       "sites:\n  zingst:\n    agents: [a.example.org]\n",
		AgentPath("a.example.org"):       "mute:\n  until: 2026-12-20T06:00:00Z\n",
		AgentPath("b.example.org"):       "# nothing\n",
		"_stacks/web/" + FileName:        "deploy: x\n",                     // not an agent folder: not read in A3
		"a.example.org/web/_rosdock.yml": "compose_files: [compose.yaml]\n", // stack level (D-169)
	})
	c1, err := Load(context.Background(), r.Head(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if c1.SiteOf["a.example.org"] != "zingst" || len(c1.Sites) != 1 || c1.Mutes["a.example.org"].Until.Hour() != 6 || len(c1.Problems) != 0 ||
		!slices.Equal(c1.ComposeFiles("a.example.org", "web"), []string{"compose.yaml"}) {
		t.Fatalf("%+v", c1)
	}
	commit(map[string]string{GlobalPath: "sites: [\n", AgentPath("a.example.org"): "mute:\n  until: never\n"})
	c2, err := Load(context.Background(), r.Head(), c1)
	if err != nil {
		t.Fatal(err)
	}
	if len(c2.Problems) != 2 || c2.SiteOf["a.example.org"] != "zingst" || c2.Mutes["a.example.org"].Until.Hour() != 6 {
		t.Fatalf("last valid content not kept: %+v", c2)
	}
	c3, _ := Load(context.Background(), r.Head(), nil)
	if len(c3.Problems) != 2 || len(c3.SiteOf) != 0 {
		t.Fatalf("without a previous state: %+v", c3)
	}
	if c, _ := Load(context.Background(), nil, nil); len(c.SiteOf) != 0 {
		t.Fatal("empty repository")
	}
}

// An edit never passes on a file that rosdock cannot read again (FuzzEdit in the CI).
// go-yaml writes the key vmid without a value, in a flow mapping, back as an empty string, which
// is no number.
func TestEditUnreadable(t *testing.T) {
	data := []byte("sites:\n 000000a:\n    agents: #0\n    machines:\n     00a00:\n        guests:\n          - {name: 000000, kind: !00, vmid}")
	if _, err := parseGlobal(data); err != nil {
		t.Fatalf("the file itself is readable: %v", err)
	}
	for name, edit := range map[string]func() ([]byte, error){
		"delete": func() ([]byte, error) { return DeleteMachine(data, "pve1", nil) },
		"leave":  func() ([]byte, error) { return SetSite(data, "", "a.example.org") },
		"colour": func() ([]byte, error) { return SetGlobalNetworkColor(data, "web", "#123456") },
		"graph": func() ([]byte, error) {
			return SetGraph(data, GraphSettings{CollapseNetworksAt: 3, LinesMaxMembers: 40})
		},
	} {
		if out, err := edit(); !errors.Is(err, ErrUnreadableEdit) {
			t.Errorf("%s: want ErrUnreadableEdit, got %v\n%s", name, err, out)
		}
	}
	// With a value for vmid the same file stays editable.
	plain := []byte(strings.Replace(string(data), "vmid}", "vmid: 101}", 1))
	if _, err := DeleteMachine(plain, "pve1", nil); err != nil {
		t.Errorf("with a vmid: %v", err)
	}
}

// FuzzEdit: any content either is refused or can be read, edited and read again (M-FS-06).
func FuzzEdit(f *testing.F) {
	f.Add([]byte("sites:\n  zingst:\n    agents: [a.example.org]\n"))
	f.Add([]byte("# comment\nmute:\n  until: 2026-12-20T06:00:00Z\n"))
	f.Add([]byte("a: &a [x]\nb: *a\n"))
	f.Add([]byte(machinesYAML))
	f.Add([]byte(planYAML))
	f.Add([]byte("ignore:\n  containers:\n    pihole: {codes: [socket.mounted], reason: x}\n  networks: {}\n"))
	f.Add([]byte("machine:\n  name: pve1\nnetwork_colors:\n  web: \"#000000\"\n"))
	f.Add([]byte("internet: {outbound: proxy}\nvpn_cidrs: [10.8.0.0/24]\nsites:\n  zingst:\n    internet: {inbound: none}\n"))
	f.Add([]byte("proxies:\n  traefik: {kind: traefik, entrypoints: {web: lan}}\nauth_providers:\n  a: {kind: basic, match: {images: [a/b]}}\n"))
	routes := RouteLevel{
		Internet:      InternetSettings{Inbound: InboundForwarded},
		VPNCIDRs:      []string{"10.8.0.0/24"},
		AuthProviders: map[string]AuthProviderSettings{"sso": {Kind: "login", Match: AuthMatchSettings{Images: []string{"example/sso"}}}},
	}
	agentRoutes := routes
	agentRoutes.Proxies = map[string]ProxySettings{"traefik": {Kind: "traefik", Entrypoints: map[string]string{"web": ExposureLAN}}}
	siteRoutes := RouteLevel{Internet: routes.Internet, VPNCIDRs: routes.VPNCIDRs}
	metrics := MetricsSettings{ThresholdMinutes: 3, Thresholds: map[string]LimitSettings{ThresholdHostCPU: {Warning: "85"}, ThresholdDockerDisk: {}}}
	f.Fuzz(func(t *testing.T, data []byte) {
		if _, err := parseGlobal(data); err == nil {
			for name, edit := range map[string]func([]byte) ([]byte, error){
				"site":    func(d []byte) ([]byte, error) { return AddToSite(d, "zingst", "new.example.org") },
				"move":    func(d []byte) ([]byte, error) { return SetSite(d, "berlin", "a.example.org") },
				"leave":   func(d []byte) ([]byte, error) { return SetSite(d, "", "a.example.org") },
				"machine": func(d []byte) ([]byte, error) { return SetMachine(d, "pve1", MachineSettings{Site: "berlin"}) },
				"delete":  func(d []byte) ([]byte, error) { return DeleteMachine(d, "pve1", nil) },
				"colour":  func(d []byte) ([]byte, error) { return SetGlobalNetworkColor(d, "web", "#123456") },
				"plan": func(d []byte) ([]byte, error) {
					return SetIPPlan(d, IPPlanSettings{Purposes: []PurposeSettings{{Name: "proxy", CIDR: "10.12.0.0/16"}}})
				},
				"routes":          func(d []byte) ([]byte, error) { return SetGlobalRoutes(d, routes) },
				"routes empty":    func(d []byte) ([]byte, error) { return SetGlobalRoutes(d, RouteLevel{}) },
				"site routes":     func(d []byte) ([]byte, error) { return SetSiteRoutes(d, "zingst", siteRoutes) },
				"thresholds":      func(d []byte) ([]byte, error) { return SetGlobalMetrics(d, metrics) },
				"site thresholds": func(d []byte) ([]byte, error) { return SetSiteMetrics(d, "zingst", metrics) },
			} {
				if out, err := edit(data); err == nil {
					if _, err := parseGlobal(out); err != nil {
						t.Fatalf("%s: edited global file does not parse: %v\n%s", name, err, out)
					}
				}
			}
		}
		if _, err := parseAgent(data); err == nil {
			for _, m := range []MetricsSettings{metrics, {}} {
				if out, err := SetAgentMetrics(data, m); err == nil {
					if _, err := parseAgent(out); err != nil {
						t.Fatalf("thresholds: %v\n%s", err, out)
					}
				}
			}
			for _, l := range []RouteLevel{agentRoutes, {}} {
				if out, err := SetAgentRoutes(data, l); err == nil {
					if _, err := parseAgent(out); err != nil {
						t.Fatalf("routes: %v\n%s", err, out)
					}
				}
			}
			if out, err := SetAgentMachine(data, AgentMachine{Name: "pve1", Kind: KindVM, VMID: 101}); err == nil {
				if a, err := parseAgent(out); err != nil || a.Machine == nil {
					t.Fatalf("machine: %v\n%s", err, out)
				}
			}
			if out, err := Hide(data, IgnoreContainer, "pihole", "port.bypass", "DNS"); err == nil {
				if a, err := parseAgent(out); err != nil || a.Ignore == nil {
					t.Fatalf("hide: %v\n%s", err, out)
				}
				if back, err := Unhide(out, IgnoreContainer, "pihole", "port.bypass"); err == nil {
					if _, err := parseAgent(back); err != nil {
						t.Fatalf("unhide: %v\n%s", err, back)
					}
				}
			}
			out, err := SetMute(data, Mute{Until: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), Reason: "x"})
			if err == nil {
				if a, err := parseAgent(out); err != nil || a.Mute == nil {
					t.Fatalf("muted file does not parse: %v\n%s", err, out)
				}
				if back, err := ClearMute(out); err == nil {
					if a, err := parseAgent(back); err != nil || a.Mute != nil {
						t.Fatalf("cleared file: %v\n%s", err, back)
					}
				}
			}
		}
	})
}
