package agents

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/ids"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
)

// The log of a deploy (architecture 5.12, 6.5): every part the host sends is one line of JSON in
// jobs/<id>.log in the data directory, 0600, in the order of its number; when the job ends the
// file is compressed to jobs/<id>.log.gz. The host blacks out the values of secrets before it
// sends (M-DOCKER-07); the server keeps what it gets, up to 16 MiB a job.

// JobsDir is the folder of the logs of jobs in the data directory.
const JobsDir = "jobs"

// maxStoredLog bounds the file of one log: the text the host may send, with the room of the
// lines of JSON around it.
const maxStoredLog = protocol.MaxJobLogTotal + protocol.MaxJobLogTotal/4

// LogEntry is one line of a log file.
type LogEntry struct {
	Seq    uint64 `json:"seq"`
	At     string `json:"at"`
	Stream string `json:"stream"`
	Text   string `json:"text"`
}

// jobLogFile is the log of one job while it runs.
type jobLogFile struct {
	name string // jobs/<id>.log; "" when the server keeps no logs

	mu     sync.Mutex
	seq    uint64 // the last part written
	bytes  int
	cut    bool
	closed bool // compressed: a part that comes late is dropped, so that it starts no new file
	packed bool // the file is name + ".gz"; false after a compression that failed
	// notified and timer bound the events of the log (logChanged).
	notified time.Time
	timer    *time.Timer
}

func (r *Registry) newJobLog(id string) *jobLogFile {
	if r.o.Data == nil {
		return &jobLogFile{}
	}
	return &jobLogFile{name: JobsDir + "/" + id + ".log"}
}

// prepareLogs creates the folder of the logs and compresses the logs of jobs that were open
// when the server stopped; the start ends those jobs (loadJobs).
func (r *Registry) prepareLogs(ctx context.Context) error {
	if r.o.Data == nil {
		return nil
	}
	if err := r.o.Data.Mkdir(JobsDir, 0o700); err != nil {
		return err
	}
	// One listing, each name once: a log that cannot be compressed, as on a full disk, stops it
	// and stays as it is, and the server starts all the same.
	entries, more, err := r.o.Data.ReadDir(JobsDir, maxJobFiles)
	if err != nil {
		return err
	}
	if more {
		r.log.Warn("the folder of the job logs holds more files than the server looks at; it compresses only those it sees",
			logx.KeyArea, "jobs", "max", maxJobFiles)
	}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name, ".log")
		if !ok || !ids.Valid(id) {
			continue
		}
		if !r.compressLog(ctx, id, &jobLogFile{name: JobsDir + "/" + e.Name}) {
			return nil
		}
	}
	return nil
}

// maxJobFiles bounds the listing of jobs/ at the start: far more than the logs of the retention.
const maxJobFiles = 100_000

// appendLog writes one part of the log of j and tells the pages. A part that came before is
// passed over, so that a part sent twice is stored once; a part that never came is noted.
func (r *Registry) appendLog(j *job, m protocol.JobLog) error {
	written, err := r.writeLog(j, m)
	if err != nil {
		return err
	}
	if written {
		r.logChanged(j)
	}
	if m.Phase == protocol.PhaseWatch && j.deploy != nil {
		r.startedWatching(j)
	}
	return nil
}

// startedWatching notes that the deploy j only watches its services now (D-187): it gives its
// place of the queue to the next deploy, and a new deploy of its stack may be queued.
func (r *Registry) startedWatching(j *job) {
	r.mu.Lock()
	changed := !j.watching && !j.final()
	if changed {
		j.watching = true
	}
	closed := r.closed
	r.mu.Unlock()
	if !changed {
		return
	}
	r.jobChanged(j)
	if !closed {
		r.dispatch(context.Background())
	}
}

