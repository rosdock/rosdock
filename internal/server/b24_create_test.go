package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/auth"
)

// B2.4 PR 2b, D-189: a new stack is made on its own route in a session, after its name is
// checked; the values its Compose files read are asked for first. The templates are read
// like the archive. The checks of gitleaks and of the host are tested in package agents.
func TestCreateStackAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS, "ROSDOCK_DOCKER_STACKS_DIR="+t.TempDir())
	commitFiles(t, p, map[string]string{
		ownHost + "/app/compose.yaml":                  "services:\n  app:\n    image: nginx\n",
		agents.TemplatesDir + "/web/compose.yaml":      "services:\n  web:\n    image: nginx:${TAG}\n",
		agents.TemplatesDir + "/web/.env":              "TAG=1\n",
		agents.ArchiveFolder(ownHost, "old") + "/a.md": "a\n",
	})
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	send := func(method, path string, body any, want int, code string) []byte {
		t.Helper()
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		w := call(p.handler, method, path, string(b), "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json")
		if w.Code != want || code != "" && errCode(w) != code {
			t.Fatalf("%s %s %s: %d %s, want %d %s", method, path, b, w.Code, w.Body, want, code)
		}
		if want == http.StatusOK && method == http.MethodGet && w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: Cache-Control %q", path, w.Header().Get("Cache-Control"))
		}
		return w.Body.Bytes()
	}
	taken := func(name string) string {
		t.Helper()
		var a api.TakenAnswer
		if err := json.Unmarshal(send(http.MethodGet, "/api/stacks/"+ownHost+"/"+name+"/taken", nil, http.StatusOK, ""), &a); err != nil {
			t.Fatal(err)
		}
		return a.Taken
	}
	// An entry of the archive does not take the name.
	if taken("app") != agents.TakenRepo || taken("new") != "" || taken("old") != "" {
		t.Fatal("taken")
	}
	send(http.MethodGet, "/api/stacks/"+ownHost+"/Bad/taken", nil, http.StatusBadRequest, api.CodeEditorInvalid)
	send(http.MethodGet, "/api/stacks/nope.example.org/new/taken", nil, http.StatusNotFound, api.CodeHostNotFound)

	var list agents.TemplateList
	if err := json.Unmarshal(send(http.MethodGet, "/api/templates", nil, http.StatusOK, ""), &list); err != nil ||
		len(list.Items) != 1 || list.Items[0].Name != "web" {
		t.Fatalf("templates: %+v %v", list, err)
	}
	var files agents.StackFiles
	if err := json.Unmarshal(send(http.MethodGet, "/api/templates/web/files", nil, http.StatusOK, ""), &files); err != nil || len(files.Files) != 2 {
		t.Fatalf("template files: %+v %v", files, err)
	}
	var fc agents.FileContent
	if err := json.Unmarshal(send(http.MethodGet, "/api/templates/web/files/compose.yaml", nil, http.StatusOK, ""), &fc); err != nil || fc.Content == "" {
		t.Fatalf("template file: %+v %v", fc, err)
	}
	send(http.MethodGet, "/api/templates/web/files/.env", nil, http.StatusUnprocessableEntity, api.CodeEditorRefused)
	send(http.MethodGet, "/api/templates/none/files", nil, http.StatusNotFound, api.CodeTemplateNotFound)

	head := p.repo.Head().Commit
	create := "/api/stacks/" + ownHost + "/new/create"
	in := api.CreateInput{Source: agents.SourceTemplate, Files: api.SaveFiles{{Path: "compose.yaml", Content: fc.Content}}}
	var res agents.CreateResult
	if err := json.Unmarshal(send(http.MethodPost, create, in, http.StatusOK, ""), &res); err != nil || res.Commit != "" ||
		!slices.Equal(res.Missing, []string{"TAG"}) {
		t.Fatalf("missing: %+v %v", res, err)
	}
	// The names of the API, as the browser reads them.
	var raw map[string]any
	if err := json.Unmarshal(send(http.MethodPost, create, in, http.StatusOK, ""), &raw); err != nil || raw["missing"] == nil || raw["saved"] == nil {
		t.Fatalf("answer: %v %v", raw, err)
	}
	send(http.MethodPost, "/api/stacks/"+ownHost+"/app/create", in, http.StatusConflict, api.CodeStackTaken)
	bad := in
	bad.Source = "git"
	send(http.MethodPost, create, bad, http.StatusBadRequest, api.CodeEditorInvalid)
	values := in
	values.Values = api.NewValues{"COMPOSE_FILE": "x"}
	send(http.MethodPost, create, values, http.StatusBadRequest, api.CodeEditorInvalid)
	tooMany := in
	tooMany.Values = api.NewValues{}
	for i := range agents.MaxNewValues + 1 {
		tooMany.Values[fmt.Sprintf("V%d", i)] = "x"
	}
	send(http.MethodPost, create, tooMany, http.StatusBadRequest, "http.bad_json")
	env := in
	env.Files = api.SaveFiles{{Path: ".env", Content: "TAG=1\n"}}
	send(http.MethodPost, create, env, http.StatusUnprocessableEntity, api.CodeEditorRefused)
	if p.repo.Head().Commit != head {
		t.Fatal("a refused create made a commit")
	}
}

