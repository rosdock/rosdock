package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// D-169: a Compose file named like a password that only docker compose -f uses is named as one
// in compose_files, with the button of the stack page or at the takeover; then it counts as a
// Compose file.
func TestComposeFilesAPI(t *testing.T) {
	needPrograms(t, "ROSDOCK_TEST_GITLEAKS", "ROSDOCK_TEST_SOPS")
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
	write("app/compose.yaml", "services:\n  web:\n    image: nginx\n")
	write("app/credentials.yaml", "services:\n  web:\n    environment: [A=1]\n")
	write("app/notes.txt", "notes\n")
	write("two/compose.yaml", "services:\n  db:\n    image: postgres\n")
	write("two/passwords.yaml", "services: {}\n")
	p, _ := ownHostServer(t, dockertest.LXCFS, "ROSDOCK_DOCKER_STACKS_DIR="+dir)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{}, 1)
	go func() { p.agents.Run(ctx); done <- struct{}{} }()
	t.Cleanup(func() { cancel(); <-done })
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	var page api.StacksPage
	waitFor(t, "the first scan", func() bool {
		getJSON(t, p.handler, cookie, "/api/hosts/"+ownHost+"/stacks", &page)
		return !page.Scan.At.IsZero()
	})
	post := func(path string, body any, want int, code string) *http.Response {
		t.Helper()
		b, _ := json.Marshal(body)
		w := call(p.handler, http.MethodPost, path, string(b), "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json")
		if w.Code != want || code != "" && errCode(w) != code {
			t.Fatalf("%s %s: %d %s, want %d %s", path, b, w.Code, w.Body, want, code)
		}
		return w.Result()
	}
	file := func(stack, path string) (f struct {
		Kind    string
		Compose bool
	}, list []string) {
		t.Helper()
		var one api.StackPage
		getJSON(t, p.handler, cookie, "/api/stacks/"+ownHost+"/"+stack, &one)
		for _, x := range one.Stack.Files {
			if x.Path == path {
				f.Kind, f.Compose = x.Kind, x.Compose
			}
		}
		return f, one.Stack.ComposeFiles
	}

	// Before: a secret file, not known as a Compose file.
	if f, list := file("app", "credentials.yaml"); f.Kind != protocol.FileSecret || f.Compose || list != nil {
		t.Fatalf("before: %+v %q", f, list)
	}
	// The button of the stack page writes compose_files, starting with what Compose takes itself.
	post("/api/stacks/"+ownHost+"/app/compose-files", api.ComposeFilesInput{Add: []string{"credentials.yaml"}}, http.StatusNoContent, "")
	b, err := p.repo.Head().ReadFile(ctx, rosdockyml.StackPath(ownHost, "app"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := rosdockyml.ReadComposeFiles(b); err != nil || !slices.Equal(got, []string{"compose.yaml", "credentials.yaml"}) || !strings.Contains(string(b), "rosdock-stack.schema.json") {
		t.Fatalf("file:\n%s (%v)", b, err)
	}
	if f, list := file("app", "credentials.yaml"); f.Kind != protocol.FileSecret || !f.Compose || !slices.Equal(list, []string{"compose.yaml", "credentials.yaml"}) {
		t.Errorf("after: %+v %q", f, list)
	}
	// Not a YAML file, one that counts as a Compose file already, a file that is not there.
	for _, add := range [][]string{{"notes.txt"}, {"compose.yaml"}, {"credentials.yaml"}, {"none.yaml"}, {}, {"../two/passwords.yaml"}} {
		post("/api/stacks/"+ownHost+"/app/compose-files", api.ComposeFilesInput{Add: add}, http.StatusBadRequest, api.CodeStacksInvalid)
	}
	post("/api/stacks/"+ownHost+"/none/compose-files", api.ComposeFilesInput{Add: []string{"a.yaml"}}, http.StatusNotFound, api.CodeStackNotFound)

	// At the takeover: the file named there goes into compose_files in the same commit.
	before := p.repo.Head().Commit
	w := post("/api/stacks/"+ownHost+"/two/adopt", api.AdoptInput{Paths: []string{"compose.yaml"}, ComposeFiles: []string{"passwords.yaml"}}, http.StatusOK, "")
	var res agents.AdoptResult
	if err := json.NewDecoder(w.Body).Decode(&res); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.ComposeFiles, []string{"compose.yaml", "passwords.yaml"}) || !slices.Equal(res.Adopted, []string{"compose.yaml"}) {
		t.Fatalf("takeover: %+v", res)
	}
	// One commit for both: the head before had neither file.
	if _, err := p.repo.Head().ReadFile(ctx, ownHost+"/two/compose.yaml"); err != nil || p.repo.Head().Commit != res.Commit {
		t.Errorf("compose.yaml at %s: %v", res.Commit, err)
	}
	if b, err := p.repo.Head().ReadFile(ctx, rosdockyml.StackPath(ownHost, "two")); err != nil || !strings.Contains(string(b), "- passwords.yaml") {
		t.Errorf("compose_files at the takeover:\n%s (%v)", b, err)
	}
	if _, err := p.repo.At(before).ReadFile(ctx, rosdockyml.StackPath(ownHost, "two")); err == nil {
		t.Error("compose_files written before the takeover")
	}
	// A secret file cannot be taken over, also not as a Compose file; and only a YAML file of the
	// stack can be named.
	post("/api/stacks/"+ownHost+"/two/adopt", api.AdoptInput{Paths: []string{"passwords.yaml"}}, http.StatusBadRequest, api.CodeStacksInvalid)
	post("/api/stacks/"+ownHost+"/two/adopt", api.AdoptInput{Paths: []string{"compose.yaml"}, ComposeFiles: []string{"none.yaml"}}, http.StatusBadRequest, api.CodeStacksInvalid)

	entries, _, err := p.audit.Query(ctx, audit.Filter{Code: audit.StackComposeFiles})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Params["stack"] != "app" || entries[0].Params["files"] != "compose.yaml, credentials.yaml" {
		t.Errorf("audit: %+v", entries)
	}
	entries, _, err = p.audit.Query(ctx, audit.Filter{Code: audit.StackAdopted})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Params["compose_files"] != "1" {
		t.Errorf("audit of the takeover: %+v", entries)
	}
}
