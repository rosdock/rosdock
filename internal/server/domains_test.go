package server

import (
	"net/http"
	"slices"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/auth"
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
