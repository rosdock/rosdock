package agents

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/rosdock/rosdock/internal/ids"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/store"
)

// Job statuses on the server (architecture 5.8). The agent reports the final ones.
const (
	jobQueued  = "queued" // a queued job waits for its place in the queue (D-175)
	jobReady   = "ready"
	jobOffered = "offered"
	jobAcked   = "acked"
	jobExpired = "expired"
	// jobCancelled ends a job the server can no longer finish, such as a direct job that
	// was open when the server stopped: nobody waits for its result any more.
	jobCancelled = "cancelled"
)

// Errors of jobs, for the browser API.
var (
	ErrUnreachable = errors.New("agents: the agent has no open connection") // agent.unreachable at once (D-82)
	ErrJobExpired  = errors.New("agents: the job expired without a result")
)

// JobError is a job the agent finished without success; Code is a result code of package
// protocol.
type JobError struct {
	Status string
	Code   string
}

func (e *JobError) Error() string {
	return "agents: the job ended with " + e.Status + ": " + e.Code
}

// recentContact counts as an open connection: the agent is between two polls.
const recentContact = 10 * time.Second

// job is a job in memory, from its creation until its result was handed over or it
// expired. Fields are guarded by Registry.mu; done is closed once, when it ends.
type job struct {
	desc   protocol.Job
	agent  string
	actor  string
	status string
	code   string // the result code of a final status
	done   chan struct{}
	// result is the final result. Its data lives only here, never in the database, but for a
	// deploy: its DeployData, which is never secret, goes into jobs.data too.
	result *protocol.JobResult

	deploy *deployJob // stack.deploy: what its payload is made of
	remove *removeJob // stack.remove: what the person chose (D-189)
	// settled: deployEnded or removeEnded is done with the job; a deploy that succeeded is
	// recorded as the last of its stack. Until then it holds its stack.
	settled bool
	// watching: the host said that the deploy only watches its services now (D-187). It holds
	// no place of the queue and no longer its stack; a new deploy of the stack ends the watching
	// on the host.
	watching bool
	check    *protocol.Payload // stack.check: its files, in memory only (D-20)
	log      *jobLogFile       // stack.deploy, stack.remove: its log
}

// queued reports whether j is a job of the queue (D-175): a deploy or a remove.
func (j *job) queued() bool {
	return j.deploy != nil || j.remove != nil
}

// taken reports whether j takes no result any more: it ended, or it is a remove whose host is
// done and whose commit runs (finishRemove). Callers hold r.mu.
func (j *job) taken() bool {
	return j.final() || (j.remove != nil && j.remove.committing)
}

func (j *job) final() bool {
	switch j.status {
	case jobQueued, jobReady, jobOffered, jobAcked:
		return false
	}
	return true
}

