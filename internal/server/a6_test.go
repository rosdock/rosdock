package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/findings"
	"github.com/rosdock/rosdock/internal/server/tasks"
)

// Stage A6: the tasks over the API (6.26, D-160).
func TestTasksAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.Proxy)
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	h := []string{"Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json"}
	flushFindings(p)

	var f *api.FindingRow
	page := getAs[api.FindingsPage](t, p.handler, cookie, "/api/findings")
	for i := range page.Findings {
		if page.Findings[i].Kind == findings.KindContainer {
			f = &page.Findings[i]
			break
		}
	}
	if f == nil {
		t.Fatal("no finding of a container")
	}

	// A task from a finding, linked to it and to its container, and to a container that is gone.
	in := map[string]any{"title": "Socket prüfen", "priority": "high", "tags": []string{"Wartung"}, "due": "2027-01-05", "repeat": "weekly",
		"body": "- [ ] Label setzen\n- [ ] neu starten", "from": "finding",
		"links": []map[string]any{
			{"finding": map[string]string{"host": f.Agent, "code": f.Code, "kind": f.Kind, "object": f.Object}},
			{"host": f.Agent, "container": f.Object},
			{"host": f.Agent, "container": "gibt-es-nicht"},
		}}
	b, _ := json.Marshal(in)
	w := call(p.handler, http.MethodPost, "/api/tasks", string(b), h...)
	var created map[string]string
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &created) != nil || created["id"] == "" {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	tid := created["id"]
	row := getAs[api.TaskRow](t, p.handler, cookie, "/api/tasks/"+tid)
	if row.Title != "Socket prüfen" || row.Created.By == "" || fmt.Sprint(row.Gone) != "[2]" || !strings.HasPrefix(row.Body, "- [ ] Label") {
		t.Fatalf("task: %+v", row)
	}
	list := getAs[api.TasksPage](t, p.handler, cookie, "/api/tasks")
	if len(list.Tasks) != 1 || list.Tasks[0].Body != "" || list.Today == "" || list.Max != tasks.MaxTasks {
		t.Fatalf("list: %+v", list)
	}

	// The search finds the task by its title and its tags.
	for _, q := range []string{"socket", "wartung"} {
		found := false
		for _, g := range getAs[api.SearchAnswer](t, p.handler, cookie, "/api/search?q="+q).Groups {
			found = found || (g.Kind == api.HitTask && g.Hits[0].Detail == tid)
		}
		if !found {
			t.Errorf("search %s: no task", q)
		}
	}

	// The check box, then a change with the old version: refused.
	if w := call(p.handler, http.MethodPost, "/api/tasks/"+tid+"/check", fmt.Sprintf(`{"version":%q,"line":0,"want":false,"checked":true}`, row.Version), h...); w.Code != http.StatusNoContent {
		t.Fatalf("check: %d %s", w.Code, w.Body)
	}
	if w := call(p.handler, http.MethodPost, "/api/tasks/"+tid+"/done", fmt.Sprintf(`{"version":%q,"done":true}`, row.Version), h...); w.Code != http.StatusConflict ||
		!strings.Contains(w.Body.String(), api.CodeTaskConflict) {
		t.Fatalf("old version: %d %s", w.Code, w.Body)
	}
	row = getAs[api.TaskRow](t, p.handler, cookie, "/api/tasks/"+tid)
	w = call(p.handler, http.MethodPost, "/api/tasks/"+tid+"/done", fmt.Sprintf(`{"version":%q,"done":true}`, row.Version), h...)
	var next map[string]string
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &next) != nil || next["next"] == "" {
		t.Fatalf("done: %d %s", w.Code, w.Body)
	}
	if n := getAs[api.TaskRow](t, p.handler, cookie, "/api/tasks/"+next["next"]); n.Status != tasks.StatusOpen || strings.Contains(n.Body, "[x]") || n.Repeat != "weekly" {
		t.Fatalf("next: %+v", n)
	}

	// Rules, unknown tasks, and deletion.
	if w := call(p.handler, http.MethodPost, "/api/tasks", `{"title":"x","priority":"urgent"}`, h...); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), api.CodeTaskInvalid) {
		t.Fatalf("invalid: %d %s", w.Code, w.Body)
	}
	if w := call(p.handler, http.MethodGet, "/api/tasks/gibt-es-nicht", "", "Cookie", cookie); w.Code != http.StatusNotFound {
		t.Fatalf("unknown: %d", w.Code)
	}
	row = getAs[api.TaskRow](t, p.handler, cookie, "/api/tasks/"+tid)
	if w := call(p.handler, http.MethodPost, "/api/tasks/"+tid+"/delete", fmt.Sprintf(`{"version":%q}`, row.Version), h...); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if list = getAs[api.TasksPage](t, p.handler, cookie, "/api/tasks"); len(list.Tasks) != 1 {
		t.Fatalf("after delete: %+v", list.Tasks)
	}
	// Without the CSRF token nothing is written.
	if w := call(p.handler, http.MethodPost, "/api/tasks", `{"title":"x","priority":"low"}`, "Cookie", cookie, "Origin", testUIURL, "Content-Type", "application/json"); w.Code != http.StatusForbidden {
		t.Fatalf("without csrf: %d", w.Code)
	}
}
