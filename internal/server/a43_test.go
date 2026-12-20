package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/findings"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/routes"
)

// 6.15, D-116, D-123: the routes of a host and their counts in the host list; the files of a
// proxy come from the commit of the settings, through git, without "_" folders.
func TestRoutesAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS)
	id, _ := login(t, p.handler)
	cookie := auth.CookieName + "=" + id

	w := call(p.handler, http.MethodGet, "/api/hosts/"+ownHost+"/routes", "", "Cookie", cookie)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), dockertest.Canary) ||
		!strings.Contains(w.Body.String(), `"proxies":[]`) || !strings.Contains(w.Body.String(), `"routes":[]`) {
		t.Fatalf("routes: %d %s", w.Code, w.Body)
	}
	rp := getAs[api.RoutesPage](t, p.handler, cookie, "/api/hosts/"+ownHost+"/routes?container=rosdock-sample-web-1")
	if rp.Agent != ownHost || rp.Internet != (rosdockyml.Internet{Inbound: rosdockyml.InboundPublic, Outbound: rosdockyml.OutboundDirect}) {
		t.Fatalf("routes of a container: %+v", rp)
	}
	if w := call(p.handler, http.MethodGet, "/api/hosts/missing.example.org/routes", "", "Cookie", cookie); w.Code != http.StatusNotFound {
		t.Fatalf("unknown host: %d", w.Code)
	}
	list := getAs[api.Page[api.HostRow]](t, p.handler, cookie, "/api/hosts")
	if len(list.Items) != 1 || list.Items[0].Counts.OpenRoutes != 0 || list.Items[0].Counts.Sleeping != 0 {
		t.Fatalf("host list: %+v", list)
	}

	const router = "http:\n  routers:\n    %s:\n      rule: Host(`f.x`)\n      service: s\n  services:\n    s:\n      loadBalancer:\n        servers: [{url: 'http://whoami:80'}]\n"
	commitFiles(t, p, map[string]string{
		ownHost + "/traefik/dynamic/routes.yml":   strings.Replace(router, "%s", "from-file", 1),
		ownHost + "/traefik/dynamic/_old/old.yml": strings.Replace(router, "%s", "hidden", 1),
		ownHost + "/traefik/dynamic/.env":         "X=" + dockertest.Canary + "\n",
	})
	proxy := protocol.Container{Name: "traefik", Image: "traefik:v3.6", State: "running",
		Cmd:    []string{"--providers.file.directory=/etc/traefik/dynamic", "--entrypoints.websecure.address=:443"},
		Labels: map[string]string{"com.docker.compose.project.working_dir": "/opt/docker/traefik"},
		Ports:  []protocol.Port{{Port: 443, Proto: "tcp", HostIP: "0.0.0.0", HostPort: 443}},
		Mounts: []protocol.Mount{{Type: "bind", Source: "/opt/docker/traefik/dynamic", Destination: "/etc/traefik/dynamic"}}}
	whoami := protocol.Container{Name: "whoami", Image: "traefik/whoami", State: "exited", Labels: map[string]string{"sablier.enable": "true"}}
	h := p.routeCache.Get(ownHost, &protocol.StateObjects{Containers: []protocol.Container{proxy, whoami}}, p.agents.Config())
	if len(h.Routes) != 1 || h.Routes[0].Name != "from-file" || h.Routes[0].File != ownHost+"/traefik/dynamic/routes.yml" ||
		h.Routes[0].Target.Container != "whoami" || !h.Routes[0].Sleeping || h.Counts.Open != 1 {
		t.Fatalf("routes from the repository: %+v", h)
	}
}

