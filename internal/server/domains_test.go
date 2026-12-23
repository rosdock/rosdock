package server

import (
	"net/http"
	"slices"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/routes"
)

// D-186: the page of the domains lists the host names of the routes of every host, also with the
// DNS check off, with their source and container; it filters by text, host and site and refuses
// unknown parameters.
func TestDomainsAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.Proxy)
	id, _ := login(t, p.handler)
	cookie := auth.CookieName + "=" + id

	page := getAs[api.DomainsPage](t, p.handler, cookie, "/api/domains")
	var names []string
	for _, d := range page.Items {
		names = append(names, d.Name)
		if d.Host != ownHost || d.Source != routes.KindTraefik || d.Container == "" || d.Checked || len(d.Results) != 0 || d.Problem {
			t.Errorf("row: %+v", d)
		}
	}
	if want := []string{"status.example.org", "traefik.example.org", "web.example.org"}; !slices.Equal(names, want) || page.Total != 3 ||
		page.Enabled || !slices.Equal(page.Hosts, []string{ownHost}) {
		t.Fatalf("domains: %v %+v", names, page)
	}
	if got := getAs[api.DomainsPage](t, p.handler, cookie, "/api/domains?q=STATUS"); got.Total != 1 || got.Items[0].Name != "status.example.org" {
		t.Errorf("text: %+v", got.Items)
	}
	if got := getAs[api.DomainsPage](t, p.handler, cookie, "/api/domains?host=other.example.org"); got.Total != 0 || len(got.Hosts) != 1 {
		t.Errorf("another host: %+v", got)
	}
	if got := getAs[api.DomainsPage](t, p.handler, cookie, "/api/domains?site=nowhere"); got.Total != 0 {
		t.Errorf("another site: %+v", got)
	}
	if got := getAs[api.DomainsPage](t, p.handler, cookie, "/api/domains?problem=true"); got.Total != 0 {
		t.Errorf("problems: %+v", got)
	}
	if got := getAs[api.DomainsPage](t, p.handler, cookie, "/api/domains?sort=-name&limit=1"); got.Total != 3 || len(got.Items) != 1 || got.Items[0].Name != "web.example.org" {
		t.Errorf("sorted: %+v", got.Items)
	}
	for _, q := range []string{"?problem=maybe", "?sort=size", "?state=x"} {
		if w := call(p.handler, http.MethodGet, "/api/domains"+q, "", "Cookie", cookie); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", q, w.Code)
		}
	}
}

// D-186: the agents that look a name up too stand at the name in the list, those of a name no
// host names any more as unused; a request names only agents that can take jobs, and an empty
// list removes the name, with one commit and one audit entry.
func TestDomainsAlsoFromAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.Proxy)
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	put := func(body string) int {
		return call(p.handler, http.MethodPut, "/api/domains/also-from", body, "Cookie", cookie, "Origin", testUIURL,
			"X-CSRF-Token", csrf, "Content-Type", "application/json").Code
	}
	commitFiles(t, p, map[string]string{rosdockyml.GlobalPath: "dns_check:\n  also_from:\n" +
		"    - name: gone.example.org\n      agents: [nas.example.org]\n" +
		"    - name: web.example.org\n      agents: [nas.example.org, pve.example.org]\n"})
	page := getAs[api.DomainsPage](t, p.handler, cookie, "/api/domains")
	for _, d := range page.Items {
		want := []string{}
		if d.Name == "web.example.org" {
			want = []string{"nas.example.org", "pve.example.org"}
		}
		if !slices.Equal(d.AlsoFrom, want) {
			t.Errorf("%s: %v", d.Name, d.AlsoFrom)
		}
	}
	if len(page.Unused) != 1 || page.Unused[0].Name != "gone.example.org" || len(page.Lookers) != 0 {
		t.Fatalf("unused: %+v, lookers: %+v", page.Unused, page.Lookers)
	}
	if got := getAs[api.DomainsPage](t, p.handler, cookie, "/api/domains?host="+ownHost); len(got.Unused) != 0 {
		t.Errorf("the list of one host names no unused: %+v", got.Unused)
	}
	for body, want := range map[string]int{
		`{"name":"web.example.org","agents":["pi.example.org"]}`:  http.StatusNotFound, // no agent that takes jobs
		`{"name":"web.example.org","agents":["` + ownHost + `"]}`: http.StatusNotFound, // asks as the server does
		`{"name":"*.example.org","agents":[]}`:                    http.StatusBadRequest,
		`{"name":"web.example.org"}`:                              http.StatusBadRequest, // a missing list would remove it unnoticed
		`{"name":"web.example.org","agents":"nas"}`:               http.StatusBadRequest,
	} {
		if got := put(body); got != want {
			t.Errorf("%s: %d, want %d", body, got, want)
		}
	}
	if n := auditCount(t, p, audit.DNSAlsoFromChanged); n != 0 {
		t.Errorf("%d entries before", n)
	}
	// An agent the name has already may stay, though it takes no jobs: the list stays savable.
	if got := put(`{"name":"web.example.org","agents":["nas.example.org"]}`); got != http.StatusNoContent || auditCount(t, p, audit.DNSAlsoFromChanged) != 1 {
		t.Fatalf("keep one: %d, %d entries", got, auditCount(t, p, audit.DNSAlsoFromChanged))
	}
	if got := put(`{"name":"Gone.example.org.","agents":[]}`); got != http.StatusNoContent {
		t.Fatalf("remove: %d", got)
	}
	page = getAs[api.DomainsPage](t, p.handler, cookie, "/api/domains")
	if len(page.Unused) != 0 || auditCount(t, p, audit.DNSAlsoFromChanged) != 2 {
		t.Fatalf("removed: %+v, %d entries", page.Unused, auditCount(t, p, audit.DNSAlsoFromChanged))
	}
	if d := p.agents.Config().DNSCheck(); len(d.AlsoFrom) != 1 || d.AlsoFrom[0].Name != "web.example.org" || !slices.Equal(d.AlsoFrom[0].Agents, []string{"nas.example.org"}) {
		t.Errorf("file: %+v", d.AlsoFrom)
	}
}
