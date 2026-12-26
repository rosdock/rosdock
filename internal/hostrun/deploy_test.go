package hostrun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/safefs"
)

// The test binary doubles as the Compose CLI: called with "compose" first, it does what
// fake.json in the data directory asks and writes each call into calls.log there. Its
// DOCKER_CONFIG is <data>/run/<job>/docker.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "compose" {
		os.Exit(fakeCompose())
	}
	os.Exit(m.Run())
}

// fakeSetup is fake.json.
type fakeSetup struct {
	Config    string            `json:"config"`     // output of config; @DIR@ becomes the working directory
	ConfigErr string            `json:"config_err"` // config fails with this on stderr
	Fail      string            `json:"fail"`       // a command that fails
	Say       map[string]string `json:"say"`        // what a command prints
}

func fakeCompose() int {
	cfg := filepath.Join(os.Getenv("DOCKER_CONFIG"), "..", "..", "..")
	var s fakeSetup
	if b, err := os.ReadFile(filepath.Join(cfg, "fake.json")); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	args := os.Args[2:]
	// compose --ansi never --progress plain --project-directory d [--project-name p] [--file f]… command …
	for len(args) > 1 && strings.HasPrefix(args[0], "--") {
		args = args[2:]
	}
	wd, _ := os.Getwd()
	f, _ := os.OpenFile(filepath.Join(cfg, "calls.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	fmt.Fprintln(f, strings.Join(os.Args[2:], " "))
	_ = f.Close()
	if len(args) == 0 {
		return 2
	}
	if say := s.Say[args[0]]; say != "" {
		fmt.Println(say)
	}
	switch {
	case args[0] == "config" && s.ConfigErr != "":
		fmt.Fprintln(os.Stderr, s.ConfigErr)
		return 15
	case args[0] == "config":
		fmt.Print(strings.ReplaceAll(s.Config, "@DIR@", wd))
	case args[0] == s.Fail:
		fmt.Fprintln(os.Stderr, "failed on purpose")
		return 1
	}
	return 0
}

type fakeLink struct {
	mu      sync.Mutex
	payload protocol.Payload
	err     error
	logs    []protocol.JobLog
}

func (l *fakeLink) Payload(_ context.Context, job string) (protocol.Payload, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p := l.payload
	p.Job = job
	return p, l.err
}

func (l *fakeLink) Log(_ context.Context, m protocol.JobLog) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := m.Check(); err != nil {
		return err
	}
	if n := len(l.logs); n > 0 && l.logs[n-1].Job == m.Job && l.logs[n-1].Seq+1 != m.Seq {
		return errors.New("a gap in the log")
	}
	l.logs = append(l.logs, m)
	return nil
}

func (l *fakeLink) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var b strings.Builder
	for _, m := range l.logs {
		b.WriteString(m.Text)
	}
	return b.String()
}

// deployDocker lists containers, before and after up: calls.log tells which.
type deployDocker struct {
	Docker
	calls          string
	before, after  []container.Summary
	networks       []network.Summary
	volumes        []volume.Volume
	containersFail bool
}

func (d *deployDocker) Containers(context.Context) ([]container.Summary, error) {
	if d.containersFail {
		return nil, errors.New("docker is gone")
	}
	b, _ := os.ReadFile(d.calls)
	if strings.Contains(string(b), " up ") || strings.HasPrefix(string(b), "up ") || strings.Contains(string(b), "\nup ") {
		return d.after, nil
	}
	return d.before, nil
}

// Container tells the exit code of an exited container: the second hex digit of its ID.
func (d *deployDocker) Container(_ context.Context, id string) (container.InspectResponse, error) {
	codes := map[byte]int{'0': 0, '1': 1, '7': 137, '3': 143}
	return container.InspectResponse{ID: id, State: &container.State{ExitCode: codes[id[1]]}}, nil
}

func (d *deployDocker) Networks(context.Context) ([]network.Summary, error) { return d.networks, nil }
func (d *deployDocker) Volumes(context.Context) ([]volume.Volume, error)    { return d.volumes, nil }

type deployEnv struct {
	t      *testing.T
	stacks string
	data   string
	link   *fakeLink
	docker *deployDocker
	host   Host
	setup  fakeSetup
}

func newDeployEnv(t *testing.T) *deployEnv {
	t.Helper()
	stacks, data := t.TempDir(), t.TempDir()
	if err := os.Chmod(data, 0o700); err != nil {
		t.Fatal(err)
	}
	dd, err := safefs.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dd.Close() })
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	workingDir = filepath.Join(stacks, "shop")
	e := &deployEnv{t: t, stacks: stacks, data: data, link: &fakeLink{},
		docker: &deployDocker{calls: filepath.Join(data, "calls.log")}}
	e.host = Host{Docker: e.docker, StacksDir: stacks, Log: slog.New(slog.DiscardHandler), Link: e.link, Data: dd, DataPath: data,
		ComposeCLI: self, Busy: &Busy{}}
	return e
}

func file(p, content string) protocol.PayloadFile {
	sum := sha256.Sum256([]byte(content))
	return protocol.PayloadFile{Path: p, Content: []byte(content), SHA256: hex.EncodeToString(sum[:]), Mode: 0o644}
}

