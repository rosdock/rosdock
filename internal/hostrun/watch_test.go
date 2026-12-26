package hostrun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/moby/moby/api/types/container"
	"github.com/rosdock/rosdock/internal/collect"
	"github.com/rosdock/rosdock/internal/dockerapi"
	"github.com/rosdock/rosdock/internal/protocol"
)

// watchDocker is the Docker of a deploy that is watched: what each container looks like, as a
// function of how often it was looked at, and its log.
type watchDocker struct {
	*deployDocker
	mu      sync.Mutex
	looks   map[string]int
	inspect func(id string, look int) container.InspectResponse
	logs    map[string][]dockerapi.LogLine
	since   time.Time
	fail    map[string]bool // containers Docker does not answer for, "gone:id" removed after the first look, "cut:id" a log longer than read
	read    map[string]bool // containers whose log was read
	list    func([]container.Summary) []container.Summary
}

func (w *watchDocker) Containers(ctx context.Context) ([]container.Summary, error) {
	all, err := w.deployDocker.Containers(ctx)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.list != nil && err == nil {
		all = w.list(all)
	}
	return all, err
}

func (w *watchDocker) Container(ctx context.Context, id string) (container.InspectResponse, error) {
	if ctx.Err() != nil {
		return container.InspectResponse{}, ctx.Err()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.looks[id]++
	if w.fail[id] {
		return container.InspectResponse{}, errors.New("no answer")
	}
	if w.fail["gone:"+id] && w.looks[id] > 1 {
		return container.InspectResponse{}, dockerapi.ErrNotFound
	}
	return w.inspect(id, w.looks[id]), nil
}

func (w *watchDocker) Logs(ctx context.Context, id string, since time.Time, _ bool) ([]dockerapi.LogLine, bool, error) {
	if w.fail["hang:"+id] {
		<-ctx.Done()
		return nil, false, ctx.Err()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.since = since
	w.read[id] = true
	if w.fail["log:"+id] {
		return nil, false, errors.New("the log driver cannot be read")
	}
	return w.logs[id], w.fail["cut:"+id], nil
}

func running(service, id string) container.Summary {
	return container.Summary{ID: id, State: container.StateRunning,
		Labels: map[string]string{labelProject: "shop", labelService: service}}
}

func newWatchEnv(t *testing.T, w *protocol.Watch) (*deployEnv, *watchDocker) {
	t.Helper()
	was := watchEvery
	watchEvery = 20 * time.Millisecond
	t.Cleanup(func() { watchEvery = was })
	e := newDeployEnv(t)
	wd := &watchDocker{deployDocker: e.docker, looks: map[string]int{}, read: map[string]bool{}}
	e.host.Docker = wd
	env := secretFile(".env", "DB_PASSWORD=s3cret-password-1\n")
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {web: {image: nginx}, db: {image: postgres}}\n"), env},
		Watch: w}
	e.setup = fakeSetup{Config: `{"name":"shop","services":{"web":{"image":"nginx"},"db":{"image":"postgres"}}}`}
	e.docker.after = []container.Summary{running("web", "a1"), running("db", "b1")}
	return e, wd
}

func watchOf(t *testing.T, res protocol.JobResult) *protocol.WatchResult {
	t.Helper()
	if res.Status != protocol.JobSucceeded {
		t.Fatalf("%+v", res)
	}
	d := data(t, res)
	if d.Watch == nil {
		t.Fatal("no watch result")
	}
	return d.Watch
}

// D-102, D-187: after up the host watches the services; lines that look like a warning or an
// error are counted, at most 20 kept, errors first and redacted; a healthcheck that has not
// passed yet is a warning. The place of the job is given back when the watching starts.
func TestDeployWatch(t *testing.T) {
	e, wd := newWatchEnv(t, &protocol.Watch{Seconds: 1, Error: []string{`OOPS`}})
	wd.inspect = func(id string, _ int) container.InspectResponse {
		st := &container.State{Status: container.StateRunning}
		if id == "b1" {
			st.Health = &container.Health{Status: container.Starting}
		}
		return container.InspectResponse{ID: id, State: st, Config: &container.Config{}}
	}
	wd.logs = map[string][]dockerapi.LogLine{
		"a1": {
			{At: "2026-12-24T10:00:01.000000001Z", Text: "INFO listening on :80"},
			{At: "2026-12-24T10:00:02.000000001Z", Text: "WARN disk almost full"},
			{At: "2026-12-24T10:00:03.000000001Z", Text: `level=error msg="login failed" password=s3cret-password-1`},
			{At: "2026-12-24T10:00:04.000000001Z", Text: "something OOPS happened"},
		},
		"b1": {{At: "2026-12-24T10:00:05.000000001Z", Stderr: true, Text: "error in lower case is no error"}},
	}
	idle := 0
	e.host.Idle = func() { idle++ }
	before := time.Now()
	w := watchOf(t, e.run(protocol.DeployParams{}))
	if w.Result != protocol.WatchErrors || w.Errors != 2 || w.Warnings != 1 || w.Cut || w.Seconds != 1 {
		t.Errorf("result %+v", w)
	}
	if len(w.Lines) != 3 || w.Lines[0].Level != protocol.LevelError || w.Lines[2].Level != protocol.LevelWarn || w.Lines[0].Service != "web" {
		t.Fatalf("lines %+v", w.Lines)
	}
	for _, l := range w.Lines {
		if strings.Contains(l.Text, "s3cret-password-1") {
			t.Errorf("a secret in a line: %q", l.Text)
		}
	}
	// The services in the order of their names.
	if len(w.Services) != 2 || w.Services[1].Service != "web" || w.Services[1].Problem != "" ||
		w.Services[0].Service != "db" || w.Services[0].Problem != protocol.WatchStarting || w.Services[0].Health != "starting" {
		t.Errorf("services %+v", w.Services)
	}
	if idle != 1 {
		t.Errorf("idle called %d times", idle)
	}
	if wd.since.Before(before) || wd.looks["a1"] < 3 {
		t.Errorf("logs since %v (deploy from %v), %d looks", wd.since, before, wd.looks["a1"])
	}
	phases := 0
	for _, m := range e.link.logs {
		if m.Phase != "" {
			phases++
			if m.Phase != protocol.PhaseWatch || m.Stream != protocol.StreamRosdock || m.Check() != nil {
				t.Errorf("phase message %+v", m)
			}
		}
	}
	if phases != 1 || !strings.Contains(e.link.text(), "Watched: errors") {
		t.Errorf("%d phase messages, log:\n%s", phases, e.link.text())
	}
}

// A one-off service that ended with 0 is clean, though Docker marks a container with a check that
// ended unhealthy, also when its last check passed.
func TestDeployWatchEndedCleanly(t *testing.T) {
	e, wd := newWatchEnv(t, &protocol.Watch{Seconds: 1})
	made := time.Now().UTC().Format(time.RFC3339Nano)
	wd.inspect = func(id string, _ int) container.InspectResponse {
		st := &container.State{Status: container.StateRunning}
		if id == "b1" {
			st = &container.State{Status: container.StateExited, ExitCode: 0, FinishedAt: time.Now().UTC().Format(time.RFC3339Nano),
				Health: &container.Health{Status: container.Unhealthy}}
		}
		return container.InspectResponse{ID: id, Created: made, State: st, Config: &container.Config{}}
	}
	w := watchOf(t, e.run(protocol.DeployParams{}))
	if w.Result != protocol.WatchClean || len(w.Services) != 2 || w.Services[0].Problem != "" || w.Services[0].Health != "" {
		t.Errorf("result %+v", w)
	}
}

// A container that restarts and one that exits with an error are errors; a new deploy of the
// stack ends the watching early, and takes the stack once it ended.
func TestDeployWatchRestartsAndCut(t *testing.T) {
	e, wd := newWatchEnv(t, &protocol.Watch{Seconds: 600})
	wd.inspect = func(id string, look int) container.InspectResponse {
		st := &container.State{Status: container.StateRunning}
		if id == "b1" && look > 1 {
			st.Status, st.ExitCode = container.StateExited, 3
		}
		return container.InspectResponse{ID: id, State: st, RestartCount: look - 1, Config: &container.Config{Tty: true}}
	}
	done := make(chan protocol.JobResult, 1)
	go func() { done <- e.run(protocol.DeployParams{}) }()
	deadline := time.Now().Add(30 * time.Second)
	for !e.link.has(protocol.PhaseWatch) {
		if time.Now().After(deadline) {
			t.Fatal("the watching did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	// While it watches, the working folder of the job is gone.
	if entries, _ := os.ReadDir(filepath.Join(e.data, RunDir)); len(entries) != 0 {
		t.Errorf("working folders while watching: %v", entries)
	}
	if !e.host.Busy.endWatch(context.Background(), "shop", 30*time.Second) {
		t.Fatal("the new deploy did not get the stack")
	}
	e.host.Busy.release("shop")
	var res protocol.JobResult
	select {
	case res = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the deploy did not end")
	}
	w := watchOf(t, res)
	if !w.Cut || w.Seconds >= 600 || w.Result != protocol.WatchErrors {
		t.Errorf("result %+v", w)
	}
	if w.Services[1].Problem != protocol.WatchRestarted || w.Services[1].Restarts < 1 ||
		w.Services[0].Problem != protocol.WatchRestarted || w.Services[0].ExitCode != 3 {
		t.Errorf("services %+v", w.Services)
	}
	if !strings.Contains(e.link.text(), "a new deploy of the stack starts") || strings.Contains(e.link.text(), "Docker did not answer") || w.Incomplete {
		t.Errorf("log:\n%s", e.link.text())
	}
}

// What a result holds of the lines: all counted, at most 20 kept with errors first, each
// cleaned of terminal sequences before the secrets are blacked out, and cut to 512 bytes.
func TestDeployWatchLines(t *testing.T) {
	e, wd := newWatchEnv(t, &protocol.Watch{Seconds: 1})
	wd.inspect = func(id string, _ int) container.InspectResponse {
		return container.InspectResponse{ID: id, State: &container.State{Status: container.StateRunning}}
	}
	var lines []dockerapi.LogLine
	lines = append(lines, dockerapi.LogLine{At: "2026-12-24T10:00:00.000000001Z", Text: "WARN first, but warnings come after errors"})
	for i := range 25 {
		lines = append(lines, dockerapi.LogLine{At: "2026-12-24T10:00:01.000000001Z", Text: fmt.Sprintf("\x1b[31mERROR\x1b[0m %d login s3cret-\x1b[1mpassword-1", i)})
	}
	lines = append(lines, dockerapi.LogLine{At: "2026-12-24T10:00:02.000000001Z", Text: "ERROR " + strings.Repeat("é", 2000)})
	wd.logs = map[string][]dockerapi.LogLine{"a1": lines}
	w := watchOf(t, e.run(protocol.DeployParams{}))
	if w.Errors != 26 || w.Warnings != 1 || len(w.Lines) != protocol.MaxWatchLines || w.Result != protocol.WatchErrors {
		t.Fatalf("%d errors, %d warnings, %d lines, %s", w.Errors, w.Warnings, len(w.Lines), w.Result)
	}
	for _, l := range w.Lines {
		if l.Level != protocol.LevelError || strings.Contains(l.Text, "s3cret") || strings.Contains(l.Text, "\x1b") || !strings.HasPrefix(l.Text, "ERROR ") {
			t.Errorf("line %q", l.Text)
		}
	}
	if err := w.Check(); err != nil {
		t.Error(err)
	}
	e2, wd2 := newWatchEnv(t, &protocol.Watch{Seconds: 1})
	wd2.inspect = wd.inspect
	wd2.logs = map[string][]dockerapi.LogLine{"a1": lines[25:]}
	w = watchOf(t, e2.run(protocol.DeployParams{}))
	if len(w.Lines) != 2 || len(w.Lines[1].Text) > protocol.MaxWatchLine || len(w.Lines[1].Text) < protocol.MaxWatchLine-1 || !utf8.ValidString(w.Lines[1].Text) {
		t.Errorf("lines %+v", w.Lines)
	}
}

// Only what up started is watched: a one-off container of `compose run` and one that had
// stopped before up are left out; a container up made counts every restart, also one before
// the first look.
func TestDeployWatchOnlyWhatUpStarted(t *testing.T) {
	e, wd := newWatchEnv(t, &protocol.Watch{Seconds: 1})
	oneOff := running("web", "o1")
	oneOff.Labels[labelOneOff] = "True"
	e.docker.after = append(e.docker.after, oneOff, running("db", "l1"))
	later := time.Now().Add(time.Hour).Format(time.RFC3339Nano)
	wd.inspect = func(id string, _ int) container.InspectResponse {
		switch id {
		case "a1":
			return container.InspectResponse{ID: id, Created: later, RestartCount: 2, State: &container.State{Status: container.StateRunning}}
		case "o1":
			return container.InspectResponse{ID: id, State: &container.State{Status: container.StateExited, ExitCode: 1}}
		case "l1":
			return container.InspectResponse{ID: id, Created: "2020-01-01T00:00:00Z",
				State: &container.State{Status: container.StateExited, ExitCode: 2, FinishedAt: "2020-01-02T00:00:00Z"}}
		}
		return container.InspectResponse{ID: id, RestartCount: 5, State: &container.State{Status: container.StateRunning}}
	}
	wd.logs = map[string][]dockerapi.LogLine{"o1": {{Text: "ERROR from a one-off"}}, "l1": {{Text: "ERROR from before"}}}
	w := watchOf(t, e.run(protocol.DeployParams{}))
	if w.Errors != 0 || w.Services[1].Restarts != 2 || w.Services[1].Problem != protocol.WatchRestarted ||
		w.Services[0].Restarts != 0 || w.Services[0].Problem != "" || w.Services[0].ExitCode != 0 {
		t.Errorf("result %+v", w)
	}
	if wd.looks["o1"] != 0 || wd.looks["l1"] != 1 || wd.read["o1"] || wd.read["l1"] {
		t.Errorf("looks %v, logs read %v", wd.looks, wd.read)
	}
}

// What could not be seen is never clean: Docker that does not answer, a log that cannot be
// read; each said once in the log of the job. A service with no container is gone.
func TestDeployWatchIncomplete(t *testing.T) {
	e, wd := newWatchEnv(t, &protocol.Watch{Seconds: 1})
	wd.inspect = func(id string, _ int) container.InspectResponse {
		return container.InspectResponse{ID: id, State: &container.State{Status: container.StateRunning}}
	}
	wd.fail = map[string]bool{"b1": true, "log:a1": true}
	w := watchOf(t, e.run(protocol.DeployParams{}))
	if !w.Incomplete || w.Result != protocol.WatchWarnings || w.Services[0].Problem != "" {
		t.Errorf("result %+v", w)
	}
	text := e.link.text()
	if strings.Count(text, "Docker did not answer") != 1 || strings.Count(text, "could not be read") != 1 ||
		!strings.Contains(text, "not everything could be seen") {
		t.Errorf("log:\n%s", text)
	}
	// Reading the logs takes too long: what is left is not looked at.
	was := watchLogsTimeout
	watchLogsTimeout = 200 * time.Millisecond
	t.Cleanup(func() { watchLogsTimeout = was })
	e, wd = newWatchEnv(t, &protocol.Watch{Seconds: 1})
	wd.inspect = func(id string, _ int) container.InspectResponse {
		return container.InspectResponse{ID: id, State: &container.State{Status: container.StateRunning}}
	}
	wd.fail = map[string]bool{"hang:a1": true}
	w = watchOf(t, e.run(protocol.DeployParams{}))
	if !w.Incomplete || w.Result != protocol.WatchWarnings || !strings.Contains(e.link.text(), "took too long") {
		t.Errorf("result %+v, log:\n%s", w, e.link.text())
	}
	e, wd = newWatchEnv(t, &protocol.Watch{Seconds: 1})
	wd.inspect = func(id string, _ int) container.InspectResponse {
		return container.InspectResponse{ID: id, State: &container.State{Status: container.StateRunning}}
	}
	wd.list = func(all []container.Summary) []container.Summary {
		if len(wd.looks) > 0 { // after the first look db has no container
			return all[:1]
		}
		return all
	}
	w = watchOf(t, e.run(protocol.DeployParams{}))
	if w.Incomplete || w.Result != protocol.WatchErrors || w.Services[0].Problem != protocol.WatchGone {
		t.Errorf("result %+v", w)
	}
	// The container is removed between the list and the look at it: gone, not a Docker that
	// does not answer.
	e, wd = newWatchEnv(t, &protocol.Watch{Seconds: 1})
	wd.inspect = func(id string, _ int) container.InspectResponse {
		return container.InspectResponse{ID: id, State: &container.State{Status: container.StateRunning}}
	}
	wd.fail = map[string]bool{"gone:b1": true}
	w = watchOf(t, e.run(protocol.DeployParams{}))
	if w.Incomplete || w.Result != protocol.WatchErrors || w.Services[0].Problem != protocol.WatchGone ||
		strings.Contains(e.link.text(), "Docker did not answer") {
		t.Errorf("result %+v, log:\n%s", w, e.link.text())
	}
	// A log longer than rosdock reads: its start since up was not seen.
	e, wd = newWatchEnv(t, &protocol.Watch{Seconds: 1})
	wd.inspect = func(id string, _ int) container.InspectResponse {
		return container.InspectResponse{ID: id, State: &container.State{Status: container.StateRunning}}
	}
	wd.fail = map[string]bool{"cut:a1": true}
	w = watchOf(t, e.run(protocol.DeployParams{}))
	if !w.Incomplete || w.Result != protocol.WatchWarnings || !strings.Contains(e.link.text(), "only its end was looked at") {
		t.Errorf("result %+v, log:\n%s", w, e.link.text())
	}
	// A Docker that cannot read logs: nothing was seen of them, so it is not clean.
	e, wd = newWatchEnv(t, &protocol.Watch{Seconds: 1})
	wd.inspect = func(id string, _ int) container.InspectResponse {
		return container.InspectResponse{ID: id, State: &container.State{Status: container.StateRunning}}
	}
	e.host.Docker = noLogs{wd}
	w = watchOf(t, e.run(protocol.DeployParams{}))
	if !w.Incomplete || w.Result != protocol.WatchWarnings || len(wd.read) != 0 {
		t.Errorf("result %+v, read %v", w, wd.read)
	}
}

// noLogs is a Docker without a way to read logs.
type noLogs struct{ collect.Docker }

// Without Watch in the payload, or with nothing started, there is no watching.
func TestDeployWithoutWatch(t *testing.T) {
	e, _ := newWatchEnv(t, nil)
	if d := data(t, e.run(protocol.DeployParams{})); d.Watch != nil {
		t.Errorf("watched without being asked: %+v", d.Watch)
	}
	if e.link.has(protocol.PhaseWatch) {
		t.Error("a phase message without watching")
	}
}

// A stack whose job does more than watch stays busy for a new deploy.
func TestBusyEndWatch(t *testing.T) {
	var b Busy
	if !b.take("shop") {
		t.Fatal("take")
	}
	if b.endWatch(context.Background(), "shop", time.Second) {
		t.Error("a job that does not watch was ended")
	}
	ended := false
	b.watching("shop", func() { ended = true; go b.release("shop") })
	if !b.endWatch(context.Background(), "shop", 5*time.Second) || !ended {
		t.Error("the watching job was not ended")
	}
	if b.take("shop") {
		t.Error("the stack is free after endWatch took it")
	}
	b.release("shop")
	if !b.endWatch(context.Background(), "other", time.Second) {
		t.Error("a free stack was not taken")
	}
	// The wait ends just as the stack is given back: both are ready, and it is taken.
	b.release("other")
	for range 100 {
		if !b.take("shop") {
			t.Fatal("take")
		}
		b.watching("shop", func() { b.release("shop") })
		if !b.endWatch(context.Background(), "shop", 0) {
			t.Fatal("a stack given back as the wait ended was refused")
		}
		b.release("shop")
	}
}

func TestClassify(t *testing.T) {
	custom := compiled([]string{`(?i)disk full`, `[`})
	for text, want := range map[string]string{
		"ERROR: cannot connect":                      protocol.LevelError,
		"2026/12/24 FATAL boom":                      protocol.LevelError,
		"panic: runtime error":                       protocol.LevelError,
		"Traceback (most recent call last):":         protocol.LevelError,
		`time=x level=error msg=y`:                   protocol.LevelError,
		`{"level":"fatal","msg":"x"}`:                protocol.LevelError,
		"[WARNING] slow query":                       protocol.LevelWarn,
		"level=warn msg=x":                           protocol.LevelWarn,
		`{"level": "warning"}`:                       protocol.LevelWarn,
		"Disk Full soon":                             protocol.LevelWarn,
		"no errors here":                             "",
		"ERRORS=0":                                   "",
		"a Traceback (most recent call last) quoted": "",
	} {
		if got := classify(text, custom, nil); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	if len(custom) != 1 {
		t.Errorf("a pattern that does not compile was kept: %d", len(custom))
	}
}

// has reports whether a message of the phase arrived.
func (l *fakeLink) has(phase string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, m := range l.logs {
		if m.Phase == phase {
			return true
		}
	}
	return false
}
