package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/auth"
)

// B2.4 PR 2c, D-189: the networks of a new stack are planned into its Compose files on their own
// route in a session, from the IP plan of the host; nothing is saved. The plan itself is tested
// in package netplan.
func TestPlanStackAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS, "ROSDOCK_DOCKER_STACKS_DIR="+t.TempDir())
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	send := func(method, path string, body any, want int, code string) []byte {
		t.Helper()
		b, _ := json.Marshal(body)
		w := call(p.handler, method, path, string(b), "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json")
		if w.Code != want || code != "" && errCode(w) != code {
			t.Fatalf("%s %s %s: %d %s, want %d %s", method, path, b, w.Code, w.Body, want, code)
		}
		if want == http.StatusOK && w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: Cache-Control %q", path, w.Header().Get("Cache-Control"))
		}
		return w.Body.Bytes()
	}
	plan := `{"stack_cidr":"10.100.0.0/16","purposes":[{"name":"proxy","cidr":"10.20.0.0/16","pattern":"{service}_proxy","hub":"traefik","label":"Proxy","color":"#06658e"}]}`
	send(http.MethodPut, "/api/settings/ip-plan", json.RawMessage(plan), http.StatusOK, "")
	head := p.repo.Head().Commit

	route := "/api/stacks/" + ownHost + "/new/plan"
	compose := "services:\n  app:\n    image: nginx:1.29 # the image\n"
	in := api.PlanInput{Files: []api.PlanFile{{Path: "compose.yaml", Content: compose}, {Path: "notes.md", Content: "services:\n"}},
		Service: "app", Purposes: []string{"proxy"}, StackNet: true}
	var out api.PlanAnswer
	if err := json.Unmarshal(send(http.MethodPost, route, in, http.StatusOK, ""), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Files) != 1 || out.Files[0].Path != "compose.yaml" || !strings.Contains(out.Files[0].Content, "subnet: 10.100.") ||
		!strings.Contains(out.Files[0].Content, "new_proxy:\n    name: new_proxy\n    internal: true") || !strings.Contains(out.Files[0].Content, "# the image") {
		t.Fatalf("files: %+v", out.Files)
	}
	if len(out.Connect) != 1 || out.Connect[0] != "docker network connect new_proxy traefik" || len(out.Changes) != 3 || out.Changes[0].Params["path"] != "compose.yaml" {
		t.Fatalf("answer: %+v", out)
	}
	// The names of the API, as the browser reads them.
	var raw map[string]any
	if err := json.Unmarshal(send(http.MethodPost, route, in, http.StatusOK, ""), &raw); err != nil || raw["files"] == nil || raw["warnings"] == nil || raw["connect"] == nil {
		t.Fatalf("answer: %v %v", raw, err)
	}
	// Without a service only taken subnets change: here none.
	if err := json.Unmarshal(send(http.MethodPost, route, api.PlanInput{Files: in.Files}, http.StatusOK, ""), &out); err != nil || len(out.Files) != 0 || len(out.Changes) != 0 {
		t.Fatalf("without a service: %+v %v", out, err)
	}

	missing := in
	missing.Service = "db"
	send(http.MethodPost, route, missing, http.StatusBadRequest, api.CodeNetplanNoService)
	// A file that cannot be read is left as it is, with a warning; another file has the service.
	broken := in
	broken.Files = []api.PlanFile{{Path: "conf.yml", Content: "a: [\n"}, {Path: "compose.yaml", Content: compose}}
	if err := json.Unmarshal(send(http.MethodPost, route, broken, http.StatusOK, ""), &out); err != nil || len(out.Files) != 1 || out.Files[0].Path != "compose.yaml" ||
		len(out.Warnings) != 1 || out.Warnings[0].Code != api.NoteUnreadable || out.Warnings[0].Params["path"] != "conf.yml" {
		t.Fatalf("a file that cannot be read: %+v %v", out, err)
	}
	// The service may be in the file that cannot be read: its warning, no error that it is nowhere.
	only := in
	only.Files = []api.PlanFile{{Path: "compose.yaml", Content: "services: [\n"}}
	out = api.PlanAnswer{}
	if err := json.Unmarshal(send(http.MethodPost, route, only, http.StatusOK, ""), &out); err != nil || len(out.Files) != 0 ||
		len(out.Warnings) != 1 || out.Warnings[0].Code != api.NoteUnreadable || out.Warnings[0].Params["path"] != "compose.yaml" {
		t.Fatalf("the service in a file that cannot be read: %+v %v", out, err)
	}
	send(http.MethodPost, "/api/stacks/"+ownHost+"/Bad/plan", in, http.StatusBadRequest, api.CodeEditorInvalid)
	send(http.MethodPost, "/api/stacks/nope.example.org/new/plan", in, http.StatusNotFound, api.CodeHostNotFound)
	if p.repo.Head().Commit != head {
		t.Fatal("planning made a commit")
	}
}
