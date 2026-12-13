package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/netview"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/tokens"
)

// commitFiles writes files into the repository as a person would and reloads the settings.
func commitFiles(t *testing.T, p *parts, files map[string]string) {
	t.Helper()
	ctx := context.Background()
	if _, err := p.repo.Commit(ctx, repo.Change{Action: "test", Author: "rosdock-user", Trigger: "rosdock-user",
		Build: func(context.Context, *repo.Snapshot) (repo.Edit, error) {
			e := repo.Edit{Write: map[string]repo.File{}, Subject: "test"}
			for path, data := range files {
				e.Write[path] = repo.File{Data: []byte(data)}
			}
			return e, nil
		}}); err != nil {
		t.Fatal(err)
	}
	p.agents.ReloadConfig(ctx)
}

// D-93, D-98: the site of an agent comes from its machine; a site in sites that contradicts
// it counts for the scope of no token.
func TestMachineSiteScope(t *testing.T) {
	p := testParts(t)
	invite(t, p, "nas.zingst.example.org", "zingst")
	invite(t, p, "vm.example.org", "")
	commitFiles(t, p, map[string]string{
		rosdockyml.GlobalPath:                          "sites:\n  zingst:\n    agents: [nas.zingst.example.org]\nmachines:\n  pve2:\n    site: berlin\n",
		rosdockyml.AgentPath("nas.zingst.example.org"): "machine:\n  name: pve2\n",
		rosdockyml.AgentPath("vm.example.org"):         "machine:\n  name: pve2\n  kind: vm\n  vmid: 101\n",
	})
	zingst := mustToken(t, p, tokens.CreateRequest{Name: "zingst", Rights: []string{tokens.RightRead}, Sites: []string{"zingst"}})
	berlin := mustToken(t, p, tokens.CreateRequest{Name: "berlin", Rights: []string{tokens.RightRead}, Sites: []string{"berlin"}})
	byName := mustToken(t, p, tokens.CreateRequest{Name: "names", Rights: []string{tokens.RightRead}, Names: []string{"nas.*"}})
	for _, c := range []struct {
		token, agent string
		want         int
	}{
		{zingst, "nas.zingst.example.org", http.StatusNotFound}, // contradiction: no site counts
		{berlin, "nas.zingst.example.org", http.StatusNotFound},
		{byName, "nas.zingst.example.org", http.StatusOK}, // a name pattern still does
		{berlin, "vm.example.org", http.StatusOK},         // the site of its machine
		{zingst, "vm.example.org", http.StatusNotFound},
	} {
		if w := call(p.handler, http.MethodGet, "/api/v1/agents/"+c.agent, "", bearer(c.token)...); w.Code != c.want {
			t.Errorf("%s with token %s: %d, want %d", c.agent, c.token[:8], w.Code, c.want)
		}
	}
	// A contradicting site cannot be used to invite the agent again either.
	inv := mustToken(t, p, tokens.CreateRequest{Name: "inv", Rights: []string{tokens.RightInvite}, Sites: []string{"zingst"}})
	if w := call(p.handler, http.MethodPost, "/api/v1/agents/nas.zingst.example.org/invite", `{"site":"zingst"}`,
		append(bearer(inv), "Content-Type", "application/json")...); w.Code != http.StatusForbidden && w.Code != http.StatusNotFound {
		t.Errorf("invite with a contradicting site: %d %s", w.Code, w.Body)
	}
}

// getAs reads a JSON answer into a new value: decoding into a used one keeps old fields.
func getAs[T any](t *testing.T, h http.Handler, cookie, path string) T {
	t.Helper()
	var v T
	getJSON(t, h, cookie, path, &v)
	return v
}

