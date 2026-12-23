package agents

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/rosdock/rosdock/internal/hostrun"
	"github.com/rosdock/rosdock/internal/ids"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/store"
)

// Deploying (prompt 6.9, architecture 5.8, 5.9, D-175, D-176): stack.deploy is a queued job.
// The queue of B2 is simple: one open job per stack of a host, and at most queue.max_parallel deploys
// running on all hosts together; the others wait in the order they came. A job becomes ready
// when it gets its place and expires 24 hours later (O-3). Policies, time windows, sites and
// waves come with B4.

// QueuedJobExpiry is how long a queued job stays offered once it is ready (O-3).
const QueuedJobExpiry = 24 * time.Hour

// Errors of deploying, for the browser API.
var (
	// ErrStackBusy: another deploy or check of the stack is open (stack.busy, 5.8).
	ErrStackBusy = errors.New("agents: a job of this stack is open")
	// ErrInvalid: the request does not have the form a deploy needs.
	ErrInvalid = errors.New("agents: invalid deploy request")
)

// CannotDeployError says why a host takes no deploy (D-184): State is protocol.DeployReadOnly or
// DeployNoDir, or "" for an agent too old to deploy.
type CannotDeployError struct{ State string }

// ErrNoRepository: the server has no repository to render payloads from.
var ErrNoRepository = errors.New("agents: the server has no repository to deploy from")

func (e *CannotDeployError) Error() string {
	if e.State == "" {
		return "agents: the agent is too old to deploy"
	}
	return "agents: the host cannot deploy: " + e.State
}

// DeployRequest is a deploy a person or rosdock asks for.
type DeployRequest struct {
	Host, Stack, Commit string
	// StartStopped starts the services that someone stopped as well (D-179).
	StartStopped bool
	// Allowed is the access to the host that the person confirmed (D-176): the access of the
	// last deploy and what the dialog named as new. The agent refuses to start more.
	Allowed []protocol.Access
	// Overwrite names files changed on the host that the person chose to overwrite (O-17).
	Overwrite []protocol.Overwrite
	Actor     string
}

// deployJob is what the payload of a deploy is made of.
type deployJob struct {
	commit    string
	allowed   []protocol.Access
	overwrite []protocol.Overwrite
}

func (q DeployRequest) check() error {
	if names.Agent(q.Host) != nil || names.Stack(q.Stack) != nil || !protocol.ValidCommit(q.Commit) ||
		len(q.Allowed) > protocol.MaxAccess || len(q.Overwrite) > protocol.MaxOverwrite || q.Actor == "" {
		return ErrInvalid
	}
	for _, a := range q.Allowed {
		if a.Check() != nil {
			return ErrInvalid
		}
	}
	for _, o := range q.Overwrite {
		if !protocol.ValidStackPath(o.Path) || !protocol.ValidSHA256(o.SHA256) {
			return ErrInvalid
		}
	}
	return nil
}

// deployState returns whether the host a can deploy (D-184). Callers hold r.mu.
func (r *Registry) deployState(a *agent) string {
	if a == r.local {
		return hostrun.DeployState(r.o.StacksDir)
	}
	return a.deploy
}

// openJobOf returns the open deploy or check of stack on host. Callers hold r.mu.
func (r *Registry) openJobOf(host, stack string) *job {
	for _, j := range r.jobs {
		if j.agent == host && j.desc.Stack == stack && !j.final() &&
			(j.desc.Kind == protocol.KindStackDeploy || j.desc.Kind == protocol.KindStackCheck) {
			return j
		}
	}
	return nil
}

