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

// D-163: a password of a Compose file goes encrypted into the .env of its stack, and the Compose
// file in the repository gets ${NAME} in its place.
func TestMoveSecretAPI(t *testing.T) {
	needPrograms(t, "ROSDOCK_TEST_GITLEAKS", "ROSDOCK_TEST_SOPS")
	const canary = "canary-pw-7d2f9b"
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
	write("taken/compose.yaml", compose)
	write("taken/.env", "POSTGRES_PASSWORD=other\n")
	write("used/compose.yaml", compose+"  web:\n    image: nginx\n    environment:\n      PW: ${POSTGRES_PASSWORD:-x}\n")
	// The same password in a healthcheck, which gitleaks does not name.
	write("again/compose.yaml", compose+"    healthcheck:\n      test: [\"CMD\", \"pg_isready\", \"--password="+canary+"\"]\n")
	write("envfile/compose.yaml", compose+"    env_file: .env\n")
	// A Compose file that stays on the host: Compose reads it too, rosdock cannot check it.
	write("hostonly/compose.yaml", compose)
	write("hostonly/compose.override.yaml", "services:\n  db:\n    env_file: .env\n")
	write("flow/compose.yaml", "services:\n  db:\n    image: postgres\n    environment: {POSTGRES_PASSWORD: "+canary+"}\n")
	// D-165: YAML files that a container reads, in a subfolder; one refers to the name itself,
	// and a JSON file is not moved out of yet.
	const cfgCanary = "canary-cfg-3k9q2w"
	const cfgCompose = "services:\n  app:\n    image: nginx\n    volumes:\n      - ./conf/app.yml:/etc/app.yml:ro\n"
	const cfgFile = "# settings\ndatabase:\n  POSTGRES_PASSWORD: " + cfgCanary + "\n"
	write("cfg/compose.yaml", cfgCompose)
	write("cfg/conf/app.yml", cfgFile)
	write("cfg/.env", "TZ=UTC\n")
	write("cfgused/compose.yaml", cfgCompose)
	write("cfgused/conf/app.yml", cfgFile+"  url: postgres://app:${APP_DB_PW}@db/app\n")
	write("cfgjson/compose.yaml", "services:\n  app:\n    image: nginx\n    volumes:\n      - ./conf/app.json:/etc/app.json:ro\n")
	write("cfgjson/conf/app.json", "{\n  \"POSTGRES_PASSWORD\": \""+cfgCanary+"\"\n}\n")
	// So many files in one folder that the scan of the stack is cut.
	write("big/compose.yaml", compose)
	write("big/.env", "TZ=UTC\n")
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
	adopt := func(stack string, in api.AdoptInput, want int, why string) (res agents.AdoptResult) {
		t.Helper()
		b, _ := json.Marshal(in)
		w := call(p.handler, http.MethodPost, "/api/stacks/"+ownHost+"/"+stack+"/adopt", string(b),
			"Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json")
		answers.WriteString(w.Body.String())
		if w.Code != want {
			t.Fatalf("adopt %s %+v: %d %s, want %d", stack, in, w.Code, w.Body, want)
		}
		if why != "" {
			var e struct {
				Error struct {
					Code   string            `json:"code"`
					Params map[string]string `json:"params"`
				} `json:"error"`
			}
			_ = json.Unmarshal(w.Body.Bytes(), &e)
			if e.Error.Code != api.CodeStacksSecret+why {
				t.Fatalf("adopt %s: %s, want %s", stack, w.Body, why)
			}
		}
		if want == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
				t.Fatal(err)
			}
		}
		return res
	}
	move := map[string][]agents.MoveChoice{"compose.yaml": {{Line: 5, Name: "POSTGRES_PASSWORD"}}}
	head := func() string {
		if h := p.repo.Head(); h != nil {
			return h.Commit
		}
		return ""
	}

	// The finding names the value that can move, and without a key why it cannot yet.
	res := adopt("app", api.AdoptInput{Paths: []string{"compose.yaml"}}, http.StatusOK, "")
	if len(res.Leaks) != 1 || !res.Leaks[0].Movable || res.Leaks[0].Name != "POSTGRES_PASSWORD" || res.Leaks[0].Line != 5 || res.MoveWhy != secrets.EnvNoKey {
		t.Fatalf("leaks: %+v", res)
	}
	before := head()
	adopt("app", api.AdoptInput{Paths: []string{"compose.yaml"}, Secrets: move}, http.StatusConflict, agents.MoveNoKey)
	if head() != before {
		t.Fatal("written without a key")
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
	before = head()
	// The .env of the host must come too, or the one in the repository would hold only the moved value.
	adopt("app", api.AdoptInput{Paths: []string{"compose.yaml"}, Secrets: move}, http.StatusConflict, agents.MoveNeedsEnv)
	// A name that the .env has with another value, or that a Compose file uses already, is refused.
	adopt("taken", api.AdoptInput{Paths: []string{"compose.yaml", ".env"}, Secrets: move}, http.StatusConflict, agents.MoveTaken)
	adopt("used", api.AdoptInput{Paths: []string{"compose.yaml"}, Secrets: move}, http.StatusConflict, agents.MoveUsed)
	// Found by the security review: the password stays readable at another place, a service reads
	// the .env into its container, and a flow mapping would not parse with ${NAME} in it.
	adopt("again", api.AdoptInput{Paths: []string{"compose.yaml"}, Secrets: move}, http.StatusConflict, agents.MoveElsewhere)
	adopt("hostonly", api.AdoptInput{Paths: []string{"compose.yaml"}, Secrets: move}, http.StatusConflict, agents.MoveHostOnly)
	// A scan that could not list all files of the stack may miss what Compose reads.
	if res := adopt("big", api.AdoptInput{Paths: []string{"compose.yaml"}}, http.StatusOK, ""); len(res.Leaks) != 1 || res.MoveWhy != agents.MoveIncomplete {
		t.Errorf("cut scan: %+v", res)
	}
	adopt("big", api.AdoptInput{Paths: []string{"compose.yaml", ".env"}, Secrets: move}, http.StatusConflict, agents.MoveIncomplete)
	if res := adopt("envfile", api.AdoptInput{Paths: []string{"compose.yaml"}}, http.StatusOK, ""); len(res.Leaks) != 1 || res.Leaks[0].Movable {
		t.Errorf("env_file offered: %+v", res.Leaks)
	}
	adopt("envfile", api.AdoptInput{Paths: []string{"compose.yaml"}, Secrets: move}, http.StatusConflict, agents.MoveEnvFile)
	flowMove := map[string][]agents.MoveChoice{"compose.yaml": {{Line: 4, Name: "POSTGRES_PASSWORD"}}}
	if res := adopt("flow", api.AdoptInput{Paths: []string{"compose.yaml"}}, http.StatusOK, ""); len(res.Leaks) != 1 || res.Leaks[0].Movable {
		t.Errorf("flow offered: %+v", res.Leaks)
	}
	adopt("flow", api.AdoptInput{Paths: []string{"compose.yaml"}, Secrets: flowMove}, http.StatusConflict, agents.MoveNoSpot)
	// A line without a value of its own.
	adopt("app", api.AdoptInput{Paths: []string{"compose.yaml", ".env"}, Secrets: map[string][]agents.MoveChoice{"compose.yaml": {{Line: 2, Name: "DB"}}}},
		http.StatusConflict, agents.MoveNoSpot)
	// Only Compose files taken over, and names such as DB_PASSWORD.
	for _, in := range []api.AdoptInput{
		{Paths: []string{".env"}, Secrets: map[string][]agents.MoveChoice{".env": {{Line: 1, Name: "TZ"}}}},
		{Paths: []string{".env"}, Secrets: move},
		{Paths: []string{"compose.yaml"}, Secrets: map[string][]agents.MoveChoice{"compose.yaml": {{Line: 5, Name: "a b"}}}},
		{Paths: []string{"compose.yaml"}, Secrets: map[string][]agents.MoveChoice{"compose.yaml": {{Line: 5, Name: "A"}, {Line: 5, Name: "B"}}}},
		{Paths: []string{"compose.yaml"}, Secrets: map[string][]agents.MoveChoice{"compose.yaml": {}}},
	} {
		adopt("app", in, http.StatusBadRequest, "")
	}
	if head() != before {
		t.Fatal("a refused move wrote the repository")
	}

	res = adopt("app", api.AdoptInput{Paths: []string{"compose.yaml", ".env"}, Secrets: move}, http.StatusOK, "")
	if res.Commit == "" || len(res.Leaks) != 0 || !slices.Equal(res.Moved, []agents.MovedSecret{{Path: "compose.yaml", Name: "POSTGRES_PASSWORD"}}) {
		t.Fatalf("moved: %+v", res)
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
	// On the host the value still stands in the file: with it filled in, the file is the same.
	var one api.StackPage
	getJSON(t, p.handler, cookie, "/api/stacks/"+ownHost+"/app", &one)
	for _, f := range one.Stack.Files {
		if f.Path == "compose.yaml" && (f.State != "same" || !f.Moved) {
			t.Errorf("compose.yaml after the move: %+v", f)
		}
	}
	if one.Stack.State != "in-sync" {
		t.Errorf("app after the move: %+v", one.Stack)
	}

	// D-165: a YAML file that a container reads, in a subfolder. rosdock fills the value in when
	// it deploys, so the answer says so; a file that refers to the name itself, and a JSON file,
	// are refused.
	cfgPaths := []string{"compose.yaml", "conf/app.yml", ".env"}
	cfgMove := map[string][]agents.MoveChoice{"conf/app.yml": {{Line: 3, Name: "POSTGRES_PASSWORD"}}}
	if res := adopt("cfg", api.AdoptInput{Paths: cfgPaths}, http.StatusOK, ""); len(res.Leaks) != 1 || !res.Leaks[0].Movable || !res.Leaks[0].OnDeploy ||
		res.Leaks[0].Path != "conf/app.yml" || res.Leaks[0].Name != "POSTGRES_PASSWORD" {
		t.Fatalf("config file: %+v", res.Leaks)
	}
	// A name the file refers to itself: rosdock would fill the value in there too.
	adopt("cfgused", api.AdoptInput{Paths: []string{"compose.yaml", "conf/app.yml"},
		Secrets: map[string][]agents.MoveChoice{"conf/app.yml": {{Line: 3, Name: "APP_DB_PW"}}}}, http.StatusConflict, agents.MoveUsed)
	if res := adopt("cfgjson", api.AdoptInput{Paths: []string{"compose.yaml", "conf/app.json"}}, http.StatusOK, ""); len(res.Leaks) != 1 || res.Leaks[0].Movable {
		t.Errorf("JSON offered: %+v", res.Leaks)
	}
	adopt("cfgjson", api.AdoptInput{Paths: []string{"compose.yaml", "conf/app.json"},
		Secrets: map[string][]agents.MoveChoice{"conf/app.json": {{Line: 2, Name: "POSTGRES_PASSWORD"}}}}, http.StatusBadRequest, "")
	res = adopt("cfg", api.AdoptInput{Paths: cfgPaths, Secrets: cfgMove}, http.StatusOK, "")
	if res.Commit == "" || len(res.Leaks) != 0 || !slices.Equal(res.Moved, []agents.MovedSecret{{Path: "conf/app.yml", Name: "POSTGRES_PASSWORD"}}) {
		t.Fatalf("config moved: %+v", res)
	}
	snap = p.repo.Head()
	if got := string(read(ownHost + "/cfg/conf/app.yml")); got != strings.Replace(cfgFile, cfgCanary, "${POSTGRES_PASSWORD}", 1) {
		t.Errorf("conf/app.yml in the repository:\n%s", got)
	}
	if values, err := p.secrets.EnvValues(ctx, read(ownHost+"/cfg/.env")); err != nil || values["POSTGRES_PASSWORD"] != cfgCanary || values["TZ"] != "UTC" {
		t.Errorf("cfg/.env: %d %v", len(values), err)
	}
	var cfg api.StackPage
	getJSON(t, p.handler, cookie, "/api/stacks/"+ownHost+"/cfg", &cfg)
	for _, f := range cfg.Stack.Files {
		if f.Path == "conf/app.yml" && (f.State != "same" || !f.Moved) {
			t.Errorf("conf/app.yml after the move: %+v", f)
		}
	}
	if cfg.Stack.State != "in-sync" {
		t.Errorf("cfg after the move: %+v", cfg.Stack)
	}
	// A Compose file taken over later that refers to the name moved out of conf/app.yml: Compose
	// would fill the password in there, for another service (security review of D-165).
	write("cfg/compose.override.yaml", "services:\n  other:\n    image: nginx\n    environment:\n      OTHER_SETTING: ${POSTGRES_PASSWORD}\n")
	if w := call(p.handler, http.MethodPost, "/api/hosts/"+ownHost+"/stacks/scan", "", "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf); w.Code != http.StatusNoContent {
		t.Fatalf("scan: %d %s", w.Code, w.Body)
	}
	adopt("cfg", api.AdoptInput{Paths: []string{"compose.override.yaml"}}, http.StatusConflict, agents.MoveUsed)

	// The .env of the host taken over again keeps the value that compose.yaml still needs.
	write("app/.env", "TZ=UTC\n")
	write("app/compose.override.yaml", "services:\n  db:\n    environment:\n      OTHER: zz-pw-91k3\n")
	if w := call(p.handler, http.MethodPost, "/api/hosts/"+ownHost+"/stacks/scan", "", "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf); w.Code != http.StatusNoContent {
		t.Fatalf("scan: %d %s", w.Code, w.Body)
	}
	// While the .env holds a moved value, no file taken over later may read it, also without a move.
	write("app/compose.extra.yaml", "services:\n  w:\n    image: nginx\n    env_file: .env\n")
	if w := call(p.handler, http.MethodPost, "/api/hosts/"+ownHost+"/stacks/scan", "", "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf); w.Code != http.StatusNoContent {
		t.Fatalf("scan: %d %s", w.Code, w.Body)
	}
	adopt("app", api.AdoptInput{Paths: []string{"compose.extra.yaml"}}, http.StatusConflict, agents.MoveEnvFile)
	// A name that compose.yaml in the repository uses for its moved value is not free for another.
	adopt("app", api.AdoptInput{Paths: []string{"compose.override.yaml"},
		Secrets: map[string][]agents.MoveChoice{"compose.override.yaml": {{Line: 4, Name: "POSTGRES_PASSWORD"}}}}, http.StatusConflict, agents.MoveUsed)
	if res = adopt("app", api.AdoptInput{Paths: []string{".env"}}, http.StatusOK, ""); res.Commit == "" {
		t.Fatalf(".env again: %+v", res)
	}
	snap = p.repo.Head()
	if values, err = p.secrets.EnvValues(ctx, read(ownHost+"/app/.env")); err != nil || values["POSTGRES_PASSWORD"] != canary || values["TZ"] != "UTC" {
		t.Errorf(".env again: %d %v", len(values), err)
	}
	// compose.yaml taken over again as it is on the host, with a reason: nothing is moved out of it any more.
	if res = adopt("app", api.AdoptInput{Paths: []string{"compose.yaml"}, Reasons: map[string]string{"compose.yaml": "Testwert"}}, http.StatusOK, ""); res.Commit == "" {
		t.Fatalf("compose.yaml again: %+v", res)
	}
	snap = p.repo.Head()
	// The .env still holds the value: the name stays, and no file read later may pass it on.
	if got := string(read(rosdockyml.AgentPath(ownHost))); !strings.Contains(got, "POSTGRES_PASSWORD") {
		t.Errorf("moved_secrets went while the .env holds the value:\n%s", got)
	}
	adopt("app", api.AdoptInput{Paths: []string{"compose.extra.yaml"}}, http.StatusConflict, agents.MoveEnvFile)
	// The .env of the host taken over again: no file refers to the name any more, so its value
	// does not come along, and the name goes.
	if res = adopt("app", api.AdoptInput{Paths: []string{".env"}}, http.StatusOK, ""); res.Commit == "" {
		t.Fatalf(".env once more: %+v", res)
	}
	snap = p.repo.Head()
	if values, err = p.secrets.EnvValues(ctx, read(ownHost+"/app/.env")); err != nil || values["POSTGRES_PASSWORD"] != "" || values["TZ"] != "UTC" {
		t.Errorf(".env once more: %d %v", len(values), err)
	}
	if got := string(read(rosdockyml.AgentPath(ownHost))); strings.Contains(got, "app/compose.yaml:\n      -") || !strings.Contains(got, "cfg/conf/app.yml") {
		t.Errorf("moved_secrets of app stayed, or those of cfg went:\n%s", got)
	}
	if res = adopt("app", api.AdoptInput{Paths: []string{"compose.extra.yaml"}}, http.StatusOK, ""); res.Commit == "" {
		t.Fatalf("compose.extra.yaml without moved values: %+v", res)
	}

	entries, _, err := p.audit.Query(ctx, audit.Filter{Code: audit.StackAdopted})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 6 || entries[0].Params["moved"] != "0" || entries[len(entries)-1].Params["moved"] != "1" || entries[len(entries)-2].Params["moved"] != "1" {
		t.Errorf("audit: %+v", entries)
	}
	if strings.Contains(answers.String(), canary) || strings.Contains(answers.String(), cfgCanary) {
		t.Error("an answer holds the secret")
	}
}