// 6.15 with the real answers of Docker: the Traefik of the recording lxc-proxy, its entry
// points and its three routes from labels, the open one counted in the host list, and the
// cloud in the graph. The basic auth label holds the canary, which no answer shows.
func TestRoutesFromRecording(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.Proxy)
	id, _ := login(t, p.handler)
	cookie := auth.CookieName + "=" + id

	for _, path := range []string{"/api/hosts/" + ownHost + "/routes", "/api/hosts/" + ownHost + "/graph"} {
		w := call(p.handler, http.MethodGet, path, "", "Cookie", cookie)
		if w.Code != http.StatusOK || strings.Contains(w.Body.String(), dockertest.Canary) {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		if strings.HasSuffix(path, "/graph") && !strings.Contains(w.Body.String(), `"cloud":true`) {
			t.Fatalf("graph without the cloud: %s", w.Body)
		}
	}
	rp := getAs[api.RoutesPage](t, p.handler, cookie, "/api/hosts/"+ownHost+"/routes")
	if len(rp.Proxies) != 1 || rp.Proxies[0].Container != "rosdock-sample-proxy-1" || rp.Proxies[0].Kind != routes.KindTraefik ||
		rp.Proxies[0].Exposure != rosdockyml.ExposureInternet || len(rp.Proxies[0].Listeners) != 2 {
		t.Fatalf("proxies: %+v", rp.Proxies)
	}
	want := map[string]string{"web.example.org": routes.StateProtected, "traefik.example.org": routes.StateProtected, "status.example.org": routes.StateOpen}
	got := map[string]string{}
	for _, r := range rp.Routes {
		for _, h := range r.Hosts {
			got[h] = r.State
		}
		if r.State == routes.StateProtected && (len(r.Protection) != 1 || r.Protection[0].Kind != routes.ProtBasic) {
			t.Errorf("%v: %+v", r.Hosts, r.Protection)
		}
	}
	if !reflect.DeepEqual(got, want) || rp.Counts != (routes.Counts{Open: 1, Protected: 2}) {
		t.Fatalf("routes: %v, counts %+v", got, rp.Counts)
	}
	list := getAs[api.Page[api.HostRow]](t, p.handler, cookie, "/api/hosts")
	if len(list.Items) != 1 || list.Items[0].Counts.OpenRoutes != 1 {
		t.Fatalf("host list: %+v", list)
	}
}

