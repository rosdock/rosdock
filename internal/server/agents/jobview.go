package agents

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"strings"
	"time"

	"github.com/rosdock/rosdock/internal/ids"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/audit"
)

// What the browser sees of a job (architecture 7.2, 7.5): the job with what a person confirmed
// and what the host reported at its end, its log in pages, and an event when it changes.

// ErrJobNotFound: no job has the ID.
var ErrJobNotFound = errors.New("agents: no such job")

// JobEvent is the event of a deploy that changed (topic jobs, 7.5): its status, or a new part
// of its log. It names the job, never its content; the page fetches what it shows.
type JobEvent struct {
	ID     string `json:"id"`
	Agent  string `json:"agent"`
	Stack  string `json:"stack,omitempty"`
	Status string `json:"status"`
	// Seq is the last part of its log the server has, 0 without.
	Seq uint64 `json:"seq"`
	// Watching: the deploy only watches its services now (D-187).
	Watching bool `json:"watching,omitzero"`
}

// logNotifyEvery bounds the events of the log of one deploy: a log arrives in many parts, and a
// stream of the browser that falls behind is closed (package events).
const logNotifyEvery = time.Second

// jobChanged tells the pages that the deploy j changed. Other jobs have no event: they are
// answered at once.
func (r *Registry) jobChanged(j *job) {
	if r.o.OnJob == nil || (j.desc.Kind != protocol.KindStackDeploy && j.desc.Kind != protocol.KindStackRemove) {
		return
	}
	r.mu.Lock()
	status, watching := j.status, j.watching && !j.final()
	r.mu.Unlock()
	var seq uint64
	if j.log != nil {
		j.log.mu.Lock()
		seq = j.log.seq
		j.log.mu.Unlock()
	}
	r.o.OnJob(JobEvent{ID: j.desc.ID, Agent: j.agent, Stack: j.desc.Stack, Status: status, Seq: seq, Watching: watching})
}

// jobsChanged calls jobChanged for each job.
func (r *Registry) jobsChanged(list []*job) {
	for _, j := range list {
		r.jobChanged(j)
	}
}

// logChanged tells the pages of a new part of the log of j, at most once a second; a part that
// comes within the second is told at its end.
func (r *Registry) logChanged(j *job) {
	lf := j.log
	if r.o.OnJob == nil || lf == nil {
		return
	}
	lf.mu.Lock()
	if lf.timer != nil || lf.closed {
		lf.mu.Unlock()
		return // told when the timer runs, or by the end of the job
	}
	wait := logNotifyEvery - time.Since(lf.notified)
	if wait <= 0 {
		lf.notified = time.Now()
		lf.mu.Unlock()
		r.jobChanged(j)
		return
	}
	lf.timer = time.AfterFunc(wait, func() {
		lf.mu.Lock()
		lf.timer, lf.notified = nil, time.Now()
		lf.mu.Unlock()
		r.jobChanged(j)
	})
	lf.mu.Unlock()
}

// auditDeployEnded records the end of a deploy: how it ended and with what code.
func (r *Registry) auditDeployEnded(ctx context.Context, j *job, status, code string) {
	e := audit.Entry{Level: audit.Info, Code: audit.StackDeployEnded, Agent: j.agent, Stack: j.desc.Stack, Actor: j.actor,
		Result: audit.OK, Job: j.desc.ID, Params: map[string]string{"stack": j.desc.Stack, "status": status, "code": code}}
	if j.deploy != nil {
		e.Commit = j.deploy.commit
	}
	switch status {
	case protocol.JobSucceeded:
	case protocol.JobRejected:
		e.Level, e.Result = audit.Warn, audit.Rejected
	default:
		e.Level, e.Result = audit.Warn, audit.Failed
	}
	_ = r.o.Audit.Record(ctx, e)
}

// JobView is a job as the browser sees it (GET /api/jobs/{id}).
type JobView struct {
	ID     string `json:"id"`
	Class  string `json:"class"`
	Kind   string `json:"kind"`
	Agent  string `json:"agent"`
	Stack  string `json:"stack,omitempty"`
	Commit string `json:"commit,omitempty"`
	Actor  string `json:"actor"`
	Status string `json:"status"`
	Code   string `json:"code,omitempty"`
	// Params name what the code is about, as the host said: a path, a step, an exit code.
	Params  map[string]string `json:"params,omitzero"`
	Created time.Time         `json:"created"`
	Expires time.Time         `json:"expires"`
	// Finished is when it ended, zero while it is open.
	Finished time.Time `json:"finished,omitzero"`
	// Confirmed is what a person confirmed for a deploy (D-176).
	Confirmed *DeployConfirmation `json:"confirmed,omitzero"`
	// Data is what the host reported at the end of a deploy.
	Data *protocol.DeployData `json:"data,omitzero"`
	// Remove is what a person chose for a remove, Removed what its host reported (D-189).
	Remove  *RemoveConfirmation  `json:"remove,omitzero"`
	Removed *protocol.RemoveData `json:"removed,omitzero"`
	// Log: the job has a log; LogSeq is its last part while the job is open.
	Log    bool   `json:"log,omitzero"`
	LogSeq uint64 `json:"log_seq,omitzero"`
	// Watching: the deploy is done with up and only watches its services now (D-187); its
	// result, with what watching saw, comes at its end in Data.
	Watching bool `json:"watching,omitzero"`
}

