package agents

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rosdock/rosdock/internal/ids"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/store"
)

// Removing a stack (prompt 6.9, 5, D-189): stack.remove is a queued job like a deploy and holds
// its stack the same way. The host takes the project down, without its volumes unless the
// person chose them, and deletes only the files rosdock wrote. Once the host is done, the server
// commits: the folder of the stack moves to the archive (_archive/<host>/<stack>/), or it is
// deleted. A remove that failed on the host leaves the repository as it was.

// ArchiveDir is the folder of the repository that keeps archived stacks, one folder per host.
// Its "_" keeps it apart from the folders of the hosts, whose names never start with one.
const ArchiveDir = "_archive"

// Actions of the commits of removing (Rosdock-Action): the archive list reads from them whether
// the volumes went with the stack.
const (
	ActionArchiveStack        = "archive-stack"
	ActionArchiveStackNoData  = "archive-stack-without-volumes"
	ActionDeleteStack         = "delete-stack"
	ActionDeleteArchivedStack = "delete-archived-stack"
	ActionEditArchivedStack   = "edit-archived-stack"
	// ActionCreateStack makes a new stack (6.6).
	ActionCreateStack = "create-stack"
	// ActionUnarchiveStack brings an entry of the archive back as a stack (D-189).
	ActionUnarchiveStack = "unarchive-stack"
)

// Codes of removing.
const (
	// CodeRemoveNotInRepo: archiving needs the folder of the stack in the repository.
	CodeRemoveNotInRepo = "remove.not_in_repo"
	// CodeRemoveRepoFailed ends a remove that the host carried out but whose commit failed: the
	// folder is still in the repository, and removing again commits it (the host has nothing
	// more to do).
	CodeRemoveRepoFailed = "remove.repo_failed"
)

// ErrRemoveNotInRepo refuses to archive a stack that the repository does not have.
var ErrRemoveNotInRepo = errors.New("agents: the stack is not in the repository")

// RemoveRequest is a remove a person asks for, always reconfirmed (5.2).
type RemoveRequest struct {
	Host, Stack string
	// Archive moves the folder into the archive; otherwise it is deleted.
	Archive bool
	// Volumes takes the volumes of the project with it (docker compose down --volumes).
	Volumes bool
	Actor   string
}

// RemoveConfirmation is what a person chose for a remove, stored with its job.
type RemoveConfirmation struct {
	Archive bool `json:"archive"`
	Volumes bool `json:"volumes"`
}

// removeJob is what a remove needs at its end.
type removeJob struct {
	archive, volumes bool
	// committing: the host is done and the server commits; the job takes no other result, and
	// it neither expires nor ends with a revocation meanwhile (job.taken).
	committing bool
}

func (q RemoveRequest) check() error {
	if names.Agent(q.Host) != nil || names.Stack(q.Stack) != nil || q.Actor == "" {
		return ErrInvalid
	}
	return nil
}

// StackDir is the folder of stack on host in the repository.
func StackDir(host, stack string) string {
	return host + "/" + stack
}

// Remove queues a remove of the stack and returns the ID of the job. It refuses before
// anything is stored when the host cannot deploy, a job of the stack is open, or the stack to
// archive is not in the repository.
func (r *Registry) Remove(ctx context.Context, q RemoveRequest) (string, error) {
	if err := q.check(); err != nil {
		return "", err
	}
	if !r.canDeploy() {
		return "", ErrNoRepository
	}
	if err := r.hostCanDeploy(q.Host); err != nil {
		return "", err
	}
	if q.Archive {
		files, err := r.o.Repo.Head().Tree(ctx, StackDir(q.Host, q.Stack))
		if err != nil {
			return "", err
		}
		if len(files) == 0 {
			return "", ErrRemoveNotInRepo
		}
	}
	raw, err := protocol.EncodeParams(protocol.RemoveParams{Volumes: q.Volumes})
	if err != nil {
		return "", err
	}
	confirmed, err := json.Marshal(RemoveConfirmation{Archive: q.Archive, Volumes: q.Volumes}, json.Deterministic(true))
	if err != nil {
		return "", err
	}
	now := r.o.Now()
	j := &job{agent: q.Host, actor: q.Actor, status: jobQueued, done: make(chan struct{}),
		remove: &removeJob{archive: q.Archive, volumes: q.Volumes},
		desc: protocol.Job{ID: ids.At(now), Class: protocol.ClassQueued, Kind: protocol.KindStackRemove, Stack: q.Stack, Params: raw,
			Created: protocol.FormatTime(now), Expires: protocol.FormatTime(now.Add(QueuedJobExpiry))}}
	j.log = r.newJobLog(j.desc.ID)
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return "", ErrUnreachable
	}
	if r.openJobOf(q.Host, q.Stack) != nil {
		r.mu.Unlock()
		return "", ErrStackBusy
	}
	r.jobs[j.desc.ID] = j
	r.mu.Unlock()
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO jobs (id, class, kind, agent, stack, params, actor, status, created, expires, log_file, confirmed)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, j.desc.ID, j.desc.Class, j.desc.Kind, q.Host, q.Stack, string(raw), q.Actor,
			jobQueued, store.Time(now), store.Time(j.desc.ExpiresAt()), nullString(j.log.name), string(confirmed))
		return err
	}); err != nil {
		r.mu.Lock()
		delete(r.jobs, j.desc.ID)
		r.mu.Unlock()
		return "", err
	}
	r.mu.Lock()
	queued := !j.final() // a revocation meanwhile ended it (cancelJobs)
	if queued {
		r.queue = append(r.queue, j)
	}
	status, code := j.status, j.code
	r.mu.Unlock()
	if !queued {
		if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`UPDATE jobs SET status = ?, result_code = ?, finished = ? WHERE id = ? AND finished IS NULL`,
				status, nullString(code), store.Time(r.o.Now()), j.desc.ID)
			return err
		}); err != nil {
			r.writeFailed(ctx, "cannot store the end of a job; check the data directory", "job", j.desc.ID, "err", err)
		}
		return "", ErrNotFound
	}
	r.log.Info("remove queued", logx.KeyArea, "jobs", "job", j.desc.ID, "agent", q.Host, "stack", q.Stack,
		"archive", q.Archive, "volumes", q.Volumes)
	_ = r.o.Audit.Record(context.WithoutCancel(ctx), audit.Entry{Level: audit.Warn, Code: audit.StackRemove, Agent: q.Host, Stack: q.Stack,
		Actor: q.Actor, Result: audit.OK, Job: j.desc.ID, Params: map[string]string{"stack": q.Stack,
			"archive": strconv.FormatBool(q.Archive), "volumes": strconv.FormatBool(q.Volumes)}})
	r.jobChanged(j)
	r.dispatch(ctx)
	return j.desc.ID, nil
}