// D-117: the route settings of the global file, of a site and of a host written by the UI;
// each change one commit and one audit entry, and the routes page shows the levels.
func TestRouteSettingsAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS)
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	h := []string{"Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json"}
	put := func(path, body string) *httptest.ResponseRecorder {
		return call(p.handler, http.MethodPut, path, body, h...)
	}
	commitFiles(t, p, map[string]string{rosdockyml.GlobalPath: "sites:\n  home:\n    agents: [" + ownHost + "]\n"})

	global := `{"internet":{"outbound":"proxy"},"vpn_cidrs":["10.8.0.0/24"],"auth_providers":{"my-sso":{"kind":"login","match":{"traefik_middlewares":["sso@file"]}}}}`
	if w := put("/api/settings/routes", global); w.Code != http.StatusNoContent {
		t.Fatalf("global: %d %s", w.Code, w.Body)
	}
	if w := put("/api/settings/routes", global); w.Code != http.StatusNoContent {
		t.Fatalf("global again: %d %s", w.Code, w.Body)
	}
	if w := put("/api/sites/home/route-settings", `{"internet":{"inbound":"forwarded"}}`); w.Code != http.StatusNoContent {
		t.Fatalf("site: %d %s", w.Code, w.Body)
	}
	if w := put("/api/hosts/"+ownHost+"/route-settings", `{"vpn_cidrs":["100.100.0.0/16"],"proxies":{"traefik":{"kind":"traefik","entrypoints":{"wg":"vpn"}}}}`); w.Code != http.StatusNoContent {
		t.Fatalf("host: %d %s", w.Code, w.Body)
	}
	for _, bad := range []struct{ path, body string }{
		{"/api/settings/routes", `{"proxies":{"traefik":{"kind":"traefik"}}}`},
		{"/api/settings/routes", `{"internet":{"inbound":"maybe"}}`},
		{"/api/settings/routes", `{"vpn_cidrs":["wireguard"]}`},
		{"/api/sites/home/route-settings", `{"auth_providers":{"a":{"kind":"login","match":{"images":["a/b"]}}}}`},
		{"/api/hosts/" + ownHost + "/route-settings", `{"proxies":{"traefik":{"kind":"haproxy"}}}`},
	} {
		if w := put(bad.path, bad.body); w.Code != http.StatusBadRequest || errCode(w) != api.CodeSettingsInvalid {
			t.Errorf("%s %s: %d %s", bad.path, bad.body, w.Code, w.Body)
		}
	}
	if w := put("/api/sites/rostock/route-settings", `{}`); w.Code != http.StatusNotFound || errCode(w) != api.CodeSiteNotFound {
		t.Fatalf("unknown site: %d %s", w.Code, w.Body)
	}
	if w := put("/api/hosts/missing.example.org/route-settings", `{}`); w.Code != http.StatusNotFound || errCode(w) != api.CodeHostNotFound {
		t.Fatalf("unknown host: %d %s", w.Code, w.Body)
	}
	if w := call(p.handler, http.MethodPut, "/api/settings/routes", global, "Cookie", cookie, "Content-Type", "application/json"); w.Code == http.StatusNoContent {
		t.Fatal("written without the CSRF token")
	}
	if n := auditCount(t, p, audit.RoutesChanged); n != 3 {
		t.Fatalf("%d audit entries, want 3 (an unchanged PUT records nothing)", n)
	}

	rs := getAs[api.RouteSettingsPage](t, p.handler, cookie, "/api/settings/routes")
	if rs.Global.Internet.Outbound != rosdockyml.OutboundProxy || len(rs.Global.AuthProviders) != 1 || rs.Problem != nil || rs.Agent != nil {
		t.Fatalf("global settings: %+v", rs)
	}
	rp := getAs[api.RoutesPage](t, p.handler, cookie, "/api/hosts/"+ownHost+"/routes")
	want := rosdockyml.Internet{Inbound: rosdockyml.InboundForwarded, Outbound: rosdockyml.OutboundProxy, InboundSet: true}
	if rp.Internet != want || rp.Levels.Site != "home" || rp.Levels.SiteLevel == nil || rp.Levels.SiteLevel.Internet.Inbound != rosdockyml.InboundForwarded ||
		rp.Levels.Agent == nil || rp.Levels.Agent.Proxies["traefik"].Entrypoints["wg"] != rosdockyml.ExposureVPN {
		t.Fatalf("routes page: %+v %+v", rp.Internet, rp.Levels)
	}
	site := getAs[api.SitePage](t, p.handler, cookie, "/api/sites/home")
	if site.Routes == nil || site.Routes.SiteLevel == nil || site.Routes.SiteLevel.Internet.Inbound != rosdockyml.InboundForwarded {
		t.Fatalf("site page: %+v", site.Routes)
	}

	// Empty values remove the keys again; the site stays.
	for _, path := range []string{"/api/settings/routes", "/api/sites/home/route-settings", "/api/hosts/" + ownHost + "/route-settings"} {
		if w := put(path, `{}`); w.Code != http.StatusNoContent {
			t.Fatalf("%s empty: %d %s", path, w.Code, w.Body)
		}
	}
	rp = getAs[api.RoutesPage](t, p.handler, cookie, "/api/hosts/"+ownHost+"/routes")
	if rp.Internet.InboundSet || rp.Levels.Site != "home" || len(rp.Levels.Agent.Proxies) != 0 {
		t.Fatalf("after removing: %+v %+v", rp.Internet, rp.Levels)
	}
}

// flushFindings computes the findings now, as the service does after a change.
func flushFindings(p *parts) {
	p.findings.Changed("")
	p.findings.Flush(context.Background())
}