func secretFile(p, content string) protocol.PayloadFile {
	f := file(p, content)
	f.Mode, f.Secret = 0o600, true
	return f
}

func sumOf(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

var commit = strings.Repeat("ab", 20)

// webConfig is the output of config for one service web that mounts ./conf.
const webConfig = `{"name":"shop","services":{"web":{"image":"nginx","volumes":[{"type":"bind","source":"@DIR@/conf/app.conf","target":"/etc/app.conf"}]}}}`

func (e *deployEnv) run(params protocol.DeployParams) protocol.JobResult {
	e.t.Helper()
	b, _ := json.Marshal(e.setup)
	if err := os.WriteFile(filepath.Join(e.data, "fake.json"), b, 0o600); err != nil {
		e.t.Fatal(err)
	}
	_ = os.Remove(e.docker.calls)
	if params.Commit == "" {
		params.Commit = commit
	}
	e.link.payload.Commit = params.Commit
	j := job(e.t, protocol.ClassQueued, protocol.KindStackDeploy, params, time.Now().Add(time.Hour))
	j.Stack = "shop"
	if _, ok := Check(j, time.Now()); !ok {
		e.t.Fatal("Check refused stack.deploy")
	}
	return Run(context.Background(), e.host, j)
}

func (e *deployEnv) calls() []string {
	b, _ := os.ReadFile(e.docker.calls)
	var out []string
	for l := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
		if l == "" {
			continue
		}
		// without the global flags
		f := strings.Fields(l)
		for len(f) > 1 && strings.HasPrefix(f[0], "--") {
			f = f[2:]
		}
		out = append(out, strings.Join(f, " "))
	}
	return out
}

// rawCalls returns the calls with their global flags.
func (e *deployEnv) rawCalls() []string {
	b, _ := os.ReadFile(e.docker.calls)
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func (e *deployEnv) read(p string) string {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.stacks, "shop", p))
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

func (e *deployEnv) mode(p string) fs.FileMode {
	e.t.Helper()
	st, err := os.Lstat(filepath.Join(e.stacks, "shop", p))
	if err != nil {
		e.t.Fatal(err)
	}
	return st.Mode().Perm()
}

