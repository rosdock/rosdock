package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// D-174, step 6b: the thresholds of the global file, of a site and of a host written by the
// UI; each change one commit and one audit entry, the pages show the levels, and the thresholds
// of the host take effect without a delivery.
func TestThresholdSettingsAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS)
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	h := []string{"Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json"}
	put := func(path, body string) *httptest.ResponseRecorder {
		return call(p.handler, http.MethodPut, path, body, h...)
	}
	commitFiles(t, p, map[string]string{rosdockyml.GlobalPath: "sites:\n  home:\n    agents: [" + ownHost + "]\n"})

	global := `{"threshold_minutes":10,"thresholds":{"host_cpu_percent":{"warning":"85","error":"95"},"docker_disk_bytes":{"warning":"200GB","error":""}}}`
	for range 2 { // the second changes nothing
		if w := put("/api/settings/thresholds", global); w.Code != http.StatusNoContent {
			t.Fatalf("global: %d %s", w.Code, w.Body)
		}
	}
	if w := put("/api/sites/home/thresholds", `{"thresholds":{"docker_disk_bytes":{"warning":"","error":""}}}`); w.Code != http.StatusNoContent {
		t.Fatalf("site: %d %s", w.Code, w.Body)
	}
	if w := put("/api/hosts/"+ownHost+"/thresholds", `{"threshold_minutes":1,"thresholds":{"host_cpu_percent":{"warning":"50","error":""}}}`); w.Code != http.StatusNoContent {
		t.Fatalf("host: %d %s", w.Code, w.Body)
	}
	for _, bad := range []struct{ path, body string }{
		{"/api/settings/thresholds", `{"threshold_minutes":0,"thresholds":{"host_cpu_percent":{"warning":"100"}}}`},
		{"/api/settings/thresholds", `{"threshold_minutes":2000}`},
		{"/api/settings/thresholds", `{"thresholds":{"docker_disk_bytes":{"warning":"200"}}}`},
		{"/api/sites/home/thresholds", `{"thresholds":{"disk_free_percent":{"warning":"10"}}}`},
		{"/api/hosts/" + ownHost + "/thresholds", `{"thresholds":{"host_cpu_percent":{"warning":"90","error":"80"}}}`},
	} {
		if w := put(bad.path, bad.body); w.Code != http.StatusBadRequest || errCode(w) != api.CodeSettingsInvalid {
			t.Errorf("%s %s: %d %s", bad.path, bad.body, w.Code, w.Body)
		}
	}
	if w := put("/api/sites/rostock/thresholds", `{}`); w.Code != http.StatusNotFound || errCode(w) != api.CodeSiteNotFound {
		t.Fatalf("unknown site: %d %s", w.Code, w.Body)
	}
	if w := put("/api/hosts/missing.example.org/thresholds", `{}`); w.Code != http.StatusNotFound || errCode(w) != api.CodeHostNotFound {
		t.Fatalf("unknown host: %d %s", w.Code, w.Body)
	}
	if w := call(p.handler, http.MethodGet, "/api/hosts/missing.example.org/thresholds", "", "Cookie", cookie); w.Code != http.StatusNotFound {
		t.Fatalf("unknown host read: %d", w.Code)
	}
	if w := call(p.handler, http.MethodPut, "/api/settings/thresholds", global, "Cookie", cookie, "Content-Type", "application/json"); w.Code == http.StatusNoContent {
		t.Fatal("written without the CSRF token")
	}
	if n := auditCount(t, p, audit.ThresholdsChanged); n != 3 {
		t.Fatalf("%d audit entries, want 3 (an unchanged PUT records nothing)", n)
	}

	gs := getAs[api.ThresholdSettingsPage](t, p.handler, cookie, "/api/settings/thresholds")
	if gs.Global.ThresholdMinutes != 10 || gs.Global.Thresholds[rosdockyml.ThresholdHostCPU].Error != "95" || gs.Problem != nil || gs.Agent != nil {
		t.Fatalf("global settings: %+v", gs)
	}
	hs := getAs[api.ThresholdSettingsPage](t, p.handler, cookie, "/api/hosts/"+ownHost+"/thresholds")
	if hs.Site != "home" || hs.SiteLevel == nil || hs.SiteLevel.Thresholds[rosdockyml.ThresholdDockerDisk] != (rosdockyml.LimitSettings{}) ||
		hs.Agent == nil || hs.Agent.ThresholdMinutes != 1 || hs.Agent.Thresholds[rosdockyml.ThresholdHostCPU].Warning != "50" {
		t.Fatalf("host settings: %+v %+v %+v", hs, hs.SiteLevel, hs.Agent)
	}
	site := getAs[api.SitePage](t, p.handler, cookie, "/api/sites/home")
	if site.Thresholds == nil || site.Thresholds.SiteLevel == nil || len(site.Thresholds.SiteLevel.Thresholds) != 1 {
		t.Fatalf("site page: %+v", site.Thresholds)
	}
	if got := p.agents.Config().Thresholds(ownHost); got.Minutes != 1 || len(got.Limits) != 1 {
		t.Fatalf("in effect: %+v", got)
	}

	// The threshold of the host takes effect at once: a value of 75 % makes a warning.
	if _, err := p.metrics.Add(context.Background(), ownHost, []protocol.MetricsRecord{{Host: &protocol.HostSample{
		Time: time.Now().Add(3 * time.Minute).Unix(), CPUs: 4, MemoryBytes: 1000, ContainersCPUMilli: 3000, ContainersMemoryBytes: 100}}}); err != nil {
		t.Fatal(err)
	}
	p.thresholds.Flush(context.Background())
	if got := p.thresholds.Of(ownHost); len(got) != 1 || got[0].Limit != "50" {
		t.Fatalf("over: %+v", got)
	}

	// Empty levels remove the key again; the site stays.
	for _, path := range []string{"/api/settings/thresholds", "/api/sites/home/thresholds", "/api/hosts/" + ownHost + "/thresholds"} {
		if w := put(path, `{}`); w.Code != http.StatusNoContent {
			t.Fatalf("%s empty: %d %s", path, w.Code, w.Body)
		}
	}
	hs = getAs[api.ThresholdSettingsPage](t, p.handler, cookie, "/api/hosts/"+ownHost+"/thresholds")
	if hs.Site != "home" || hs.SiteLevel == nil || hs.Agent == nil || len(hs.Global.Thresholds) != 0 || len(hs.SiteLevel.Thresholds) != 0 || len(hs.Agent.Thresholds) != 0 {
		t.Fatalf("after removing: %+v", hs)
	}
}
