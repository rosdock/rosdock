package server

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/findings"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/secrets"
)

// needPrograms skips a test without the programs of the image, except in the CI.
func needPrograms(t *testing.T, vars ...string) {
	t.Helper()
	for _, v := range vars {
		if os.Getenv(v) == "" {
			if os.Getenv("CI") != "" {
				t.Fatalf("%s is required in CI", v)
			}
			t.Skipf("%s is not set", v)
		}
	}
}

// Prompt 6.4, D-161: a stack is taken over in one commit; gitleaks stops a file with a secret
// until somebody decides; .env goes in only encrypted; a file that changed since the scan is
// read again.
func TestAdoptAPI(t *testing.T) {
	needPrograms(t, "ROSDOCK_TEST_GITLEAKS", "ROSDOCK_TEST_SOPS")
	const canary = "canary-pw-5c1e8a"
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
	write("shop/compose.yaml", "services:\n  web:\n    image: nginx\n")
	write("shop/nginx.conf", "events {}\n")
	write("shop/.env", "DB_PASSWORD="+canary+"\n")
	write("shop/.env.production", "API_TOKEN="+canary+"\n")
	write("shop/agent.key", "k\n")
	write("shop/.sops.yaml", "creation_rules: []\n")
	write("leaky/compose.yaml", "services:\n  db:\n    environment:\n      POSTGRES_PASSWORD: "+canary+"\n")
	write("leaky/notes.txt", "notes\n")
	p, _ := ownHostServer(t, dockertest.LXCFS, "ROSDOCK_DOCKER_STACKS_DIR="+dir)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{}, 3)
	go func() { p.agents.Run(ctx); done <- struct{}{} }()
	go func() { p.findings.Run(ctx); done <- struct{}{} }()
	go func() { p.leaks.Run(ctx); done <- struct{}{} }()
	t.Cleanup(func() { cancel(); <-done; <-done; <-done })
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	var page api.StacksPage
	waitFor(t, "the first scan", func() bool {
		getJSON(t, p.handler, cookie, "/api/hosts/"+ownHost+"/stacks", &page)
		return !page.Scan.At.IsZero()
	})
	var answers strings.Builder
	adopt := func(stack string, in api.AdoptInput, want int, code string) (res agents.AdoptResult) {
		t.Helper()
		b, _ := json.Marshal(in)
		w := call(p.handler, http.MethodPost, "/api/stacks/"+ownHost+"/"+stack+"/adopt", string(b),
			"Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json")
		answers.WriteString(w.Body.String())
		if w.Code != want || code != "" && errCode(w) != code {
			t.Fatalf("adopt %s %+v: %d %s, want %d %s", stack, in, w.Code, w.Body, want, code)
		}
		if want == http.StatusOK {
			// The page reads the length of every list.
			if strings.Contains(w.Body.String(), "null") {
				t.Errorf("a list is null: %s", w.Body)
			}
			if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
				t.Fatal(err)
			}
		}
		return res
	}
	head := func() string {
		if h := p.repo.Head(); h != nil {
			return h.Commit
		}
		return ""
	}
	read := func(path string) string {
		t.Helper()
		b, err := p.repo.Head().ReadFile(ctx, path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		return string(b)
	}

	// A finding of gitleaks stops the takeover and names file, line and rule.
	before := head()
	res := adopt("leaky", api.AdoptInput{Paths: []string{"compose.yaml", "notes.txt"}}, http.StatusOK, "")
	if res.Commit != "" || head() != before || len(res.Leaks) != 1 || res.Leaks[0].Path != "compose.yaml" || res.Leaks[0].Line != 4 {
		t.Fatalf("leaks: %+v", res)
	}
	// Taken over with a reason, the other file left out on purpose.
	res = adopt("leaky", api.AdoptInput{Paths: []string{"compose.yaml"}, Ignore: []string{"notes.txt"},
		Reasons: map[string]string{"compose.yaml": "Nur ein Testwert"}}, http.StatusOK, "")
	if res.Commit == "" || !slices.Equal(res.Adopted, []string{"compose.yaml"}) || !slices.Equal(res.Hidden, []string{"compose.yaml"}) {
		t.Fatalf("with a reason: %+v", res)
	}
	if got := read(ownHost + "/leaky/.rosdockignore"); got != "notes.txt\n" {
		t.Errorf(".rosdockignore: %q", got)
	}
	if got := read(rosdockyml.AgentPath(ownHost)); !strings.Contains(got, "leaky/compose.yaml:") || !strings.Contains(got, "Nur ein Testwert") {
		t.Errorf("host file:\n%s", got)
	}
	var one api.StackPage
	getJSON(t, p.handler, cookie, "/api/stacks/"+ownHost+"/leaky", &one)
	states := map[string]string{}
	for _, f := range one.Stack.Files {
		states[f.Path] = f.State
	}
	if one.Stack.State != "in-sync" || states["compose.yaml"] != "same" || states["notes.txt"] != "ignored" {
		t.Errorf("leaky after the takeover: %+v", one.Stack)
	}
	// The secret in the repository is a finding, hidden by the reason.
	waitFor(t, "the finding repo.secret", func() bool {
		for _, f := range p.findings.Of(ownHost) {
			if f.Code == findings.CodeRepoSecret && f.Object == "leaky/compose.yaml" && f.Hidden != nil && f.Hidden.Reason == "Nur ein Testwert" {
				return true
			}
		}
		return false
	})

	// Without a key the .env stays out.
	res = adopt("shop", api.AdoptInput{Paths: []string{"compose.yaml", ".env"}}, http.StatusOK, "")
	if !slices.Equal(res.Adopted, []string{"compose.yaml"}) || len(res.LeftOut) != 1 || res.LeftOut[0] != (agents.LeftOut{Path: ".env", Why: secrets.EnvNoKey}) {
		t.Fatalf("without a key: %+v", res)
	}
	// With the key it goes in encrypted.
	if err := p.secrets.CreateKey(ctx, "rosdock-user"); err != nil {
		t.Fatal(err)
	}
	st, err := p.secrets.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.secrets.ConfirmKey(ctx, []string{st.Recipients[0].ID}, "rosdock-user"); err != nil {
		t.Fatal(err)
	}
	// A variant such as .env.production too (D-165).
	res = adopt("shop", api.AdoptInput{Paths: []string{".env", ".env.production"}}, http.StatusOK, "")
	if !slices.Equal(res.Adopted, []string{".env", ".env.production"}) || len(res.LeftOut) != 0 || len(res.Plain) != 0 {
		t.Fatalf("with a key: %+v", res)
	}
	for _, f := range []string{".env", ".env.production"} {
		if env := read(ownHost + "/shop/" + f); !secrets.Encrypted([]byte(env)) || strings.Contains(env, canary) {
			t.Errorf("%s not encrypted:\n%s", f, env)
		}
	}
	if conf := read(".sops.yaml"); !strings.Contains(conf, `\.env(\.[^/]+)?$`) {
		t.Errorf(".sops.yaml:\n%s", conf)
	}

	// A .env that sops cannot take names the line, and nothing is written.
	write("multi/compose.yaml", "services: {}\n")
	write("multi/.env", "A=1\nCERT=\"one\n  two\"\n")
	before = head()
	if w := call(p.handler, http.MethodPost, "/api/hosts/"+ownHost+"/stacks/scan", "", "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf); w.Code != http.StatusNoContent {
		t.Fatalf("scan: %d %s", w.Code, w.Body)
	}
	adopt("multi", api.AdoptInput{Paths: []string{"compose.yaml", ".env"}}, http.StatusConflict, api.CodeSecretsQuote)
	if head() != before {
		t.Error("written all the same")
	}

	// What the scan does not offer, or not for reading, is refused.
	for _, in := range []api.AdoptInput{
		{Paths: []string{"agent.key"}}, {Paths: []string{"none.txt"}}, {Paths: []string{"../leaky/compose.yaml"}},
		{Paths: []string{".sops.yaml"}},
		{Paths: []string{"nginx.conf", "nginx.conf"}}, {}, {Paths: []string{"nginx.conf"}, Ignore: []string{"nginx.conf"}},
		{Paths: []string{"nginx.conf"}, Reasons: map[string]string{"compose.yaml": "x"}},
		{Paths: []string{"nginx.conf"}, Reasons: map[string]string{"nginx.conf": "a\nb"}},
	} {
		adopt("shop", in, http.StatusBadRequest, api.CodeStacksInvalid)
	}
	adopt("none", api.AdoptInput{Paths: []string{"compose.yaml"}}, http.StatusNotFound, api.CodeStackNotFound)
	// A file that changed since the scan is not taken over.
	write("shop/nginx.conf", "events { worker_connections 10; }\n")
	adopt("shop", api.AdoptInput{Paths: []string{"nginx.conf"}}, http.StatusConflict, api.CodeStacksChanged)

	// The audit log names the numbers, never a content; no answer carries the secret.
	entries, _, err := p.audit.Query(ctx, audit.Filter{Code: audit.StackAdopted})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 || entries[len(entries)-1].Params["hidden"] != "1" || entries[len(entries)-1].Level != audit.Warn {
		t.Errorf("audit: %+v", entries)
	}
	if strings.Contains(answers.String(), canary) {
		t.Error("an answer holds the secret")
	}
}