func data(t *testing.T, res protocol.JobResult) protocol.DeployData {
	t.Helper()
	var d protocol.DeployData
	if len(res.Data) > 0 {
		if err := res.DecodeData(&d); err != nil {
			t.Fatal(err)
		}
		if err := d.Check(); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

// Prompt 6.9: write the files, then pull, (build) and up; the log goes live to the server, with
// the values of the secrets blacked out (D-20).
func TestDeployNewStack(t *testing.T) {
	e := newDeployEnv(t)
	env := file(".env", "DB_PASSWORD=s3cret-password-1\nPORT=80\n")
	env.Mode, env.Secret = 0o600, true
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {web: {image: nginx}}\n"), env, file("conf/app.conf", "a=1\n")}}
	e.setup = fakeSetup{Config: webConfig, Say: map[string]string{"pull": "pulling with s3cret-password-1"}}
	res := e.run(protocol.DeployParams{})
	if res.Status != protocol.JobSucceeded {
		t.Fatalf("%+v\n%s", res, e.link.text())
	}
	d := data(t, res)
	if d.Written != 3 || d.Removed != 0 || len(d.Access) != 0 {
		t.Errorf("data %+v", d)
	}
	if got := e.calls(); !slices.Equal(got, []string{"config --no-env-resolution --format json", "pull --ignore-buildable", "up --detach"}) {
		t.Errorf("calls %q", got)
	}
	if e.read("conf/app.conf") != "a=1\n" || e.mode(".env") != 0o600 || e.mode("compose.yaml") != 0o644 {
		t.Errorf("files: %q, .env %o, compose.yaml %o", e.read("conf/app.conf"), e.mode(".env"), e.mode("compose.yaml"))
	}
	log := e.link.text()
	if strings.Contains(log, "s3cret-password-1") || !strings.Contains(log, "pulling with ***") || !strings.Contains(log, "Deployed") {
		t.Errorf("log:\n%s", log)
	}
	man, err := loadManifest(e.host.Data, "shop")
	if err != nil || man.Commit != commit || len(man.Files) != 3 || man.Files[".env"].Mode != 0o600 {
		t.Errorf("manifest %+v, %v", man, err)
	}
}

// O-17: a file that changed on the host is never overwritten without a choice; with the
// checksum the server expects, the one rosdock wrote, or a choice to overwrite, it is.
func TestDeployChangedOnHost(t *testing.T) {
	e := newDeployEnv(t)
	if err := os.MkdirAll(filepath.Join(e.stacks, "shop"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.stacks, "shop", "app.conf"), []byte("edited on the host\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	e.setup = fakeSetup{Config: `{"name":"shop","services":{"web":{"image":"nginx"}}}`}
	conf := file("app.conf", "from the repository\n")
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n"), conf}}
	res := e.run(protocol.DeployParams{})
	d := data(t, res)
	if res.Status != protocol.JobFailed || res.Code != protocol.ResultChangedOnHost || len(d.Conflicts) != 1 ||
		d.Conflicts[0] != (protocol.Conflict{Path: "app.conf", SHA256: sumOf("edited on the host\n")}) {
		t.Fatalf("%+v %+v", res, d)
	}
	if len(e.calls()) != 0 || e.read("app.conf") != "edited on the host\n" {
		t.Errorf("something was done: %q", e.calls())
	}
	if _, err := os.Stat(filepath.Join(e.stacks, "shop", "compose.yaml")); err == nil {
		t.Error("a file was written although another one conflicts")
	}

	for name, change := range map[string]func(*protocol.Payload){
		"base": func(p *protocol.Payload) { p.Files[1].Base = sumOf("edited on the host\n") },
		"overwrite": func(p *protocol.Payload) {
			p.Overwrite = []protocol.Overwrite{{Path: "app.conf", SHA256: sumOf("edited on the host\n")}}
		},
	} {
		if err := os.WriteFile(filepath.Join(e.stacks, "shop", "app.conf"), []byte("edited on the host\n"), 0o640); err != nil {
			t.Fatal(err)
		}
		e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n"), conf}}
		change(&e.link.payload)
		if res := e.run(protocol.DeployParams{}); res.Status != protocol.JobSucceeded {
			t.Fatalf("%s: %+v", name, res)
		}
		// D-177: overwriting keeps the mode of the file on the host.
		if e.read("app.conf") != "from the repository\n" || e.mode("app.conf") != 0o640 {
			t.Errorf("%s: %q, mode %o", name, e.read("app.conf"), e.mode("app.conf"))
		}
	}
	// Now the manifest knows the file: rosdock may replace what it wrote itself.
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n"), file("app.conf", "second\n")}}
	if res := e.run(protocol.DeployParams{}); res.Status != protocol.JobSucceeded || e.read("app.conf") != "second\n" {
		t.Errorf("after the manifest: %+v", res)
	}
}

// Prompt 5.6: only what rosdock deployed is deleted, and only while it is unchanged.
func TestDeployRemovesOnlyUnchanged(t *testing.T) {
	e := newDeployEnv(t)
	e.setup = fakeSetup{Config: `{"name":"shop","services":{"web":{"image":"nginx"}}}`}
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n"), file("old.conf", "x\n"), file("edited.conf", "y\n")}}
	if res := e.run(protocol.DeployParams{}); res.Status != protocol.JobSucceeded {
		t.Fatal(res)
	}
	if err := os.WriteFile(filepath.Join(e.stacks, "shop", "edited.conf"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.stacks, "shop", "mine.txt"), []byte("not rosdock's\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n")}}
	res := e.run(protocol.DeployParams{})
	d := data(t, res)
	if res.Status != protocol.JobSucceeded || d.Removed != 1 || !slices.Equal(d.Kept, []string{"edited.conf"}) {
		t.Fatalf("%+v %+v", res, d)
	}
	for p, want := range map[string]bool{"old.conf": false, "edited.conf": true, "mine.txt": true} {
		if _, err := os.Stat(filepath.Join(e.stacks, "shop", p)); (err == nil) != want {
			t.Errorf("%s: exists %v", p, err == nil)
		}
	}
	man, _ := loadManifest(e.host.Data, "shop")
	if len(man.Files) != 1 {
		t.Errorf("manifest %+v", man.Files)
	}
}

// D-177: the mode and owner a stack asks for, set at every deploy.
func TestDeployFileAttr(t *testing.T) {
	e := newDeployEnv(t)
	e.setup = fakeSetup{Config: `{"name":"shop","services":{"web":{"image":"nginx"}}}`}
	acme := file("acme.json", "{}\n")
	acme.Attr = &protocol.FileAttr{Mode: 0o600}
	root := os.Getuid() == 0
	if root {
		uid, gid := 999, 998
		acme.Attr.UID, acme.Attr.GID = &uid, &gid
	}
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n"), acme}}
	for range 2 { // the second time the file is unchanged, and the attributes are set again
		if res := e.run(protocol.DeployParams{}); res.Status != protocol.JobSucceeded {
			t.Fatal(res)
		}
		if e.mode("acme.json") != 0o600 {
			t.Errorf("mode %o", e.mode("acme.json"))
		}
		if err := os.Chmod(filepath.Join(e.stacks, "shop", "acme.json"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if root {
		dd, err := safefs.Open(e.stacks)
		if err != nil {
			t.Fatal(err)
		}
		defer dd.Close()
		o, err := dd.OwnerOf("shop/acme.json")
		if err != nil || o.UID != 999 || o.GID != 998 {
			t.Errorf("owner %d:%d", o.UID, o.GID)
		}
	}
}

// D-176: the agent refuses more access than a person confirmed, before anything starts.
func TestDeployAccessUnconfirmed(t *testing.T) {
	e := newDeployEnv(t)
	e.setup = fakeSetup{Config: `{"name":"shop","services":{"web":{"image":"nginx","privileged":true,
		"volumes":[{"type":"bind","source":"/var/run/docker.sock","target":"/var/run/docker.sock"}]}}}`}
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n")},
		Allowed: []protocol.Access{{Service: "web", Kind: protocol.AccessPrivileged}}}
	res := e.run(protocol.DeployParams{})
	d := data(t, res)
	sock := protocol.Access{Service: "web", Kind: protocol.AccessBind, Detail: "/var/run/docker.sock"}
	if res.Code != protocol.ResultAccessUnconfirmed || !slices.Equal(d.Access, []protocol.Access{sock}) {
		t.Fatalf("%+v %+v", res, d)
	}
	if got := e.calls(); !slices.Equal(got, []string{"config --no-env-resolution --format json"}) {
		t.Errorf("calls %q", got)
	}
	e.link.payload.Allowed = append(e.link.payload.Allowed, sock)
	res = e.run(protocol.DeployParams{})
	if d := data(t, res); res.Status != protocol.JobSucceeded || len(d.Access) != 2 {
		t.Errorf("confirmed: %+v %+v", res, d)
	}
}

// workingDir is the folder of the stack shop in the containers of summary; set by newDeployEnv.
var workingDir string

// summary is a container of the project; for an exited one the second character of id is
// its exit code in deployDocker.Container.
func summary(id, service, state string) container.Summary {
	return container.Summary{ID: (id + strings.Repeat("f", 64))[:64], State: container.ContainerState(state),
		Labels: map[string]string{labelProject: "shop", labelService: service, labelWorkingDir: workingDir}}
}

// D-179: services someone stopped stay stopped, unless asked otherwise.
func TestDeployStoppedServices(t *testing.T) {
	e := newDeployEnv(t)
	e.setup = fakeSetup{Config: `{"name":"shop","services":{"web":{"image":"nginx"},"tool":{"image":"pgadmin"},"new":{"image":"x"},
		"crashed":{"image":"x"},"created":{"image":"x"},"killed":{"image":"x"}}}`}
	e.docker.before = []container.Summary{summary("a", "web", "running"), summary("b3", "tool", "exited"), summary("c1", "crashed", "exited"),
		summary("d", "created", "created"), summary("e7", "killed", "exited"), summary("f0", "killed", "exited")}
	e.docker.after = e.docker.before
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n")}}
	res := e.run(protocol.DeployParams{})
	if d := data(t, res); res.Status != protocol.JobSucceeded || !slices.Equal(d.Stopped, []string{"killed", "tool"}) {
		t.Fatalf("%+v %+v", res, d)
	}
	if got := e.calls(); got[len(got)-1] != "up --detach -- crashed created new web" {
		t.Errorf("calls %q", got)
	}
	res = e.run(protocol.DeployParams{StartStopped: true})
	if got := e.calls(); res.Status != protocol.JobSucceeded || got[len(got)-1] != "up --detach" {
		t.Errorf("start stopped: %q", got)
	}
	// D-189: leftover containers go only when asked, with the services started and without.
	res = e.run(protocol.DeployParams{RemoveOrphans: true})
	if got := e.calls(); res.Status != protocol.JobSucceeded || got[len(got)-1] != "up --detach --remove-orphans -- crashed created new web" {
		t.Errorf("remove orphans: %q", got)
	}
	res = e.run(protocol.DeployParams{StartStopped: true, RemoveOrphans: true})
	if got := e.calls(); res.Status != protocol.JobSucceeded || got[len(got)-1] != "up --detach --remove-orphans" {
		t.Errorf("start stopped, remove orphans: %q", got)
	}
	// All stopped: the files are written and the images pulled, nothing starts.
	e.setup.Config = `{"name":"shop","services":{"tool":{"image":"pgadmin"},"killed":{"image":"x"}}}`
	res = e.run(protocol.DeployParams{})
	if got := e.calls(); res.Status != protocol.JobSucceeded || slices.ContainsFunc(got, func(c string) bool { return strings.HasPrefix(c, "up") }) {
		t.Errorf("all stopped: %q", got)
	}
	// Without up, leftover containers stay too, also when asked (D-189).
	res = e.run(protocol.DeployParams{RemoveOrphans: true})
	if got := e.calls(); res.Status != protocol.JobSucceeded || slices.ContainsFunc(got, func(c string) bool { return strings.HasPrefix(c, "up") }) {
		t.Errorf("all stopped, remove orphans: %q", got)
	}
}

// D-178: a running service that up did not create again sees a changed file it mounts only
// after a restart; one that up created again needs none.
func TestDeployRestartsForChangedMounts(t *testing.T) {
	e := newDeployEnv(t)
	e.setup = fakeSetup{Config: `{"name":"shop","services":{
		"web":{"image":"nginx","volumes":[{"type":"bind","source":"@DIR@/conf","target":"/etc/conf","read_only":true}]},
		"api":{"image":"api","volumes":[{"type":"bind","source":"@DIR@/conf/api.yaml","target":"/api.yaml"}]},
		"db":{"image":"postgres","volumes":[{"type":"bind","source":"@DIR@/db.conf","target":"/db.conf"}]},
		"job":{"image":"x","volumes":[{"type":"bind","source":"@DIR@/db.conf","target":"/db.conf"}]}}}`}
	e.docker.before = []container.Summary{summary("a", "web", "running"), summary("b", "api", "running"), summary("c", "db", "running"),
		summary("e1", "job", "exited")}
	e.docker.after = []container.Summary{summary("a", "web", "running"), summary("d", "api", "running"), summary("c", "db", "running"),
		summary("e1", "job", "running")}
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n"), file("conf/api.yaml", "x\n"), file("db.conf", "y\n")}}
	if res := e.run(protocol.DeployParams{}); res.Status != protocol.JobSucceeded {
		t.Fatal(res)
	}
	// The first deploy wrote everything: web mounts conf (changed), api was created again, db's
	// file was written too, and job, which had crashed, was started by up and sees it already.
	got := e.calls()
	if got[len(got)-1] != "restart -- db web" {
		t.Errorf("calls %q", got)
	}
	// Nothing changed: no restart.
	if res := e.run(protocol.DeployParams{}); res.Status != protocol.JobSucceeded {
		t.Fatal(res)
	}
	if got := e.calls(); strings.HasPrefix(got[len(got)-1], "restart") {
		t.Errorf("restart without a change: %q", got)
	}
}

// D-180: a missing external network is named before anything starts.
func TestDeployExternalMissing(t *testing.T) {
	e := newDeployEnv(t)
	e.setup = fakeSetup{Config: `{"name":"shop","services":{"web":{"image":"nginx"}},"networks":{"proxy":{"name":"proxy","external":true}}}`}
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n")}}
	res := e.run(protocol.DeployParams{})
	if res.Code != protocol.ResultExternalMissing || res.Params["kind"] != "network" || res.Params["name"] != "proxy" {
		t.Fatalf("%+v", res)
	}
	e.docker.networks = []network.Summary{{Network: network.Network{Name: "proxy"}}}
	if res := e.run(protocol.DeployParams{}); res.Status != protocol.JobSucceeded {
		t.Errorf("with the network: %+v", res)
	}
}

// The error of Compose reaches the person, with the secrets blacked out.
// canary is a made-up secret that the tests put into a secret file and then search for in the
// log and the answer; joined at run time, so that it does not look like a key.
var canary = strings.Repeat("canary-", 2) + "value"

func TestDeployConfigError(t *testing.T) {
	e := newDeployEnv(t)
	env := file(".env", "TOKEN="+canary+"\n")
	env.Mode, env.Secret = 0o600, true
	e.setup = fakeSetup{ConfigErr: "services.web: invalid value " + canary}
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n"), env}}
	res := e.run(protocol.DeployParams{})
	d := data(t, res)
	if res.Code != protocol.ResultConfigInvalid || d.Error != "services.web: invalid value ***" {
		t.Fatalf("%+v %q", res, d.Error)
	}
}

// D-183: Compose never gets an include it would fetch, nor one outside the stack.
func TestDeployRefusesForeignInclude(t *testing.T) {
	e := newDeployEnv(t)
	for _, c := range []string{"include: [https://example.com/x.yaml]\n", "include: [../other/compose.yaml]\n",
		"services: {web: {env_file: /etc/shadow}}\n"} {
		e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", c)}}
		res := e.run(protocol.DeployParams{})
		if res.Code != protocol.ResultComposeRefused || len(e.calls()) != 0 {
			t.Errorf("%q: %+v %q", c, res, e.calls())
		}
	}
}

// A failed step ends the deploy: up only after pull and build (prompt 6.9).
func TestDeployStepFailed(t *testing.T) {
	e := newDeployEnv(t)
	e.setup = fakeSetup{Config: `{"name":"shop","services":{"web":{"image":"nginx","build":{}}}}`, Fail: "build"}
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n")}}
	res := e.run(protocol.DeployParams{})
	if res.Code != protocol.ResultStepFailed || res.Params["step"] != protocol.StepBuild || res.Params["exit_code"] != "1" {
		t.Fatalf("%+v", res)
	}
	if got := e.calls(); !slices.Equal(got, []string{"config --no-env-resolution --format json", "pull --ignore-buildable", "build --pull"}) {
		t.Errorf("calls %q", got)
	}
	if !strings.Contains(e.link.text(), "failed on purpose") {
		t.Errorf("log:\n%s", e.link.text())
	}
}

// Prompt 5.6: rosdock never writes through a link, not even one inside the stacks directory.
func TestDeployRefusesLinks(t *testing.T) {
	e := newDeployEnv(t)
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(e.stacks, "shop"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(e.stacks, "shop", "conf")); err != nil {
		t.Fatal(err)
	}
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n"), file("conf/app.conf", "x\n")}}
	res := e.run(protocol.DeployParams{})
	if res.Code != protocol.ResultWriteFailed || res.Params["path"] != "conf/app.conf" {
		t.Fatalf("%+v", res)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Error("a file was written through the link")
	}
}

func TestDeployRefusals(t *testing.T) {
	e := newDeployEnv(t)
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n")}}
	// The payload must name the commit of the job.
	e.link.payload.Commit = strings.Repeat("cd", 20)
	j := job(t, protocol.ClassQueued, protocol.KindStackDeploy, protocol.DeployParams{Commit: commit}, time.Now().Add(time.Hour))
	j.Stack = "shop"
	if res := Run(context.Background(), e.host, j); res.Code != protocol.ResultPayload {
		t.Errorf("other commit: %+v", res)
	}
	// One job per stack.
	e.host.Busy.take("shop")
	if res := e.run(protocol.DeployParams{}); res.Code != ResultStackBusy {
		t.Errorf("busy: %+v", res)
	}
	e.host.Busy.release("shop")
	// No stacks directory.
	e.host.StacksDir = filepath.Join(e.stacks, "missing")
	if res := e.run(protocol.DeployParams{}); res.Code != protocol.ResultStacksDir || res.Params["problem"] != protocol.DeployNoDir {
		t.Errorf("no dir: %+v", res)
	}
	// A host without a link takes no deploy.
	e.host.Link = nil
	if res := e.run(protocol.DeployParams{}); res.Code != protocol.ResultKindUnknown {
		t.Errorf("no link: %+v", res)
	}
}

func TestDeployState(t *testing.T) {
	dir := t.TempDir()
	if s := DeployState(dir); s != protocol.DeployReady {
		t.Errorf("writable: %s", s)
	}
	if s := DeployState(filepath.Join(dir, "x")); s != protocol.DeployNoDir {
		t.Errorf("missing: %s", s)
	}
	f := filepath.Join(dir, "file")
	_ = os.WriteFile(f, nil, 0o600)
	if s := DeployState(f); s != protocol.DeployNoDir {
		t.Errorf("a file: %s", s)
	}
	if os.Getuid() != 0 { // root writes anyway; a read-only mount says it in CI of the images
		ro := filepath.Join(dir, "ro")
		_ = os.Mkdir(ro, 0o500)
		if s := DeployState(ro); s != protocol.DeployReadOnly {
			t.Errorf("read-only: %s", s)
		}
	}
}

// D-183: a check runs Compose in a folder of its own, answers with the access in the paths of
// the stack, and leaves nothing behind.
func TestStackCheck(t *testing.T) {
	e := newDeployEnv(t)
	env := file(".env", "TOKEN="+canary+"\n")
	env.Mode, env.Secret = 0o600, true
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n"), env}}
	e.setup = fakeSetup{Config: `{"name":"shop","services":{"web":{"image":"nginx","volumes":[
		{"type":"bind","source":"@DIR@/data","target":"/data"},
		{"type":"bind","source":"/srv/media","target":"/media"}]}}}`}
	b, _ := json.Marshal(e.setup)
	_ = os.WriteFile(filepath.Join(e.data, "fake.json"), b, 0o600)
	j := job(t, protocol.ClassDirect, protocol.KindStackCheck, protocol.CheckParams{}, time.Now().Add(time.Minute))
	j.Stack = "shop"
	res := Run(context.Background(), e.host, j)
	var d protocol.CheckData
	if res.Status != protocol.JobSucceeded || res.DecodeData(&d) != nil || d.Error != "" ||
		!slices.Equal(d.Access, []protocol.Access{{Service: "web", Kind: protocol.AccessBind, Detail: "/srv/media"}}) ||
		!slices.Equal(d.Services, []string{"web"}) || d.Project != "shop" {
		t.Fatalf("%+v %+v", res, d)
	}
	if entries, _ := os.ReadDir(filepath.Join(e.data, RunDir)); len(entries) != 0 {
		t.Errorf("left behind: %v", entries)
	}
	if _, err := os.Stat(filepath.Join(e.stacks, "shop")); err == nil {
		t.Error("a check wrote into the stacks directory")
	}
	// The error of Compose, without the secret.
	e.setup = fakeSetup{ConfigErr: "invalid interpolation of " + canary}
	b, _ = json.Marshal(e.setup)
	_ = os.WriteFile(filepath.Join(e.data, "fake.json"), b, 0o600)
	j = job(t, protocol.ClassDirect, protocol.KindStackCheck, protocol.CheckParams{}, time.Now().Add(time.Minute))
	j.Stack = "shop"
	res = Run(context.Background(), e.host, j)
	if res.Status != protocol.JobSucceeded || res.DecodeData(&d) != nil || d.Error != "invalid interpolation of ***" {
		t.Errorf("%+v %+v", res, d)
	}
	// A check gets no payload with a commit or a confirmation.
	e.link.payload.Allowed = []protocol.Access{{Service: "web", Kind: protocol.AccessPrivileged}}
	j = job(t, protocol.ClassDirect, protocol.KindStackCheck, protocol.CheckParams{}, time.Now().Add(time.Minute))
	j.Stack = "shop"
	if res := Run(context.Background(), e.host, j); res.Code != protocol.ResultPayload {
		t.Errorf("payload with allowed: %+v", res)
	}
}

func TestCleanRuns(t *testing.T) {
	e := newDeployEnv(t)
	if err := os.MkdirAll(filepath.Join(e.data, RunDir, "x", "y"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := CleanRuns(e.host.Data); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.data, RunDir)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("still there: %v", err)
	}
	if err := CleanRuns(e.host.Data); err != nil {
		t.Errorf("again: %v", err)
	}
}

// The log goes in order, in parts small enough for a message, and stops at 16 MiB.
func TestJobLogParts(t *testing.T) {
	link := &fakeLink{}
	l := newJobLog(context.Background(), link, "01890000-0000-7000-8000-000000000000", slog.New(slog.DiscardHandler), nil)
	long := strings.Repeat(`a"\`, 40<<10) // escapes to twice its length
	l.Live(false, []byte(long+"\n"))
	l.Line("step")
	l.Live(true, []byte("no end of line"))
	l.Close()
	if got := link.text(); got != long+"\nstep\nno end of line\n" {
		t.Errorf("text of %d bytes, want %d", len(got), len(long)+21)
	}
	for _, m := range link.logs {
		if escaped(m.Text) > logChunk {
			t.Errorf("part %d: %d escaped bytes", m.Seq, escaped(m.Text))
		}
	}
	// Past 16 MiB the log is cut, with a note.
	link = &fakeLink{}
	l = newJobLog(context.Background(), link, "01890000-0000-7000-8000-000000000000", slog.New(slog.DiscardHandler), nil)
	line := []byte(strings.Repeat("x", 1023) + "\n")
	for range 17 << 10 {
		l.Live(false, line)
	}
	l.Close()
	got := link.text()
	if len(got) > protocol.MaxJobLogTotal+100 || !strings.HasSuffix(got, "it reached 16 MiB\n") {
		t.Errorf("%d bytes, ends %q", len(got), got[len(got)-40:])
	}
}

func TestSecretMask(t *testing.T) {
	m := secretMask([][]byte{[]byte("# comment=long-long-long\nA=short\nB=\"quoted-secret\"\nC='single-quoted'\n" +
		"export D=exported-secret\nE=commented-secret # the token\nexport\tF=tabbed-secret\nG: colon-secret\nH=\"esc\\\"aped-secret\"\n"),
		[]byte("-----BEGIN KEY-----\nMIIEvQIBADANBg\n")})
	got := m.Replace("short quoted-secret single-quoted -----BEGIN KEY----- MIIEvQIBADANBg exported-secret commented-secret " +
		"tabbed-secret colon-secret esc\"aped-secret")
	if got != "short *** *** *** *** *** *** *** *** ***" {
		t.Errorf("got %q", got)
	}
}

// A line longer than a part of the log is blacked out before it is split, so that no secret is
// sent in two halves.
func TestJobLogLongLine(t *testing.T) {
	link := &fakeLink{}
	secret := strings.Repeat("s3cr3t-", 4) + "äöü"
	l := newJobLog(context.Background(), link, "01890000-0000-7000-8000-000000000000", slog.New(slog.DiscardHandler),
		[][]byte{[]byte("K=" + secret + "\n")})
	for i := range 3 {
		// The secret straddles the point where a full chunk would be cut.
		l.Live(false, []byte(strings.Repeat("ä", (logChunk-10+i)/2)+secret))
	}
	l.Close()
	if all := link.text(); strings.Contains(all, "s3cr3t") || strings.Count(all, "***") != 3 || strings.ContainsRune(all, utf8.RuneError) {
		t.Errorf("the secret was split: %d masks", strings.Count(all, "***"))
	}
}

// D-183: Compose reads only what the payload holds and nowhere a container may write; the .env
// cannot steer Compose itself, and a resolved path never carries a secret to the server.
func TestDeployReadChecks(t *testing.T) {
	e := newDeployEnv(t)
	base := []protocol.PayloadFile{file("compose.yaml", "services: {}\n")}
	for name, c := range map[string]struct {
		files  []protocol.PayloadFile
		config string
		code   string
	}{
		"env file only on the host": {base, `{"name":"shop","services":{"web":{"image":"x","env_file":[{"path":"@DIR@/host.env"}]}}}`,
			protocol.ResultComposeRefused},
		"compose file writable": {base, `{"name":"shop","services":{"web":{"image":"x","volumes":[{"type":"bind","source":"@DIR@","target":"/s"}]}}}`,
			protocol.ResultComposeRefused},
		"env of compose": {append(slices.Clone(base), file(".env", "COMPOSE_REMOVE_ORPHANS=true\n")), `{"name":"shop","services":{}}`,
			protocol.ResultComposeRefused},
		"secret in a path": {append(slices.Clone(base), secretFile(".env", "DB_PASSWORD=very-secret-value\n")),
			`{"name":"shop","services":{"web":{"image":"x","volumes":[{"type":"bind","source":"/very-secret-value","target":"/x"}]}}}`,
			protocol.ResultConfigInvalid},
		"secret in a name": {append(slices.Clone(base), secretFile(".env", "DB_PASSWORD=very-secret-value\n")),
			`{"name":"shop","services":{},"networks":{"n":{"name":"very-secret-value","external":true}}}`, protocol.ResultConfigInvalid},
	} {
		e.link.payload = protocol.Payload{Files: c.files}
		e.setup = fakeSetup{Config: c.config}
		res := e.run(protocol.DeployParams{})
		if res.Code != c.code || slices.ContainsFunc(e.calls(), func(s string) bool { return strings.HasPrefix(s, "up") }) ||
			strings.Contains(string(res.Data), "very-secret") || strings.Contains(fmt.Sprint(res.Params), "very-secret") {
			t.Errorf("%s: %+v", name, res)
		}
	}
	// An include reads the .env beside the included file: one that only the host has is refused.
	if err := os.MkdirAll(filepath.Join(e.stacks, "shop", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.stacks, "shop", "sub", ".env"), []byte("HOSTONLY=/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "include: [sub/inc.yaml]\n"), file("sub/inc.yaml", "services: {}\n")}}
	e.setup = fakeSetup{Config: `{"name":"shop","services":{}}`}
	if res := e.run(protocol.DeployParams{}); res.Code != protocol.ResultComposeRefused || res.Params["path"] != "sub/.env" {
		t.Errorf("host-only .env of an include: %+v", res)
	}
	// A .env that only the host has, as in the secrets mode off, is refused: Compose would not
	// get its variables.
	if err := os.WriteFile(filepath.Join(e.stacks, "shop", ".env"), []byte("DB_PASSWORD=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.link.payload = protocol.Payload{Files: base}
	if res := e.run(protocol.DeployParams{}); res.Code != protocol.ResultComposeRefused || res.Params["path"] != ".env" ||
		slices.ContainsFunc(e.calls(), func(s string) bool { return strings.HasPrefix(s, "up") }) {
		t.Errorf("host-only .env: %+v", res)
	}
	if err := os.Remove(filepath.Join(e.stacks, "shop", ".env")); err != nil {
		t.Fatal(err)
	}
	// A folder that a running container writes counts too: a bind below it is access.
	e.docker.before = []container.Summary{{ID: "w0", State: "running", Labels: map[string]string{labelProject: "other"},
		Mounts: []container.MountPoint{{Type: "volume", Name: "other_data", Source: "/var/lib/docker/volumes/other_data/_data", RW: true}}}}
	e.docker.volumes = []volume.Volume{{Name: "other_data", Driver: "local", Options: map[string]string{"o": "bind", "device": filepath.Join(e.stacks, "shop", "data")}}}
	e.link.payload = protocol.Payload{Files: base}
	e.setup = fakeSetup{Config: `{"name":"shop","services":{"web":{"image":"x","volumes":[{"type":"bind","source":"@DIR@/data/x","target":"/x"}]}}}`}
	if res := e.run(protocol.DeployParams{}); res.Code != protocol.ResultAccessUnconfirmed {
		t.Errorf("below a writable mount of a running container: %+v", res)
	}
}

// Threat model M-DOCKER-05: every call names the project directory and the Compose files, so
// that COMPOSE_FILE in a .env has no effect, and every step after config the checked project
// name; a name that belongs to containers of another folder, the agent's own, or the folder of
// another stack is refused.
func TestDeployProjectName(t *testing.T) {
	e := newDeployEnv(t)
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n"), file(".env", "COMPOSE_FILE=/etc/x.yaml\n")}}
	e.setup = fakeSetup{Config: `{"name":"shop","services":{"web":{"image":"nginx"}}}`}
	if res := e.run(protocol.DeployParams{}); res.Status != protocol.JobSucceeded {
		t.Fatal(res)
	}
	dir := filepath.Join(e.stacks, "shop")
	for i, c := range e.rawCalls() {
		env := filepath.Join(dir, ".env") // the .env of the payload, given explicitly
		want := "--project-directory " + dir + " --env-file " + env + " --file compose.yaml "
		if i > 0 {
			want = "--project-directory " + dir + " --env-file " + env + " --project-name shop --file compose.yaml "
		}
		if !strings.Contains(c, want) {
			t.Errorf("call %q lacks %q", c, want)
		}
	}
	legacy := func(wd string) container.Summary {
		c := summary("a", "web", "running")
		c.Labels[labelProject], c.Labels[labelWorkingDir] = "legacy", wd
		return c
	}
	if err := os.Mkdir(filepath.Join(e.stacks, "billing"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		project    string
		containers []container.Summary
		ok         bool
	}{
		"taken over here":   {"legacy", []container.Summary{legacy(dir)}, true},
		"another folder":    {"legacy", []container.Summary{legacy("/srv/legacy")}, false},
		"no folder label":   {"legacy", []container.Summary{legacy("")}, false},
		"the agent":         {"rosdock", nil, false},
		"another stack":     {"billing", nil, false},
		"a new name":        {"fresh", nil, true},
		"another stack (2)": {"shop2", []container.Summary{}, true},
	} {
		e.setup.Config = `{"name":"` + c.project + `","services":{"web":{"image":"nginx"}}}`
		e.docker.before, e.docker.after = c.containers, c.containers
		res := e.run(protocol.DeployParams{})
		if (res.Status == protocol.JobSucceeded) != c.ok || (!c.ok && (res.Code != protocol.ResultProjectForeign || res.Params["name"] != c.project)) {
			t.Errorf("%s: %+v", name, res)
		}
		if calls := e.rawCalls(); c.ok && !strings.Contains(calls[len(calls)-1], "--project-name "+c.project+" ") {
			t.Errorf("%s: %q", name, calls)
		}
	}
}