// loadJobs ends the jobs that were open when the server stopped: the browser request that waited
// for a direct job is gone, and a deploy, queued or not, is asked for again by a person (5.8).
func (r *Registry) loadJobs(ctx context.Context) error {
	return r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		// A deploy that was open may have changed the services (it may have watched for minutes
		// after up) and is never recorded: the next deploy of its stack asks for all of its
		// access (D-176, D-187). Kept in the table, so that a later restart keeps it too.
		// So is a remove that was open: the host may have taken the services down (D-189).
		if _, err := tx.Exec(`UPDATE stack_deploys SET access = '[]' WHERE EXISTS (SELECT 1 FROM jobs
			WHERE jobs.finished IS NULL AND jobs.kind IN (?, ?) AND jobs.agent = stack_deploys.agent AND jobs.stack = stack_deploys.stack)`,
			protocol.KindStackDeploy, protocol.KindStackRemove); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE jobs SET status = ?, result_code = ?, finished = ? WHERE finished IS NULL`,
			jobCancelled, CodeServerRestarted, store.Time(r.o.Now()))
		return err
	})
}

// CodeServerRestarted is the result code of a job that the server ended at its start.
const CodeServerRestarted = "server.restarted"

// CodeAgentRevoked ends the open jobs of an agent whose key became invalid.
const CodeAgentRevoked = "agent.revoked"

// cancelJobs ends the open jobs of an agent whose key was revoked or replaced (M-PROTO-10):
// nobody can deliver their results any more, and whoever waits learns it at once.
func (r *Registry) cancelJobs(ctx context.Context, name string) {
	r.mu.Lock()
	var open []*job
	for _, j := range r.jobs { // also the deploys still waiting in the queue
		if j.agent == name && !j.taken() { // a remove that commits ends with its commit
			open = append(open, j)
		}
	}
	r.mu.Unlock()
	for _, j := range open {
		r.endJob(ctx, j, jobCancelled, CodeAgentRevoked, nil)
	}
}

// newJob creates a direct job for agent, stores it and offers it with the next poll; a
// job of the server's own host starts at once, in-process.
func (r *Registry) newJob(ctx context.Context, agent, kind, actor string, params any) (*job, error) {
	return r.newDirectJob(ctx, jobSpec{agent: agent, kind: kind, actor: actor, params: params})
}

// jobSpec describes a direct job. prepare, if set, runs before the job is stored, with its ID.
type jobSpec struct {
	agent, kind, actor, stack string
	params                    any
	prepare                   func(j *job) error
	// exclusive: the job is refused with ErrStackBusy while a deploy or check of its stack is
	// open, checked under the same lock that enters it.
	exclusive bool
}

func (r *Registry) newDirectJob(ctx context.Context, sp jobSpec) (*job, error) {
	raw, err := protocol.EncodeParams(sp.params)
	if err != nil {
		return nil, err
	}
	now := r.o.Now()
	agent, kind := sp.agent, sp.kind
	j := &job{agent: agent, actor: sp.actor, status: jobReady, done: make(chan struct{}),
		desc: protocol.Job{ID: ids.At(now), Class: protocol.ClassDirect, Kind: kind, Stack: sp.stack, Params: raw,
			Created: protocol.FormatTime(now), Expires: protocol.FormatTime(now.Add(protocol.DirectJobExpiry))}}
	if sp.prepare != nil {
		if err := sp.prepare(j); err != nil {
			return nil, err
		}
	}
	if sp.exclusive {
		// Entered in memory before the database, so that a second request for the stack sees it;
		// not yet offered, as it is in no list of an agent.
		r.mu.Lock()
		if r.openJobOf(agent, sp.stack) != nil {
			r.mu.Unlock()
			return nil, ErrStackBusy
		}
		r.jobs[j.desc.ID] = j
		r.mu.Unlock()
	}
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO jobs (id, class, kind, agent, stack, params, actor, status, created, expires)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, j.desc.ID, j.desc.Class, kind, agent, nullString(sp.stack), string(raw), sp.actor, jobReady,
			store.Time(now), store.Time(j.desc.ExpiresAt()))
		return err
	}); err != nil {
		if sp.exclusive {
			r.mu.Lock()
			delete(r.jobs, j.desc.ID)
			r.mu.Unlock()
		}
		return nil, err
	}
	r.mu.Lock()
	a := r.host(agent)
	if a != nil && a == r.local {
		started := r.startLocal(j)
		r.mu.Unlock()
		if !started {
			r.endJob(ctx, j, jobCancelled, "", nil)
			return nil, ErrUnreachable
		}
		return j, nil
	}
	if a == nil || a.key == nil {
		r.mu.Unlock()
		r.endJob(ctx, j, jobCancelled, "", nil)
		return nil, ErrNotFound
	}
	r.jobs[j.desc.ID] = j
	a.jobs = append(a.jobs, j)
	w := a.waiter
	r.mu.Unlock()
	if w != nil {
		w.send(sigJobs)
	}
	return j, nil
}

// connected reports whether a has an open poll or was heard of a moment ago. Callers hold
// r.mu.
func (r *Registry) connected(a *agent, now time.Time) bool {
	return a.key != nil && (a.polls > 0 || now.Sub(a.lastContact) < recentContact)
}

// offer returns the jobs to put into a poll.ok of a and marks them offered. Jobs that were
// offered before but not acknowledged are offered again (architecture 5.8).
func (r *Registry) offer(ctx context.Context, a *agent) []protocol.Job {
	now := r.o.Now()
	var out []protocol.Job
	var newly []string
	var changed []*job
	r.mu.Lock()
	for _, j := range a.jobs {
		if len(out) >= protocol.MaxJobsPerPoll {
			break
		}
		if (j.status != jobReady && j.status != jobOffered) || !now.Before(j.desc.ExpiresAt()) {
			continue
		}
		if j.status == jobReady {
			j.status = jobOffered
			newly = append(newly, j.desc.ID)
			changed = append(changed, j)
		}
		out = append(out, j.desc)
	}
	r.mu.Unlock()
	r.storeJobStatus(ctx, newly, jobOffered, "offered", now)
	r.jobsChanged(changed)
	return out
}

// ack records the acknowledgements of a poll. Unknown IDs and jobs of other agents are
// ignored: an acknowledgement changes nothing but the status.
func (r *Registry) ack(ctx context.Context, a *agent, acks []string) {
	if len(acks) == 0 {
		return
	}
	now := r.o.Now()
	var acked []string
	var changed []*job
	r.mu.Lock()
	for _, id := range acks {
		j, ok := r.jobs[id]
		if !ok || j.agent != a.name || j.status != jobOffered {
			continue
		}
		j.status = jobAcked
		acked = append(acked, id)
		changed = append(changed, j)
	}
	r.mu.Unlock()
	r.storeJobStatus(ctx, acked, jobAcked, "acked", now)
	r.jobsChanged(changed)
}

// storeJobStatus writes a status change of several jobs; col is the time column to set.
func (r *Registry) storeJobStatus(ctx context.Context, jobIDs []string, status, col string, now time.Time) {
	if len(jobIDs) == 0 {
		return
	}
	q := `UPDATE jobs SET status = ?, offered = ? WHERE id = ? AND finished IS NULL`
	if col == "acked" {
		q = `UPDATE jobs SET status = ?, acked = ? WHERE id = ? AND finished IS NULL`
	}
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		for _, id := range jobIDs {
			if _, err := tx.Exec(q, status, store.Time(now), id); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		r.log.Error("cannot store the status of a job; check the data directory", "err", err)
	}
}

// endJob gives j its final status and wakes whoever waits for it. res may be nil.
func (r *Registry) endJob(ctx context.Context, j *job, status, code string, res *protocol.JobResult) {
	now := r.o.Now()
	r.mu.Lock()
	if j.final() {
		r.mu.Unlock()
		return
	}
	j.status, j.code, j.result = status, code, res
	j.check = nil // the decrypted files of a check go with its end
	if a, ok := r.byName[j.agent]; ok {
		for i, x := range a.jobs {
			if x == j {
				a.jobs = append(a.jobs[:i:i], a.jobs[i+1:]...)
				break
			}
		}
	}
	r.mu.Unlock()
	// The waiter learns of the end only once the database has it: whoever reads the job
	// right after sees the same status.
	defer close(j.done)
	switch j.desc.Kind {
	case protocol.KindStackDeploy:
		defer r.deployEnded(context.WithoutCancel(ctx), j, status, code, res)
	case protocol.KindStackRemove:
		defer r.removeEnded(context.WithoutCancel(ctx), j, status, code, res)
	}
	var params, data any
	if res != nil && len(res.Params) > 0 {
		b, _ := json.Marshal(res.Params)
		params = string(b)
	}
	if res != nil && len(res.Data) > 0 && (j.desc.Kind == protocol.KindStackDeploy || j.desc.Kind == protocol.KindStackRemove) {
		data = string(res.Data) // protocol.DeployData or RemoveData, checked in finish; never secret (D-20)
	}
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE jobs SET status = ?, result_code = ?, result = ?, data = ?, finished = ? WHERE id = ?`,
			status, nullString(code), params, data, store.Time(now), j.desc.ID)
		return err
	}); err != nil {
		r.writeFailed(ctx, "cannot store the result of a job; check the data directory", "job", j.desc.ID, "err", err)
	}
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// expireJobs ends jobs whose time has passed and forgets ended jobs nobody fetched.
func (r *Registry) expireJobs(ctx context.Context) {
	now := r.o.Now()
	var expired []*job
	r.mu.Lock()
	for id, j := range r.jobs {
		switch {
		case !j.taken() && j.status != jobQueued && !now.Before(j.desc.ExpiresAt()): // a queued one expires once it is ready
			expired = append(expired, j)
		case j.final() && (!j.queued() || j.settled) && now.Sub(j.desc.ExpiresAt()) > time.Minute: // a deploy once recorded
			delete(r.jobs, id) // drops a result nobody fetched, with its data
		}
	}
	waiting := len(r.queue) > 0
	r.mu.Unlock()
	for _, j := range expired {
		r.endJob(ctx, j, jobExpired, protocol.ResultExpired, nil)
	}
	if waiting {
		r.dispatch(ctx) // a host that went away gives its places back (dispatch)
	}
}