// D-118 to D-122: the findings of the recording lxc-proxy, the open route among them; hiding
// it writes ignore.containers into the file of the host, one commit and one audit entry, and
// showing it again removes the entry.
func TestFindingsAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.Proxy)
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	h := []string{"Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json"}
	flushFindings(p)

	// The basic auth label of the recording holds the canary; no finding names it.
	for _, path := range []string{"/api/findings", "/api/hosts/" + ownHost + "/findings"} {
		if w := call(p.handler, http.MethodGet, path, "", "Cookie", cookie); w.Code != http.StatusOK || strings.Contains(w.Body.String(), dockertest.Canary) {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	page := getAs[api.FindingsPage](t, p.handler, cookie, "/api/findings")
	var open *api.FindingRow
	for i, f := range page.Findings {
		if f.Code == findings.CodeRouteOpen && f.Object == "status.example.org" {
			open = &page.Findings[i]
		}
		if strings.Contains(fmt.Sprint(f.Params), dockertest.Canary) {
			t.Errorf("canary in %+v", f)
		}
	}
	if open == nil || open.Level != findings.Warning || open.Agent != ownHost || open.FirstSeen.IsZero() || len(page.Hidden) != 0 {
		t.Fatalf("findings: %+v", page)
	}
	if hp := getAs[api.FindingsPage](t, p.handler, cookie, "/api/hosts/"+ownHost+"/findings"); len(hp.Findings) != len(page.Findings) {
		t.Errorf("host page: %d of %d", len(hp.Findings), len(page.Findings))
	}
	if f := getAs[api.FindingsPage](t, p.handler, cookie, "/api/findings?level=error&code=route.open"); len(f.Findings) != 0 || len(f.Codes) == 0 {
		t.Errorf("filter: %+v", f)
	}
	// The numbers of the host count the shown findings (D-122); the IP plan names the proxies (D-124).
	if d := getAs[api.HostDetail](t, p.handler, cookie, "/api/hosts/"+ownHost); d.Counts.Warnings != page.Counts.Warnings || d.Counts.Errors != page.Counts.Errors {
		t.Errorf("host counts %+v, findings %+v", d.Counts, page.Counts)
	}
	if ip := getAs[api.IPPlanPage](t, p.handler, cookie, "/api/hosts/"+ownHost+"/ip-plan"); len(ip.Proxies) == 0 {
		t.Errorf("ip plan without proxies: %+v", ip.Proxies)
	}

	body := `{"code":"route.open","kind":"route","object":"status.example.org","reason":"Statusseite für alle"}`
	post := func(path, body string) *httptest.ResponseRecorder {
		return call(p.handler, http.MethodPost, "/api/hosts/"+ownHost+"/findings/"+path, body, h...)
	}
	if w := post("hide", `{"code":"route.open","kind":"route","object":"status.example.org","reason":" "}`); w.Code != http.StatusBadRequest {
		t.Fatalf("without a reason: %d %s", w.Code, w.Body)
	}
	if w := post("hide", `{"code":"route.open","kind":"route","object":"nothing.example.org","reason":"x"}`); w.Code != http.StatusNotFound {
		t.Fatalf("unknown finding: %d %s", w.Code, w.Body)
	}
	if w := post("hide", body); w.Code != http.StatusNoContent {
		t.Fatalf("hide: %d %s", w.Code, w.Body)
	}
	if auditCount(t, p, audit.FindingHidden) != 1 {
		t.Error("no audit entry")
	}
	file, err := p.repo.Head().ReadFile(context.Background(), rosdockyml.AgentPath(ownHost))
	if err != nil || !strings.Contains(string(file), "rosdock-sample-web-1:") || !strings.Contains(string(file), "Statusseite für alle") {
		t.Fatalf("file: %s %v", file, err)
	}
	flushFindings(p)
	page = getAs[api.FindingsPage](t, p.handler, cookie, "/api/findings")
	if len(page.Hidden) != 1 || page.Hidden[0].Hidden.By != findings.HiddenByAgent || page.Counts.Hidden != 1 {
		t.Fatalf("hidden: %+v", page.Hidden)
	}
	if w := post("hide", body); w.Code != http.StatusConflict {
		t.Fatalf("hide twice: %d %s", w.Code, w.Body)
	}
	if w := post("show", body); w.Code != http.StatusNoContent {
		t.Fatalf("show: %d %s", w.Code, w.Body)
	}
	flushFindings(p)
	if page = getAs[api.FindingsPage](t, p.handler, cookie, "/api/findings"); len(page.Hidden) != 0 || auditCount(t, p, audit.FindingShown) != 1 {
		t.Fatalf("shown again: %+v", page.Hidden)
	}
	if w := post("show", body); w.Code != http.StatusConflict {
		t.Fatalf("show twice: %d %s", w.Code, w.Body)
	}
	if w := call(p.handler, http.MethodPost, "/api/hosts/missing.example.org/findings/hide", body, h...); w.Code != http.StatusNotFound {
		t.Fatalf("unknown host: %d", w.Code)
	}

	// D-159: the volume of the recording without a container is a finding; the filter takes a
	// group and several codes; hiding it writes ignore.volumes.
	group := getAs[api.FindingsPage](t, p.handler, cookie, "/api/findings?code=volume.*")
	if len(group.Findings) != 1 || group.Findings[0].Code != findings.CodeVolumeOrphaned || group.Findings[0].Object != "rosdock-sample-orphan" ||
		group.Findings[0].Kind != findings.KindVolume {
		t.Fatalf("volume.*: %+v", group.Findings)
	}
	if two := getAs[api.FindingsPage](t, p.handler, cookie, "/api/findings?code=volume.orphaned,%20route.open,,x.*,*"); len(two.Findings) != 2 {
		t.Errorf("two codes: %+v", two.Findings)
	}
	vol := `{"code":"volume.orphaned","kind":"volume","object":"rosdock-sample-orphan","reason":"Für das Backup"}`
	if w := post("hide", vol); w.Code != http.StatusNoContent {
		t.Fatalf("hide a volume: %d %s", w.Code, w.Body)
	}
	file, err = p.repo.Head().ReadFile(context.Background(), rosdockyml.AgentPath(ownHost))
	if err != nil || !strings.Contains(string(file), "volumes:\n    rosdock-sample-orphan:") {
		t.Fatalf("file: %s %v", file, err)
	}
	flushFindings(p)
	if page = getAs[api.FindingsPage](t, p.handler, cookie, "/api/findings?code=volume.*"); len(page.Hidden) != 1 || page.Hidden[0].Hidden.Reason != "Für das Backup" {
		t.Fatalf("volume hidden: %+v", page)
	}
	if w := post("show", vol); w.Code != http.StatusNoContent {
		t.Fatalf("show a volume: %d %s", w.Code, w.Body)
	}
}

// D-147: the switches of the integrations in the global file, one commit and one audit entry per
// change; off, the labels mean nothing. An unchanged or an incomplete request changes nothing.
func TestIntegrationsAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS)
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	put := func(body string) *httptest.ResponseRecorder {
		return call(p.handler, http.MethodPut, "/api/settings/integrations", body, "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json")
	}
	get := func() api.IntegrationsPage {
		return getAs[api.IntegrationsPage](t, p.handler, cookie, "/api/settings/integrations")
	}
	if got := get(); got.Integrations != rosdockyml.DefaultIntegrations || got.Hosts != (api.IntegrationHosts{}) || got.Problem != nil {
		t.Fatalf("default: %+v", got)
	}
	for body, want := range map[string]int{
		`{"sablier":true}`: http.StatusBadRequest,
		`{"sablier":true,"dnsweaver":true,"other":true}`: http.StatusBadRequest,
		`{"sablier":"no","dnsweaver":true}`:              http.StatusBadRequest,
		`{"dnsweaver":null,"sablier":true}`:              http.StatusBadRequest,
	} {
		if w := put(body); w.Code != want {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if n := auditCount(t, p, audit.IntegrationsChanged); n != 0 {
		t.Fatalf("%d entries without a change", n)
	}
	for range 2 { // the second changes nothing
		if w := put(`{"sablier":false,"dnsweaver":true}`); w.Code != http.StatusNoContent {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	if got := get(); got.Sablier || !got.DNSWeaver || auditCount(t, p, audit.IntegrationsChanged) != 1 {
		t.Fatalf("after the change: %+v", got)
	}
	sleepy := protocol.Container{Name: "sleepy", Image: "x", State: "exited", Labels: map[string]string{"sablier.enable": "true"}}
	if h := p.routeCache.Get("other", &protocol.StateObjects{Containers: []protocol.Container{sleepy}}, p.agents.Config()); h.Sablier != nil {
		t.Errorf("switched off: %v", h.Sablier)
	}
	if w := call(p.handler, http.MethodPut, "/api/settings/integrations", `{"sablier":true,"dnsweaver":true}`, "Cookie", cookie, "Content-Type", "application/json"); w.Code == http.StatusNoContent {
		t.Error("changed without the CSRF token")
	}
}

// D-158: the switches of one host in its own file, one commit and one audit entry per change;
// null follows the global switch, and all null takes the key away again.
func TestHostIntegrationsAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS)
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	put := func(host, body string) *httptest.ResponseRecorder {
		return call(p.handler, http.MethodPut, "/api/hosts/"+host+"/integrations", body, "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json")
	}
	detail := func() api.HostIntegrations {
		return getAs[api.HostDetail](t, p.handler, cookie, "/api/hosts/"+ownHost).Integrations
	}
	if got := detail(); got.Own != (rosdockyml.IntegrationOverrides{}) || got.Global != rosdockyml.DefaultIntegrations {
		t.Fatalf("default: %+v", got)
	}
	for body, want := range map[string]int{
		`{"sablier":"no","dnsweaver":null}`: http.StatusBadRequest,
		`{"other":true}`:                    http.StatusBadRequest,
		`[true]`:                            http.StatusBadRequest,
		// A missing switch would fall back to the global one unnoticed.
		`{"sablier":false}`: http.StatusBadRequest,
		`{}`:                http.StatusBadRequest,
		`null`:              http.StatusBadRequest,
	} {
		if w := put(ownHost, body); w.Code != want {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if w := put(ownHost, `{"sablier":null,"dnsweaver":null}`); w.Code != http.StatusNoContent || auditCount(t, p, audit.HostIntegrationsChanged) != 0 {
		t.Errorf("as global already: %d, %d entries", w.Code, auditCount(t, p, audit.HostIntegrationsChanged))
	}
	if w := put("nobody", `{"sablier":false,"dnsweaver":null}`); w.Code != http.StatusNotFound {
		t.Errorf("unknown host: %d", w.Code)
	}
	for range 2 { // the second changes nothing
		if w := put(ownHost, `{"sablier":false,"dnsweaver":null}`); w.Code != http.StatusNoContent {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	got := detail()
	if got.Own.Sablier == nil || *got.Own.Sablier || got.Own.DNSWeaver != nil || auditCount(t, p, audit.HostIntegrationsChanged) != 1 {
		t.Fatalf("after the change: %+v", got)
	}
	if page := getAs[api.IntegrationsPage](t, p.handler, cookie, "/api/settings/integrations"); page.Own != (api.IntegrationHosts{Sablier: 1}) || !page.Sablier {
		t.Errorf("the global page counts the host and keeps its switch: %+v", page)
	}
	sleepy := protocol.Container{Name: "sleepy", Image: "x", State: "exited", Labels: map[string]string{"sablier.enable": "true"}}
	objects := &protocol.StateObjects{Containers: []protocol.Container{sleepy}}
	if h := p.routeCache.Get(ownHost, objects, p.agents.Config()); h.Sablier != nil {
		t.Errorf("switched off for the host: %v", h.Sablier)
	}
	if h := p.routeCache.Get("other", objects, p.agents.Config()); h.Sablier == nil {
		t.Error("another host keeps the global switch")
	}
	if w := put(ownHost, `{"sablier":null,"dnsweaver":null}`); w.Code != http.StatusNoContent {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := detail(); got.Own != (rosdockyml.IntegrationOverrides{}) || auditCount(t, p, audit.HostIntegrationsChanged) != 2 {
		t.Errorf("back to global: %+v", got)
	}
	if w := call(p.handler, http.MethodPut, "/api/hosts/"+ownHost+"/integrations", `{"sablier":false,"dnsweaver":null}`, "Cookie", cookie, "Content-Type", "application/json"); w.Code == http.StatusNoContent {
		t.Error("changed without the CSRF token")
	}
}
