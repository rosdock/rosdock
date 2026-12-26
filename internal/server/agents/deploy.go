package agents

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/rosdock/rosdock/internal/hostrun"
	"github.com/rosdock/rosdock/internal/ids"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/audit"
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
	// RemoveOrphans removes the containers of services the Compose files no longer have
	// (`up --remove-orphans`, D-189).
	RemoveOrphans bool
	// Allowed is the access to the host that the person confirmed (D-176): the access of the
	// last deploy and what the dialog named as new. The agent refuses to start more.
	Allowed []protocol.Access
	// Overwrite names files changed on the host that the person chose to overwrite (O-17).
	Overwrite []protocol.Overwrite
	// Confirmed: the person reconfirmed (5.2), so Allowed may gain access over the last
	// deploy (D-176). Only the route of the class confirm sets it.
	Confirmed bool
	Actor     string
}

// ConfirmError refuses a deploy whose allowed access gains something over the last deploy of
// the stack on the host without a reconfirmation (D-176): Gained is what is new.
type ConfirmError struct{ Gained []protocol.Access }

func (e *ConfirmError) Error() string {
	return "agents: the deploy gains access to the host and needs a reconfirmation"
}

// CodeDeployConfirmNeeded is the code of a *ConfirmError.
const CodeDeployConfirmNeeded = "deploy.confirm_needed"

// DeployConfirmation is what a person confirmed for a deploy, stored with its job (D-176): the
// access allowed, what of it was new over the last deploy, the files to overwrite (O-17),
// whether stopped services start too (D-179) and whether leftover containers go (D-189).
type DeployConfirmation struct {
	Allowed       []protocol.Access `json:"allowed"`
	Gained        []protocol.Access `json:"gained"`
	Overwrite     []string          `json:"overwrite"`
	StartStopped  bool              `json:"start_stopped"`
	RemoveOrphans bool              `json:"remove_orphans"`
}

// accessSummary names access for the audit log, clipped: service, kind and detail of each.
func accessSummary(list []protocol.Access) string {
	parts := make([]string, 0, len(list))
	for _, a := range list {
		s := a.Service + ":" + a.Kind
		if a.Detail != "" {
			s += ":" + clipText(a.Detail, 120)
		}
		parts = append(parts, s)
	}
	return joinMax(parts, 10)
}

