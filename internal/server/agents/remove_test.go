package agents

import (
	"context"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

func (e *deployEnv) remove(stack string, archive, volumes bool) (string, error) {
	return e.r.Remove(context.Background(), RemoveRequest{Host: nas, Stack: stack, Archive: archive, Volumes: volumes, Actor: "rosdock-user"})
}

// removed hands the remove id the success of its host and waits for its end: the commit runs
// in the background.
func (e *deployEnv) removed(t *testing.T, id string, d protocol.RemoveData) *job {
	t.Helper()
	j := e.job(t, id)
	data, _ := json.Marshal(d)
	if !e.r.finish(context.Background(), j, protocol.JobResult{Job: id, Status: protocol.JobSucceeded, Data: data}) {
		t.Fatal("result refused")
	}
	select {
	case <-j.done:
	case <-time.After(30 * time.Second): // the slow runner of the CI
		t.Fatal("the remove did not end")
	}
	return j
}

// D-189: a remove is a queued job that holds its stack. Once its host is done, the folder moves
// into the archive with its objects unchanged, under a name with the date when the archive has
// the stack already, or it is deleted. The audit log names what the person chose.
func TestRemoveStack(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	c := e.commit(t, map[string]string{nas + "/a/compose.yaml": composeText, nas + "/a/conf/run.sh": "#!/bin/sh\n",
		nas + "/b/compose.yaml": composeText})
	// A last deploy of a, which the remove makes forgotten.
	bind := protocol.Access{Service: "app", Kind: protocol.AccessBind, Detail: "/srv"}
	dep, err := e.deploy("a", c)
	if err != nil {
		t.Fatal(err)
	}
	e.r.offer(ctx, e.r.byName[nas])
	e.succeed(t, dep, []protocol.Access{bind})
	if _, got, _ := e.r.LastDeploy(ctx, nas, "a"); len(got) != 1 {
		t.Fatalf("last deploy %+v", got)
	}
	before, err := e.repo.Head().Tree(ctx, nas+"/a")
	if err != nil {
		t.Fatal(err)
	}
	e.clk.set(t0.Add(time.Second)) // the remove is queued after the deploy
	id, err := e.remove("a", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.deploy("a", c); !errors.Is(err, ErrStackBusy) {
		t.Fatalf("a deploy while the remove is open: %v", err)
	}
	if _, err := e.remove("a", false, false); !errors.Is(err, ErrStackBusy) {
		t.Fatalf("a second remove: %v", err)
	}
	jobs := e.r.offer(ctx, e.r.byName[nas])
	if len(jobs) != 1 || jobs[0].ID != id || jobs[0].Kind != protocol.KindStackRemove || jobs[0].Class != protocol.ClassQueued {
		t.Fatalf("offered: %+v", jobs)
	}
	var p protocol.RemoveParams
	if err := jobs[0].DecodeParams(&p); err != nil || p.Volumes {
		t.Fatalf("params: %+v %v", p, err)
	}
	j := e.removed(t, id, protocol.RemoveData{Project: "a", Removed: 2, Folder: true})
	if j.status != protocol.JobSucceeded {
		t.Fatalf("status %s %s", j.status, j.code)
	}
	if got, _ := e.repo.Head().Tree(ctx, nas+"/a"); len(got) != 0 {
		t.Fatalf("still in the repository: %+v", got)
	}
	after, err := e.repo.Head().Tree(ctx, ArchiveDir+"/"+nas+"/a")
	if err != nil || len(after) != len(before) {
		t.Fatalf("archive: %+v %v", after, err)
	}
	for i := range after {
		if after[i].OID != before[i].OID || after[i].Mode != before[i].Mode {
			t.Errorf("archived %+v, was %+v", after[i], before[i])
		}
	}
	log, err := e.repo.Head().Log(ctx, ArchiveDir+"/"+nas+"/a", 0, 1)
	if err != nil || len(log) != 1 || log[0].Action != ActionArchiveStack {
		t.Fatalf("log %+v %v", log, err)
	}
	v, err := e.r.Job(ctx, id)
	if err != nil || v.Remove == nil || !v.Remove.Archive || v.Remove.Volumes || v.Removed == nil || v.Removed.Removed != 2 || v.Confirmed != nil {
		t.Fatalf("view %+v %v", v, err)
	}
	if last, got, _ := e.r.LastDeploy(ctx, nas, "a"); last != "" || len(got) != 0 {
		t.Fatalf("the last deploy of a removed stack stayed: %s %+v", last, got)
	}
	// The result of the deploy before, coming late, does not bring its access back.
	e.r.recordDeploy(ctx, e.job(t, dep), []protocol.Access{bind})
	if last, got, _ := e.r.LastDeploy(ctx, nas, "a"); last != "" || len(got) != 0 {
		t.Fatalf("a late deploy came back: %s %+v", last, got)
	}
	if got, err := e.r.accessBase(ctx, nas, "a"); err != nil || len(got) != 0 {
		t.Fatalf("access base %+v %v", got, err)
	}
	// The same stack again, now with its volumes: a name with the date.
	e.commit(t, map[string]string{nas + "/a/compose.yaml": composeText})
	id, err = e.remove("a", true, true)
	if err != nil {
		t.Fatal(err)
	}
	if j := e.removed(t, id, protocol.RemoveData{Project: "a"}); j.status != protocol.JobSucceeded {
		t.Fatalf("status %s %s", j.status, j.code)
	}
	dated := ArchiveDir + "/" + nas + "/a-" + t0.Format(time.DateOnly)
	log, err = e.repo.Head().Log(ctx, dated, 0, 1)
	if err != nil || len(log) != 1 || log[0].Action != ActionArchiveStackNoData {
		t.Fatalf("log %+v %v", log, err)
	}
	// Deleted for good: nothing goes into the archive.
	id, err = e.remove("b", false, false)
	if err != nil {
		t.Fatal(err)
	}
	if j := e.removed(t, id, protocol.RemoveData{Project: "b"}); j.status != protocol.JobSucceeded {
		t.Fatalf("status %s %s", j.status, j.code)
	}
	if got, _ := e.repo.Head().Tree(ctx, nas+"/b"); len(got) != 0 {
		t.Fatal("b still in the repository")
	}
	if got, _ := e.repo.Head().Tree(ctx, ArchiveDir+"/"+nas+"/b"); len(got) != 0 {
		t.Fatal("b archived")
	}
	queued := auditParams(t, e, "stack.remove")
	ended := auditParams(t, e, "stack.remove_ended")
	if len(queued) != 3 || queued[1]["volumes"] != "true" || queued[2]["archive"] != "false" || len(ended) != 3 || ended[0]["status"] != protocol.JobSucceeded {
		t.Fatalf("audit %+v %+v", queued, ended)
	}
}

// A remove that its host refused or that failed there leaves the repository as it is; one that
// would archive a stack the repository does not have is refused before it is queued, and one
// that deletes a stack only on the host succeeds without a commit.
func TestRemoveRefusalsAndFailures(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	e.commit(t, map[string]string{nas + "/a/compose.yaml": composeText})
	head := e.repo.Status().Head
	if _, err := e.remove("gone", true, false); !errors.Is(err, ErrRemoveNotInRepo) {
		t.Fatalf("archive of a stack not in the repository: %v", err)
	}
	if _, err := e.r.Remove(ctx, RemoveRequest{Host: nas, Stack: "A", Actor: "x"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid name: %v", err)
	}
	e.setDeploy(protocol.DeployReadOnly)
	if _, err := e.remove("a", true, false); err == nil {
		t.Fatal("a host that cannot deploy took a remove")
	}
	e.setDeploy(protocol.DeployReady)
	id, err := e.remove("a", true, false)
	if err != nil {
		t.Fatal(err)
	}
	e.r.offer(ctx, e.r.byName[nas])
	if !e.r.finish(ctx, e.job(t, id), protocol.JobResult{Job: id, Status: protocol.JobFailed, Code: protocol.ResultStepFailed,
		Params: map[string]string{"step": protocol.StepDown}}) {
		t.Fatal("result refused")
	}
	if e.status(id) != protocol.JobFailed || e.repo.Status().Head != head {
		t.Fatalf("after a failure: %s, head moved %v", e.status(id), e.repo.Status().Head != head)
	}
	// Data out of form ends the job as failed and commits nothing.
	id, err = e.remove("a", true, false)
	if err != nil {
		t.Fatal(err)
	}
	e.r.offer(ctx, e.r.byName[nas])
	bad, _ := json.Marshal(protocol.RemoveData{Project: "A B"})
	if e.r.finish(ctx, e.job(t, id), protocol.JobResult{Job: id, Status: protocol.JobSucceeded, Data: bad}) {
		t.Fatal("bad data taken")
	}
	if e.status(id) != protocol.JobFailed || e.repo.Status().Head != head {
		t.Fatal("bad data committed")
	}
	// Only on the host: nothing to commit.
	id, err = e.remove("other", false, false)
	if err != nil {
		t.Fatal(err)
	}
	e.r.offer(ctx, e.r.byName[nas])
	if j := e.removed(t, id, protocol.RemoveData{Project: "other"}); j.status != protocol.JobSucceeded || e.repo.Status().Head != head {
		t.Fatalf("remove only on the host: %s %s", j.status, j.code)
	}
}

// A long name taken in the archive is shortened before the date, so that the entry keeps a
// valid stack name and can be restored under it.
func TestArchiveNameStaysValid(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	long := strings.Repeat("a", 60) + "-bc"
	e.commit(t, map[string]string{nas + "/" + long + "/compose.yaml": composeText, ArchiveFolder(nas, long) + "/compose.yaml": composeText})
	id, err := e.remove(long, true, false)
	if err != nil {
		t.Fatal(err)
	}
	e.r.offer(ctx, e.r.byName[nas])
	if j := e.removed(t, id, protocol.RemoveData{Project: long}); j.status != protocol.JobSucceeded {
		t.Fatalf("status %s %s", j.status, j.code)
	}
	list, err := e.r.Archive(ctx)
	if err != nil || len(list.Items) != 2 {
		t.Fatalf("archive %+v %v", list, err)
	}
	for _, it := range list.Items {
		if names.Stack(it.Name) != nil {
			t.Errorf("not a stack name: %q", it.Name)
		}
	}
	want := strings.Repeat("a", 49) + "-" + t0.Format(time.DateOnly)
	if !slices.ContainsFunc(list.Items, func(it ArchiveEntry) bool { return it.Name == want }) {
		t.Fatalf("archive %+v, want %s", list.Items, want)
	}
}

// While its commit runs, a remove takes no other result, and it neither expires nor ends with
// a revocation of its host: it ends with the commit.
func TestRemoveCommittingTakesNothing(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	e.commit(t, map[string]string{nas + "/a/compose.yaml": composeText})
	id, err := e.remove("a", true, false)
	if err != nil {
		t.Fatal(err)
	}
	e.r.offer(ctx, e.r.byName[nas])
	j := e.job(t, id)
	e.r.mu.Lock()
	j.remove.committing = true
	e.r.mu.Unlock()
	if !e.r.finish(ctx, j, protocol.JobResult{Job: id, Status: protocol.JobFailed, Code: protocol.ResultStepFailed,
		Params: map[string]string{"step": protocol.StepDown}}) {
		t.Fatal("the second result was refused instead of ignored")
	}
	e.r.cancelJobs(ctx, nas)
	e.clk.set(t0.Add(QueuedJobExpiry + time.Hour))
	e.r.expireJobs(ctx)
	if st := e.status(id); st == protocol.JobFailed || st == jobCancelled || st == jobExpired {
		t.Fatalf("a committing remove ended: %s", st)
	}
	e.r.mu.Lock()
	taken := j.taken()
	e.r.mu.Unlock()
	if !taken {
		t.Fatal("a committing remove takes results")
	}
}

// D-189: what the file of the host holds for the files of a stack (the names moved into its
// .env, the findings hidden in it) goes with it: into the kept file of the archive under the
// name of the entry when it is archived, nowhere when it is deleted for good, and out of the
// kept file when the entry is deleted for good. The other stacks keep theirs.
func TestRemoveTakesLeft(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	own := rosdockyml.AgentPath(nas)
	hostFile := "timezone: Europe/Berlin\nmoved_secrets:\n  web/config/app.yaml: [DB]\n  shop/compose.yaml: [SHOP_PW]\n" +
		"ignore:\n  files:\n    web/notes.md: {codes: [repo.secret], reason: an old reason}\n"
	e.commit(t, map[string]string{own: hostFile, nas + "/web/compose.yaml": composeText, nas + "/shop/compose.yaml": composeText})
	remove := func(stack string, archive bool) {
		t.Helper()
		id, err := e.remove(stack, archive, false)
		if err != nil {
			t.Fatal(err)
		}
		if j := e.removed(t, id, protocol.RemoveData{Project: stack}); j.status != protocol.JobSucceeded {
			t.Fatalf("status %s %s", j.status, j.code)
		}
	}
	remove("web", true)
	left := func(path, stack string) rosdockyml.StackLeft {
		t.Helper()
		b, err := e.repo.Head().ReadFile(ctx, path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		l, err := rosdockyml.LeftOf(b, stack)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	kept := ArchiveKeptPath(nas)
	if l := left(kept, "web"); !slices.Equal(l.Moved["config/app.yaml"], []string{"DB"}) || l.Hidden["notes.md"].Reason != "an old reason" {
		t.Fatalf("kept: %+v", l)
	}
	if l := left(own, "web"); !l.Empty() {
		t.Fatalf("still in the file of the host: %+v", l)
	}
	if l := left(own, "shop"); !slices.Equal(l.Moved["compose.yaml"], []string{"SHOP_PW"}) {
		t.Fatalf("shop lost its names: %+v", l)
	}
	if !strings.Contains(readHead(t, e, own), "timezone: Europe/Berlin") {
		t.Fatal("the rest of the file of the host")
	}
	// The kept file is no entry of the archive.
	if list, err := e.r.Archive(ctx); err != nil || len(list.Items) != 1 || list.Items[0].Name != "web" {
		t.Fatalf("archive: %+v %v", list, err)
	}
	// A second web, archived under a name with the date, keeps its own.
	e.commit(t, map[string]string{own: "moved_secrets:\n  shop/compose.yaml: [SHOP_PW]\n" +
		"ignore:\n  files:\n    web/x.yaml: {codes: [repo.secret], reason: the second one}\n", nas + "/web/compose.yaml": composeText})
	remove("web", true)
	dated := "web-" + t0.Format(time.DateOnly)
	if l := left(kept, dated); l.Hidden["x.yaml"].Reason != "the second one" || len(l.Moved) != 0 {
		t.Fatalf("kept for %s: %+v", dated, l)
	}
	// Deleting an entry for good takes what was kept for it, and the file goes with the last.
	if err := e.r.DeleteArchived(ctx, nas, "web", "rosdock-user"); err != nil {
		t.Fatal(err)
	}
	if l := left(kept, "web"); !l.Empty() {
		t.Fatalf("kept after deleting: %+v", l)
	}
	if l := left(kept, dated); l.Empty() {
		t.Fatal("the other entry lost its part")
	}
	if err := e.r.DeleteArchived(ctx, nas, dated, "rosdock-user"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.repo.Head().ReadFile(ctx, kept); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("the kept file stayed: %v", err)
	}
	// A stack deleted for good leaves nothing behind.
	remove("shop", false)
	if l := left(own, "shop"); !l.Empty() {
		t.Fatalf("shop still in the file of the host: %+v", l)
	}
}
