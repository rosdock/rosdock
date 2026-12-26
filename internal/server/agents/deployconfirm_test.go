package agents

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
)

// auditParams returns the parameters of the audit entries with code, oldest first.
func auditParams(t *testing.T, e *deployEnv, code string) []map[string]string {
	t.Helper()
	rows, err := e.db.Read().Query(`SELECT params FROM audit WHERE code = ? ORDER BY id`, code)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []map[string]string
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var m map[string]string
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func (e *deployEnv) succeed(t *testing.T, id string, access []protocol.Access) {
	t.Helper()
	data, _ := json.Marshal(protocol.DeployData{Written: 1, Access: access})
	if !e.r.finish(context.Background(), e.job(t, id), protocol.JobResult{Job: id, Status: protocol.JobSucceeded, Data: data}) {
		t.Fatal("result refused")
	}
}

// D-176: a deploy whose allowed access gains something over the last deploy of the stack on the
// host needs a reconfirmation; what it confirmed is stored with the job and named in the audit
// log. The same access again needs none.
func TestDeployConfirm(t *testing.T) {
	e := deployRegistry(t)
	c := e.commit(t, map[string]string{nas + "/a/compose.yaml": composeText})
	bind := protocol.Access{Service: "app", Kind: protocol.AccessBind, Detail: "/srv"}
	priv := protocol.Access{Service: "app", Kind: protocol.AccessPrivileged}
	deploy := func(allowed []protocol.Access, confirmed bool) (string, error) {
		return e.r.Deploy(context.Background(), DeployRequest{Host: nas, Stack: "a", Commit: c, Allowed: allowed, Confirmed: confirmed,
			Actor: "rosdock-user"})
	}

	// Never deployed: everything is new.
	_, err := deploy([]protocol.Access{bind}, false)
	var ce *ConfirmError
	if !errors.As(err, &ce) || len(ce.Gained) != 1 || ce.Gained[0] != bind {
		t.Fatalf("without confirmation: %v", err)
	}
	if n := jobCount(t, e.db); n != 0 || len(e.r.jobs) != 0 {
		t.Fatalf("a refused deploy left %d jobs, %d in memory", n, len(e.r.jobs))
	}
	if CodeOf(err) != "" || CodeDeployConfirmNeeded != "deploy.confirm_needed" {
		t.Fatalf("code: %q", CodeOf(err))
	}
	// Nothing to allow: nothing gained, no confirmation needed.
	id, err := deploy(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	e.heard(nas, e.clk.Now())
	e.succeed(t, id, nil)

	id, err = deploy([]protocol.Access{bind, bind}, true)
	if err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := e.db.Read().QueryRow(`SELECT confirmed FROM jobs WHERE id = ?`, id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var conf DeployConfirmation
	if err := json.Unmarshal([]byte(raw), &conf); err != nil || len(conf.Allowed) != 1 || len(conf.Gained) != 1 || conf.Gained[0] != bind {
		t.Fatalf("stored confirmation: %s %v", raw, err)
	}
	params := auditParams(t, e, "stack.deploy")
	if len(params) != 2 || params[1]["new"] != "1" || params[1]["gained"] != "app:bind:/srv" || params[1]["stack"] != "a" ||
		params[0]["new"] != "0" || params[0]["gained"] != "" {
		t.Fatalf("audit: %v", params)
	}
	e.succeed(t, id, []protocol.Access{bind})

	// The access of the last deploy needs no confirmation; one more does, and names only it.
	id, err = deploy([]protocol.Access{bind}, false)
	if err != nil {
		t.Fatalf("the same access again: %v", err)
	}
	e.succeed(t, id, []protocol.Access{bind})
	if _, err := deploy([]protocol.Access{bind, priv}, false); !errors.As(err, &ce) || len(ce.Gained) != 1 || ce.Gained[0] != priv {
		t.Fatalf("one more: %v", err)
	}
	ended := auditParams(t, e, "stack.deploy_ended")
	if len(ended) != 3 || ended[2]["status"] != protocol.JobSucceeded || ended[2]["code"] != "" {
		t.Fatalf("audit of the ends: %v", ended)
	}
	var data string
	if err := e.db.Read().QueryRow(`SELECT data FROM jobs WHERE id = ?`, id).Scan(&data); err != nil || !strings.Contains(data, `"written":1`) {
		t.Fatalf("stored data: %s %v", data, err)
	}
}

// A deploy holds its stack until it is recorded as the last deploy, so that the next one is
// compared with it and not with the one before (D-176).
func TestDeployHoldsStackUntilRecorded(t *testing.T) {
	e := deployRegistry(t)
	c := e.commit(t, map[string]string{nas + "/a/compose.yaml": composeText})
	id, err := e.deploy("a", c)
	if err != nil {
		t.Fatal(err)
	}
	j := e.job(t, id)
	e.r.mu.Lock()
	j.status = protocol.JobSucceeded // ended, but deployEnded has not run yet
	e.r.mu.Unlock()
	if _, err := e.deploy("a", c); !errors.Is(err, ErrStackBusy) {
		t.Fatalf("while it is recorded: %v", err)
	}
	e.r.mu.Lock()
	j.settled = true
	e.r.mu.Unlock()
	if _, err := e.deploy("a", c); err != nil {
		t.Fatalf("after: %v", err)
	}
}

// D-189: removing leftover containers goes to the host in the params, is stored with what was
// confirmed and named in the audit log; without it the params do not name it, as an agent from
// before it refuses the field.
func TestDeployRemoveOrphans(t *testing.T) {
	e := deployRegistry(t)
	c := e.commit(t, map[string]string{nas + "/a/compose.yaml": composeText})
	for _, on := range []bool{false, true} {
		id, err := e.r.Deploy(context.Background(), DeployRequest{Host: nas, Stack: "a", Commit: c, RemoveOrphans: on, Actor: "rosdock-user"})
		if err != nil {
			t.Fatal(err)
		}
		j := e.job(t, id)
		var p protocol.DeployParams
		if err := j.desc.DecodeParams(&p); err != nil || p.RemoveOrphans != on || strings.Contains(string(j.desc.Params), "remove_orphans") != on {
			t.Fatalf("params %v: %s %v", on, j.desc.Params, err)
		}
		var raw string
		if err := e.db.Read().QueryRow(`SELECT confirmed FROM jobs WHERE id = ?`, id).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var conf DeployConfirmation
		if err := json.Unmarshal([]byte(raw), &conf); err != nil || conf.RemoveOrphans != on {
			t.Fatalf("stored confirmation %v: %s %v", on, raw, err)
		}
		e.heard(nas, e.clk.Now())
		e.succeed(t, id, nil)
	}
	params := auditParams(t, e, "stack.deploy")
	if len(params) != 2 || params[0]["remove_orphans"] != "false" || params[1]["remove_orphans"] != "true" {
		t.Fatalf("audit: %v", params)
	}
}

// The preview runs the check of the host and says what is new over the last deploy and which
// services someone stopped (D-176, D-179), and those with a container that the files no longer
// have (D-189).
func TestDeployPreview(t *testing.T) {
	e := deployRegistry(t)
	c := e.commit(t, map[string]string{nas + "/a/compose.yaml": composeText})
	e.heard(nas, e.clk.Now())
	bind := protocol.Access{Service: "app", Kind: protocol.AccessBind, Detail: "/srv"}
	e.r.mu.Lock()
	a := e.r.byName[nas]
	a.stacks.last.Scan = &protocol.StackScan{Dir: "/srv/stacks"}
	label := func(svc string) map[string]string {
		return map[string]string{labelComposeDir: "/srv/stacks/a", labelComposeService: svc, labelComposeProject: "a"}
	}
	oneOff := label("backup")
	oneOff[labelComposeOneOff] = "True"
	other := label("legacy")
	other[labelComposeProject] = "old"
	gone := label("gone")
	a.objects = &protocol.StateObjects{Containers: []protocol.Container{
		{ID: strings.Repeat("1", 64), Name: "a-app-1", State: "running", Labels: label("app")},
		{ID: strings.Repeat("2", 64), Name: "a-db-1", State: "exited", ExitCode: 0, Labels: label("db")},
		{ID: strings.Repeat("3", 64), Name: "a-worker-1", State: "exited", ExitCode: 143, Labels: label("worker")},
		{ID: strings.Repeat("4", 64), Name: "a-worker-2", State: "exited", ExitCode: 1, Labels: label("worker")}, // crashed
		{ID: strings.Repeat("5", 64), Name: "a-cache-1", State: "exited", ExitCode: 137, Labels: label("cache")},
		{ID: strings.Repeat("6", 64), Name: "b-db-1", State: "exited", Labels: map[string]string{labelComposeDir: "/srv/stacks/b", labelComposeService: "db"}},
		{ID: strings.Repeat("7", 64), Name: "a-backup-run-1", State: "exited", Labels: oneOff}, // compose run
		{ID: strings.Repeat("8", 64), Name: "old-legacy-1", State: "running", Labels: other},   // another project
		{ID: strings.Repeat("9", 64), Name: "a-gone-1", State: "exited", Labels: gone},         // stopped, no longer in the files
	}}
	e.r.mu.Unlock()
	type answer struct {
		p    *Preview
		code string
		err  error
	}
	preview := func(d protocol.CheckData) *Preview {
		t.Helper()
		got := make(chan answer, 1)
		go func() {
			p, code, err := e.r.DeployPreview(context.Background(), nas, "a", "", "rosdock-user")
			got <- answer{p, code, err}
		}()
		var check *job
		deadline := time.Now().Add(10 * time.Second)
		for check == nil && time.Now().Before(deadline) {
			e.r.mu.Lock()
			for _, j := range e.r.jobs {
				if j.desc.Kind == protocol.KindStackCheck && j.status == jobReady {
					check = j
				}
			}
			e.r.mu.Unlock()
			time.Sleep(10 * time.Millisecond)
		}
		if check == nil {
			t.Fatal("no check job")
		}
		data, _ := json.Marshal(d)
		if !e.r.finish(context.Background(), check, protocol.JobResult{Job: check.desc.ID, Status: protocol.JobSucceeded, Data: data}) {
			t.Fatal("check result refused")
		}
		res := <-got
		if res.err != nil {
			t.Fatalf("preview: %s %v", res.code, res.err)
		}
		return res.p
	}
	p := preview(protocol.CheckData{Access: []protocol.Access{bind}, Services: []string{"app", "cache", "db"}, Project: "a"})
	// Leftover: worker and gone, not the container of compose run nor that of another project;
	// gone is stopped, but no longer among the services that stay stopped.
	if p.Commit != c || p.LastCommit != "" || len(p.Access) != 1 || len(p.Gained) != 1 ||
		!slices.Equal(p.Stopped, []string{"cache", "db"}) || !slices.Equal(p.Running, []string{"app"}) || !slices.Equal(p.Orphans, []string{"gone", "worker"}) {
		t.Fatalf("preview: %+v", p)
	}
	// An agent from before it names no services: nothing is offered to remove, the services
	// with a container are named as before.
	p = preview(protocol.CheckData{Access: []protocol.Access{bind}})
	if p.Orphans == nil || len(p.Orphans) != 0 || !slices.Contains(p.Stopped, "gone") || !slices.Contains(p.Running, "legacy") {
		t.Fatalf("preview of an older agent: %+v", p)
	}
}

// A job is read from the database with the status in memory, and its log in pages: from the
// file while it runs, from the compressed file after (7.2).
func TestJobViewAndLog(t *testing.T) {
	e := deployRegistry(t)
	c := e.commit(t, map[string]string{nas + "/a/compose.yaml": composeText})
	e.heard(nas, e.clk.Now())
	id, err := e.deploy("a", c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.r.Job(context.Background(), "nope"); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	e.r.offer(context.Background(), e.r.byName[nas])
	j := e.job(t, id)
	big := strings.Repeat("x", protocol.MaxJobLogText-1) + "\n"
	for i := uint64(1); i <= 20; i++ {
		text := "line\n"
		if i <= 18 {
			text = big
		}
		if err := e.r.appendLog(j, protocol.JobLog{Job: id, Seq: i, Stream: protocol.StreamStdout, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	v, err := e.r.Job(context.Background(), id)
	if err != nil || v.Status != jobOffered || v.Commit != c || !v.Log || v.LogSeq != 20 || v.Confirmed == nil || !v.Finished.IsZero() {
		t.Fatalf("view: %+v %v", v, err)
	}
	read := func(after uint64) LogPage {
		t.Helper()
		p, err := e.r.JobLog(context.Background(), id, after)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := read(0)
	if !p.More || p.Done || len(p.Entries) == 0 || p.Entries[0].Seq != 1 || p.Next != p.Entries[len(p.Entries)-1].Seq {
		t.Fatalf("first page: more %v done %v, %d entries, next %d", p.More, p.Done, len(p.Entries), p.Next)
	}
	seen := len(p.Entries)
	for p.More {
		p = read(p.Next)
		seen += len(p.Entries)
	}
	if seen != 20 || p.Next != 20 || p.Done {
		t.Fatalf("all pages: %d entries, next %d, done %v", seen, p.Next, p.Done)
	}
	if p := read(20); len(p.Entries) != 0 || p.Next != 20 || p.Done {
		t.Fatalf("nothing new: %+v", p)
	}
	e.succeed(t, id, nil)
	if p := read(19); len(p.Entries) != 1 || p.Entries[0].Text != "line\n" || !p.Done {
		t.Fatalf("after the end: %d entries, done %v", len(p.Entries), p.Done)
	}
	// Once the job is no longer in memory the log comes from what the database names.
	e.r.mu.Lock()
	delete(e.r.jobs, id)
	e.r.mu.Unlock()
	v, err = e.r.Job(context.Background(), id)
	if err != nil || v.Status != protocol.JobSucceeded || v.Finished.IsZero() || v.Data == nil || v.Data.Written != 1 || !v.Log {
		t.Fatalf("view after: %+v %v", v, err)
	}
	if p := read(19); len(p.Entries) != 1 || !p.Done {
		t.Fatalf("from the database: %d entries, done %v", len(p.Entries), p.Done)
	}
}

// The log tells the pages at most once a second, and the last part of a burst still comes;
// statuses come at once (7.5).
func TestJobEvents(t *testing.T) {
	e := deployRegistry(t)
	c := e.commit(t, map[string]string{nas + "/a/compose.yaml": composeText})
	var mu sync.Mutex
	var events []JobEvent
	e.r.o.OnJob = func(ev JobEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}
	snapshot := func() []JobEvent {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(events)
	}
	e.heard(nas, e.clk.Now())
	id, err := e.deploy("a", c)
	if err != nil {
		t.Fatal(err)
	}
	e.r.offer(context.Background(), e.r.byName[nas])
	e.r.ack(context.Background(), e.r.byName[nas], []string{id})
	var statuses []string
	for _, ev := range snapshot() {
		statuses = append(statuses, ev.Status)
	}
	if !slices.Equal(statuses, []string{jobQueued, jobReady, jobOffered, jobAcked}) {
		t.Fatalf("statuses: %v", statuses)
	}
	j := e.job(t, id)
	for i := uint64(1); i <= 3; i++ {
		if err := e.r.appendLog(j, protocol.JobLog{Job: id, Seq: i, Stream: protocol.StreamStdout, Text: "x\n"}); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if evs := snapshot(); evs[len(evs)-1].Seq == 3 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	evs := snapshot()[4:]
	if len(evs) != 2 || evs[0].Seq != 1 || evs[1].Seq != 3 || evs[0].ID != id || evs[0].Agent != nas || evs[0].Stack != "a" {
		t.Fatalf("log events: %+v", evs)
	}
	// A part sent again changes nothing and tells nothing (AI review).
	before := len(snapshot())
	if err := e.r.appendLog(j, protocol.JobLog{Job: id, Seq: 3, Stream: protocol.StreamStdout, Text: "x\n"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(logNotifyEvery + 500*time.Millisecond)
	if n := len(snapshot()); n != before {
		t.Fatalf("a repeated part made %d events", n-before)
	}
	e.succeed(t, id, nil)
	if evs := snapshot(); evs[len(evs)-1].Status != protocol.JobSucceeded || evs[len(evs)-1].Seq != 3 {
		t.Fatalf("end: %+v", evs[len(evs)-1])
	}
}

// Found by the separate review: a revocation while Deploy reserved the stack leaves no job row
// open (L1); a deploy is forgotten only once it is recorded (L2); a deploy that could not be
// recorded, and a key enrolled after the last deploy, make all access new (L3); a log that could
// not be compressed is still read (remark).
func TestDeployReviewFixes(t *testing.T) {
	e := deployRegistry(t)
	c := e.commit(t, map[string]string{nas + "/a/compose.yaml": composeText})
	bind := protocol.Access{Service: "app", Kind: protocol.AccessBind, Detail: "/srv"}
	ctx := context.Background()

	// L1
	e.r.reservedHook = func(j *job) { e.r.endJob(ctx, j, jobCancelled, CodeAgentRevoked, nil) }
	if _, err := e.deploy("a", c); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked meanwhile: %v", err)
	}
	e.r.reservedHook = nil
	var open int
	if err := e.db.Read().QueryRow(`SELECT count(*) FROM jobs WHERE finished IS NULL`).Scan(&open); err != nil || open != 0 {
		t.Fatalf("open rows: %d %v", open, err)
	}

	// L2
	id, err := e.r.Deploy(ctx, DeployRequest{Host: nas, Stack: "a", Commit: c, Allowed: []protocol.Access{bind}, Confirmed: true, Actor: "rosdock-user"})
	if err != nil {
		t.Fatal(err)
	}
	j := e.job(t, id)
	e.r.mu.Lock()
	j.status = protocol.JobSucceeded // ended, not yet recorded
	e.r.mu.Unlock()
	e.clk.set(j.desc.ExpiresAt().Add(2 * time.Minute))
	e.r.expireJobs(ctx)
	e.r.mu.Lock()
	_, kept := e.r.jobs[id]
	j.status, j.settled = jobAcked, false
	e.r.mu.Unlock()
	if !kept {
		t.Fatal("an unrecorded deploy was forgotten")
	}
	e.clk.set(t0)
	e.heard(nas, e.clk.Now())
	e.succeed(t, id, []protocol.Access{bind})
	if _, err := e.r.Deploy(ctx, DeployRequest{Host: nas, Stack: "a", Commit: c, Allowed: []protocol.Access{bind}, Actor: "rosdock-user"}); err != nil {
		t.Fatalf("recorded access: %v", err)
	}
	e.r.mu.Lock()
	for _, x := range e.r.jobs {
		if x.deploy != nil && !x.final() {
			j = x
		}
	}
	e.r.mu.Unlock()
	e.succeed(t, j.desc.ID, []protocol.Access{bind})

	// L3: a deploy that could not be recorded, then a key enrolled after the last deploy.
	ask := func() error {
		_, err := e.r.Deploy(ctx, DeployRequest{Host: nas, Stack: "a", Commit: c, Allowed: []protocol.Access{bind}, Actor: "rosdock-user"})
		return err
	}
	e.r.mu.Lock()
	e.r.unrecorded[nas+"/a"] = "9999"
	e.r.mu.Unlock()
	var ce *ConfirmError
	if err := ask(); !errors.As(err, &ce) {
		t.Fatalf("unrecorded: %v", err)
	}
	e.r.mu.Lock()
	delete(e.r.unrecorded, nas+"/a")
	e.r.byName[nas].enrolled = e.clk.Now().Add(time.Second)
	e.r.mu.Unlock()
	if err := ask(); !errors.As(err, &ce) {
		t.Fatalf("new key: %v", err)
	}

	// Remark: the log stays readable when it could not be compressed.
	e.r.mu.Lock()
	e.r.byName[nas].enrolled = time.Time{}
	e.r.mu.Unlock()
	id, err = e.r.Deploy(ctx, DeployRequest{Host: nas, Stack: "a", Commit: c, Allowed: []protocol.Access{bind}, Actor: "rosdock-user"})
	if err != nil {
		t.Fatal(err)
	}
	j = e.job(t, id)
	if err := e.r.appendLog(j, protocol.JobLog{Job: id, Seq: 1, Stream: protocol.StreamStdout, Text: "hello\n"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(e.data, JobsDir, id+".log.gz"), 0o700); err != nil { // the compressed file cannot be written
		t.Fatal(err)
	}
	e.succeed(t, id, nil)
	p, err := e.r.JobLog(ctx, id, 0)
	if err != nil || len(p.Entries) != 1 || p.Entries[0].Text != "hello\n" || !p.Done {
		t.Fatalf("log after a failed compression: %+v %v", p, err)
	}
}

// A failed deploy names what its code is about: the params of the result come with the job.
func TestJobViewParams(t *testing.T) {
	e := deployRegistry(t)
	c := e.commit(t, map[string]string{nas + "/a/compose.yaml": composeText})
	e.heard(nas, e.clk.Now())
	id, err := e.deploy("a", c)
	if err != nil {
		t.Fatal(err)
	}
	e.r.offer(context.Background(), e.r.byName[nas])
	res := protocol.JobResult{Job: id, Status: protocol.JobFailed, Code: protocol.ResultStepFailed,
		Params: map[string]string{"step": "up", "exit_code": "1"}}
	if !e.r.finish(context.Background(), e.job(t, id), res) {
		t.Fatal("result refused")
	}
	e.r.mu.Lock()
	delete(e.r.jobs, id)
	e.r.mu.Unlock()
	v, err := e.r.Job(context.Background(), id)
	if err != nil || v.Status != protocol.JobFailed || v.Code != protocol.ResultStepFailed || v.Params["step"] != "up" || v.Params["exit_code"] != "1" {
		t.Fatalf("view: %+v %v", v, err)
	}
}
