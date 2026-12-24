package agents

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/safefs"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/store"
)

const (
	nas = "nas.example.org"
	pi  = "pi.example.org"
)

// deployEnv is a registry with a repository and a data directory, and an agent that can deploy.
type deployEnv struct {
	r    *Registry
	db   *store.DB
	repo *repo.Repo
	data string
	clk  *clock
	mode string // what EnvMode says
}

// fakeEncrypted marks a file as encrypted for the tests: the fake Plain removes the line.
const fakeEncrypted = "sops_version=3.13.3\n"

func deployRegistry(t *testing.T) *deployEnv {
	t.Helper()
	g, err := exec.LookPath("git")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("git is required in CI")
		}
		t.Skip("git not found")
	}
	ctx, cancel := context.WithCancel(context.Background())
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e := &deployEnv{clk: &clock{now: t0}, data: filepath.Join(t.TempDir(), "data"), mode: "plaintext"}
	if e.db, err = store.Open(ctx, e.data, log); err != nil {
		t.Fatal(err)
	}
	if e.repo, err = repo.Open(ctx, repo.Options{GitPath: g, DataDir: e.data, Branch: "main", Log: log}); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { e.repo.Run(ctx); close(done) }()
	for _, name := range []string{nas, pi} {
		key, _ := protocol.NewPrivateKey(protocol.NewSeed())
		if err := e.db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`INSERT INTO agents (name, created, created_by, key_id, public_key, enrolled, reach_state, reach_since, last_contact)
				VALUES (?, ?, 'test', ?, ?, ?, 'connected', ?, ?)`, name, store.Time(t0), key.Public().ID().String(), key.Public().String(),
				store.Time(t0), store.Time(t0), store.Time(t0))
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	d, err := safefs.Open(e.data)
	if err != nil {
		t.Fatal(err)
	}
	e.r, err = New(ctx, Options{DB: e.db, Audit: audit.New(e.db, log), Log: log, HostName: "rosdock.example.org", Repo: e.repo,
		StaleAfter: 2 * time.Minute, DeadAfter: 5 * time.Minute, Now: e.clk.Now, Data: d, DataPath: e.data,
		Deploy: DeployOptions{
			Plain: func(_ context.Context, b []byte) ([]byte, error) {
				return bytes.ReplaceAll(b, []byte(fakeEncrypted), nil), nil
			},
			EnvMode: func(context.Context) string { return e.mode },
		}})
	if err != nil {
		t.Fatal(err)
	}
	e.setDeploy(protocol.DeployReady)
	t.Cleanup(func() {
		e.r.Close()
		cancel()
		<-done
		_ = d.Close()
		_ = e.db.Close()
	})
	return e
}

func (e *deployEnv) setDeploy(state string) {
	e.r.mu.Lock()
	e.r.byName[nas].deploy = state
	e.r.byName[pi].deploy = protocol.DeployReady
	e.r.mu.Unlock()
}

// heard sets when the server last heard of host: an agent counts as connected for a moment.
func (e *deployEnv) heard(host string, at time.Time) {
	e.r.mu.Lock()
	e.r.byName[host].lastContact = at
	e.r.mu.Unlock()
}