// removeTimeout bounds the commit after a remove: fetch, rebase, commit and push.
const removeTimeout = 2 * time.Minute

// finishRemove takes the success of a remove on its host: the server commits in the background,
// and the job ends once the commit is done; meanwhile it stays open and holds its stack.
func (r *Registry) finishRemove(j *job, res protocol.JobResult) {
	r.mu.Lock()
	if j.final() || j.remove.committing {
		r.mu.Unlock()
		return // a second result of the same job: the first one counts
	}
	j.remove.committing = true
	r.mu.Unlock()
	r.commits.Go(func() {
		ctx, cancel := context.WithTimeout(context.Background(), removeTimeout)
		defer cancel()
		status, code := res.Status, res.Code
		if err := r.commitRemove(ctx, j); err != nil {
			r.log.Error("cannot commit a removed stack; removing it again commits it", logx.KeyArea, "jobs", "job", j.desc.ID,
				"agent", j.agent, "stack", j.desc.Stack, "err", err)
			status, code = protocol.JobFailed, CodeRemoveRepoFailed
		}
		// The end is stored even when the commit used up the time.
		r.endJob(context.WithoutCancel(ctx), j, status, code, &res)
	})
}

// commitRemove moves the folder of the stack into the archive or deletes it. A folder that the
// repository no longer has is no error: the stack is gone from it either way.
func (r *Registry) commitRemove(ctx context.Context, j *job) error {
	dir := StackDir(j.agent, j.desc.Stack)
	action := ActionDeleteStack
	if j.remove.archive {
		action = ActionArchiveStack
		if j.remove.volumes {
			action = ActionArchiveStackNoData
		}
	}
	_, err := r.o.Repo.Commit(ctx, repo.Change{Action: action, Author: j.actor, Trigger: j.actor, Job: j.desc.ID,
		Build: func(ctx context.Context, head *repo.Snapshot) (repo.Edit, error) {
			files, err := head.Tree(ctx, dir)
			if err != nil {
				return repo.Edit{}, err
			}
			if len(files) == 0 {
				return repo.Edit{}, repo.ErrNoChange
			}
			p := map[string]string{"agent": j.agent, "stack": j.desc.Stack}
			if !j.remove.archive {
				e := repo.Edit{Write: map[string]repo.File{}, Subject: r.o.Msgs.Must("commit.stack.deleted", p)}
				for _, f := range files {
					e.Delete = append(e.Delete, f.Path)
				}
				return e, takeLeft(ctx, head, j.agent, j.desc.Stack, "", &e)
			}
			to, err := archiveTarget(ctx, head, j.agent, j.desc.Stack, r.o.Now())
			if err != nil {
				return repo.Edit{}, err
			}
			p["folder"] = to
			e := repo.Edit{Write: map[string]repo.File{}, Move: map[string]string{dir: to}, Subject: r.o.Msgs.Must("commit.stack.archived", p)}
			if j.remove.volumes {
				e.Body = r.o.Msgs.Must("commit.stack.archivedWithoutVolumes", nil)
			}
			return e, takeLeft(ctx, head, j.agent, j.desc.Stack, path.Base(to), &e)
		}})
	if errors.Is(err, repo.ErrNoChange) {
		return nil
	}
	return err
}