// ServeJobResult is POST /agent/v1/jobs/result (architecture 5.12): accepted exactly once,
// only for a job offered to this agent. The data of a reveal goes to the waiting browser
// request and nowhere else.
func (r *Registry) ServeJobResult(w http.ResponseWriter, req *http.Request) {
	in, ok := r.receive(w, req, endpoint{maxBody: protocol.MaxJobResult, maxPlain: protocol.MaxJobResult,
		types: []string{protocol.TypeJobResult}})
	if !ok {
		return
	}
	var res protocol.JobResult
	if err := in.msg.DecodeBody(&res); err != nil || res.Check() != nil {
		r.sealError(w, in, nil, http.StatusBadRequest, protocol.CodeBodyInvalid, nil)
		return
	}
	r.mu.Lock()
	j, found := r.jobs[res.Job]
	var status string
	final := false
	if found {
		status, final = j.status, j.taken() // read under r.mu: endJob writes the status
	}
	r.mu.Unlock()
	switch {
	case !found || j.agent != in.agent.name || status == jobReady || status == jobQueued:
		r.sealError(w, in, nil, http.StatusNotFound, protocol.CodeJobUnknown, nil)
		return
	case final:
		r.sealError(w, in, nil, http.StatusConflict, protocol.CodeJobFinished, nil)
		return
	}
	if !r.finish(req.Context(), j, res) {
		r.sealError(w, in, nil, http.StatusBadRequest, protocol.CodeBodyInvalid, nil)
		return
	}
	r.reply(w, in, http.StatusOK, protocol.TypeJobResultOK, protocol.JobResultOK{})
}