// Job returns the job id from the database, with the status in memory if it is open there.
func (r *Registry) Job(ctx context.Context, id string) (JobView, error) {
	if !ids.Valid(id) {
		return JobView{}, ErrJobNotFound
	}
	var v JobView
	var stack, commit, code, params, finished, confirmed, data, logFile sql.NullString
	var created, expires string
	err := r.o.DB.Read().QueryRowContext(ctx, `SELECT id, class, kind, agent, stack, commit_id, actor, status, result_code, result, created,
		expires, finished, confirmed, data, log_file FROM jobs WHERE id = ?`, id).Scan(&v.ID, &v.Class, &v.Kind, &v.Agent, &stack, &commit,
		&v.Actor, &v.Status, &code, &params, &created, &expires, &finished, &confirmed, &data, &logFile)
	if errors.Is(err, sql.ErrNoRows) {
		return JobView{}, ErrJobNotFound
	}
	if err != nil {
		return JobView{}, err
	}
	v.Stack, v.Commit, v.Code = stack.String, commit.String, code.String
	v.Created, v.Expires = parseTime(created), parseTime(expires)
	if finished.Valid {
		v.Finished = parseTime(finished.String)
	}
	if params.Valid {
		var m map[string]string
		if json.Unmarshal([]byte(params.String), &m) == nil && len(m) > 0 {
			v.Params = m
		}
	}
	switch v.Kind {
	case protocol.KindStackRemove:
		if confirmed.Valid {
			var c RemoveConfirmation
			if json.Unmarshal([]byte(confirmed.String), &c) == nil {
				v.Remove = &c
			}
		}
		if data.Valid {
			var d protocol.RemoveData
			if json.Unmarshal([]byte(data.String), &d) == nil {
				v.Removed = &d
			}
		}
	default:
		if confirmed.Valid {
			var c DeployConfirmation
			if json.Unmarshal([]byte(confirmed.String), &c) == nil {
				v.Confirmed = &c
			}
		}
		if data.Valid {
			var d protocol.DeployData
			if json.Unmarshal([]byte(data.String), &d) == nil {
				v.Data = &d
			}
		}
	}
	v.Log = logFile.String != ""
	r.mu.Lock()
	j, ok := r.jobs[id]
	if ok {
		v.Status = j.status
		if j.final() {
			v.Code = j.code
		} else {
			v.Watching = j.watching
		}
	}
	r.mu.Unlock()
	if ok && j.log != nil && j.log.name != "" {
		j.log.mu.Lock()
		v.LogSeq, v.Log = j.log.seq, true
		j.log.mu.Unlock()
	}
	return v, nil
}

// LastWatch returns the newest deploy of stack on host that watches now or succeeded (D-187):
// the page of a container shows what watching saw after it. ErrJobNotFound if there is none.
func (r *Registry) LastWatch(ctx context.Context, host, stack string) (JobView, error) {
	var id string
	var created time.Time
	r.mu.Lock()
	for _, j := range r.jobs {
		if !j.watching || j.final() || j.agent != host || j.desc.Stack != stack {
			continue
		}
		if t, _ := protocol.ParseTime(j.desc.Created); id == "" || t.After(created) {
			id, created = j.desc.ID, t
		}
	}
	r.mu.Unlock()
	var done, at string
	err := r.o.DB.Read().QueryRowContext(ctx, `SELECT id, created FROM jobs WHERE agent = ? AND kind = ? AND stack = ? AND status = ?
		ORDER BY created DESC LIMIT 1`, host, protocol.KindStackDeploy, stack, protocol.JobSucceeded).Scan(&done, &at)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return JobView{}, err
	}
	if done != "" && (id == "" || parseTime(at).After(created)) {
		id = done
	}
	if id == "" {
		return JobView{}, ErrJobNotFound
	}
	return r.Job(ctx, id)
}

