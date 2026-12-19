package server

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/repo"
)

// Prompt 6.3, 6.4, D-150: the stacks of a host with their state, from its folders, its
// containers and the repository; the server asks for the files on its own.
func TestStacksAPI(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("wiki/compose.yaml", "services: {}\n")
	write("wiki/.env", "A=top-secret\n")
	write("shop/compose.yaml", "services: {}\n")
	p, _ := ownHostServer(t, dockertest.LXCFS, "ROSDOCK_DOCKER_STACKS_DIR="+dir)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.agents.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id

	var page api.StacksPage
	waitFor(t, "the first scan", func() bool {
		getJSON(t, p.handler, cookie, "/api/hosts/"+ownHost+"/stacks", &page)
		return !page.Scan.At.IsZero()
	})
	if page.Agent != ownHost || page.Scan.StacksDir != dir || page.Scan.Code != "" || len(page.Stacks) < 3 {
		t.Fatalf("%+v", page)
	}
	find := func(name string) (n int, state string) {
		for _, s := range page.Stacks {
			if s.Files != nil {
				t.Error("files in the list")
			}
			if s.Name == name {
				n, state = n+1, s.State
			}
		}
		return n, state
	}
	for _, name := range []string{"wiki", "shop", "rosdock-sample"} {
		if n, state := find(name); n != 1 || state != "not-in-repo" {
			t.Errorf("%s: %d %s", name, n, state)
		}
	}
	// A stack in the repository is compared with the host.
	if _, err := p.repo.Commit(ctx, repo.Change{Action: "test", Author: "a", Trigger: "a",
		Build: func(context.Context, *repo.Snapshot) (repo.Edit, error) {
			return repo.Edit{Subject: "test", Write: map[string]repo.File{
				ownHost + "/wiki/compose.yaml": {Data: []byte("services: {}\n")},
				ownHost + "/shop/compose.yaml": {Data: []byte("services: {a: {}}\n")},
				ownHost + "/new/compose.yaml":  {Data: []byte("services: {}\n")},
			}}, nil
		}}); err != nil {
		t.Fatal(err)
	}
	p.agents.ReloadConfig(ctx)
	getJSON(t, p.handler, cookie, "/api/hosts/"+ownHost+"/stacks", &page)
	for name, want := range map[string]string{"wiki": "in-sync", "shop": "changed-on-host", "new": "not-deployed"} {
		if n, state := find(name); n != 1 || state != want {
			t.Errorf("%s: %d %s instead of %s", name, n, state, want)
		}
	}
	// A changed file is seen after the button, not only after an hour.
	write("shop/compose.yaml", "services: {a: {}}\n")
	if w := call(p.handler, http.MethodPost, "/api/hosts/"+ownHost+"/stacks/scan", "", "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf); w.Code != http.StatusNoContent {
		t.Fatalf("scan: %d %s", w.Code, w.Body)
	}
	var one api.StackPage
	getJSON(t, p.handler, cookie, "/api/stacks/"+ownHost+"/shop", &one)
	if one.Stack.State != "in-sync" || len(one.Stack.Files) != 1 || one.Stack.Files[0].State != "same" {
		t.Errorf("after the scan: %+v", one)
	}
	getJSON(t, p.handler, cookie, "/api/stacks/"+ownHost+"/wiki", &one)
	if len(one.Stack.Files) != 2 || one.Stack.Files[1].Kind != protocol.FileSecret || one.Stack.Files[1].Readable {
		t.Errorf("wiki: %+v", one)
	}

	for path, want := range map[string]string{
		"/api/hosts/x.example.org/stacks": api.CodeHostNotFound, "/api/stacks/x.example.org/shop": api.CodeHostNotFound,
		"/api/stacks/" + ownHost + "/none": api.CodeStackNotFound, "/api/stacks/" + ownHost + "/rosdock-sample": api.CodeStackNotFound,
	} {
		if w := call(p.handler, http.MethodGet, path, "", "Cookie", cookie); w.Code != http.StatusNotFound || errCode(w) != want {
			t.Errorf("%s: %d %s", path, w.Code, errCode(w))
		}
	}
	invite(t, p, "a.example.org", "")
	if w := call(p.handler, http.MethodPost, "/api/hosts/a.example.org/stacks/scan", "", "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf); w.Code != http.StatusServiceUnavailable || !strings.Contains(errCode(w), "unreachable") {
		t.Errorf("agent that never came: %d %s", w.Code, errCode(w))
	}
	if w := call(p.handler, http.MethodPost, "/api/hosts/x.example.org/stacks/scan", "", "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf); w.Code != http.StatusNotFound {
		t.Errorf("unknown host: %d", w.Code)
	}
}
