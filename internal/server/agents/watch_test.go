package agents

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/store"
)

// D-187: the settings of watching go only to a host that says it watches; a deploy that only
// watches holds no place of the queue and not its stack, and while it is open the next deploy
// of the stack asks for all of its access; its late result never replaces a newer deploy.
func TestDeployWatching(t *testing.T) {
	e := deployRegistry(t)
	c := e.commit(t, map[string]string{"_rosdock.yml": "queue:\n  max_parallel: 1\nwatch:\n  seconds: 60\n  error: [OOPS]\n",
		nas + "/a/compose.yaml": composeText, nas + "/b/compose.yaml": composeText, nas + "/shop/compose.yaml": composeText})
	ctx := context.Background()

	if pl := e.payload(t, c); pl.Watch != nil {
		t.Errorf("watch sent to an agent that does not say it watches: %+v", pl.Watch)
	}
	e.r.mu.Lock()
	e.r.byName[nas].watch = true
	e.r.mu.Unlock()
	if pl := e.payload(t, c); pl.Watch == nil || pl.Watch.Seconds != 60 || len(pl.Watch.Error) != 1 {
		t.Errorf("watch: %+v", pl.Watch)
	}

	bind := []protocol.Access{{Service: "app", Kind: protocol.AccessBind, Detail: "/srv"}}
	minutes := 0
	deploy := func(stack string, confirmed bool) (string, error) {
		minutes++ // jobs queued one after another, as in life
		e.clk.set(t0.Add(time.Duration(minutes) * time.Minute))
		e.heard(nas, e.clk.Now())
		return e.r.Deploy(ctx, DeployRequest{Host: nas, Stack: stack, Commit: c, Allowed: bind, Confirmed: confirmed, Actor: "rosdock-user"})
	}
	var mu sync.Mutex
	var events []JobEvent
	e.r.o.OnJob = func(ev JobEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}
	lastWatch := func(want string) {
		t.Helper()
		v, err := e.r.LastWatch(ctx, nas, "a")
		if err != nil || v.ID != want {
			t.Errorf("last deploy that watched: %s %v, want %s", v.ID, err, want)
		}
	}
	if _, err := e.r.LastWatch(ctx, nas, "a"); !errors.Is(err, ErrJobNotFound) {
		t.Errorf("last deploy that watched, never deployed: %v", err)
	}
	first, err := deploy("a", true)
	if err != nil {
		t.Fatal(err)
	}
	e.succeed(t, first, bind)
	lastWatch(first)

	second, err := deploy("a", false) // the access of the last deploy: no confirmation
	if err != nil {
		t.Fatal(err)
	}
	other, err := deploy("b", true)
	if err != nil {
		t.Fatal(err)
	}
	if e.status(second) != jobReady || e.status(other) != jobQueued {
		t.Fatalf("statuses: %s %s", e.status(second), e.status(other))
	}
	if _, err := deploy("a", true); !errors.Is(err, ErrStackBusy) {
		t.Fatalf("a deploy that does more than watch holds its stack: %v", err)
	}

	// The host starts watching: the place goes to the next deploy, the stack is free.
	log := func(id string, seq uint64, phase string) {
		t.Helper()
		if err := e.r.appendLog(e.job(t, id), protocol.JobLog{Job: id, Seq: seq, Stream: protocol.StreamRosdock, Text: "Watching the services\n", Phase: phase}); err != nil {
			t.Fatal(err)
		}
	}
	log(second, 1, "")
	if e.job(t, second).watching {
		t.Fatal("a part without phase started watching")
	}
	log(second, 2, protocol.PhaseWatch)
	if e.status(other) != jobReady {
		t.Errorf("the watching deploy still holds the place of the queue: %s", e.status(other))
	}
	if v, err := e.r.Job(ctx, second); err != nil || !v.Watching || v.Status != jobReady {
		t.Errorf("job view: %+v %v", v, err)
	}
	mu.Lock()
	told := slices.ContainsFunc(events, func(ev JobEvent) bool { return ev.ID == second && ev.Watching })
	mu.Unlock()
	if !told {
		t.Error("the pages were not told that the deploy watches")
	}
	lastWatch(second)
	// While it watches, the next deploy of the stack is compared with nothing.
	var ce *ConfirmError
	if _, err := deploy("a", false); !errors.As(err, &ce) || len(ce.Gained) != 1 {
		t.Fatalf("the access of the last deploy counted while another one watches: %v", err)
	}
	third, err := deploy("a", true)
	if err != nil {
		t.Fatalf("a new deploy while the open one watches: %v", err)
	}
	if v, _ := e.r.Job(ctx, third); v.Watching {
		t.Error("the new deploy watches")
	}

	// The new deploy ends first; the result of the one that watched comes after and is not the
	// last deploy.
	e.succeed(t, third, bind)
	e.succeed(t, second, nil)
	var job string
	if err := e.db.Read().QueryRow(`SELECT job FROM stack_deploys WHERE agent = ? AND stack = 'a'`, nas).Scan(&job); err != nil || job != third {
		t.Fatalf("the last deploy is %s, want %s (%v)", job, third, err)
	}
	if _, access, _ := e.r.LastDeploy(ctx, nas, "a"); len(access) != 1 {
		t.Errorf("the access of the older deploy replaced the newer: %+v", access)
	}
	if v, _ := e.r.Job(ctx, second); v.Watching || v.Status != protocol.JobSucceeded {
		t.Errorf("an ended deploy still watches: %+v", v)
	}
	lastWatch(third)
	// Which of the two runs on the host is not sure after a late result (or a clock that went
	// back): the next deploy asks for all of its access.
	if _, err := deploy("a", false); !errors.As(err, &ce) {
		t.Fatalf("no confirmation after a late result: %v", err)
	}

	// The mark of a newer deploy that could not be recorded stays when an older one is recorded
	// after it, and goes when a deploy queued after it is recorded.
	fourth, err := deploy("a", true)
	if err != nil {
		t.Fatal(err)
	}
	log(fourth, 1, protocol.PhaseWatch)
	fifth, err := deploy("a", true)
	if err != nil {
		t.Fatal(err)
	}
	mark := func() string {
		e.r.mu.Lock()
		defer e.r.mu.Unlock()
		return e.r.unrecorded[nas+"/a"]
	}
	e.r.mu.Lock()
	e.r.unrecorded[nas+"/a"] = store.Time(t0.Add(time.Duration(minutes) * time.Minute)) // as if the record of fifth failed
	e.r.mu.Unlock()
	e.succeed(t, fourth, bind)
	if err := e.db.Read().QueryRow(`SELECT job FROM stack_deploys WHERE agent = ? AND stack = 'a'`, nas).Scan(&job); err != nil || job != fourth {
		t.Fatalf("the last deploy is %s, want %s (%v)", job, fourth, err)
	}
	if mark() == "" {
		t.Error("an older result cleared the mark of a newer deploy that could not be recorded")
	}
	e.succeed(t, fifth, bind)
	if m := mark(); m != "" {
		t.Errorf("the mark stays after the newest deploy was recorded: %q", m)
	}
}