// writeLog writes the part m and reports whether the log changed.
func (r *Registry) writeLog(j *job, m protocol.JobLog) (bool, error) {
	lf := j.log
	if lf == nil || lf.name == "" {
		return false, nil
	}
	lf.mu.Lock()
	defer lf.mu.Unlock()
	if lf.closed || m.Seq <= lf.seq {
		return false, nil
	}
	if lf.cut { // past the limit nothing is written, not even a note of a gap
		lf.seq = m.Seq
		return false, nil
	}
	at := protocol.FormatTime(r.o.Now())
	var buf bytes.Buffer
	add := func(e LogEntry) {
		b, err := json.Marshal(e)
		if err == nil {
			buf.Write(b)
			buf.WriteByte('\n')
		}
	}
	if m.Seq > lf.seq+1 {
		text := "(1 part of this log did not reach the server)\n"
		if n := m.Seq - lf.seq - 1; n > 1 {
			text = "(" + strconv.FormatUint(n, 10) + " parts of this log did not reach the server)\n"
		}
		add(LogEntry{Seq: lf.seq + 1, At: at, Stream: protocol.StreamRosdock, Text: text})
	}
	cut := false
	add(LogEntry{Seq: m.Seq, At: at, Stream: m.Stream, Text: m.Text})
	if lf.bytes+buf.Len() > maxStoredLog {
		cut = true
		buf.Reset()
		add(LogEntry{Seq: m.Seq, At: at, Stream: protocol.StreamRosdock, Text: "(the log is longer than the server keeps; the rest is left out)\n"})
	}
	if err := r.o.Data.AppendFile(lf.name, buf.Bytes(), 0o600); err != nil {
		return false, err // nothing counted: the agent sends the part again
	}
	// Counted once it is written, so that a part the server could not write is taken again.
	lf.seq, lf.bytes, lf.cut = m.Seq, lf.bytes+buf.Len(), cut
	return true, nil
}

// closeJobLog compresses the log of a job that ended.
func (r *Registry) closeJobLog(ctx context.Context, j *job) {
	if j.log == nil || j.log.name == "" {
		return
	}
	j.log.mu.Lock()
	defer j.log.mu.Unlock()
	if j.log.closed {
		return
	}
	j.log.closed = true
	if j.log.timer != nil && j.log.timer.Stop() {
		j.log.timer = nil // the end of the job is told anyway
	}
	j.log.packed = r.compressLog(ctx, j.desc.ID, j.log)
}

// compressLog turns jobs/<id>.log into jobs/<id>.log.gz and notes it at the job; a job without
// a log gets none. It reports whether it could. Callers hold lf.mu if the job runs.
func (r *Registry) compressLog(ctx context.Context, id string, lf *jobLogFile) bool {
	stored := any(nil)
	b, err := r.o.Data.ReadFile(lf.name, maxStoredLog+(1<<20))
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		r.log.Warn("cannot read the log of a job to compress it", logx.KeyArea, "jobs", "job", id, "err", err)
		return false
	default:
		var gz bytes.Buffer
		w, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression)
		_, _ = w.Write(b) // a bytes.Buffer takes everything
		err := w.Close()
		if err == nil {
			err = r.o.Data.WriteFile(lf.name+".gz", gz.Bytes(), 0o600)
		}
		if err == nil {
			err = r.o.Data.Remove(lf.name)
		}
		if err != nil {
			r.log.Warn("cannot compress the log of a job; it stays as it is", logx.KeyArea, "jobs", "job", id, "err", err)
			return false
		}
		stored = lf.name + ".gz"
	}
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE jobs SET log_file = ? WHERE id = ?`, stored, id)
		return err
	}); err != nil {
		r.writeFailed(ctx, "cannot store where the log of a job is; check the data directory", "job", id, "err", err)
	}
	return true
}

// ServeJobLog is POST /agent/v1/jobs/log (architecture 5.12): a part of the log of a deploy,
// only from the agent the job was offered to and only while it is open.
func (r *Registry) ServeJobLog(w http.ResponseWriter, req *http.Request) {
	in, ok := r.receive(w, req, endpoint{maxBody: protocol.MaxJobLogRequest, maxPlain: protocol.MaxJobLogRequest,
		types: []string{protocol.TypeJobLog}})
	if !ok {
		return
	}
	var m protocol.JobLog
	if err := in.msg.DecodeBody(&m); err != nil || m.Check() != nil {
		r.sealError(w, in, nil, http.StatusBadRequest, protocol.CodeBodyInvalid, nil)
		return
	}
	j, code := r.openJobFor(in.agent.name, m.Job)
	if code == "" && j.desc.Kind != protocol.KindStackDeploy && j.desc.Kind != protocol.KindStackRemove {
		code = protocol.CodeJobUnknown // a check has no log
	}
	if code != "" {
		status := http.StatusNotFound
		if code == protocol.CodeJobFinished {
			status = http.StatusConflict
		}
		r.sealError(w, in, nil, status, code, nil)
		return
	}
	if err := r.appendLog(j, m); err != nil {
		r.log.Error("cannot write the log of a job; check the data directory", logx.KeyArea, "jobs", "job", j.desc.ID, "err", err)
		r.sealError(w, in, nil, http.StatusInternalServerError, protocol.CodeInternal, nil)
		return
	}
	r.reply(w, in, http.StatusOK, protocol.TypeJobLogOK, protocol.JobLogOK{})
}