// Deploy queues a deploy of the stack at the commit and returns the ID of the job. It refuses
// before anything is stored when the host cannot deploy, a job of the stack is open, or the
// files of the commit cannot be sent (a *DeployError).
func (r *Registry) Deploy(ctx context.Context, q DeployRequest) (string, error) {
	if err := q.check(); err != nil {
		return "", err
	}
	if !r.canDeploy() {
		return "", ErrNoRepository
	}
	if err := r.hostCanDeploy(q.Host); err != nil {
		return "", err
	}
	if _, err := r.render(ctx, q.Host, q.Stack, q.Commit, renderDeploy); err != nil {
		return "", err
	}
	raw, err := protocol.EncodeParams(protocol.DeployParams{Commit: q.Commit, StartStopped: q.StartStopped})
	if err != nil {
		return "", err
	}
	now := r.o.Now()
	allowed := slices.Clone(q.Allowed)
	slices.SortFunc(allowed, protocol.CompareAccess)
	j := &job{agent: q.Host, actor: q.Actor, status: jobQueued, done: make(chan struct{}),
		deploy: &deployJob{commit: q.Commit, allowed: slices.Compact(allowed), overwrite: slices.Clone(q.Overwrite)},
		desc: protocol.Job{ID: ids.At(now), Class: protocol.ClassQueued, Kind: protocol.KindStackDeploy, Stack: q.Stack, Params: raw,
			Created: protocol.FormatTime(now), Expires: protocol.FormatTime(now.Add(QueuedJobExpiry))}}
	j.log = r.newJobLog(j.desc.ID)
	// The check for an open job and the entry in memory under one lock, so that two requests
	// for the same stack never both pass; the database follows.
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
	r.queue = append(r.queue, j)
	r.mu.Unlock()
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO jobs (id, class, kind, agent, stack, params, commit_id, actor, status, created, expires, log_file)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, j.desc.ID, j.desc.Class, j.desc.Kind, q.Host, q.Stack, string(raw), q.Commit, q.Actor,
			jobQueued, store.Time(now), store.Time(j.desc.ExpiresAt()), j.log.name)
		return err
	}); err != nil {
		r.mu.Lock()
		delete(r.jobs, j.desc.ID)
		r.queue = slices.DeleteFunc(r.queue, func(x *job) bool { return x == j })
		r.mu.Unlock()
		return "", err
	}
	r.log.Info("deploy queued", logx.KeyArea, "jobs", "job", j.desc.ID, "agent", q.Host, "stack", q.Stack, "commit", q.Commit[:12])
	r.dispatch(ctx)
	return j.desc.ID, nil
}

// canDeploy reports whether the server can render payloads at all.
func (r *Registry) canDeploy() bool {
	return r.o.Repo != nil
}

// hostCanDeploy returns why host takes no deploy, nil if it does.
func (r *Registry) hostCanDeploy(host string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.host(host)
	if a == nil || (a != r.local && a.key == nil) {
		return ErrNotFound
	}
	if a == r.local && (r.o.Data == nil || r.o.DataPath == "") {
		return &CannotDeployError{State: protocol.DeployNoDir}
	}
	if s := r.deployState(a); s != protocol.DeployReady {
		return &CannotDeployError{State: s}
	}
	if a != r.local && !r.connected(a, r.o.Now()) {
		return ErrUnreachable // its deploy would hold a place of the queue for nothing
	}
	return nil
}

// dispatch gives waiting deploys their place: as many as queue.max_parallel allows, in the order
// they came. A deploy of the own host starts at once, in-process; one of an agent is offered with
// its next poll.
func (r *Registry) dispatch(ctx context.Context) {
	ctx = context.WithoutCancel(ctx) // the request that queued a deploy may be gone; the queue goes on
	limit := r.Config().MaxParallel()
	now := r.o.Now()
	var ready, gone []*job
	var wake []*waiter
	r.mu.Lock()
	running := 0
	for _, j := range r.queue {
		// A deploy offered to a host that is not connected holds no place: it waits for the host
		// or for its expiry, and the others go on.
		if a := r.host(j.agent); j.status != jobQueued && (j.status != jobReady || a != nil && (a == r.local || r.connected(a, now))) {
			running++
		}
	}
	for _, j := range r.queue {
		if running >= limit {
			break
		}
		if j.status != jobQueued {
			continue
		}
		a := r.host(j.agent)
		if a == nil || (a != r.local && a.key == nil) {
			gone = append(gone, j) // revoked or replaced while it waited (M-PROTO-10)
			continue
		}
		if a != r.local && !r.connected(a, now) {
			continue // its host went away while it waited: it keeps waiting and takes no place
		}
		j.status = jobReady
		j.desc.Expires = protocol.FormatTime(now.Add(QueuedJobExpiry))
		running++
		ready = append(ready, j)
		if a == r.local {
			if !r.startLocal(j) {
				j.status = jobQueued // the registry closes: the next start ends it
			}
			continue
		}
		a.jobs = append(a.jobs, j)
		if a.waiter != nil {
			wake = append(wake, a.waiter)
		}
	}
	r.mu.Unlock()
	for _, w := range wake {
		w.send(sigJobs)
	}
	for _, j := range gone {
		r.endJob(ctx, j, jobCancelled, CodeAgentRevoked, nil)
	}
	if len(ready) == 0 {
		return
	}
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		for _, j := range ready {
			if _, err := tx.Exec(`UPDATE jobs SET status = ?, expires = ? WHERE id = ? AND finished IS NULL`,
				jobReady, store.Time(j.desc.ExpiresAt()), j.desc.ID); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		r.writeFailed(ctx, "cannot store the status of a job; check the data directory", "err", err)
	}
}