// LogPage is a part of the log of a job (GET /api/jobs/{id}/log).
type LogPage struct {
	Entries []LogEntry `json:"entries"`
	// Next is the number to ask after for the next page: the last part in Entries, or the one
	// asked after if there was none.
	Next uint64 `json:"next"`
	// More: the server has more parts already; ask again at once.
	More bool `json:"more,omitzero"`
	// Done: the job ended and its log has nothing after Next.
	Done bool `json:"done,omitzero"`
}

// maxLogPage bounds the text of one page; a line of the log is far shorter (5.12).
const maxLogPage = 1 << 20

// maxLogReads bounds the logs read at once: each takes up to the size of a log in memory.
const maxLogReads = 4

// JobLog returns the parts of the log of job id after the part after, at most about 1 MiB.
func (r *Registry) JobLog(ctx context.Context, id string, after uint64) (LogPage, error) {
	v, err := r.Job(ctx, id)
	if err != nil {
		return LogPage{}, err
	}
	page := LogPage{Entries: []LogEntry{}, Next: after}
	if r.o.Data == nil || !v.Log {
		page.Done = !v.Finished.IsZero()
		return page, nil
	}
	select {
	case r.logReads <- struct{}{}:
		defer func() { <-r.logReads }()
	case <-ctx.Done():
		return LogPage{}, ctx.Err()
	}
	r.mu.Lock()
	j, open := r.jobs[id]
	r.mu.Unlock()
	if open && j.log != nil && j.log.name != "" {
		// Read under the lock of the log, so that it is not compressed and removed meanwhile.
		j.log.mu.Lock()
		name := j.log.name
		if j.log.packed {
			name += ".gz" // else it stays where it was: not compressed, or not yet
		}
		b, err := r.readLog(name)
		final := j.log.closed
		j.log.mu.Unlock()
		if err != nil && !errors.Is(err, fs.ErrNotExist) { // none yet: the first part makes it
			return LogPage{}, err
		}
		page.fill(b, after)
		page.Done = final && !page.More
		return page, nil
	}
	var name sql.NullString
	if err := r.o.DB.Read().QueryRowContext(ctx, `SELECT log_file FROM jobs WHERE id = ?`, id).Scan(&name); err != nil {
		return LogPage{}, err
	}
	if name.String == "" || !validLogName(id, name.String) {
		page.Done = !v.Finished.IsZero()
		return page, nil
	}
	b, err := r.readLog(name.String)
	if errors.Is(err, fs.ErrNotExist) {
		page.Done = !v.Finished.IsZero() // removed with the retention
		return page, nil
	}
	if err != nil {
		return LogPage{}, err
	}
	page.fill(b, after)
	page.Done = !v.Finished.IsZero() && !page.More
	return page, nil
}

// validLogName reports whether name is a log the server gives job id (joblog.go).
func validLogName(id, name string) bool {
	return name == JobsDir+"/"+id+".log" || name == JobsDir+"/"+id+".log.gz"
}

// readLog reads a log file, unpacking a compressed one; both are bounded.
func (r *Registry) readLog(name string) ([]byte, error) {
	b, err := r.o.Data.ReadFile(name, maxStoredLog+(1<<20))
	if err != nil || !strings.HasSuffix(name, ".gz") {
		return b, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	out, err := io.ReadAll(io.LimitReader(zr, maxStoredLog+(1<<20)))
	if err != nil {
		return nil, err
	}
	return out, nil
}

// fill takes the parts after after from the lines of a log, up to maxLogPage of text. A last
// line without its line feed is still being written: it does not parse and waits for the next
// page.
func (p *LogPage) fill(b []byte, after uint64) {
	size := 0
	for len(b) > 0 {
		line, rest, ok := bytes.Cut(b, []byte{'\n'})
		b = rest
		if !ok {
			return
		}
		if seq, ok := lineSeq(line); ok && seq <= after {
			continue // sent before: passed over without decoding the line
		}
		var e LogEntry
		if json.Unmarshal(line, &e) != nil || e.Seq <= after {
			continue
		}
		if size > 0 && size+len(e.Text) > maxLogPage {
			p.More = true
			return
		}
		p.Entries = append(p.Entries, e)
		p.Next, size = e.Seq, size+len(e.Text)
	}
}

// lineSeq reads the number of a line of a log, which begins with it as the server writes it.
func lineSeq(line []byte) (uint64, bool) {
	rest, ok := bytes.CutPrefix(line, []byte(`{"seq":`))
	if !ok {
		return 0, false
	}
	var n uint64
	i := 0
	for ; i < len(rest) && i < 20 && rest[i] >= '0' && rest[i] <= '9'; i++ {
		n = n*10 + uint64(rest[i]-'0')
	}
	return n, i > 0 && i < 20 && i < len(rest) && rest[i] == ','
}
