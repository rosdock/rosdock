package agent

// End-to-end tests of deploying (stage B2.1, architecture 5.8, 5.9, 5.12, D-175 to D-177, O-17):
// the server queues the deploy, renders the files of the commit, the agent fetches them, writes
// them, runs Compose and sends its log, and the server keeps the log and the last deploy.

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/safefs"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/repo"
)

// The test binary doubles as the Compose CLI: called with "compose" first, it answers config
// with the content of compose.json in the data directory of the agent, prints the canary at up,
// and writes each call into calls.log there. Its DOCKER_CONFIG is <data>/run/<job>/docker.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "compose" {
		os.Exit(fakeCompose())
	}
	os.Exit(m.Run())
}

func fakeCompose() int {
	data := filepath.Join(os.Getenv("DOCKER_CONFIG"), "..", "..", "..")
	args := os.Args[2:]
	for len(args) > 1 && strings.HasPrefix(args[0], "--") {
		args = args[2:]
	}
	if f, err := os.OpenFile(filepath.Join(data, "calls.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil { // #nosec G304 -- test
		_, _ = fmt.Fprintln(f, strings.Join(os.Args[2:], " "))
		_ = f.Close()
	}
	if len(args) == 0 {
		return 2
	}
	switch args[0] {
	case "config":
		b, err := os.ReadFile(filepath.Join(data, "compose.json")) // #nosec G304 -- test
		if err != nil {
			return 3
		}
		wd, _ := os.Getwd()
		fmt.Print(strings.ReplaceAll(string(b), "@DIR@", wd))
	case "up":
		fmt.Println("Container shop-app-1 Started, token " + canary)
	}
	return 0
}

// deployServer is a server whose own repository and data directory take deploys, with an
// agent whose Compose is the fake above.
func deployServer(t *testing.T) (*server, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s := newServerWith(t, 30*time.Second, func(s *server, o *agents.Options) {
		d, err := safefs.Open(s.data)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		o.Data, o.DataPath = d, s.data
		o.Deploy = agents.DeployOptions{
			Plain:   func(_ context.Context, b []byte) ([]byte, error) { return b, nil },
			EnvMode: func(context.Context) string { return "plaintext" },
		}
	})
	s.stacksDir, s.composeCLI = t.TempDir(), exe
	// Watching is off: the tests that watch turn it on (e2e_watch_test.go). The server reads
	// its settings from the repository whenever it changes.
	s.commitFiles(t, map[string]string{"_rosdock.yml": "watch:\n  seconds: 0\n"})
	data := filepath.Join(privDir(t), "data")
	if err := os.Mkdir(data, 0o700); err != nil {
		t.Fatal(err)
	}
	return s, data
}

func (s *server) commitFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	w := map[string]repo.File{}
	for p, c := range files {
		w[p] = repo.File{Data: []byte(c)}
	}
	c, err := s.repo.Commit(context.Background(), repo.Change{Action: "test", Author: "rosdock-user", Trigger: "rosdock-user",
		Build: func(context.Context, *repo.Snapshot) (repo.Edit, error) {
			return repo.Edit{Write: w, Subject: "test"}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// deployWhenReady asks for a deploy until the agent told the server that it can deploy.
func (s *server) deployWhenReady(t *testing.T, q agents.DeployRequest) string {
	t.Helper()
	var id string
	eventually(t, "the deploy is queued", func() bool {
		var err error
		id, err = s.reg.Deploy(context.Background(), q)
		var ce *agents.CannotDeployError
		if errors.As(err, &ce) || errors.Is(err, agents.ErrNotFound) { // not enrolled or not polled yet
			return false
		}
		if err != nil {
			t.Fatal(err)
		}
		return true
	})
	return id
}

// jobEnd waits until job ended and returns its status and result code.
func (s *server) jobEnd(t *testing.T, id string) (string, string) {
	t.Helper()
	var status string
	var code sql.NullString
	eventually(t, "the job ended", func() bool {
		var finished sql.NullString
		err := s.db.Read().QueryRowContext(context.Background(), `SELECT status, result_code, finished FROM jobs WHERE id = ?`, id).Scan(&status, &code, &finished)
		if err != nil {
			t.Fatal(err)
		}
		return finished.Valid
	})
	return status, code.String
}

// jobLog reads the stored log of a job.
func (s *server) jobLog(t *testing.T, id string) []agents.LogEntry {
	t.Helper()
	var file sql.NullString
	eventually(t, "the log is compressed", func() bool {
		if err := s.db.Read().QueryRowContext(context.Background(), `SELECT log_file FROM jobs WHERE id = ?`, id).Scan(&file); err != nil {
			t.Fatal(err)
		}
		return strings.HasSuffix(file.String, ".gz")
	})
	if file.String != agents.JobsDir+"/"+id+".log.gz" {
		t.Fatalf("log file %q", file.String)
	}
	p := filepath.Join(s.data, file.String)
	if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("log: %v %v", st, err)
	}
	if _, err := os.Stat(strings.TrimSuffix(p, ".gz")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the plain log stayed: %v", err)
	}
	f, err := os.Open(p) // #nosec G304 -- test
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	var out []agents.LogEntry
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var e agents.LogEntry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("log line %q: %v", sc.Text(), err)
		}
		out = append(out, e)
	}
	return out
}

func logText(entries []agents.LogEntry) string {
	var b strings.Builder
	for _, e := range entries {
		b.WriteString(e.Text)
	}
	return b.String()
}

// lastDeploy reads the last deploy of stack on host once there is one. The server stores a job
// as ended first and records its deploy right after (deployEnded), so a read right after jobEnd
// may come between the two.
func (s *server) lastDeploy(t *testing.T, host, stack string) (string, []protocol.Access) {
	t.Helper()
	var last string
	var access []protocol.Access
	eventually(t, "the deploy is recorded", func() bool {
		var err error
		if last, access, err = s.reg.LastDeploy(context.Background(), host, stack); err != nil {
			t.Fatal(err)
		}
		return last != ""
	})
	return last, access
}

// A deploy runs from the queue to the host and back: the files of the commit land in the folder
// of the stack with the mode that files sets, the .env with 0600 and its values blacked out of
// the log, the settings of rosdock stay in the repository, and the server keeps the log and the
// deploy. A second deploy finds the file a person changed on the host and overwrites nothing.
func TestDeployEndToEnd(t *testing.T) {
	s, data := deployServer(t)
	const host = "nas.example.org"
	commit := s.commitFiles(t, map[string]string{
		host + "/shop/compose.yaml":   "services:\n  app:\n    image: nginx\n    volumes: [./conf/app.conf:/etc/app.conf:ro]\n",
		host + "/shop/conf/app.conf":  "listen 80\n",
		host + "/shop/.env":           "TOKEN=" + canary + "\n",
		host + "/shop/_rosdock.yml":   "files:\n  conf/app.conf: {mode: \"0640\"}\n",
		host + "/shop/.rosdockignore": "data/\n",
	})
	model := `{"name":"shop","services":{"app":{"image":"nginx","volumes":[{"type":"bind","source":"@DIR@/conf/app.conf","target":"/etc/app.conf","read_only":true}]}}}`
	if err := os.WriteFile(filepath.Join(data, "compose.json"), []byte(model), 0o600); err != nil {
		t.Fatal(err)
	}
	a := startAgent(t, s, s.invite(t, host), data)
	id := s.deployWhenReady(t, agents.DeployRequest{Host: host, Stack: "shop", Commit: commit, Actor: "rosdock-user"})
	// The first may have ended already, then the second is taken; TestDeployRefusals in the server
	// checks the refusal itself.
	id1b, err := s.reg.Deploy(context.Background(), agents.DeployRequest{Host: host, Stack: "shop", Commit: commit, Actor: "rosdock-user"})
	if err != nil && !errors.Is(err, agents.ErrStackBusy) {
		t.Fatalf("second deploy while the first is open: %v", err)
	}
	if err == nil { // taken, so it ends before the host changes a file
		s.jobEnd(t, id1b)
	}
	if status, code := s.jobEnd(t, id); status != protocol.JobSucceeded {
		t.Fatalf("deploy: %s %s\n%s", status, code, a.log.String())
	}
	dir := filepath.Join(s.stacksDir, "shop")
	for name, want := range map[string]os.FileMode{"compose.yaml": 0o644, "conf/app.conf": 0o640, ".env": 0o600} {
		st, err := os.Stat(filepath.Join(dir, name))
		if err != nil || st.Mode().Perm() != want {
			t.Errorf("%s: %v %v, want %v", name, st, err, want)
		}
	}
	for _, name := range []string{"_rosdock.yml", ".rosdockignore"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s reached the host: %v", name, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".env")); string(b) != "TOKEN="+canary+"\n" { // #nosec G304 -- test
		t.Errorf(".env: %q", b)
	}
	if last, access := s.lastDeploy(t, host, "shop"); last != commit || len(access) != 0 {
		t.Fatalf("last deploy: %q %v", last, access)
	}
	entries := s.jobLog(t, id)
	text := logText(entries)
	if !strings.Contains(text, "Container shop-app-1 Started") || strings.Contains(text, canary) {
		t.Errorf("log:\n%s", text)
	}
	for i, e := range entries {
		if e.Seq != uint64(i+1) || e.At == "" {
			t.Errorf("entry %d: %+v", i, e)
		}
	}

	// A person changes the file on the host; the repository changes it as well.
	if err := os.WriteFile(filepath.Join(dir, "conf", "app.conf"), []byte("listen 8080\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	commit2 := s.commitFiles(t, map[string]string{host + "/shop/conf/app.conf": "listen 81\n"})
	id2 := s.deployWhenReady(t, agents.DeployRequest{Host: host, Stack: "shop", Commit: commit2, Actor: "rosdock-user"})
	if status, code := s.jobEnd(t, id2); status != protocol.JobFailed || code != protocol.ResultChangedOnHost {
		t.Fatalf("deploy over a change on the host: %s %s", status, code)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "conf", "app.conf")); string(b) != "listen 8080\n" { // #nosec G304 -- test
		t.Errorf("the change on the host was overwritten: %q", b)
	}
	// The log is packed after the server would have recorded the deploy (deployEnded): only then
	// does the last deploy tell that the failed one was not recorded.
	s.jobLog(t, id2)
	if last, _, _ := s.reg.LastDeploy(context.Background(), host, "shop"); last != commit {
		t.Errorf("a failed deploy became the last one: %s", last)
	}
	noCanary(t, s, a)
}

// Architecture 5.8, 5.9: the files and the log of a job are only for the agent it was offered
// to, and only while it is open; a log keeps each part once and notes the parts that never came;
// a check has files but no log, and its result reaches the one who asked.
func TestDeployWire(t *testing.T) {
	s, _ := deployServer(t)
	const host = "a.example.org"
	k := enrollRaw(t, s, host)
	kb := enrollRaw(t, s, "b.example.org")
	settings := ""
	poll := func() protocol.PollOK {
		t.Helper()
		p := protocol.Poll{Platform: "linux/amd64", Deploy: protocol.DeployReady, Settings: settings}
		status, m := raw(t, s, "/agent/v1/poll", k, protocol.TypePoll, host, p, s.clock.now(), 0)
		var ok protocol.PollOK
		if status != http.StatusOK || m.DecodeBody(&ok) != nil {
			t.Fatalf("poll: %d %s", status, errorCode(m))
		}
		if ok.Settings != nil {
			settings = ok.Settings.Version
		}
		return ok
	}
	type answer struct {
		status int
		code   string
		m      *protocol.Message
	}
	send := func(from *protocol.PrivateKey, name, path, typ string, body any) answer {
		t.Helper()
		status, m := raw(t, s, path, from, typ, name, body, s.clock.now(), 0)
		return answer{status, errorCode(m), m}
	}
	payload := func(from *protocol.PrivateKey, name, id string) answer {
		t.Helper()
		return send(from, name, "/agent/v1/jobs/payload", protocol.TypeJobPayloadRequest, protocol.PayloadRequest{Job: id})
	}
	logPart := func(from *protocol.PrivateKey, name, id string, seq uint64, text string) answer {
		t.Helper()
		return send(from, name, "/agent/v1/jobs/log", protocol.TypeJobLog, protocol.JobLog{Job: id, Seq: seq, Stream: protocol.StreamStdout, Text: text})
	}
	result := func(id string, data any) answer {
		t.Helper()
		b, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		return send(k, host, "/agent/v1/jobs/result", protocol.TypeJobResult, protocol.JobResult{Job: id, Status: protocol.JobSucceeded, Data: b})
	}
	want := func(what string, a answer, status int, code string) {
		t.Helper()
		if a.status != status || a.code != code {
			t.Errorf("%s: %d %q, want %d %q", what, a.status, a.code, status, code)
		}
	}
	poll()
	commit := s.commitFiles(t, map[string]string{host + "/shop/compose.yaml": "services:\n  app:\n    image: nginx\n", host + "/shop/.env": "A=1\n"})
	id, err := s.reg.Deploy(context.Background(), agents.DeployRequest{Host: host, Stack: "shop", Commit: commit, Actor: "rosdock-user"})
	if err != nil {
		t.Fatal(err)
	}
	want("files before the offer", payload(k, host, id), http.StatusNotFound, protocol.CodeJobUnknown)
	want("log before the offer", logPart(k, host, id, 1, "x\n"), http.StatusNotFound, protocol.CodeJobUnknown)
	if ok := poll(); len(ok.Jobs) != 1 || ok.Jobs[0].ID != id {
		t.Fatalf("offered: %+v", ok.Jobs)
	}
	a := payload(k, host, id)
	var pl protocol.Payload
	if a.status != http.StatusOK || a.m.Type != protocol.TypeJobPayload || a.m.DecodeBody(&pl) != nil || pl.Check() != nil {
		t.Fatalf("files: %d %s", a.status, a.code)
	}
	if pl.Job != id || pl.Commit != commit || len(pl.Files) != 2 || pl.Files[0].Path != ".env" || !pl.Files[0].Secret {
		t.Errorf("payload: %+v", pl)
	}
	want("files for another agent", payload(kb, "b.example.org", id), http.StatusNotFound, protocol.CodeJobUnknown)
	want("log of another agent", logPart(kb, "b.example.org", id, 1, "x\n"), http.StatusNotFound, protocol.CodeJobUnknown)
	want("log part 1", logPart(k, host, id, 1, "one\n"), http.StatusOK, "")
	want("log part 3", logPart(k, host, id, 3, "three\n"), http.StatusOK, "")
	want("log part again", logPart(k, host, id, 1, "one again\n"), http.StatusOK, "")
	// M-SEC-07: the log and the request of the files may not be compressed.
	for typ, body := range map[string]any{protocol.TypeJobLog: protocol.JobLog{Job: id, Seq: 5, Stream: protocol.StreamStdout, Text: "x\n"},
		protocol.TypeJobPayloadRequest: protocol.PayloadRequest{Job: id}} {
		path := map[string]string{protocol.TypeJobLog: "/agent/v1/jobs/log", protocol.TypeJobPayloadRequest: "/agent/v1/jobs/payload"}[typ]
		status, m := raw(t, s, path, k, typ, host, body, s.clock.now(), protocol.FlagGzip)
		if status != http.StatusBadRequest || errorCode(m) != protocol.CodeType {
			t.Errorf("%s compressed: %d %s", typ, status, errorCode(m))
		}
	}
	want("result", result(id, protocol.DeployData{Written: 2}), http.StatusOK, "")
	want("files after the result", payload(k, host, id), http.StatusConflict, protocol.CodeJobFinished)
	want("log after the result", logPart(k, host, id, 4, "x\n"), http.StatusConflict, protocol.CodeJobFinished)
	if got := logText(s.jobLog(t, id)); got != "one\n(1 part of this log did not reach the server)\nthree\n" {
		t.Errorf("log: %q", got)
	}

	// A check: the files without the log, and the access it found.
	type checked struct {
		d    *protocol.CheckData
		code string
		err  error
	}
	ch := make(chan checked, 1)
	go func() {
		d, code, err := s.reg.CheckStack(context.Background(), host, "shop", commit, "rosdock-user")
		ch <- checked{d, code, err}
	}()
	var cid string
	eventually(t, "the check is offered", func() bool {
		ok := poll()
		for _, j := range ok.Jobs {
			if j.Kind == protocol.KindStackCheck {
				cid = j.ID
			}
		}
		return cid != ""
	})
	if a := payload(k, host, cid); a.status != http.StatusOK || a.m.DecodeBody(&pl) != nil || pl.Job != cid || len(pl.Files) != 2 {
		t.Fatalf("files of the check: %d %s %+v", a.status, a.code, pl)
	}
	want("log of a check", logPart(k, host, cid, 1, "x\n"), http.StatusNotFound, protocol.CodeJobUnknown)
	access := []protocol.Access{{Service: "app", Kind: protocol.AccessBind, Detail: "/srv"}}
	want("result of the check", result(cid, protocol.CheckData{Access: access}), http.StatusOK, "")
	select {
	case c := <-ch:
		if c.err != nil || len(c.d.Access) != 1 || c.d.Access[0] != access[0] {
			t.Fatalf("check: %+v %s %v", c.d, c.code, c.err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the check did not end")
	}
}
