package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/auth"
)

// D-171: the global switches of the lookup by the agents stay as they are when a request leaves
// them out; the switch of a host is true, false or null, one audit entry per change. The server's
// own host is no agent of its own: it asks as the server does.
func TestDNSAgentAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS)
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	put := func(path, body string) *httptest.ResponseRecorder {
		return call(p.handler, http.MethodPut, path, body, "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json")
	}
	page := func() api.DNSCheckPage {
		return getAs[api.DNSCheckPage](t, p.handler, cookie, "/api/settings/dns-check")
	}
	if got := page(); got.Agents || got.AgentFindings || got.Views == nil || len(got.Views) != 0 || got.Remote != 0 || got.OwnAgent != 0 {
		t.Fatalf("default: %+v", got)
	}
	const servers = `"interval_minutes":60,"servers":[{"name":"System","address":"system"}]`
	if w := put("/api/settings/dns-check", `{"enabled":true,`+servers+`,"agents":true,"agent_findings":true}`); w.Code != http.StatusNoContent {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := page(); !got.Agents || !got.AgentFindings {
		t.Fatalf("switched on: %+v", got)
	}
	// A page of an older version knows no switches of the agents: they stay on.
	if w := put("/api/settings/dns-check", `{"enabled":true,"interval_minutes":30,"servers":[{"name":"System","address":"system"}]}`); w.Code != http.StatusNoContent {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := page(); !got.Agents || !got.AgentFindings || got.Minutes != 30 {
		t.Fatalf("left out: %+v", got)
	}
	if w := put("/api/settings/dns-check", `{"enabled":true,`+servers+`,"agent_findings":false}`); w.Code != http.StatusNoContent {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := page(); !got.Agents || got.AgentFindings {
		t.Fatalf("findings off: %+v", got)
	}
	if w := put("/api/settings/dns-check", `{"enabled":true,`+servers+`,"agents":"yes"}`); w.Code != http.StatusBadRequest {
		t.Errorf("not a switch: %d", w.Code)
	}

	detail := func() api.HostIntegrations {
		return getAs[api.HostDetail](t, p.handler, cookie, "/api/hosts/"+ownHost).Integrations
	}
	if got := detail(); got.DNSAgent != nil || !got.GlobalDNSAgent || got.Remote {
		t.Fatalf("host: %+v", got)
	}
	path := "/api/hosts/" + ownHost + "/dns-check/agent"
	for body, want := range map[string]int{
		`{}`:                http.StatusBadRequest, // a missing switch would follow the global one unnoticed
		`{"enabled":"no"}`:  http.StatusBadRequest,
		`{"enabled":1}`:     http.StatusBadRequest,
		`{"other":true}`:    http.StatusBadRequest,
		`[false]`:           http.StatusBadRequest,
		`{"enabled":false}`: http.StatusNoContent,
	} {
		if w := put(path, body); w.Code != want {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if got := detail(); got.DNSAgent == nil || *got.DNSAgent || auditCount(t, p, audit.HostDNSAgentChanged) != 1 {
		t.Fatalf("off for the host: %+v, %d entries", got, auditCount(t, p, audit.HostDNSAgentChanged))
	}
	if w := put(path, `{"enabled":false}`); w.Code != http.StatusNoContent || auditCount(t, p, audit.HostDNSAgentChanged) != 1 {
		t.Errorf("unchanged: %d, %d entries", w.Code, auditCount(t, p, audit.HostDNSAgentChanged))
	}
	if w := put(path, `{"enabled":null}`); w.Code != http.StatusNoContent {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := detail(); got.DNSAgent != nil || auditCount(t, p, audit.HostDNSAgentChanged) != 2 {
		t.Errorf("back to global: %+v", got)
	}
	if w := put("/api/hosts/nobody/dns-check/agent", `{"enabled":true}`); w.Code != http.StatusNotFound {
		t.Errorf("unknown host: %d", w.Code)
	}
	if w := call(p.handler, http.MethodPut, path, `{"enabled":true}`, "Cookie", cookie, "Content-Type", "application/json"); w.Code == http.StatusNoContent {
		t.Error("changed without the CSRF token")
	}
}
