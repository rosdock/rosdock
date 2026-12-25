package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// B2.2, D-187: the key watch of the global file written by the UI; each change one commit and
// one audit entry, the page reads it back, and the next deploy sends it to the host.
func TestWatchSettingsAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS)
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	h := []string{"Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json"}
	put := func(body string) *httptest.ResponseRecorder {
		return call(p.handler, http.MethodPut, "/api/settings/watch", body, h...)
	}

	page := getAs[api.WatchSettingsPage](t, p.handler, cookie, "/api/settings/watch")
	if page.Watch.Seconds != nil || page.Watch.Warn == nil || page.DefaultSeconds != protocol.DefaultWatchSeconds ||
		page.MaxSeconds != protocol.MaxWatchSeconds || page.MaxPatterns != protocol.MaxWatchPatterns || page.MaxPattern != protocol.MaxWatchPattern {
		t.Fatalf("before: %+v", page)
	}
	body := `{"seconds":300,"warn":["slow query"],"error":["\"status\":\\s*5\\d\\d"]}`
	for range 2 { // the second changes nothing
		if w := put(body); w.Code != http.StatusNoContent {
			t.Fatalf("put: %d %s", w.Code, w.Body)
		}
	}
	page = getAs[api.WatchSettingsPage](t, p.handler, cookie, "/api/settings/watch")
	if page.Watch.Seconds == nil || *page.Watch.Seconds != 300 || len(page.Watch.Warn) != 1 || len(page.Watch.Error) != 1 || page.Watch.Error[0] != `"status":\s*5\d\d` || page.Problem != nil {
		t.Fatalf("after: %+v", page)
	}
	if w := p.agents.Config().Watch(); w == nil || w.Seconds != 300 || w.Warn[0] != "slow query" {
		t.Fatalf("for the host: %+v", w)
	}
	for _, bad := range []string{
		`{"seconds":1801}`,
		`{"seconds":-1}`,
		`{"warn":["(unclosed"]}`,
		`{"error":["(abcdefgh){100}"]}`,
		`{"warn":["` + strings.Repeat("a", protocol.MaxWatchPattern+1) + `"]}`,
	} {
		if w := put(bad); w.Code != http.StatusBadRequest || errCode(w) != api.CodeSettingsInvalid {
			t.Errorf("%s: %d %s", bad, w.Code, w.Body)
		}
	}
	if w := call(p.handler, http.MethodPut, "/api/settings/watch", body, "Cookie", cookie, "Content-Type", "application/json"); w.Code == http.StatusNoContent {
		t.Fatal("written without the CSRF token")
	}
	// Off, then back to nothing set: the key leaves the file.
	if w := put(`{"seconds":0,"warn":[],"error":[]}`); w.Code != http.StatusNoContent || p.agents.Config().Watch() != nil {
		t.Fatalf("off: %d %s", w.Code, w.Body)
	}
	if w := put(`{"seconds":null,"warn":[],"error":[]}`); w.Code != http.StatusNoContent {
		t.Fatalf("usual: %d %s", w.Code, w.Body)
	}
	file, err := p.repo.Head().ReadFile(context.Background(), rosdockyml.GlobalPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(file), "watch") {
		t.Fatalf("key left in\n%s", file)
	}
	if n := auditCount(t, p, audit.WatchChanged); n != 3 {
		t.Fatalf("%d audit entries, want 3 (an unchanged PUT records nothing)", n)
	}
}