// auditCount counts the entries with code.
func auditCount(t *testing.T, p *parts, code string) int {
	t.Helper()
	entries, _, err := p.audit.Query(context.Background(), audit.Filter{Code: code})
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

// networkOf finds a network of a graph.
func networkOf(g api.GraphPage, name string) netview.Network {
	for _, n := range g.Networks {
		if n.Name == name {
			return n
		}
	}
	return netview.Network{}
}

// 6.21, D-92, D-95, D-97, D-100, D-101: the graph model, the colours of the networks, the
// settings ip_plan and graph written by the UI, the IP plan of a host and the search.
func TestViewAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS)
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	h := []string{"Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json"}
	put := func(path, body string) *httptest.ResponseRecorder {
		return call(p.handler, http.MethodPut, path, body, h...)
	}
	const front = "rosdock-sample_front"

	var g api.GraphPage
	g = getAs[api.GraphPage](t, p.handler, cookie, "/api/hosts/"+ownHost+"/graph")
	if g.Host != ownHost || len(g.Palette) != 24 || g.Settings != rosdockyml.DefaultGraph || len(g.Containers) != 3 {
		t.Fatalf("graph: %+v", g)
	}
	if n := networkOf(g, front); n.Purpose != netview.KindStack || n.ColorSource != netview.ColorFromAuto || n.Color == "" ||
		!slices.Equal(n.Members, []string{"rosdock-sample-web-1"}) {
		t.Fatalf("front: %+v", n)
	}
	if w := call(p.handler, http.MethodGet, "/api/hosts/missing.example.org/graph", "", "Cookie", cookie); w.Code != http.StatusNotFound {
		t.Fatalf("graph of an unknown host: %d", w.Code)
	}

	// Colours: for all hosts, for one host, back to automatic.
	w := put("/api/networks/colors", `{"network":"`+front+`","color":"#D64545"}`)
	var near api.ColorAnswer
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &near) != nil || !near.NearProtection {
		t.Fatalf("red colour: %d %s", w.Code, w.Body)
	}
	g = getAs[api.GraphPage](t, p.handler, cookie, "/api/hosts/"+ownHost+"/graph")
	if n := networkOf(g, front); n.Color != "#d64545" || n.ColorSource != netview.ColorFromGlobal {
		t.Fatalf("global colour: %+v", n)
	}
	if w := put("/api/networks/colors", `{"network":"`+front+`","color":"#123d93","host":"`+ownHost+`"}`); w.Code != http.StatusOK || w.Body.String() != `{"near_protection":false}`+"\n" {
		t.Fatalf("host colour: %d %s", w.Code, w.Body)
	}
	g = getAs[api.GraphPage](t, p.handler, cookie, "/api/hosts/"+ownHost+"/graph")
	if n := networkOf(g, front); n.Color != "#123d93" || n.ColorSource != netview.ColorFromAgent || n.TextColor != netview.TextLight {
		t.Fatalf("host colour: %+v", n)
	}
	if w := put("/api/networks/colors", `{"network":"`+front+`","color":"","host":"`+ownHost+`"}`); w.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", w.Code, w.Body)
	}
	g = getAs[api.GraphPage](t, p.handler, cookie, "/api/hosts/"+ownHost+"/graph")
	if n := networkOf(g, front); n.ColorSource != netview.ColorFromGlobal {
		t.Fatalf("after the reset of the host colour: %+v", n)
	}
	for body, want := range map[string]int{
		`{"network":"x","color":"red"}`:                                  http.StatusBadRequest,
		`{"network":"../x","color":"#123456"}`:                           http.StatusBadRequest,
		`{"network":"x","color":"#123456","host":"missing.example.org"}`: http.StatusNotFound,
		`{"network":"x","colour":"#123456"}`:                             http.StatusBadRequest,
	} {
		if w := put("/api/networks/colors", body); w.Code != want {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if n := auditCount(t, p, audit.NetworkColorChanged); n != 3 {
		t.Fatalf("%d colour entries", n)
	}

	// graph and ip_plan, read back; an unchanged PUT commits and records nothing.
	if w := put("/api/settings/graph", `{"collapse_networks_at":5,"lines_max_members":3}`); w.Code != http.StatusNoContent {
		t.Fatalf("graph: %d %s", w.Code, w.Body)
	}
	if w := put("/api/settings/graph", `{"collapse_networks_at":5,"lines_max_members":3}`); w.Code != http.StatusNoContent {
		t.Fatalf("graph again: %d %s", w.Code, w.Body)
	}
	if w := put("/api/settings/graph", `{"collapse_networks_at":0,"lines_max_members":3}`); w.Code != http.StatusBadRequest || errCode(w) != api.CodeSettingsInvalid {
		t.Fatalf("collapse 0: %d %s", w.Code, w.Body)
	}
	plan := `{"stack_cidr":"10.100.0.0/16","purposes":[{"name":"proxy","cidr":"10.20.0.0/16","pattern":"{service}_proxy","hub":"traefik","label":"Proxy","color":"#06658e"}]}`
	if w := put("/api/settings/ip-plan", plan); w.Code != http.StatusOK || w.Body.String() != `{"near_protection":[]}`+"\n" {
		t.Fatalf("ip plan: %d %s", w.Code, w.Body)
	}
	for _, bad := range []string{
		`{"purposes":[{"name":"proxy","cidr":"10.0.0.0/8"}]}`,
		`{"purposes":[{"name":"stack","cidr":"10.20.0.0/16"}]}`,
		`{"stack_cidr":"10.100.0.1/16"}`,
	} {
		if w := put("/api/settings/ip-plan", bad); w.Code != http.StatusBadRequest || errCode(w) != api.CodeSettingsInvalid {
			t.Errorf("%s: %d %s", bad, w.Code, w.Body)
		}
	}
	var vs api.ViewSettings
	vs = getAs[api.ViewSettings](t, p.handler, cookie, "/api/settings/ip-plan")
	if vs.Graph != (rosdockyml.GraphSettings{CollapseNetworksAt: 5, LinesMaxMembers: 3}) || len(vs.IPPlan.Purposes) != 1 || len(vs.Palette) != 24 ||
		vs.IPPlan.Purposes[0].Hub != "traefik" || vs.IPPlan.StackCIDR != "10.100.0.0/16" || vs.Problem != nil {
		t.Fatalf("settings: %+v", vs)
	}
	if n, m := auditCount(t, p, audit.GraphChanged), auditCount(t, p, audit.IPPlanChanged); n != 1 || m != 1 {
		t.Fatalf("%d graph and %d ip plan entries", n, m)
	}
	var ip api.IPPlanPage
	ip = getAs[api.IPPlanPage](t, p.handler, cookie, "/api/hosts/"+ownHost+"/ip-plan")
	if ip.Host != ownHost || len(ip.Purposes) != 1 || ip.Stack == nil {
		t.Fatalf("ip plan of the host: %+v", ip)
	}
	g = getAs[api.GraphPage](t, p.handler, cookie, "/api/hosts/"+ownHost+"/graph")
	if g.Settings.CollapseNetworksAt != 5 || len(g.Purposes) != 1 || g.Purposes[0].Color != "#06658e" {
		t.Fatalf("graph after the settings: %+v", g)
	}

	red := `{"purposes":[{"name":"proxy","cidr":"10.20.0.0/16","color":"#D64545"}]}`
	if w := put("/api/settings/ip-plan", red); w.Code != http.StatusOK || w.Body.String() != `{"near_protection":["proxy"]}`+"\n" {
		t.Fatalf("red purpose: %d %s", w.Code, w.Body)
	}

	// The search.
	var s api.SearchAnswer
	s = getAs[api.SearchAnswer](t, p.handler, cookie, "/api/search?q=FRONT")
	if len(s.Groups) != 1 || s.Groups[0].Kind != api.HitNetwork || s.Groups[0].Hits[0].Name != front || s.Groups[0].Hits[0].Host != ownHost {
		t.Fatalf("search front: %+v", s)
	}
	s = getAs[api.SearchAnswer](t, p.handler, cookie, "/api/search?q=rosdock-sample")
	kinds := map[string]int{}
	for _, gr := range s.Groups {
		kinds[gr.Kind] = gr.Total
	}
	if kinds[api.HitStack] != 1 || kinds[api.HitContainer] != 3 || kinds[api.HitNetwork] != 2 {
		t.Fatalf("search rosdock-sample: %v", kinds)
	}
	s = getAs[api.SearchAnswer](t, p.handler, cookie, "/api/search?q=172.19.0.2")
	if len(s.Groups) != 1 || s.Groups[0].Kind != api.HitAddress || s.Groups[0].Total != 2 ||
		s.Groups[0].Hits[0].Name != "rosdock-sample-web-1" || s.Groups[0].Hits[1].Detail != "172.19.0.0/16" {
		t.Fatalf("search address: %+v", s)
	}
	for _, q := range []string{"q=a", "q=%20a%20", "", "q=ab&x=1", "q=ab&q=cd", "q=" + strings.Repeat("a", 101)} {
		if w := call(p.handler, http.MethodGet, "/api/search?"+q, "", "Cookie", cookie); w.Code != http.StatusBadRequest {
			t.Errorf("search ?%s: %d", q, w.Code)
		}
	}
}

// 6.24, D-98, D-99: machines written by the UI, the machine of a host, the sites with their
// cards and the host list by site and machine.
func TestMachinesAPI(t *testing.T) {
	p := testParts(t)
	invite(t, p, "nas.zingst.example.org", "zingst")
	invite(t, p, "vm.example.org", "")
	invite(t, p, "lonely.example.org", "")
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	h := []string{"Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json"}
	do := func(method, path, body string) *httptest.ResponseRecorder {
		return call(p.handler, method, path, body, h...)
	}

	if w := do(http.MethodPut, "/api/machines/pve1", `{"site":"berlin","guests":[{"name":"pihole","kind":"lxc","vmid":105},{"name":"vm-old","kind":"vm","vmid":101}]}`); w.Code != http.StatusNoContent {
		t.Fatalf("machine: %d %s", w.Code, w.Body)
	}
	if w := do(http.MethodPut, "/api/hosts/vm.example.org/machine", `{"name":"pve1","kind":"vm","vmid":101}`); w.Code != http.StatusNoContent {
		t.Fatalf("machine of the host: %d %s", w.Code, w.Body)
	}
	for _, c := range []struct {
		method, path, body string
		want               int
		code               string
	}{
		{http.MethodPut, "/api/hosts/vm.example.org/machine", `{"name":"pve9"}`, http.StatusBadRequest, api.CodeSettingsInvalid},
		{http.MethodPut, "/api/hosts/vm.example.org/machine", `{"name":"pve1","vmid":7}`, http.StatusBadRequest, api.CodeSettingsInvalid},
		{http.MethodPut, "/api/hosts/missing.example.org/machine", `{"name":"pve1"}`, http.StatusNotFound, api.CodeHostNotFound},
		{http.MethodPut, "/api/machines/Bad%20Name", `{}`, http.StatusBadRequest, api.CodeSettingsInvalid},
		{http.MethodPut, "/api/machines/pve2", `{"site":"Bad Site"}`, http.StatusBadRequest, api.CodeSettingsInvalid},
		{http.MethodPut, "/api/machines/pve2", `{"guests":[{"name":"a","kind":"pod"}]}`, http.StatusBadRequest, api.CodeSettingsInvalid},
		{http.MethodGet, "/api/machines/pve9", ``, http.StatusNotFound, api.CodeMachineNotFound},
		{http.MethodGet, "/api/sites/nowhere", ``, http.StatusNotFound, api.CodeSiteNotFound},
		{http.MethodGet, "/api/machines?sort=vmid", ``, http.StatusBadRequest, api.CodeListInvalid},
	} {
		if w := do(c.method, c.path, c.body); w.Code != c.want || errCode(w) != c.code {
			t.Errorf("%s %s %s: %d %s", c.method, c.path, c.body, w.Code, w.Body)
		}
	}

	var machines api.Page[api.MachineRow]
	machines = getAs[api.Page[api.MachineRow]](t, p.handler, cookie, "/api/machines?site=berlin")
	if machines.Total != 1 {
		t.Fatalf("machines: %+v", machines)
	}
	m := machines.Items[0]
	if m.Name != "pve1" || m.Site != "berlin" || m.Hosts != 1 || len(m.Guests) != 2 ||
		m.Guests[0].Name != "vm.example.org" || !m.Guests[0].Host || m.Guests[0].Entered != "vm-old" || m.Guests[0].VMID != 101 ||
		m.Guests[1].Name != "pihole" || m.Guests[1].Host {
		t.Fatalf("pve1: %+v", m)
	}
	var page api.MachinePage
	page = getAs[api.MachinePage](t, p.handler, cookie, "/api/machines/pve1")
	// The guest entered by hand and the host with the same VMID are one row, with a note to
	// remove the entry.
	if page.Settings.Site != "berlin" || len(page.Settings.Guests) != 2 || len(page.Notes) != 1 || page.Notes[0].Code != rosdockyml.NoteVMIDTwice {
		t.Fatalf("machine page: %+v", page)
	}

	// The site of the host comes from its machine (D-93).
	var hosts api.Page[api.HostRow]
	hosts = getAs[api.Page[api.HostRow]](t, p.handler, cookie, "/api/hosts?site=berlin")
	if hosts.Total != 1 || hosts.Items[0].Name != "vm.example.org" || hosts.Items[0].Machine == nil || hosts.Items[0].Machine.VMID != 101 {
		t.Fatalf("hosts at berlin: %+v", hosts)
	}
	hosts = getAs[api.Page[api.HostRow]](t, p.handler, cookie, "/api/hosts?site=-")
	if hosts.Total != 2 || hosts.Items[0].Name != "lonely.example.org" || hosts.Items[1].Name != ownHost || hosts.Items[0].Site != "" {
		t.Fatalf("hosts without site: %+v", hosts)
	}
	hosts = getAs[api.Page[api.HostRow]](t, p.handler, cookie, "/api/hosts?machine=pve1")
	if hosts.Total != 1 {
		t.Fatalf("hosts of pve1: %+v", hosts)
	}
	hosts = getAs[api.Page[api.HostRow]](t, p.handler, cookie, "/api/hosts?sort=name")
	var names []string
	for _, r := range hosts.Items {
		names = append(names, r.Name)
	}
	if !slices.Equal(names, []string{"lonely.example.org", ownHost, "vm.example.org", "nas.zingst.example.org"}) {
		t.Fatalf("DNS order: %v", names)
	}

	var ov api.Overview
	ov = getAs[api.Overview](t, p.handler, cookie, "/api/overview")
	if len(ov.Sites) != 2 || ov.Machines != 1 || ov.WithoutSite == nil || ov.WithoutSite.Hosts != 2 || len(ov.Notes) != 1 {
		t.Fatalf("overview: %+v", ov)
	}
	for _, c := range ov.Sites {
		if c.Name == "berlin" && (c.Hosts != 1 || c.Machines != 1 || c.Unreachable != 0) { // never connected is no problem
			t.Fatalf("berlin: %+v", c)
		}
	}
	var site api.SitePage
	site = getAs[api.SitePage](t, p.handler, cookie, "/api/sites/berlin")
	if site.Name != "berlin" || len(site.Machines) != 1 || site.Machines[0].Name != "pve1" {
		t.Fatalf("site berlin: %+v", site)
	}
	site = getAs[api.SitePage](t, p.handler, cookie, "/api/sites/-")
	if site.Name != "" || site.Hosts != 2 || len(site.Machines) != 0 {
		t.Fatalf("without site: %+v", site)
	}

	// Moving the machine to the site of the agent that names it in sites contradicts (D-98).
	if w := do(http.MethodPut, "/api/hosts/nas.zingst.example.org/machine", `{"name":"pve1"}`); w.Code != http.StatusNoContent {
		t.Fatalf("second host: %d %s", w.Code, w.Body)
	}
	ov = getAs[api.Overview](t, p.handler, cookie, "/api/overview")
	if len(ov.Notes) != 2 || !slices.ContainsFunc(ov.Notes, func(n rosdockyml.Note) bool { return n.Code == rosdockyml.NoteSiteConflict }) {
		t.Fatalf("notes: %+v", ov.Notes)
	}

	// D-93: the site of a host is set on the server; the site of its machine still wins.
	if w := do(http.MethodPut, "/api/hosts/lonely.example.org/site", `{"site":"zingst"}`); w.Code != http.StatusNoContent {
		t.Fatalf("site: %d %s", w.Code, w.Body)
	}
	if w := do(http.MethodPut, "/api/hosts/lonely.example.org/site", `{"site":"zingst"}`); w.Code != http.StatusNoContent {
		t.Fatalf("site again: %d %s", w.Code, w.Body)
	}
	hosts = getAs[api.Page[api.HostRow]](t, p.handler, cookie, "/api/hosts?site=zingst")
	if hosts.Total != 1 || hosts.Items[0].Name != "lonely.example.org" {
		t.Fatalf("hosts at zingst: %+v", hosts)
	}
	for _, c := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodPut, "/api/hosts/lonely.example.org/site", `{"site":"Bad Site"}`, http.StatusBadRequest},
		{http.MethodPut, "/api/hosts/lonely.example.org/site", `{"site":""}`, http.StatusBadRequest},
		{http.MethodPut, "/api/hosts/missing.example.org/site", `{"site":"zingst"}`, http.StatusNotFound},
		{http.MethodDelete, "/api/hosts/missing.example.org/site", ``, http.StatusNotFound},
	} {
		if w := do(c.method, c.path, c.body); w.Code != c.want {
			t.Errorf("%s %s %s: %d %s", c.method, c.path, c.body, w.Code, w.Body)
		}
	}
	if w := do(http.MethodDelete, "/api/hosts/lonely.example.org/site", ""); w.Code != http.StatusNoContent {
		t.Fatalf("remove site: %d %s", w.Code, w.Body)
	}
	if hosts = getAs[api.Page[api.HostRow]](t, p.handler, cookie, "/api/hosts?site=-"); hosts.Total != 2 {
		t.Fatalf("hosts without site after the removal: %+v", hosts)
	}
	if n, m := auditCount(t, p, audit.HostSiteChanged), auditCount(t, p, audit.HostSiteCleared); n != 1 || m != 1 {
		t.Fatalf("%d site and %d removal entries", n, m)
	}
	// The site of vm.example.org comes from pve1; a site in sites contradicts and is noted.
	if w := do(http.MethodPut, "/api/hosts/vm.example.org/site", `{"site":"zingst"}`); w.Code != http.StatusNoContent {
		t.Fatalf("site of a host with machine: %d %s", w.Code, w.Body)
	}
	if hosts = getAs[api.Page[api.HostRow]](t, p.handler, cookie, "/api/hosts?site=berlin"); hosts.Total != 2 {
		t.Fatalf("the machine's site wins: %+v", hosts)
	}
	if w := do(http.MethodDelete, "/api/hosts/vm.example.org/site", ""); w.Code != http.StatusNoContent {
		t.Fatal(w.Code)
	}

	// A machine in use is not deleted.
	w := do(http.MethodDelete, "/api/machines/pve1", "")
	if w.Code != http.StatusConflict || errCode(w) != api.CodeMachineInUse || !strings.Contains(w.Body.String(), "nas.zingst.example.org, vm.example.org") {
		t.Fatalf("delete in use: %d %s", w.Code, w.Body)
	}
	for _, host := range []string{"vm.example.org", "nas.zingst.example.org"} {
		if w := do(http.MethodDelete, "/api/hosts/"+host+"/machine", ""); w.Code != http.StatusNoContent {
			t.Fatalf("clear %s: %d %s", host, w.Code, w.Body)
		}
	}
	if w := do(http.MethodDelete, "/api/machines/pve1", ""); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if w := do(http.MethodDelete, "/api/machines/pve1", ""); w.Code != http.StatusNotFound || errCode(w) != api.CodeMachineNotFound {
		t.Fatalf("delete again: %d %s", w.Code, w.Body)
	}
	for code, want := range map[string]int{
		audit.MachineChanged: 1, audit.HostMachineChanged: 2, audit.HostMachineCleared: 2, audit.MachineDeleted: 1,
	} {
		if n := auditCount(t, p, code); n != want {
			t.Errorf("%s: %d entries, want %d", code, n, want)
		}
	}
}