// overwrittenPaths names the files a deploy overwrites although they changed on the host, for
// the audit log: overwriting loses what was changed there (O-17).
func overwrittenPaths(over []protocol.Overwrite) string {
	paths := make([]string, len(over))
	for i, o := range over {
		paths[i] = o.Path
	}
	return joinMax(paths, 10)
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
	seen := make(map[string]bool, len(q.Overwrite))
	for _, o := range q.Overwrite {
		if !protocol.ValidStackPath(o.Path) || !protocol.ValidSHA256(o.SHA256) || seen[o.Path] {
			return ErrInvalid
		}
		seen[o.Path] = true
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

// openJobOf returns the open deploy, check or remove of stack on host; a deploy that only
// watches does not count (D-187). Callers hold r.mu.
func (r *Registry) openJobOf(host, stack string) *job {
	for _, j := range r.jobs {
		if j.watching {
			continue
		}
		// A deploy or a remove (job.queued) holds the stack until deployEnded or removeEnded is
		// done with it, so that the next deploy is compared with what it left (D-176); a check
		// holds it only while it runs.
		open := !j.final() || (j.queued() && !j.settled)
		if j.agent == host && j.desc.Stack == stack && open && (j.desc.Kind == protocol.KindStackDeploy ||
			j.desc.Kind == protocol.KindStackCheck || j.desc.Kind == protocol.KindStackRemove) {
			return j
		}
	}
	return nil
}

// Deploy queues a deploy of the stack at the commit and returns the ID of the job. It refuses
// before anything is stored when the host cannot deploy, a job of the stack is open, the files
// of the commit cannot be sent (a *DeployError), or the allowed access gains something over the
// last deploy of the stack on the host without a reconfirmation (a *ConfirmError, D-176).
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
	x, err := r.render(ctx, q.Host, q.Stack, q.Commit, renderDeploy)
	if err != nil {
		return "", err
	}
	// The host overwrites only files of the payload: a file the commit no longer has, the
	// person cannot overwrite with it (O-17). Refused now, not as a payload the host refuses.
	sums := x.sums()
	for _, o := range q.Overwrite {
		if _, ok := sums[o.Path]; !ok {
			return "", refuse(CodeDeployOverwrite, o.Path, nil)
		}
	}
	raw, err := protocol.EncodeParams(protocol.DeployParams{Commit: q.Commit, StartStopped: q.StartStopped, RemoveOrphans: q.RemoveOrphans})
	if err != nil {
		return "", err
	}
	now := r.o.Now()
	allowed := slices.Clone(q.Allowed)
	slices.SortFunc(allowed, protocol.CompareAccess)
	allowed = slices.Compact(allowed)
	j := &job{agent: q.Host, actor: q.Actor, status: jobQueued, done: make(chan struct{}),
		deploy: &deployJob{commit: q.Commit, allowed: allowed, overwrite: slices.Clone(q.Overwrite)},
		desc: protocol.Job{ID: ids.At(now), Class: protocol.ClassQueued, Kind: protocol.KindStackDeploy, Stack: q.Stack, Params: raw,
			Created: protocol.FormatTime(now), Expires: protocol.FormatTime(now.Add(QueuedJobExpiry))}}
	j.log = r.newJobLog(j.desc.ID)
	// The check for an open job and the entry in memory under one lock, so that two requests
	// for the same stack never both pass. The job is not in the queue yet: it waits there only
	// once its confirmation is checked and the database has it.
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
	hook := r.reservedHook
	r.mu.Unlock()
	if hook != nil {
		hook(j)
	}
	drop := func() {
		r.mu.Lock()
		delete(r.jobs, j.desc.ID)
		r.mu.Unlock()
	}
	// Read while the job holds the stack: a deploy that ended just before has recorded its
	// access already (deployEnded); one that still watches makes nothing count (D-187).
	last, err := r.accessBase(ctx, q.Host, q.Stack)
	if err != nil {
		drop()
		return "", err
	}
	gained := protocol.GainedAccess(last, allowed)
	if len(gained) > 0 && !q.Confirmed {
		drop()
		return "", &ConfirmError{Gained: gained}
	}
	conf := DeployConfirmation{Allowed: allowed, Gained: gained, StartStopped: q.StartStopped, RemoveOrphans: q.RemoveOrphans}
	for _, o := range q.Overwrite {
		conf.Overwrite = append(conf.Overwrite, o.Path)
	}
	confirmed, err := json.Marshal(conf, json.Deterministic(true))
	if err != nil {
		drop()
		return "", err
	}
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO jobs (id, class, kind, agent, stack, params, commit_id, actor, status, created, expires, log_file, confirmed)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, j.desc.ID, j.desc.Class, j.desc.Kind, q.Host, q.Stack, string(raw), q.Commit, q.Actor,
			jobQueued, store.Time(now), store.Time(j.desc.ExpiresAt()), nullString(j.log.name), string(confirmed))
		return err
	}); err != nil {
		drop()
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
		// endJob found no row yet: the row gets the end it had in memory.
		if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`UPDATE jobs SET status = ?, result_code = ?, finished = ? WHERE id = ? AND finished IS NULL`,
				status, nullString(code), store.Time(r.o.Now()), j.desc.ID)
			return err
		}); err != nil {
			r.writeFailed(ctx, "cannot store the end of a job; check the data directory", "job", j.desc.ID, "err", err)
		}
		return "", ErrNotFound
	}
	r.log.Info("deploy queued", logx.KeyArea, "jobs", "job", j.desc.ID, "agent", q.Host, "stack", q.Stack, "commit", q.Commit[:12])
	params := map[string]string{"stack": q.Stack, "new": strconv.Itoa(len(gained)), "gained": accessSummary(gained),
		"start_stopped": strconv.FormatBool(q.StartStopped), "remove_orphans": strconv.FormatBool(q.RemoveOrphans), "overwrite": strconv.Itoa(len(q.Overwrite)), "overwritten": overwrittenPaths(q.Overwrite)}
	_ = r.o.Audit.Record(context.WithoutCancel(ctx), audit.Entry{Level: audit.Info, Code: audit.StackDeploy, Agent: q.Host, Stack: q.Stack,
		Actor: q.Actor, Result: audit.OK, Commit: q.Commit, Job: j.desc.ID, Params: params})
	r.jobChanged(j)
	r.dispatch(ctx)
	return j.desc.ID, nil
}

