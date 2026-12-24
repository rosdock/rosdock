package hostrun

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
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
}

func (w *watchDocker) Container(_ context.Context, id string) (container.InspectResponse, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.looks[id]++
	return w.inspect(id, w.looks[id]), nil
}

func (w *watchDocker) Logs(_ context.Context, id string, since time.Time, _ bool) ([]dockerapi.LogLine, bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.since = since
	return w.logs[id], false, nil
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
	wd := &watchDocker{deployDocker: e.docker, looks: map[string]int{}}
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

// A container that restarts, one that exits with an error and one that is gone are errors; a
// new deploy of the stack ends the watching early, and takes the stack once it ended.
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
	// A deploy that is not watching keeps the stack: only a watching one ends.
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
	if !strings.Contains(e.link.text(), "a new deploy of the stack starts") {
		t.Errorf("log:\n%s", e.link.text())
	}
}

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