// B2.4 PR 2b, D-189: an entry of the archive comes back as a stack on its own route in a
// session; the values its Compose files lack are asked for first. The move itself, the kept
// settings and the check of the host are tested in package agents.
func TestUnarchiveAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS, "ROSDOCK_DOCKER_STACKS_DIR="+t.TempDir())
	commitFiles(t, p, map[string]string{
		ownHost + "/app/compose.yaml":                          "services:\n  app:\n    image: nginx\n",
		agents.ArchiveFolder(ownHost, "web") + "/compose.yaml": "services:\n  web:\n    image: nginx:${TAG}\n",
	})
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	send := func(path string, body any, want int, code string) []byte {
		t.Helper()
		b, _ := json.Marshal(body)
		w := call(p.handler, http.MethodPost, path, string(b), "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json")
		if w.Code != want || code != "" && errCode(w) != code {
			t.Fatalf("POST %s %s: %d %s, want %d %s", path, b, w.Code, w.Body, want, code)
		}
		return w.Body.Bytes()
	}
	head := p.repo.Head().Commit
	path := "/api/archive/" + ownHost + "/web/unarchive"
	var res agents.CreateResult
	if err := json.Unmarshal(send(path, api.UnarchiveInput{Host: ownHost, Stack: "web"}, http.StatusOK, ""), &res); err != nil ||
		res.Commit != "" || !slices.Equal(res.Missing, []string{"TAG"}) {
		t.Fatalf("missing: %+v %v", res, err)
	}
	send(path, api.UnarchiveInput{Host: ownHost, Stack: "app"}, http.StatusConflict, api.CodeStackTaken)
	send(path, api.UnarchiveInput{Host: ownHost, Stack: "Bad"}, http.StatusBadRequest, api.CodeEditorInvalid)
	send(path, api.UnarchiveInput{Host: "nope.example.org", Stack: "web"}, http.StatusNotFound, api.CodeHostNotFound)
	send("/api/archive/"+ownHost+"/none/unarchive", api.UnarchiveInput{Host: ownHost, Stack: "web"}, http.StatusNotFound, "archive.not_found")
	tooMany := api.UnarchiveInput{Host: ownHost, Stack: "web", Values: api.NewValues{}}
	for i := range agents.MaxNewValues + 1 {
		tooMany.Values[fmt.Sprintf("V%d", i)] = "x"
	}
	send(path, tooMany, http.StatusBadRequest, "http.bad_json")
	// Without the session's CSRF token nothing moves.
	b, _ := json.Marshal(api.UnarchiveInput{Host: ownHost, Stack: "web", Values: api.NewValues{"TAG": "1"}})
	if w := call(p.handler, http.MethodPost, path, string(b), "Cookie", cookie, "Origin", testUIURL, "Content-Type", "application/json"); w.Code != http.StatusForbidden {
		t.Fatalf("without CSRF: %d %s", w.Code, w.Body)
	}
	if p.repo.Head().Commit != head {
		t.Fatal("a refused restore made a commit")
	}
}