// CodeResultInvalid ends a job whose result did not have the form of its kind.
const CodeResultInvalid = "job.result_invalid"

// finish ends j with the result of its host, of an agent or of the own host. A result
// without the form of its kind ends the job as failed; finish then reports false.
func (r *Registry) finish(ctx context.Context, j *job, res protocol.JobResult) bool {
	r.mu.Lock()
	committing := j.remove != nil && j.remove.committing
	r.mu.Unlock()
	if committing {
		return true // a second result of a remove whose commit runs: the first one counts
	}
	switch j.desc.Kind {
	case protocol.KindReveal, protocol.KindAdoptScan, protocol.KindAdoptRead, protocol.KindDNSLookup:
		res.Params = nil // they have none; whatever an agent puts there is not stored (jobs.result)
	}
	valid := res.Check() == nil
	if res.Status != protocol.JobSucceeded && len(res.Data) > 0 && j.desc.Kind != protocol.KindStackDeploy {
		valid = false // only stack.deploy says in its data why it failed; the other kinds have none
	}
	if valid && j.desc.Kind == protocol.KindStackDeploy && len(res.Data) > 0 {
		var d protocol.DeployData
		valid = res.DecodeData(&d) == nil && d.Check() == nil
	}
	if valid && res.Status == protocol.JobSucceeded {
		switch j.desc.Kind {
		case protocol.KindStackRemove:
			var d protocol.RemoveData
			valid = res.DecodeData(&d) == nil && d.Check() == nil
		case protocol.KindStackCheck:
			var d protocol.CheckData
			valid = res.DecodeData(&d) == nil && d.Check() == nil
		case protocol.KindReveal:
			var d protocol.RevealData
			valid = res.DecodeData(&d) == nil && d.Check() == nil
		case protocol.KindAdoptScan:
			var d protocol.StackScan
			valid = res.DecodeData(&d) == nil && d.Check() == nil
		case protocol.KindAdoptRead:
			var d protocol.StackContents
			valid = res.DecodeData(&d) == nil && d.Check() == nil
		case protocol.KindDNSLookup:
			var d protocol.DNSLookupData
			valid = res.DecodeData(&d) == nil && validLookup(j.desc.Params, d)
		}
	}
	if !valid {
		r.endJob(ctx, j, protocol.JobFailed, CodeResultInvalid, nil)
		return false
	}
	if j.desc.Kind == protocol.KindStackRemove && res.Status == protocol.JobSucceeded {
		r.finishRemove(j, res) // the job ends once its commit is done
		return true
	}
	r.endJob(ctx, j, res.Status, res.Code, &res)
	return true
}