// Only a file that is encrypted as a whole is left out of the check of the repository; what is
// too large to be read is named.
func TestCheckable(t *testing.T) {
	const enc = "A=ENC[AES256_GCM,data:x]\nsops_version=3.12.0\n"
	files := map[string][]byte{
		"h/a/.env": []byte(enc), "h/b/.env": []byte(enc + "DB_PASSWORD=" + "x1y2z3\n"), "h/c/.env": []byte("sops_x=1\nDB_PASSWORD=" + "x1y2z3\n"),
		"h/d/compose.yaml": []byte("# f\xfcr die DB\n"), "h/e/app.conf": []byte(enc),
	}
	unread := checkable(files, map[string]error{"big.sql": fmt.Errorf("big.sql: %w", repo.ErrTooLarge), "link": repo.ErrNotRegular,
		"h/a\\b\n.yaml": fmt.Errorf("%w: %w", repo.ErrNotRegular, repo.ErrPath)})
	slices.Sort(unread)
	if got := slices.Sorted(maps.Keys(files)); !slices.Equal(got, []string{"h/b/.env", "h/c/.env", "h/d/compose.yaml", "h/e/app.conf"}) {
		t.Errorf("checked: %q", got)
	}
	if !slices.Equal(unread, []string{"big.sql", "h/a\\b\ufffd.yaml"}) {
		t.Errorf("unread: %q", unread)
	}
}
