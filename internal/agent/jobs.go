package agent

import (
	"context"
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/collect"
	"github.com/rosdock/rosdock/internal/ids"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/redact"
)

// JobsFile holds the IDs of received jobs (architecture 5.8, 6.6). A job in it is
// acknowledged again but never run again; one that was running when the agent stopped is
// reported as interrupted and not repeated (prompt 1.2).
const JobsFile = "jobs.json"

// Limits of jobs on the agent.
const (
	maxRunningJobs = 4
	maxJobRecords  = 10_000
	revealTimeout  = 30 * time.Second
)

// States of a job record.
const (
	recReceived = "received"
	recRunning  = "running"
	recDone     = "done"
)

type jobRecord struct {
	ID      string    `json:"id"`
	Kind    string    `json:"kind"`
	Expires time.Time `json:"expires"`
	State   string    `json:"state"`
}

// jobStore is jobs.json in memory. It never holds a result: the plaintext of a reveal must
// not reach the disk.
type jobStore struct {
	mu   sync.Mutex
	dd   *dataDir
	recs map[string]*jobRecord
}

func (dd *dataDir) jobs() (*jobStore, error) {
	s := &jobStore{dd: dd, recs: map[string]*jobRecord{}}
	b, err := dd.d.ReadFile(JobsFile, 4<<20)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := dd.private(JobsFile); err != nil {
		return nil, err
	}
	var recs []jobRecord
	if err := jsonv1.Unmarshal(b, &recs); err != nil {
		return nil, fmt.Errorf("%s is damaged: %w", JobsFile, err)
	}
	for i := range recs {
		if ids.Valid(recs[i].ID) {
			s.recs[recs[i].ID] = &recs[i]
		}
	}
	return s, nil
}

func (s *jobStore) known(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.recs[id]
	return ok
}

func (s *jobStore) set(id, kind string, expires time.Time, state string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.recs[id]; ok {
		r.State = state
		return
	}
	s.recs[id] = &jobRecord{ID: id, Kind: kind, Expires: expires, State: state}
}

func (s *jobStore) forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.recs, id)
}

// open returns the jobs that were received or running.
func (s *jobStore) open() []jobRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []jobRecord
	for _, r := range s.recs {
		if r.State != recDone {
			out = append(out, *r)
		}
	}
	return out
}

// save writes the file without the jobs whose expiry has passed: the server offers a job
// only until then, and the agent rejects it afterwards anyway.
func (s *jobStore) save(now time.Time) error {
	s.mu.Lock()
	recs := make([]jobRecord, 0, len(s.recs))
	for id, r := range s.recs {
		if r.State == recDone && now.After(r.Expires) {
			delete(s.recs, id)
			continue
		}
		recs = append(recs, *r)
	}
	s.mu.Unlock()
	slices.SortFunc(recs, func(a, b jobRecord) int { return strings.Compare(a.ID, b.ID) })
	if len(recs) > maxJobRecords {
		recs = recs[len(recs)-maxJobRecords:] // the oldest go first; IDs are ordered by time
	}
	b, err := jsonv1.MarshalIndent(recs, "", "  ")
	if err != nil {
		return err
	}
	return s.dd.d.WriteFile(JobsFile, append(b, '\n'), 0o600)
}

// receiveJobs records new jobs in jobs.json, acknowledges every job of the answer (also
// known ones, architecture 5.8) and starts the new ones. A job that cannot be recorded is
// neither acknowledged nor run: the server offers it again.
func (r *runner) receiveJobs(ctx context.Context, jobs []protocol.Job) {
	if len(jobs) == 0 {
		return
	}
	var fresh []protocol.Job
	for _, j := range jobs {
		if r.jobs.known(j.ID) {
			r.acks = append(r.acks, j.ID)
			continue
		}
		r.jobs.set(j.ID, j.Kind, j.ExpiresAt(), recReceived)
		fresh = append(fresh, j)
	}
	if len(fresh) == 0 {
		return
	}
	if err := r.jobs.save(r.now()); err != nil {
		r.log.Error("cannot write the jobs file; jobs wait until it works. Check the data volume", logx.KeyArea, "jobs", "err", err)
		for _, j := range fresh {
			r.jobs.forget(j.ID)
		}
		return
	}
	for _, j := range fresh {
		r.acks = append(r.acks, j.ID)
		r.log.Debug("job received", logx.KeyArea, "jobs", "job", j.ID, "kind", j.Kind)
		r.running.Go(func() { r.execute(ctx, j) })
	}
}