// takeLeft adds to e what takes the entries for the files of stack out of the file of host
// (moved_secrets, ignore.files): a stack removed for good leaves none, and one archived as the
// entry takes them into the kept file of the archive, under its name, for restoring it (D-189).
// They are names and reasons, never a value. A file of the host that Git cannot read stops
// the commit; one whose settings cannot be read keeps its entries, as it does when the kept
// file cannot take them, and the stack, gone from the host already, still leaves the repository.
func takeLeft(ctx context.Context, head *repo.Snapshot, host, stack, entry string, e *repo.Edit) error {
	own := rosdockyml.AgentPath(host)
	file, err := head.ReadFile(ctx, own)
	if errors.Is(err, repo.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	left, err := rosdockyml.LeftOf(file, stack)
	if err != nil || left.Empty() {
		return nil
	}
	if entry != "" {
		kp := ArchiveKeptPath(host)
		kept, err := head.ReadFile(ctx, kp)
		if errors.Is(err, repo.ErrNotFound) {
			kept, err = []byte(keptHeader), nil
		}
		if err != nil {
			return err
		}
		// What an entry of the name deleted by hand left is no part of this one.
		if kept, err = rosdockyml.DropStack(kept, entry); err != nil {
			return nil
		}
		if kept, err = rosdockyml.PutStack(kept, entry, left); err != nil {
			return nil
		}
		e.Write[kp] = repo.File{Data: kept}
	}
	clean, err := rosdockyml.DropStack(file, stack)
	if err != nil {
		delete(e.Write, ArchiveKeptPath(host))
		return nil
	}
	e.Write[own] = repo.File{Data: clean}
	return nil
}

// maxArchiveTries bounds the names tried for one archive entry.
const maxArchiveTries = 100

// maxStackName is the longest stack name (package names).
const maxStackName = 63

// archiveTarget returns a free folder in the archive for stack of host: its name, or with the
// date of the day appended when the archive has one of that name already, then a number.
func archiveTarget(ctx context.Context, head *repo.Snapshot, host, stack string, now time.Time) (string, error) {
	base := ArchiveDir + "/" + host + "/"
	day := now.UTC().Format(time.DateOnly)
	// The name stays a valid stack name, so that it can be restored under it: a long one is
	// shortened before the date.
	short := strings.TrimRight(stack[:min(len(stack), maxStackName-len("-2006-01-02-99"))], "-_")
	for i := range maxArchiveTries {
		name := stack
		switch {
		case i == 1:
			name = short + "-" + day
		case i > 1:
			name = short + "-" + day + "-" + strconv.Itoa(i)
		}
		_, err := head.Entry(ctx, base+name)
		if errors.Is(err, repo.ErrNotFound) {
			return base + name, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("agents: the archive of %s has no free name for %s", host, stack)
}

// removeEnded runs when a remove ends, however it ends: it closes the log, gives the next job
// its place and records the end. Once the host took the stack down, also when the commit
// failed, the last deploy of the stack is forgotten: a new stack of the same name asks for
// all of its access again and expects no files on the host (D-176). The row stays, naming
// the remove, so that the result of a deploy queued before it, which may come later still,
// does not bring the old access back (recordDeploy).
func (r *Registry) removeEnded(ctx context.Context, j *job, status, code string, res *protocol.JobResult) {
	if res != nil && res.Status == protocol.JobSucceeded {
		if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`INSERT INTO stack_deploys (agent, stack, job, commit_id, access, deployed, actor) VALUES (?, ?, ?, '', '[]', ?, ?)
				ON CONFLICT (agent, stack) DO UPDATE SET job = excluded.job, commit_id = '', access = '[]', deployed = excluded.deployed,
				actor = excluded.actor`, j.agent, j.desc.Stack, j.desc.ID, store.Time(r.o.Now()), j.actor)
			return err
		}); err != nil {
			created, _ := protocol.ParseTime(j.desc.Created)
			r.markUnrecorded(j.agent+"/"+j.desc.Stack, store.Time(created))
			r.writeFailed(ctx, "cannot forget the last deploy of a removed stack; its next deploy asks again for all of its access. Check the data directory",
				"agent", j.agent, "stack", j.desc.Stack, "err", err)
		}
	}
	r.mu.Lock()
	r.queue = slices.DeleteFunc(r.queue, func(x *job) bool { return x == j })
	j.settled = true
	r.mu.Unlock()
	r.closeJobLog(ctx, j)
	e := audit.Entry{Level: audit.Info, Code: audit.StackRemoveEnded, Agent: j.agent, Stack: j.desc.Stack, Actor: j.actor,
		Result: audit.OK, Job: j.desc.ID, Params: map[string]string{"stack": j.desc.Stack, "status": status, "code": code,
			"archive": strconv.FormatBool(j.remove.archive)}}
	if status != protocol.JobSucceeded {
		e.Level, e.Result = audit.Warn, audit.Failed
		if status == protocol.JobRejected {
			e.Result = audit.Rejected
		}
	}
	_ = r.o.Audit.Record(ctx, e)
	r.jobChanged(j)
	if !r.isClosed() {
		r.dispatch(ctx)
	}
}