// DeployTooOld and DeployUnknown complete the states of protocol.Deploy* for the pages (D-184):
// an agent that is connected and does not say whether it can deploy is too old for it; one that
// has not polled since the server started has not said yet.
const (
	DeployTooOld  = "too_old"
	DeployUnknown = "unknown"
)

// DeployState tells the pages whether host takes a deploy (D-184): protocol.DeployReady,
// DeployReadOnly or DeployNoDir, DeployTooOld or DeployUnknown; "" for a host rosdock does not
// know.
func (r *Registry) DeployState(host string) string {
	r.mu.Lock()
	a := r.host(host)
	switch {
	case a == nil || (a != r.local && a.key == nil):
		r.mu.Unlock()
		return ""
	case a == r.local:
		r.mu.Unlock()
		if r.o.Data == nil || r.o.DataPath == "" {
			return protocol.DeployNoDir
		}
		// Outside the lock: the stacks directory may be a slow mount, and the options (Data,
		// DataPath, StacksDir) are set when the registry is made and never change.
		return hostrun.DeployState(r.o.StacksDir)
	}
	defer r.mu.Unlock()
	if a.deploy != "" {
		return a.deploy
	}
	if r.connected(a, r.o.Now()) {
		return DeployTooOld
	}
	return DeployUnknown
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
		if a := r.host(j.agent); !j.watching && j.status != jobQueued && (j.status != jobReady || a != nil && (a == r.local || r.connected(a, now))) {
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
	defer r.jobsChanged(ready)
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
func (r *Registry) deployEnded(ctx context.Context, j *job, status, code string, res *protocol.JobResult) {
	if status == protocol.JobSucceeded && res != nil {
		var d protocol.DeployData
		if len(res.Data) > 0 {
			_ = res.DecodeData(&d) // checked in finish
		}
		r.recordDeploy(ctx, j, d.Access)
	}
	r.mu.Lock()
	r.queue = slices.DeleteFunc(r.queue, func(x *job) bool { return x == j })
	j.settled = true
	r.mu.Unlock()
	r.closeJobLog(ctx, j)
	r.auditDeployEnded(ctx, j, status, code)
	r.jobChanged(j)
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
	key := j.agent + "/" + j.desc.Stack
	parsed, _ := protocol.ParseTime(j.desc.Created)
	created := store.Time(parsed)
	older := false
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		// The result of a deploy that watched may come after a newer deploy of the stack was
		// recorded, and never replaces it (D-187): newer is the job queued later. A record whose
		// job is gone from the table (retention) is replaced.
		res, err := tx.Exec(`INSERT INTO stack_deploys (agent, stack, job, commit_id, access, deployed, actor) VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (agent, stack) DO UPDATE SET job = excluded.job, commit_id = excluded.commit_id, access = excluded.access,
			deployed = excluded.deployed, actor = excluded.actor
			WHERE ? >= COALESCE((SELECT created FROM jobs WHERE id = stack_deploys.job), '')`,
			j.agent, j.desc.Stack, j.desc.ID, j.deploy.commit, string(b), store.Time(r.o.Now()), j.actor, created)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		older = err == nil && n == 0
		return err
	}); err != nil {
		// The row still names the deploy before, whose access may be wider than this one's:
		// until a deploy is recorded, the next one asks for all of its access.
		r.markUnrecorded(key, created)
		r.writeFailed(ctx, "cannot store a deploy; the next deploy of the stack asks again for all of its access. Check the data directory",
			"agent", j.agent, "stack", j.desc.Stack, "err", err)
		return
	}
	if older {
		// A deploy queued later is the last one, or the clock went back between the two: which
		// of them runs on the host is not sure, so the next deploy asks for all of its access.
		r.markUnrecorded(key, created)
		return
	}
	r.mu.Lock()
	// A mark of a deploy queued later stays: this one does not tell what that one changed.
	if r.unrecorded[key] <= created {
		delete(r.unrecorded, key)
	}
	r.mu.Unlock()
}