// commit writes files (executable when the name ends in ".sh") and removes those with an empty
// content.
func (e *deployEnv) commit(t *testing.T, files map[string]string) string {
	t.Helper()
	edit := repo.Edit{Write: map[string]repo.File{}, Subject: "test"}
	for p, c := range files {
		if c == "" {
			edit.Delete = append(edit.Delete, p)
			continue
		}
		edit.Write[p] = repo.File{Data: []byte(c), Executable: strings.HasSuffix(p, ".sh")}
	}
	c, err := e.repo.Commit(context.Background(), repo.Change{Action: "test", Author: "rosdock-user", Trigger: "rosdock-user",
		Build: func(context.Context, *repo.Snapshot) (repo.Edit, error) { return edit, nil }})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := rosdockyml.Load(context.Background(), e.repo.At(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	e.r.SetConfig(cfg)
	return c
}

func (e *deployEnv) deploy(stack, commit string) (string, error) {
	return e.r.Deploy(context.Background(), DeployRequest{Host: nas, Stack: stack, Commit: commit, Actor: "rosdock-user"})
}

func (e *deployEnv) job(t *testing.T, id string) *job {
	t.Helper()
	e.r.mu.Lock()
	defer e.r.mu.Unlock()
	j := e.r.jobs[id]
	if j == nil {
		t.Fatalf("no job %s", id)
	}
	return j
}

func (e *deployEnv) status(id string) string {
	e.r.mu.Lock()
	defer e.r.mu.Unlock()
	return e.r.jobs[id].status
}

func sum(s string) string {
	b := sha256.Sum256([]byte(s))
	return hex.EncodeToString(b[:])
}

const composeText = "services:\n  app:\n    image: nginx\n"

// The server refuses a deploy before it stores anything: a request out of form, a host that
// cannot deploy, a stack with a job open, and files it must not or cannot send (D-183, 6.8).
func TestDeployRefusals(t *testing.T) {
	e := deployRegistry(t)
	good := e.commit(t, map[string]string{nas + "/shop/compose.yaml": composeText})
	code := func(err error) string {
		var de *DeployError
		if errors.As(err, &de) {
			return de.Code
		}
		return "no deploy error: " + errMsg(err)
	}
	many := map[string]string{}
	for i := range protocol.MaxPayloadFiles + 1 {
		many[fmt.Sprintf("f%03d.txt", i)] = "x\n"
	}
	// Each case is a stack of its own; the files are those of the stack besides a compose.yaml.
	for stack, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"many":     {many, CodeDeployTooLarge},
		"include":  {map[string]string{"compose.yaml": "include: [../shop/compose.yaml]\n"}, protocol.ResultComposeRefused},
		"envopt":   {map[string]string{".env": "COMPOSE_REMOVE_ORPHANS=true\n"}, CodeDeployEnv},
		"badfiles": {map[string]string{"_rosdock.yml": "files:\n  a.conf: {mode: \"0999\"}\n"}, CodeDeploySettings},
		"nolist":   {map[string]string{"_rosdock.yml": "compose_files: [main.yaml]\n"}, CodeDeployComposeFile},
		"novalue":  {map[string]string{"conf/app.yml": "pw: ${DB_PW}\n", ".env": "OTHER=1\n"}, CodeDeployValueMissing},
	} {
		files := map[string]string{nas + "/" + stack + "/compose.yaml": composeText}
		for p, v := range c.files {
			files[nas+"/"+stack+"/"+p] = v
		}
		if stack == "novalue" {
			files[nas+"/_rosdock.yml"] = "moved_secrets:\n  novalue/conf/app.yml: [DB_PW]\n"
		}
		commit := e.commit(t, files)
		if _, err := e.deploy(stack, commit); code(err) != c.want {
			t.Errorf("%s: %v, want %s", stack, err, c.want)
		}
	}
	if _, err := e.deploy("missing", good); code(err) != CodeDeployNotInRepo {
		t.Errorf("a stack not in the repository: %v", err)
	}
	e.mode = "encrypted"
	plainEnv := e.commit(t, map[string]string{nas + "/shop/compose.yaml": composeText, nas + "/shop/.env": "A=1\n"})
	if _, err := e.deploy("shop", plainEnv); code(err) != CodeDeployNotEncrypted {
		t.Errorf("a plain .env in mode encrypted: %v", err)
	}
	e.mode = "plaintext"
	if _, err := e.deploy("shop", strings.Repeat("ab", 20)); code(err) != CodeDeployCommit {
		t.Errorf("unknown commit: %v", err)
	}
	for _, q := range []DeployRequest{{Host: nas, Stack: "shop", Commit: "x", Actor: "a"}, {Host: nas, Stack: "../x", Commit: good, Actor: "a"},
		{Host: nas, Stack: "shop", Commit: good}, {Host: nas, Stack: "shop", Commit: good, Actor: "a", Allowed: []protocol.Access{{Service: "app", Kind: "root"}}},
		{Host: nas, Stack: "shop", Commit: good, Actor: "a", Overwrite: []protocol.Overwrite{{Path: "../x", SHA256: sum("")}}},
		{Host: nas, Stack: "shop", Commit: good, Actor: "a", Overwrite: []protocol.Overwrite{{Path: "compose.yaml", SHA256: sum("")}, {Path: "compose.yaml", SHA256: sum("a")}}}} {
		if _, err := e.r.Deploy(context.Background(), q); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", q, err)
		}
	}
	// A file to overwrite that the stack does not have at the commit: refused before the job, with
	// its path, not later as a payload the host refuses.
	var de *DeployError
	gone := DeployRequest{Host: nas, Stack: "shop", Commit: good, Actor: "a", Overwrite: []protocol.Overwrite{{Path: "app.conf", SHA256: sum("")}}}
	if _, err := e.r.Deploy(context.Background(), gone); !errors.As(err, &de) || de.Code != CodeDeployOverwrite || de.Params["path"] != "app.conf" {
		t.Errorf("a file to overwrite that the stack does not have: %v", err)
	}
	if _, err := e.r.Deploy(context.Background(), DeployRequest{Host: "other.example.org", Stack: "shop", Commit: good, Actor: "a"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown host: %v", err)
	}
	var ce *CannotDeployError
	e.setDeploy(protocol.DeployReadOnly)
	if _, err := e.deploy("shop", good); !errors.As(err, &ce) || ce.State != protocol.DeployReadOnly || CodeOf(err) != "deploy.read_only" {
		t.Errorf("read-only host: %v", err)
	}
	e.setDeploy("")
	if _, err := e.deploy("shop", good); !errors.As(err, &ce) || CodeOf(err) != "agent.too_old" {
		t.Errorf("old agent: %v", err)
	}
	e.setDeploy(protocol.DeployReady)
	if n := jobCount(t, e.db); n != 0 {
		t.Fatalf("%d jobs stored by refusals", n)
	}
	if _, err := e.deploy("shop", good); err != nil {
		t.Fatal(err)
	}
	if _, err := e.deploy("shop", good); !errors.Is(err, ErrStackBusy) || CodeOf(err) != "stack.busy" {
		t.Errorf("second deploy of the stack: %v", err)
	}
	if n := jobCount(t, e.db); n != 1 {
		t.Errorf("%d jobs, want 1", n)
	}
}

func errMsg(err error) string {
	if err == nil {
		return "nil"
	}
	return err.Error()
}

func jobCount(t *testing.T, db *store.DB) int {
	t.Helper()
	var n int
	if err := db.Read().QueryRow(`SELECT count(*) FROM jobs`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The queue lets as many deploys run as queue.max_parallel says, in the order they came; the
// next gets its place when one ends, with its expiry counted from then. A success becomes the
// last deploy of the stack, with the access its services got.
func TestDeployQueue(t *testing.T) {
	e := deployRegistry(t)
	c := e.commit(t, map[string]string{"_rosdock.yml": "queue:\n  max_parallel: 1\n", nas + "/a/compose.yaml": composeText, nas + "/b/compose.yaml": composeText})
	ida, err := e.deploy("a", c)
	if err != nil {
		t.Fatal(err)
	}
	idb, err := e.deploy("b", c)
	if err != nil {
		t.Fatal(err)
	}
	if e.status(ida) != jobReady || e.status(idb) != jobQueued {
		t.Fatalf("statuses: %s %s", e.status(ida), e.status(idb))
	}
	jobs := e.r.offer(context.Background(), e.r.byName[nas])
	if len(jobs) != 1 || jobs[0].ID != ida || jobs[0].Class != protocol.ClassQueued || jobs[0].Stack != "a" {
		t.Fatalf("offered: %+v", jobs)
	}
	var p protocol.DeployParams
	if err := jobs[0].DecodeParams(&p); err != nil || p.Commit != c {
		t.Fatalf("params: %+v %v", p, err)
	}
	e.clk.set(t0.Add(time.Hour))
	e.heard(nas, e.clk.Now())
	access := []protocol.Access{{Service: "app", Kind: protocol.AccessBind, Detail: "/srv"}}
	data, _ := json.Marshal(protocol.DeployData{Written: 1, Access: access})
	if !e.r.finish(context.Background(), e.job(t, ida), protocol.JobResult{Job: ida, Status: protocol.JobSucceeded, Data: data}) {
		t.Fatal("result refused")
	}
	if e.status(idb) != jobReady || !e.job(t, idb).desc.ExpiresAt().Equal(t0.Add(time.Hour+QueuedJobExpiry)) {
		t.Fatalf("the next deploy: %s %s", e.status(idb), e.job(t, idb).desc.Expires)
	}
	last, got, err := e.r.LastDeploy(context.Background(), nas, "a")
	if err != nil || last != c || len(got) != 1 || got[0] != access[0] {
		t.Fatalf("last deploy: %q %+v %v", last, got, err)
	}
	// A failed deploy keeps its data (why it failed) and is no last deploy.
	data, _ = json.Marshal(protocol.DeployData{Conflicts: []protocol.Conflict{{Path: "compose.yaml", SHA256: sum("x")}}})
	if !e.r.finish(context.Background(), e.job(t, idb), protocol.JobResult{Job: idb, Status: protocol.JobFailed, Code: protocol.ResultChangedOnHost, Data: data}) {
		t.Fatal("failed result refused")
	}
	if j := e.job(t, idb); j.result == nil || len(j.result.Data) == 0 {
		t.Error("the data of the failure was dropped")
	}
	if last, _, _ := e.r.LastDeploy(context.Background(), nas, "b"); last != "" {
		t.Errorf("a failure became the last deploy: %s", last)
	}
	var status, code string
	if err := e.db.Read().QueryRow(`SELECT status, result_code FROM jobs WHERE id = ?`, idb).Scan(&status, &code); err != nil ||
		status != protocol.JobFailed || code != protocol.ResultChangedOnHost {
		t.Fatalf("stored: %s %s %v", status, code, err)
	}
}

// The payload holds the files as the host needs them (5.9, D-165, D-177): the .env decrypted and
// secret, a script executable, the values rosdock moved out of a configuration file filled in
// (those of a Compose file Compose fills in), owner and mode of files, and the checksum the host
// should still have: for a stack never deployed, the content it had before the takeover; after a
// deploy, the content of that deploy.
func TestPayloadOf(t *testing.T) {
	e := deployRegistry(t)
	const (
		digits = "0123456789"
		pw     = "pw-" + digits
		key    = "key-" + digits
		appIn  = "db:\n  password: ${DB_PW}\n"
		cmpIn  = "services:\n  app:\n    image: nginx\n    environment: {KEY: \"${API_KEY}\"}\n"
	)
	env := "DB_PW=" + pw + "\nAPI_KEY=" + key + "\n"
	c1 := e.commit(t, map[string]string{
		nas + "/shop/compose.yaml":   cmpIn,
		nas + "/shop/conf/app.yml":   appIn,
		nas + "/shop/.env":           env + fakeEncrypted,
		nas + "/shop/run.sh":         "#!/bin/sh\n",
		nas + "/shop/_rosdock.yml":   "files:\n  conf/app.yml: {mode: \"0400\", owner: \"1000:1001\"}\n  gone.txt: {mode: \"0600\"}\n",
		nas + "/_rosdock.yml":        "moved_secrets:\n  shop/conf/app.yml: [DB_PW]\n  shop/compose.yaml: [API_KEY]\n",
		nas + "/shop/.rosdockignore": "data/\n",
	})
	pl := e.payload(t, c1)
	files := map[string]protocol.PayloadFile{}
	for _, f := range pl.Files {
		files[f.Path] = f
	}
	if len(files) != 4 {
		t.Fatalf("files: %v", pl.Files)
	}
	if f := files[".env"]; string(f.Content) != env || !f.Secret || f.Mode != 0o600 || f.Base != "" {
		t.Errorf(".env: %+v", f)
	}
	if f := files["run.sh"]; f.Mode != 0o755 || f.Secret {
		t.Errorf("run.sh: %+v", f)
	}
	filledApp := strings.Replace(appIn, "${DB_PW}", pw, 1)
	if f := files["conf/app.yml"]; string(f.Content) != filledApp || f.Mode != 0o600 || f.Base != "" || f.Attr == nil || f.Attr.Mode != 0o400 ||
		f.Attr.UID == nil || f.Attr.GID == nil || *f.Attr.UID != 1000 || *f.Attr.GID != 1001 {
		t.Errorf("conf/app.yml: %+v %+v", f, f.Attr)
	}
	// Compose fills the Compose file; on the host it held the value before the takeover.
	if f := files["compose.yaml"]; string(f.Content) != cmpIn || f.Base != sum(strings.Replace(cmpIn, "${API_KEY}", key, 1)) {
		t.Errorf("compose.yaml: %q base %s", f.Content, f.Base)
	}
	if pl.Commit != c1 || pl.Allowed != nil || pl.Overwrite != nil {
		t.Errorf("payload: %+v", pl)
	}
	// A comparison hides the values of the .env (O-17).
	if x, err := e.r.render(context.Background(), nas, "shop", c1, renderDeploy); err != nil || !slices.Contains(x.secrets, key) || !slices.Contains(x.secrets, pw) ||
		!slices.Equal(slices.Sorted(slices.Values(x.moved)), []string{key, pw}) {
		t.Errorf("secrets: %v", err)
	}
	// After a deploy of c1, the next deploy expects what c1 wrote.
	e.r.recordDeploy(context.Background(), &job{agent: nas, desc: protocol.Job{ID: "01000000-0000-7000-8000-000000000001", Stack: "shop"}, deploy: &deployJob{commit: c1}, actor: "x"}, nil)
	c2 := e.commit(t, map[string]string{nas + "/shop/conf/app.yml": "db:\n  password: ${DB_PW}\n  port: 5432\n", nas + "/shop/new.txt": "new\n"})
	files = map[string]protocol.PayloadFile{}
	for _, f := range e.payload(t, c2).Files {
		files[f.Path] = f
	}
	if f := files["compose.yaml"]; f.Base != "" {
		t.Errorf("compose.yaml after a deploy: base %s", f.Base)
	}
	if f := files["conf/app.yml"]; f.Base != sum(filledApp) {
		t.Errorf("conf/app.yml after a deploy: base %s", f.Base)
	}
	if f := files["new.txt"]; f.Base != "" {
		t.Errorf("new.txt: base %s", f.Base)
	}
	// A secret file cannot be given to group or others.
	for _, p := range []string{".env", "conf/app.yml"} { // the second holds values of the .env
		c3 := e.commit(t, map[string]string{nas + "/shop/_rosdock.yml": "files:\n  " + p + ": {mode: \"0640\"}\n"})
		if _, err := e.r.payloadOf(context.Background(), &job{agent: nas, desc: protocol.Job{ID: "01000000-0000-7000-8000-000000000002", Stack: "shop"},
			deploy: &deployJob{commit: c3}}); CodeOf(err) != CodeDeploySettings {
			t.Errorf("%s readable for the group: %v", p, err)
		}
	}
}

func (e *deployEnv) payload(t *testing.T, commit string) protocol.Payload {
	t.Helper()
	pl, err := e.r.payloadOf(context.Background(), &job{agent: nas, desc: protocol.Job{ID: "01000000-0000-7000-8000-00000000000a", Stack: "shop"},
		deploy: &deployJob{commit: commit}})
	if err != nil {
		t.Fatal(err)
	}
	return pl
}

// The log keeps every part once and in order, notes parts that never came, stops at its limit
// with a note, and is compressed when the job ends; the start compresses the logs of jobs it
// ended, and the cleanup of old jobs takes their logs along.
func TestJobLogFile(t *testing.T) {
	e := deployRegistry(t)
	c := e.commit(t, map[string]string{nas + "/shop/compose.yaml": composeText})
	id, err := e.deploy("shop", c)
	if err != nil {
		t.Fatal(err)
	}
	j := e.job(t, id)
	part := func(seq uint64, text string) {
		t.Helper()
		if err := e.r.appendLog(j, protocol.JobLog{Job: id, Seq: seq, Stream: protocol.StreamStdout, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	part(1, "one\n")
	part(1, "one again\n")
	part(4, "four\n")
	j.log.mu.Lock()
	j.log.bytes = maxStoredLog - 10
	j.log.mu.Unlock()
	part(5, "five\n")
	part(6, "six\n")
	part(9, "nine\n") // past the limit not even a gap is noted
	e.r.endJob(context.Background(), j, protocol.JobFailed, protocol.ResultStepFailed, nil)
	got := readLog(t, filepath.Join(e.data, JobsDir, id+".log.gz"))
	want := []string{"one\n", "(2 parts of this log did not reach the server)\n", "four\n", "(the log is longer than the server keeps; the rest is left out)\n"}
	if len(got) != len(want) {
		t.Fatalf("log: %+v", got)
	}
	for i, w := range want {
		if got[i].Text != w {
			t.Errorf("line %d: %q, want %q", i, got[i].Text, w)
		}
	}
	if got[1].Stream != protocol.StreamRosdock || got[1].Seq != 2 {
		t.Errorf("gap: %+v", got[1])
	}
	var file string
	if err := e.db.Read().QueryRow(`SELECT log_file FROM jobs WHERE id = ?`, id).Scan(&file); err != nil || file != JobsDir+"/"+id+".log.gz" {
		t.Fatalf("log_file: %q %v", file, err)
	}
	// A log left by a job the start ended.
	left := "01000000-0000-7000-8000-0000000000ff"
	if err := os.WriteFile(filepath.Join(e.data, JobsDir, left+".log"), []byte(`{"seq":1}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.r.prepareLogs(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.data, JobsDir, left+".log.gz")); err != nil {
		t.Errorf("a left log was not compressed: %v", err)
	}
	// Old jobs go with their logs.
	e.clk.set(t0.AddDate(0, 0, 3))
	e.r.o.JobRetentionDays = 1
	e.r.cleanJobs(context.Background())
	if _, err := os.Stat(filepath.Join(e.data, JobsDir, id+".log.gz")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the log of an old job stayed: %v", err)
	}
}

func readLog(t *testing.T, p string) []LogEntry {
	t.Helper()
	b, err := os.ReadFile(p) // #nosec G304 -- test
	if err != nil {
		t.Fatal(err)
	}
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	var out []LogEntry
	for line := range strings.SplitSeq(strings.TrimSuffix(string(plain), "\n"), "\n") {
		var e LogEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		out = append(out, e)
	}
	return out
}

// A log that cannot be compressed stays as it is, and the job names it so.
func TestJobLogNotCompressed(t *testing.T) {
	e := deployRegistry(t)
	c := e.commit(t, map[string]string{nas + "/shop/compose.yaml": composeText})
	id, err := e.deploy("shop", c)
	if err != nil {
		t.Fatal(err)
	}
	j := e.job(t, id)
	if err := e.r.appendLog(j, protocol.JobLog{Job: id, Seq: 1, Stream: protocol.StreamStdout, Text: "one\n"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(e.data, JobsDir, id+".log.gz"), 0o700); err != nil {
		t.Fatal(err)
	}
	e.r.endJob(context.Background(), j, protocol.JobFailed, protocol.ResultStepFailed, nil)
	var file string
	if err := e.db.Read().QueryRow(`SELECT log_file FROM jobs WHERE id = ?`, id).Scan(&file); err != nil || file != JobsDir+"/"+id+".log" {
		t.Fatalf("log_file: %q %v", file, err)
	}
	if b, err := os.ReadFile(filepath.Join(e.data, JobsDir, id+".log")); err != nil || !strings.Contains(string(b), "one") { // #nosec G304 -- test
		t.Fatalf("log: %q %v", b, err)
	}
}

// The queue after a review (M-PROTO-10, M-AVAIL-01): a revoked host takes its waiting deploys
// along; a host that is not connected takes no deploy and holds no place; a waiting deploy does
// not expire while it waits; a check waits for no deploy of its stack.
func TestDeployQueueHosts(t *testing.T) {
	e := deployRegistry(t)
	c := e.commit(t, map[string]string{"_rosdock.yml": "queue:\n  max_parallel: 1\n", nas + "/a/compose.yaml": composeText,
		nas + "/b/compose.yaml": composeText, pi + "/c/compose.yaml": composeText})
	ida, err := e.deploy("a", c)
	if err != nil {
		t.Fatal(err)
	}
	idb, err := e.deploy("b", c)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.r.CheckStack(context.Background(), nas, "a", c, "rosdock-user"); !errors.Is(err, ErrStackBusy) {
		t.Errorf("a check while the stack deploys: %v", err)
	}
	// The waiting deploy does not expire; once it is ready, its time counts from then.
	e.clk.set(t0.Add(QueuedJobExpiry + time.Hour))
	e.heard(nas, e.clk.Now())
	e.r.expireJobs(context.Background())
	if e.status(ida) != jobExpired || e.status(idb) != jobReady {
		t.Fatalf("after a day: %s %s", e.status(ida), e.status(idb))
	}
	// nas goes away: a deploy for it is refused, and its ready deploy holds no place for pi.
	e.clk.set(e.clk.Now().Add(time.Minute))
	e.heard(pi, e.clk.Now())
	c2 := e.commit(t, map[string]string{nas + "/d/compose.yaml": composeText})
	if _, err := e.deploy("d", c2); !errors.Is(err, ErrUnreachable) {
		t.Errorf("a deploy for a host that is away: %v", err)
	}
	idc, err := e.r.Deploy(context.Background(), DeployRequest{Host: pi, Stack: "c", Commit: c2, Actor: "rosdock-user"})
	if err != nil {
		t.Fatal(err)
	}
	if e.status(idc) != jobReady {
		t.Errorf("pi waits behind a host that is away: %s", e.status(idc))
	}
	// Revoked: its deploys end, the waiting ones as well.
	e.heard(pi, e.clk.Now())
	c3 := e.commit(t, map[string]string{pi + "/e/compose.yaml": composeText})
	ide, err := e.r.Deploy(context.Background(), DeployRequest{Host: pi, Stack: "e", Commit: c3, Actor: "rosdock-user"})
	if err != nil {
		t.Fatal(err)
	}
	if e.status(ide) != jobQueued {
		t.Fatalf("second deploy of pi: %s", e.status(ide))
	}
	e.r.cancelJobs(context.Background(), pi)
	for _, id := range []string{idc, ide} {
		if j := e.job(t, id); j.status != jobCancelled || j.code != CodeAgentRevoked {
			t.Errorf("%s after the revocation: %s %s", id, j.status, j.code)
		}
	}
}

// A part of the log that comes after the job ended starts no new file; a start that cannot
// compress the logs it finds goes on all the same.
func TestJobLogLateAndStuck(t *testing.T) {
	e := deployRegistry(t)
	c := e.commit(t, map[string]string{nas + "/shop/compose.yaml": composeText})
	id, err := e.deploy("shop", c)
	if err != nil {
		t.Fatal(err)
	}
	j := e.job(t, id)
	if err := e.r.appendLog(j, protocol.JobLog{Job: id, Seq: 1, Stream: protocol.StreamStdout, Text: "one\n"}); err != nil {
		t.Fatal(err)
	}
	e.r.endJob(context.Background(), j, protocol.JobFailed, protocol.ResultStepFailed, nil)
	if err := e.r.appendLog(j, protocol.JobLog{Job: id, Seq: 2, Stream: protocol.StreamStdout, Text: "late\n"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.data, JobsDir, id+".log")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a late part started a new log: %v", err)
	}
	if got := readLog(t, filepath.Join(e.data, JobsDir, id+".log.gz")); len(got) != 1 || got[0].Text != "one\n" {
		t.Errorf("log: %+v", got)
	}
	for i := range 3 { // not regular files: they cannot be read
		if err := os.Mkdir(filepath.Join(e.data, JobsDir, fmt.Sprintf("01000000-0000-7000-8000-00000000010%d.log", i)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan error, 1)
	go func() { done <- e.r.prepareLogs(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("prepareLogs does not end")
	}
}

// A part the server could not write counts as not received: sent again, it is stored.
func TestJobLogWriteFailed(t *testing.T) {
	e := deployRegistry(t)
	c := e.commit(t, map[string]string{nas + "/shop/compose.yaml": composeText})
	id, err := e.deploy("shop", c)
	if err != nil {
		t.Fatal(err)
	}
	j := e.job(t, id)
	blocker := filepath.Join(e.data, JobsDir, id+".log")
	if err := os.Mkdir(blocker, 0o700); err != nil {
		t.Fatal(err)
	}
	part := protocol.JobLog{Job: id, Seq: 1, Stream: protocol.StreamStdout, Text: "one\n"}
	if err := e.r.appendLog(j, part); err == nil {
		t.Fatal("a part was taken that could not be written")
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if err := e.r.appendLog(j, part); err != nil {
		t.Fatal(err)
	}
	e.r.endJob(context.Background(), j, protocol.JobFailed, protocol.ResultStepFailed, nil)
	if got := readLog(t, filepath.Join(e.data, JobsDir, id+".log.gz")); len(got) != 1 || got[0].Text != "one\n" || got[0].Seq != 1 {
		t.Errorf("log: %+v", got)
	}
}

// A waiting deploy whose host went away takes no place: the next behind it goes.
func TestDeployQueueSkipsAbsentHost(t *testing.T) {
	e := deployRegistry(t)
	c := e.commit(t, map[string]string{"_rosdock.yml": "queue:\n  max_parallel: 1\n", nas + "/a/compose.yaml": composeText,
		nas + "/b/compose.yaml": composeText, pi + "/c/compose.yaml": composeText})
	e.heard(pi, e.clk.Now())
	ida, err := e.deploy("a", c)
	if err != nil {
		t.Fatal(err)
	}
	idc, err := e.r.Deploy(context.Background(), DeployRequest{Host: pi, Stack: "c", Commit: c, Actor: "rosdock-user"})
	if err != nil {
		t.Fatal(err)
	}
	idb, err := e.deploy("b", c)
	if err != nil {
		t.Fatal(err)
	}
	e.clk.set(t0.Add(time.Hour)) // pi went away, nas is still heard of
	e.heard(nas, e.clk.Now())
	e.r.endJob(context.Background(), e.job(t, ida), protocol.JobFailed, protocol.ResultStepFailed, nil)
	if e.status(idc) != jobQueued || e.status(idb) != jobReady {
		t.Errorf("after the first: pi %s, nas %s", e.status(idc), e.status(idb))
	}
}

// Without a repository the server takes no deploy and says why.
func TestDeployNoRepository(t *testing.T) {
	r, _ := testRegistry(t, &clock{now: t0})
	if _, err := r.Deploy(context.Background(), DeployRequest{Host: nas, Stack: "shop", Commit: strings.Repeat("ab", 20), Actor: "a"}); !errors.Is(err, ErrNoRepository) ||
		CodeOf(err) != CodeDeployNoRepository {
		t.Errorf("deploy: %v", err)
	}
	if _, code, err := r.CheckStack(context.Background(), nas, "shop", strings.Repeat("ab", 20), "a"); code != CodeDeployNoRepository || err == nil {
		t.Errorf("check: %s %v", code, err)
	}
}

// D-184: the pages say whether a host takes a deploy, and why not.
func TestDeployState(t *testing.T) {
	e := deployRegistry(t)
	if s := e.r.DeployState("other.example.org"); s != "" {
		t.Errorf("unknown host: %q", s)
	}
	e.setDeploy(protocol.DeployReadOnly)
	if s := e.r.DeployState(nas); s != protocol.DeployReadOnly {
		t.Errorf("read-only: %q", s)
	}
	e.setDeploy("")
	e.heard(nas, e.clk.Now().Add(-24*time.Hour))
	if s := e.r.DeployState(nas); s != DeployUnknown {
		t.Errorf("not heard of since the start: %q", s)
	}
	e.heard(nas, e.clk.Now())
	if s := e.r.DeployState(nas); s != DeployTooOld {
		t.Errorf("connected, says nothing: %q", s)
	}
	if s := e.r.DeployState(pi); s != protocol.DeployReady {
		t.Errorf("ready: %q", s)
	}
}

// A deploy that overwrites files changed on the host takes them into its job and names them in
// the audit log, as overwriting loses what was changed there (O-17).
func TestDeployOverwrite(t *testing.T) {
	e := deployRegistry(t)
	c := e.commit(t, map[string]string{nas + "/shop/compose.yaml": composeText, nas + "/shop/app.conf": "listen = 80\n"})
	over := []protocol.Overwrite{{Path: "app.conf", SHA256: sum("listen = 8080\n")}, {Path: "compose.yaml", SHA256: sum("x")}}
	id, err := e.r.Deploy(context.Background(), DeployRequest{Host: nas, Stack: "shop", Commit: c, Actor: "rosdock-user", Overwrite: over})
	if err != nil {
		t.Fatal(err)
	}
	if j := e.job(t, id); !slices.Equal(j.deploy.overwrite, over) {
		t.Errorf("overwrite of the job: %v", j.deploy.overwrite)
	}
	got := auditParams(t, e, audit.StackDeploy)
	if len(got) != 1 || got[0]["overwrite"] != "2" || got[0]["overwritten"] != "app.conf, compose.yaml" {
		t.Errorf("audit: %v", got)
	}
}