// wait waits for the end of j, at most until it expires, and hands over its result. The
// data is dropped at once; the ended job stays known until expireJobs forgets it, so that
// a repeated result gets job.finished.
func (r *Registry) wait(ctx context.Context, j *job) (*protocol.JobResult, error) {
	t := time.NewTimer(j.desc.ExpiresAt().Sub(r.o.Now()) + reachTick)
	defer t.Stop()
	select {
	case <-j.done:
	case <-t.C:
		r.endJob(context.WithoutCancel(ctx), j, jobExpired, protocol.ResultExpired, nil)
		<-j.done // ended by another caller meanwhile: wait until it is stored
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	r.mu.Lock()
	status, code, res := j.status, j.code, j.result
	j.result = nil
	r.mu.Unlock()
	switch {
	case status == protocol.JobSucceeded && res != nil:
		return res, nil
	case status == jobExpired:
		return nil, ErrJobExpired
	}
	return nil, &JobError{Status: status, Code: code}
}

// Reveal asks the agent for hidden values of one container and waits for them (prompt
// 6.18, D-82). Without an open connection of the agent it fails at once with
// ErrUnreachable. The server's own host runs the job in-process. The audit log gets one
// entry without values (D-31); the values are returned to the caller only and stored
// nowhere.
func (r *Registry) Reveal(ctx context.Context, agent string, p protocol.RevealParams, actor string) (protocol.RevealData, error) {
	if err := p.Check(); err != nil {
		return protocol.RevealData{}, err
	}
	r.mu.Lock()
	a := r.host(agent)
	if a == nil {
		r.mu.Unlock()
		return protocol.RevealData{}, ErrNotFound
	}
	reachable := a == r.local || r.connected(a, r.o.Now())
	container := containerName(a, p.Container)
	r.mu.Unlock()
	value := "all"
	if p.Value != nil {
		value = p.Value.Kind
		if p.Value.Name != "" {
			value += ":" + clip(p.Value.Name)
		} else if p.Value.Kind != protocol.ValueEnv && p.Value.Kind != protocol.ValueLabel {
			value += ":" + strconv.Itoa(p.Value.Index)
		}
	}
	entry := audit.Entry{Level: audit.Info, Code: audit.ContainerRevealed, Agent: agent, Container: container, Actor: actor,
		Result: audit.OK, Params: map[string]string{"value": value}}
	if !reachable {
		entry.Result, entry.Level = audit.Failed, audit.Warn
		entry.Params["code"] = audit.AgentUnreachable
		_ = r.o.Audit.Record(ctx, entry)
		return protocol.RevealData{}, ErrUnreachable
	}
	j, err := r.newJob(ctx, agent, protocol.KindReveal, actor, p)
	if err != nil {
		return protocol.RevealData{}, err
	}
	entry.Job = j.desc.ID
	res, err := r.wait(ctx, j)
	var data protocol.RevealData
	if err == nil {
		err = res.DecodeData(&data) // checked when it arrived
	}
	if err != nil {
		entry.Result, entry.Level = audit.Failed, audit.Warn
		var je *JobError
		switch {
		case errors.As(err, &je):
			entry.Params["code"] = je.Code
		case errors.Is(err, ErrJobExpired):
			entry.Params["code"] = protocol.ResultExpired
		}
	}
	_ = r.o.Audit.Record(context.WithoutCancel(ctx), entry)
	return data, err
}

// containerName returns the name of a container of a's last state, or a short ID. Callers
// hold r.mu.
func containerName(a *agent, id string) string {
	if a.objects != nil {
		for i := range a.objects.Containers {
			if a.objects.Containers[i].ID == id {
				return a.objects.Containers[i].Name
			}
		}
	}
	return id[:12]
}