// markUnrecorded marks the stack key: its last deploy, queued at created, is not recorded.
func (r *Registry) markUnrecorded(key, created string) {
	r.mu.Lock()
	r.unrecorded[key] = max(r.unrecorded[key], created)
	r.mu.Unlock()
}

// watchingDeploy reports whether a deploy of stack on host watches and is not settled yet.
// Callers hold r.mu.
func (r *Registry) watchingDeploy(host, stack string) bool {
	for _, j := range r.jobs {
		if j.watching && !j.settled && j.agent == host && j.desc.Stack == stack {
			return true
		}
	}
	return false
}

// accessBase returns the access a new deploy of stack on host is compared with (D-176): that
// of its last recorded deploy. Nothing counts when rosdock never deployed it there, when the
// last deploy could not be recorded, and when the agent enrolled with a key after it: a new
// key may be another machine under the same name.
func (r *Registry) accessBase(ctx context.Context, host, stack string) ([]protocol.Access, error) {
	// Seen before the read: a deploy that watches now and is recorded and settled during the read
	// would otherwise leave the record before it as the base. No deploy of the stack can start
	// watching after this, the job of the caller holds the stack.
	r.mu.Lock()
	watching := r.watchingDeploy(host, stack)
	r.mu.Unlock()
	var raw, deployed string
	err := r.o.DB.Read().QueryRowContext(ctx, `SELECT access, deployed FROM stack_deploys WHERE agent = ? AND stack = ?`, host, stack).Scan(&raw, &deployed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	// While a deploy of the stack watches, it is not recorded yet and may have taken access from
	// the services: nothing counts, so that the next deploy asks for all of its access.
	unrecorded := watching || r.unrecorded[host+"/"+stack] != "" || r.watchingDeploy(host, stack)
	var enrolled time.Time
	if a := r.host(host); a != nil && a != r.local {
		enrolled = a.enrolled
	}
	r.mu.Unlock()
	if unrecorded || parseTime(deployed).Before(enrolled) {
		return nil, nil
	}
	var access []protocol.Access
	if err := json.Unmarshal([]byte(raw), &access); err != nil {
		return nil, fmt.Errorf("stack_deploys: %w", err)
	}
	return access, nil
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
	return r.checkStack(ctx, host, stack, commit, actor, renderDeploy, nil)
}

// checkStack is CheckStack of a commit rosdock took over (renderDeploy) or of a draft of the
// editor (renderDraft).
// keep, if not nil, sees the payload before it goes to the host.
func (r *Registry) checkStack(ctx context.Context, host, stack, commit, actor string, mode renderMode, keep func(*protocol.Payload)) (*protocol.CheckData, string, error) {
	if names.Agent(host) != nil || names.Stack(stack) != nil || !protocol.ValidCommit(commit) || actor == "" {
		return nil, protocol.CodeBodyInvalid, ErrInvalid
	}
	if !r.canDeploy() {
		return nil, CodeOf(ErrNoRepository), ErrNoRepository
	}
	if err := r.hostCanDeploy(host); err != nil {
		return nil, CodeOf(err), err
	}
	j, err := r.newDirectJob(ctx, jobSpec{agent: host, kind: protocol.KindStackCheck, actor: actor, stack: stack, params: protocol.CheckParams{},
		exclusive: true, prepare: func(j *job) error {
			pl, err := r.checkPayloadOf(ctx, j.desc.ID, host, stack, commit, mode)
			if err != nil {
				return err
			}
			if keep != nil {
				keep(pl)
			}
			j.check = pl
			return nil
		}})
	if err != nil {
		return nil, CodeOf(err), err
	}
	res, err := r.wait(ctx, j)
	if err != nil {
		var je *JobError
		if errors.As(err, &je) {
			return nil, je.Code, err
		}
		return nil, CodeOf(err), err
	}
	var d protocol.CheckData
	if err := res.DecodeData(&d); err != nil {
		return nil, CodeResultInvalid, err
	}
	return &d, "", nil
}

// CodeOf returns the code of an error of deploying, for the browser API.
func CodeOf(err error) string {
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
	if c := CodeOf(err); c != "" {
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
	case !ok || j.agent != agent || (j.desc.Kind != protocol.KindStackDeploy && j.desc.Kind != protocol.KindStackCheck &&
		j.desc.Kind != protocol.KindStackRemove) ||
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