// deployEnded runs when a deploy ends, however it ends: it records a success as the last deploy
// of the stack, closes the log and gives the next deploy its place.
func (r *Registry) deployEnded(ctx context.Context, j *job, status string, res *protocol.JobResult) {
	r.mu.Lock()
	r.queue = slices.DeleteFunc(r.queue, func(x *job) bool { return x == j })
	r.mu.Unlock()
	if status == protocol.JobSucceeded && res != nil {
		var d protocol.DeployData
		if len(res.Data) > 0 {
			_ = res.DecodeData(&d) // checked in finish
		}
		r.recordDeploy(ctx, j, d.Access)
	}
	r.closeJobLog(ctx, j)
	if !r.isClosed() {
		r.dispatch(ctx)
	}
}

func (r *Registry) isClosed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}

// recordDeploy stores the deploy j as the last successful one of its stack on its host, with
// the access its services got (D-176): the next deploy is compared with it.
func (r *Registry) recordDeploy(ctx context.Context, j *job, access []protocol.Access) {
	access = slices.Clone(access)
	slices.SortFunc(access, protocol.CompareAccess)
	access = slices.Compact(access)
	if access == nil {
		access = []protocol.Access{}
	}
	b, err := json.Marshal(access, json.Deterministic(true))
	if err != nil {
		r.log.Error("cannot encode the access of a deploy; this is a bug in rosdock, please report it", "err", err)
		return
	}
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO stack_deploys (agent, stack, job, commit_id, access, deployed, actor) VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (agent, stack) DO UPDATE SET job = excluded.job, commit_id = excluded.commit_id, access = excluded.access,
			deployed = excluded.deployed, actor = excluded.actor`,
			j.agent, j.desc.Stack, j.desc.ID, j.deploy.commit, string(b), store.Time(r.o.Now()), j.actor)
		return err
	}); err != nil {
		r.writeFailed(ctx, "cannot store a deploy; the next deploy of the stack may ask again for its access. Check the data directory",
			"agent", j.agent, "stack", j.desc.Stack, "err", err)
	}
}

// LastDeploy returns the commit and the access of the last successful deploy of stack on host;
// an empty commit if rosdock never deployed it there.
func (r *Registry) LastDeploy(ctx context.Context, host, stack string) (string, []protocol.Access, error) {
	var commit, raw string
	err := r.o.DB.Read().QueryRowContext(ctx, `SELECT commit_id, access FROM stack_deploys WHERE agent = ? AND stack = ?`, host, stack).Scan(&commit, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	var access []protocol.Access
	if err := json.Unmarshal([]byte(raw), &access); err != nil {
		return "", nil, fmt.Errorf("stack_deploys: %w", err)
	}
	return commit, access, nil
}

// CheckStack runs `docker compose config` on the files of stack at commit on its host (D-183)
// and returns what Compose said and the access the services would get. code names why there
// is no answer: a code of protocol, of this package or of a *DeployError.
func (r *Registry) CheckStack(ctx context.Context, host, stack, commit, actor string) (*protocol.CheckData, string, error) {
	if names.Agent(host) != nil || names.Stack(stack) != nil || !protocol.ValidCommit(commit) || actor == "" {
		return nil, protocol.CodeBodyInvalid, ErrInvalid
	}
	if !r.canDeploy() {
		return nil, codeOf(ErrNoRepository), ErrNoRepository
	}
	if err := r.hostCanDeploy(host); err != nil {
		return nil, codeOf(err), err
	}
	j, err := r.newDirectJob(ctx, jobSpec{agent: host, kind: protocol.KindStackCheck, actor: actor, stack: stack, params: protocol.CheckParams{},
		exclusive: true, prepare: func(j *job) error {
			pl, err := r.checkPayloadOf(ctx, j.desc.ID, host, stack, commit)
			if err != nil {
				return err
			}
			j.check = pl
			return nil
		}})
	if err != nil {
		return nil, codeOf(err), err
	}
	res, err := r.wait(ctx, j)
	if err != nil {
		var je *JobError
		if errors.As(err, &je) {
			return nil, je.Code, err
		}
		return nil, codeOf(err), err
	}
	var d protocol.CheckData
	if err := res.DecodeData(&d); err != nil {
		return nil, CodeResultInvalid, err
	}
	return &d, "", nil
}

// codeOf returns the code of an error of deploying, for the browser API.
func codeOf(err error) string {
	var de *DeployError
	var ce *CannotDeployError
	switch {
	case errors.As(err, &de):
		return de.Code
	case errors.As(err, &ce):
		if ce.State == "" {
			return "agent.too_old"
		}
		return "deploy." + ce.State
	case errors.Is(err, ErrStackBusy):
		return hostrun.ResultStackBusy
	case errors.Is(err, ErrNotFound):
		return "agent.not_found"
	case errors.Is(err, ErrUnreachable):
		return "agent.unreachable"
	case errors.Is(err, ErrJobExpired):
		return protocol.ResultExpired
	case errors.Is(err, ErrNoRepository):
		return CodeDeployNoRepository
	}
	return ""
}

// ServeJobPayload is POST /agent/v1/jobs/payload (architecture 5.9): the files of a deploy or
// check, only for the agent the job was offered to and only while it is open. The answer holds
// the decrypted .env and secret files, sealed for this agent; nothing of it is logged or stored.
func (r *Registry) ServeJobPayload(w http.ResponseWriter, req *http.Request) {
	in, ok := r.receive(w, req, endpoint{maxBody: protocol.MaxSmallRequest, maxPlain: protocol.MaxSmallRequest,
		types: []string{protocol.TypeJobPayloadRequest}})
	if !ok {
		return
	}
	var pr protocol.PayloadRequest
	if err := in.msg.DecodeBody(&pr); err != nil || pr.Check() != nil {
		r.sealError(w, in, nil, http.StatusBadRequest, protocol.CodeBodyInvalid, nil)
		return
	}
	j, code := r.openJobFor(in.agent.name, pr.Job)
	if code != "" {
		status := http.StatusNotFound
		if code == protocol.CodeJobFinished {
			status = http.StatusConflict
		}
		r.sealError(w, in, nil, status, code, nil)
		return
	}
	pl, err := r.payloadFor(req.Context(), j)
	if err != nil {
		var de *DeployError
		params := map[string]string(nil)
		if errors.As(err, &de) {
			params = de.Params
		}
		r.log.Warn("the files of a job cannot be sent", logx.KeyArea, "jobs", "job", j.desc.ID, "agent", j.agent, "err", err)
		r.sealError(w, in, nil, http.StatusUnprocessableEntity, codeOrPayload(err), params)
		return
	}
	r.log.Info("files of a job sent", logx.KeyArea, "jobs", "job", j.desc.ID, "agent", j.agent, "stack", j.desc.Stack, "files", len(pl.Files))
	r.reply(w, in, http.StatusOK, protocol.TypeJobPayload, pl)
}

func codeOrPayload(err error) string {
	if c := codeOf(err); c != "" {
		return c
	}
	return protocol.ResultPayload
}

// openJobFor returns the open job id of agent that has a payload or a log: a deploy or check
// that was offered to it. code is protocol.CodeJobUnknown or CodeJobFinished otherwise.
func (r *Registry) openJobFor(agent, id string) (*job, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j, ok := r.jobs[id]
	switch {
	case !ok || j.agent != agent || (j.desc.Kind != protocol.KindStackDeploy && j.desc.Kind != protocol.KindStackCheck) ||
		// ready is "not yet offered" for an agent (a poll makes it offered), but for the own host
		// "running": it runs in the server without a poll.
		j.status == jobQueued || (j.status == jobReady && (r.local == nil || j.agent != r.local.name)):
		return nil, protocol.CodeJobUnknown
	case j.final():
		return nil, protocol.CodeJobFinished
	}
	return j, ""
}

// payloadFor returns the payload of the open deploy or check j.
func (r *Registry) payloadFor(ctx context.Context, j *job) (protocol.Payload, error) {
	r.mu.Lock()
	check := j.check
	r.mu.Unlock()
	if check != nil {
		return *check, nil
	}
	if j.desc.Kind == protocol.KindStackCheck {
		return protocol.Payload{}, errors.New("agents: the check ended")
	}
	if j.deploy == nil {
		return protocol.Payload{}, errors.New("agents: the job has no payload")
	}
	return r.payloadOf(ctx, j)
}