// D-187: a deploy open when the server stopped may have changed the services (it may have watched
// for minutes after up) and is never recorded: its stack asks for all of its access, also after
// another restart.
func TestLoadJobsForgetsAccess(t *testing.T) {
	e := deployRegistry(t)
	c := e.commit(t, map[string]string{nas + "/a/compose.yaml": composeText, nas + "/b/compose.yaml": composeText})
	ctx := context.Background()
	bind := []protocol.Access{{Service: "app", Kind: protocol.AccessBind, Detail: "/srv"}}
	for _, stack := range []string{"a", "b"} {
		e.heard(nas, e.clk.Now())
		id, err := e.r.Deploy(ctx, DeployRequest{Host: nas, Stack: stack, Commit: c, Allowed: bind, Confirmed: true, Actor: "rosdock-user"})
		if err != nil {
			t.Fatal(err)
		}
		e.succeed(t, id, bind)
	}
	e.heard(nas, e.clk.Now())
	if _, err := e.r.Deploy(ctx, DeployRequest{Host: nas, Stack: "a", Commit: c, Allowed: bind, Actor: "rosdock-user"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := e.r.loadJobs(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for stack, want := range map[string]int{"a": 0, "b": 1} {
		if _, access, err := e.r.LastDeploy(ctx, nas, stack); err != nil || len(access) != want {
			t.Errorf("stack %s: access %+v (%v), want %d", stack, access, err, want)
		}
	}
}
