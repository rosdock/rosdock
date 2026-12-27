package server

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/netplan"
	"github.com/rosdock/rosdock/internal/server/routes"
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

// B2.4 PR 2c, D-189: the way in through Traefik for a new stack. The defaults come from the
// routes of the proxy, and the plan writes the labels; a public route needs a reason. The
// labels themselves are tested in package netplan.
func TestPlanStackProxyAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.Proxy, "ROSDOCK_DOCKER_STACKS_DIR="+t.TempDir())
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	send := func(method, path string, body any, want int, code string) []byte {
		t.Helper()
		b, _ := json.Marshal(body)
		w := call(p.handler, method, path, string(b), "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json")
		if w.Code != want || code != "" && errCode(w) != code {
			t.Fatalf("%s %s %s: %d %s, want %d %s", method, path, b, w.Code, w.Body, want, code)
		}
		return w.Body.Bytes()
	}
	defaults := "/api/hosts/" + ownHost + "/proxy-defaults"
	// The routes of the proxy have basic authentication only: no login service is known.
	d := getAs[api.ProxyDefaults](t, p.handler, cookie, defaults)
	if len(d.Traefik) != 1 || d.Traefik[0].Routes != 3 || len(d.Traefik[0].Logins) != 0 || len(d.Traefik[0].Entrypoints) != 0 || d.Others == nil {
		t.Fatalf("defaults: %+v", d)
	}
	proxy := d.Traefik[0].Proxy
	send(http.MethodPut, "/api/settings/routes", json.RawMessage(`{"auth_providers":{"my-sso":{"kind":"login","match":{"traefik_middlewares":["a@docker"]}}}}`), http.StatusNoContent, "")
	d = getAs[api.ProxyDefaults](t, p.handler, cookie, defaults)
	if len(d.Traefik) != 1 || len(d.Traefik[0].Logins) != 1 || d.Traefik[0].Logins[0] != (routes.Login{Provider: "my-sso", Middleware: "a@docker", Routes: 2}) {
		t.Fatalf("defaults with the login service: %+v", d)
	}
	head := p.repo.Head().Commit

	compose := "services:\n  app:\n    image: nginx:1.29 # the image\n"
	in := api.PlanInput{Files: []api.PlanFile{{Path: "compose.yaml", Content: compose}}, Service: "app",
		Proxy: &api.PlanProxy{Proxy: proxy, Address: "new.example.org", Port: 80, Login: "my-sso"}}
	var out api.PlanAnswer
	if err := json.Unmarshal(send(http.MethodPost, "/api/stacks/"+ownHost+"/new/plan", in, http.StatusOK, ""), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Files) != 1 || !strings.Contains(out.Files[0].Content, "traefik.http.routers.new.rule: Host(`new.example.org`)") ||
		!strings.Contains(out.Files[0].Content, "traefik.http.routers.new.middlewares: a@docker") || !strings.Contains(out.Files[0].Content, "# the image") {
		t.Fatalf("files: %+v", out.Files)
	}
	// Traefik is in the network front of the sample stack only, the service in the default
	// network of the new stack.
	if len(out.Changes) != 2 || out.Changes[0].Code != netplan.NoteRoute || len(out.Warnings) != 1 || out.Warnings[0].Code != netplan.NoteNoNetwork {
		t.Fatalf("answer: %+v", out)
	}
	// The host has a router web already: the router of a stack web gets the service too.
	if err := json.Unmarshal(send(http.MethodPost, "/api/stacks/"+ownHost+"/web/plan", in, http.StatusOK, ""), &out); err != nil ||
		!strings.Contains(out.Files[0].Content, "traefik.http.routers.web-app.rule") {
		t.Fatalf("a router name the host has: %+v %v", out, err)
	}
	// The router names its service too: the name Traefik gives the container worker of the
	// sample stack, which names no service, is taken as well.
	if err := json.Unmarshal(send(http.MethodPost, "/api/stacks/"+ownHost+"/worker-rosdock-sample/plan", in, http.StatusOK, ""), &out); err != nil ||
		!strings.Contains(out.Files[0].Content, "traefik.http.routers.worker-rosdock-sample-app.rule") {
		t.Fatalf("a service name the host has: %+v %v", out, err)
	}
	// A copy that brings a router of the host is a warning.
	copied := api.PlanInput{Files: []api.PlanFile{{Path: "compose.yaml", Content: "services:\n  app:\n    image: nginx:1.29\n    labels:\n      traefik.http.routers.status.rule: Host(`s.example.org`)\n"}}}
	if err := json.Unmarshal(send(http.MethodPost, "/api/stacks/"+ownHost+"/new/plan", copied, http.StatusOK, ""), &out); err != nil ||
		len(out.Warnings) != 1 || out.Warnings[0].Code != netplan.NoteRouterTaken || out.Warnings[0].Params["path"] != "compose.yaml" {
		t.Fatalf("a copy with a router of the host: %+v %v", out, err)
	}
	// Public on purpose: rosdock.auth and its reason, no middleware.
	public := in
	public.Proxy = &api.PlanProxy{Address: "new.example.org", Port: 8080, Public: true, Reason: " a page for everyone "}
	if err := json.Unmarshal(send(http.MethodPost, "/api/stacks/"+ownHost+"/new/plan", public, http.StatusOK, ""), &out); err != nil ||
		!strings.Contains(out.Files[0].Content, "rosdock.auth.reason: a page for everyone\n") || strings.Contains(out.Files[0].Content, "middlewares") {
		t.Fatalf("public: %+v %v", out, err)
	}
	// 200 characters are 400 bytes here.
	public.Proxy = &api.PlanProxy{Address: "new.example.org", Port: 8080, Public: true, Reason: strings.Repeat("ä", 200)}
	send(http.MethodPost, "/api/stacks/"+ownHost+"/new/plan", public, http.StatusOK, "")

	for name, bad := range map[string]*api.PlanProxy{
		"address":           {Address: "New Site", Port: 80, Login: "my-sso"},
		"address with tick": {Address: "a`.example.org", Port: 80, Login: "my-sso"},
		"port":              {Address: "new.example.org", Port: 70000, Login: "my-sso"},
		"login":             {Address: "new.example.org", Port: 80, Login: "other"},
		"no login":          {Address: "new.example.org", Port: 80},
		"public no reason":  {Address: "new.example.org", Port: 80, Public: true, Reason: "  "},
		"public two lines":  {Address: "new.example.org", Port: 80, Public: true, Reason: "a\nb"},
		"public long":       {Address: "new.example.org", Port: 80, Public: true, Reason: strings.Repeat("ä", 201)},
		"public and login":  {Address: "new.example.org", Port: 80, Public: true, Reason: "x", Login: "my-sso"},
		"proxy":             {Proxy: "caddy", Address: "new.example.org", Port: 80, Login: "my-sso"},
	} {
		// Not through send, whose t is that of the whole test: each case is named.
		b := in
		b.Proxy = bad
		body, _ := json.Marshal(b)
		w := call(p.handler, http.MethodPost, "/api/stacks/"+ownHost+"/new/plan", string(body), "Cookie", cookie, "Origin", testUIURL,
			"X-CSRF-Token", csrf, "Content-Type", "application/json")
		if w.Code != http.StatusBadRequest || errCode(w) != api.CodeEditorInvalid {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	noService := in
	noService.Service = ""
	send(http.MethodPost, "/api/stacks/"+ownHost+"/new/plan", noService, http.StatusBadRequest, api.CodeEditorInvalid)
	send(http.MethodGet, "/api/hosts/nope.example.org/proxy-defaults", nil, http.StatusNotFound, api.CodeHostNotFound)
	if p.repo.Head().Commit != head {
		t.Fatal("planning made a commit")
	}
}

// A host that has not sent its state yet is planned without containers: no Traefik, so a way
// in is refused, and the networks are planned as for an empty host.
func TestPlanStackWithoutState(t *testing.T) {
	p := testPartsWith(t, io.Discard, "ROSDOCK_DOCKER_HOST_URL=unix://"+filepath.Join(t.TempDir(), "missing.sock"))
	if objs, _, err := p.agents.State(ownHost); err != nil || objs != nil {
		t.Fatalf("state: %v %v", objs, err)
	}
	id, csrf := login(t, p.handler)
	for _, c := range []struct {
		proxy *api.PlanProxy
		want  int
	}{
		{nil, http.StatusOK},
		{&api.PlanProxy{Address: "new.example.org", Port: 80, Public: true, Reason: "x"}, http.StatusBadRequest},
	} {
		in := api.PlanInput{Files: []api.PlanFile{{Path: "compose.yaml", Content: "services:\n  app:\n    image: nginx:1.29\n"}}, Service: "app", Proxy: c.proxy}
		b, _ := json.Marshal(in)
		w := call(p.handler, http.MethodPost, "/api/stacks/"+ownHost+"/new/plan", string(b), "Cookie", auth.CookieName+"="+id, "Origin", testUIURL,
			"X-CSRF-Token", csrf, "Content-Type", "application/json")
		if w.Code != c.want {
			t.Fatalf("%+v: %d %s", c.proxy, w.Code, w.Body)
		}
	}
}
