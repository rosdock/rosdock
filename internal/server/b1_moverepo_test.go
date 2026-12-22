package server

import (
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/secrets"
)

// D-163 at the finding repo.secret: a password of a Compose file that is in the repository
// already goes into the .env of its stack, with the same checks as in a takeover.
func TestMoveRepoSecretAPI(t *testing.T) {
	needPrograms(t, "ROSDOCK_TEST_GITLEAKS", "ROSDOCK_TEST_SOPS")
	const canary = "canary-pw-4e8a1c"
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
	const compose = "services:\n  db:\n    image: postgres\n    environment:\n      POSTGRES_PASSWORD: " + canary + "\n"
	write("app/compose.yaml", compose)
	write("app/.env", "TZ=Europe/Berlin\n")
	write("app/notes.yaml", "title: Notes\n")
	// A secret file named like YAML that stays on the host: no Compose file, so no reason to refuse.
	write("app/credentials.yaml", "user: admin\n")
	// The host has a .env that stays out of the repository.
	write("noenv/compose.yaml", compose)
	write("noenv/.env", "TZ=UTC\n")
	// The same password in a healthcheck of the same file.
	write("again/compose.yaml", compose+"    healthcheck:\n      test: [\"CMD\", \"pg_isready\", \"--password="+canary+"\"]\n")
	// D-165: a YAML file that a container reads, in a subfolder.
	write("cfg/compose.yaml", "services:\n  app:\n    image: nginx\n    volumes:\n      - ./conf/app.yml:/etc/app.yml:ro\n")
	write("cfg/conf/app.yml", "# settings\ndatabase:\n  POSTGRES_PASSWORD: "+canary+"\n")
	write("cfg/.env", "TZ=UTC\n")
	// So many files in one folder that the scan of the stack is cut.
	write("big/compose.yaml", compose)
	for i := range 501 {
		write(fmt.Sprintf("big/cache/%03d.txt", i), "x\n")
	}
	p, _ := ownHostServer(t, dockertest.LXCFS, "ROSDOCK_DOCKER_STACKS_DIR="+dir)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{}, 2)
	go func() { p.agents.Run(ctx); done <- struct{}{} }()
	go func() { p.leaks.Run(ctx); done <- struct{}{} }()
	t.Cleanup(func() { cancel(); <-done; <-done })
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	var page api.StacksPage
	waitFor(t, "the first scan", func() bool {
		getJSON(t, p.handler, cookie, "/api/hosts/"+ownHost+"/stacks", &page)
		return !page.Scan.At.IsZero()
	})
	var answers strings.Builder
	post := func(path string, body any, want int) string {
		t.Helper()
		b, _ := json.Marshal(body)
		w := call(p.handler, http.MethodPost, path, string(b), "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json")
		answers.WriteString(w.Body.String())
		if w.Code != want {
			t.Fatalf("%s %s: %d %s, want %d", path, b, w.Code, w.Body, want)
		}
		return w.Body.String()
	}
	code := func(body string) string {
		var e struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal([]byte(body), &e)
		return e.Error.Code
	}
	// The files go into the repository readable, with a reason: the finding stays for later.
	for _, stack := range []string{"app", "again", "big"} {
		post("/api/stacks/"+ownHost+"/"+stack+"/adopt", api.AdoptInput{Paths: []string{"compose.yaml"}, Reasons: map[string]string{"compose.yaml": "later"}}, http.StatusOK)
	}
	post("/api/stacks/"+ownHost+"/noenv/adopt", api.AdoptInput{Paths: []string{"compose.yaml"}, Reasons: map[string]string{"compose.yaml": "later"}}, http.StatusOK)
	post("/api/stacks/"+ownHost+"/cfg/adopt", api.AdoptInput{Paths: []string{"compose.yaml", "conf/app.yml"}, Reasons: map[string]string{"conf/app.yml": "later"}}, http.StatusOK)
	offer := func(stack, file string, line string) agents.MoveOffer {
		t.Helper()
		var o agents.MoveOffer
		getJSON(t, p.handler, cookie, "/api/stacks/"+ownHost+"/"+stack+"/secret?path="+file+"&line="+line, &o)
		return o
	}
	move := func(stack string, in api.MoveInput, want int, why string) string {
		t.Helper()
		body := post("/api/stacks/"+ownHost+"/"+stack+"/secret", in, want)
		if why != "" && code(body) != api.CodeStacksSecret+why {
			t.Fatalf("move %s %+v: %s, want %s", stack, in, body, why)
		}
		return body
	}
	head := func() string {
		if h := p.repo.Head(); h != nil {
			return h.Commit
		}
		return ""
	}
	pw := api.MoveInput{Path: "compose.yaml", Line: 5, Name: "POSTGRES_PASSWORD"}

	// Without a key the value cannot move yet.
	if o := offer("app", "compose.yaml", "5"); o.Movable || o.Name != "POSTGRES_PASSWORD" || o.Why != secrets.EnvNoKey {
		t.Fatalf("offer without a key: %+v", o)
	}
	before := head()
	move("app", pw, http.StatusConflict, agents.MoveNoKey)
	if head() != before {
		t.Fatal("a move without a key wrote the repository")
	}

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
	// The .env goes in only encrypted, so only now.
	post("/api/stacks/"+ownHost+"/app/adopt", api.AdoptInput{Paths: []string{".env", "notes.yaml"}}, http.StatusOK)
	before = head()
	if o := offer("app", "compose.yaml", "5"); !o.Movable || o.Name != "POSTGRES_PASSWORD" {
		t.Fatalf("offer: %+v", o)
	}
	if o := offer("app", "compose.yaml", "2"); o.Movable || o.Why != agents.MoveNoSpot {
		t.Fatalf("offer of a line without a value: %+v", o)
	}
	if o := offer("app", "notes.yaml", "1"); o.Movable || o.Why != agents.MoveNotCompose {
		t.Fatalf("offer of no Compose file: %+v", o)
	}
	move("app", api.MoveInput{Path: "compose.yaml", Line: 2, Name: "DB"}, http.StatusConflict, agents.MoveNoSpot)
	move("app", api.MoveInput{Path: "notes.yaml", Line: 1, Name: "TITLE"}, http.StatusConflict, agents.MoveNotCompose)
	move("app", api.MoveInput{Path: "compose.yaml", Line: 5, Name: "a b"}, http.StatusBadRequest, "")
	move("again", pw, http.StatusConflict, agents.MoveElsewhere)
	move("noenv", pw, http.StatusConflict, agents.MoveNeedsEnv)
	if o := offer("big", "compose.yaml", "5"); o.Movable || o.Why != agents.MoveIncomplete {
		t.Fatalf("offer with a cut scan: %+v", o)
	}
	move("big", pw, http.StatusConflict, agents.MoveIncomplete)
	if body := move("gone", pw, http.StatusNotFound, ""); code(body) != api.CodeStackNotFound {
		t.Errorf("a stack that is not there: %s", body)
	}
	if head() != before {
		t.Fatal("a refused move wrote the repository")
	}

	var out struct {
		Commit string `json:"commit"`
	}
	if err := json.Unmarshal([]byte(move("app", pw, http.StatusOK, "")), &out); err != nil || out.Commit == "" {
		t.Fatalf("move: %+v %v", out, err)
	}
	snap := p.repo.Head()
	read := func(path string) []byte {
		t.Helper()
		b, err := snap.ReadFile(ctx, path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		return b
	}
	if got := string(read(ownHost + "/app/compose.yaml")); got != strings.Replace(compose, canary, "${POSTGRES_PASSWORD}", 1) {
		t.Errorf("compose.yaml in the repository:\n%s", got)
	}
	env := read(ownHost + "/app/.env")
	if !secrets.Encrypted(env) || strings.Contains(string(env), canary) {
		t.Fatalf(".env not encrypted:\n%s", env)
	}
	values, err := p.secrets.EnvValues(ctx, env)
	if err != nil || values["POSTGRES_PASSWORD"] != canary || values["TZ"] != "Europe/Berlin" || len(values) != 2 {
		t.Errorf(".env: %v %v", len(values), err)
	}
	c, err := rosdockyml.FromFiles(map[string]string{rosdockyml.AgentPath(ownHost): string(read(rosdockyml.AgentPath(ownHost)))})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Moved(ownHost, "app", "compose.yaml"); !slices.Equal(got, []string{"POSTGRES_PASSWORD"}) {
		t.Errorf("moved_secrets: %v", got)
	}
	// The file of the host still holds the value: with it filled in, it is the same.
	var one api.StackPage
	getJSON(t, p.handler, cookie, "/api/stacks/"+ownHost+"/app", &one)
	for _, f := range one.Stack.Files {
		if f.Path == "compose.yaml" && (f.State != "same" || !f.Moved) {
			t.Errorf("compose.yaml after the move: %+v", f)
		}
	}
	// Moved once, the line holds ${NAME}: nothing to move any more.
	if o := offer("app", "compose.yaml", "5"); o.Movable {
		t.Errorf("offer after the move: %+v", o)
	}
	move("app", pw, http.StatusConflict, agents.MoveUsed)

	// D-165: the YAML file that a container reads moves too; rosdock fills it in when it deploys.
	post("/api/stacks/"+ownHost+"/cfg/adopt", api.AdoptInput{Paths: []string{".env"}}, http.StatusOK)
	if o := offer("cfg", "conf/app.yml", "3"); !o.Movable || !o.OnDeploy || o.Name != "POSTGRES_PASSWORD" {
		t.Fatalf("offer of a config file: %+v", o)
	}
	if o := offer("app", "compose.yaml", "5"); o.OnDeploy {
		t.Errorf("a Compose file is filled in by Compose: %+v", o)
	}
	move("cfg", api.MoveInput{Path: "conf/app.yml", Line: 3, Name: "POSTGRES_PASSWORD"}, http.StatusOK, "")
	if b, err := p.repo.Head().ReadFile(ctx, ownHost+"/cfg/conf/app.yml"); err != nil || string(b) != "# settings\ndatabase:\n  POSTGRES_PASSWORD: ${POSTGRES_PASSWORD}\n" {
		t.Errorf("conf/app.yml after the move: %q %v", b, err)
	}

	entries, _, err := p.audit.Query(ctx, audit.Filter{Code: audit.StackSecretMoved})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[1].Params["stack"] != "app" || entries[1].Params["file"] != "compose.yaml" || entries[1].Params["name"] != "POSTGRES_PASSWORD" || entries[1].Commit != out.Commit || entries[0].Params["file"] != "conf/app.yml" {
		t.Errorf("audit: %+v", entries)
	}
	if strings.Contains(answers.String(), canary) {
		t.Error("an answer holds the secret")
	}
}