// execute runs one job and delivers its result.
func (r *runner) execute(ctx context.Context, j protocol.Job) {
	select {
	case r.jobSlots <- struct{}{}:
	case <-ctx.Done():
		return
	}
	defer func() { <-r.jobSlots }()
	res := protocol.JobResult{Job: j.ID}
	switch {
	case !r.now().Before(j.ExpiresAt()):
		res.Status, res.Code = protocol.JobRejected, protocol.ResultExpired
	case j.Kind == protocol.KindReveal && j.Class == protocol.ClassDirect:
		r.jobs.set(j.ID, j.Kind, j.ExpiresAt(), recRunning)
		if err := r.jobs.save(r.now()); err != nil {
			r.log.Error("cannot write the jobs file; check the data volume", logx.KeyArea, "jobs", "err", err)
		}
		res = r.reveal(ctx, j)
	default:
		res.Status, res.Code = protocol.JobRejected, protocol.ResultKindUnknown
	}
	if res.Status != protocol.JobSucceeded && ctx.Err() == nil {
		r.log.Warn("a job did not succeed", logx.KeyArea, "jobs", "job", j.ID, "kind", j.Kind, "status", res.Status, "code", res.Code)
	}
	if !r.sendResult(ctx, res, j.ExpiresAt()) && ctx.Err() != nil {
		return // the agent stops: the record stays open, the next start reports the job as interrupted
	}
	r.jobs.set(j.ID, j.Kind, j.ExpiresAt(), recDone)
	if err := r.jobs.save(r.now()); err != nil {
		r.log.Error("cannot write the jobs file; check the data volume", logx.KeyArea, "jobs", "err", err)
	}
}

// reveal reads hidden values of one container again (architecture 5.12). The plaintext
// stays in memory and goes only into the encrypted result; it is never logged.
func (r *runner) reveal(ctx context.Context, j protocol.Job) protocol.JobResult {
	res := protocol.JobResult{Job: j.ID}
	var p protocol.RevealParams
	if j.DecodeParams(&p) != nil || p.Check() != nil {
		res.Status, res.Code = protocol.JobRejected, protocol.ResultParamsInvalid
		return res
	}
	_, rules := r.current()
	if rules == nil {
		rules = redact.Default()
	}
	rctx, cancel := context.WithTimeout(ctx, revealTimeout)
	data, code := collect.Reveal(rctx, r.docker, rules, p)
	cancel()
	if code != "" {
		res.Status, res.Code = protocol.JobFailed, code
		return res
	}
	b, err := json.Marshal(data, json.Deterministic(true))
	if err != nil {
		res.Status, res.Code = protocol.JobFailed, protocol.ResultTooLarge
		return res
	}
	res.Status, res.Data = protocol.JobSucceeded, b
	r.log.Info("values revealed", logx.KeyArea, "jobs", "job", j.ID, "container", p.Container[:12], "count", len(data.Values))
	return res
}

// sendResult delivers a result until the server takes it, refuses it for good, or the job
// expires. It reports whether the server answered: took the result or refused it.
func (r *runner) sendResult(ctx context.Context, res protocol.JobResult, expires time.Time) bool {
	for attempt := 0; ; attempt++ {
		var ok protocol.JobResultOK
		err := r.conn.exchange(ctx, "/agent/v1/jobs/result", protocol.TypeJobResult, res, false, requestTimeout, &ok)
		if err == nil {
			return true
		}
		var re *RemoteError
		var rl *RateLimited
		wait := min(time.Second<<min(attempt, 4), 10*time.Second)
		switch {
		case ctx.Err() != nil:
			return false
		case errors.As(err, &re) && (re.Code == protocol.CodeJobUnknown || re.Code == protocol.CodeJobFinished || re.Code == protocol.CodeBodyInvalid):
			r.log.Warn("the server did not take the result of a job", logx.KeyArea, "jobs", "job", res.Job, "code", re.Code)
			return true
		case errors.Is(err, ErrUnauthorized):
			r.explain(err, "")
			return false
		case !r.now().Before(expires):
			r.log.Warn("the result of a job could not be delivered before it expired", logx.KeyArea, "jobs", "job", res.Job, "err", err)
			return false
		case errors.As(err, &rl):
			wait = rl.RetryAfter
		}
		if !r.sleep(ctx, wait) {
			return false
		}
	}
}

// reportInterrupted reports the jobs that were open when the agent stopped. They are not
// run again (prompt 1.2).
func (r *runner) reportInterrupted(ctx context.Context) {
	for _, rec := range r.jobs.open() {
		r.log.Warn("a job was interrupted by a restart of the agent; it is not repeated", logx.KeyArea, "jobs", "job", rec.ID, "kind", rec.Kind)
		r.running.Go(func() {
			if r.now().Before(rec.Expires) &&
				!r.sendResult(ctx, protocol.JobResult{Job: rec.ID, Status: protocol.JobInterrupted, Code: protocol.ResultInterrupted}, rec.Expires) &&
				ctx.Err() != nil {
				return // reported again at the next start
			}
			r.jobs.set(rec.ID, rec.Kind, rec.Expires, recDone)
			if err := r.jobs.save(r.now()); err != nil {
				r.log.Error("cannot write the jobs file; check the data volume", logx.KeyArea, "jobs", "err", err)
			}
		})
	}
}
