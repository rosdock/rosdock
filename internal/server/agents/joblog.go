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

	mu    sync.Mutex
	seq   uint64 // the last part written
	bytes int
	cut   bool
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
	for {
		entries, more, err := r.o.Data.ReadDir(JobsDir, 1000)
		if err != nil {
			return err
		}
		done := 0
		for _, e := range entries {
			id, ok := strings.CutSuffix(e.Name, ".log")
			if !ok || !ids.Valid(id) {
				continue
			}
			r.compressLog(ctx, id, &jobLogFile{name: JobsDir + "/" + e.Name})
			done++
		}
		if !more || done == 0 {
			return nil
		}
	}
}

// appendLog writes one part of the log of j. A part that came before is passed over, so that a
// part sent twice is stored once; a part that never came is noted.
func (r *Registry) appendLog(j *job, m protocol.JobLog) error {
	lf := j.log
	if lf == nil || lf.name == "" {
		return nil
	}
	lf.mu.Lock()
	defer lf.mu.Unlock()
	if m.Seq <= lf.seq {
		return nil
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
	lf.seq = m.Seq
	if lf.cut {
		return nil
	}
	add(LogEntry{Seq: m.Seq, At: at, Stream: m.Stream, Text: m.Text})
	if lf.bytes+buf.Len() > maxStoredLog {
		lf.cut = true
		buf.Reset()
		add(LogEntry{Seq: m.Seq, At: at, Stream: protocol.StreamRosdock, Text: "(the log is longer than the server keeps; the rest is left out)\n"})
	}
	lf.bytes += buf.Len()
	return r.o.Data.AppendFile(lf.name, buf.Bytes(), 0o600)
}

// closeJobLog compresses the log of a job that ended.
func (r *Registry) closeJobLog(ctx context.Context, j *job) {
	if j.log == nil || j.log.name == "" {
		return
	}
	j.log.mu.Lock()
	defer j.log.mu.Unlock()
	r.compressLog(ctx, j.desc.ID, j.log)
}

// compressLog turns jobs/<id>.log into jobs/<id>.log.gz and notes it at the job; a job without
// a log gets none. Callers hold lf.mu if the job runs.
func (r *Registry) compressLog(ctx context.Context, id string, lf *jobLogFile) {
	stored := any(nil)
	b, err := r.o.Data.ReadFile(lf.name, maxStoredLog+(1<<20))
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		r.log.Warn("cannot read the log of a job to compress it", logx.KeyArea, "jobs", "job", id, "err", err)
		return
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
			return
		}
		stored = lf.name + ".gz"
	}
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE jobs SET log_file = ? WHERE id = ?`, stored, id)
		return err
	}); err != nil {
		r.writeFailed(ctx, "cannot store where the log of a job is; check the data directory", "job", id, "err", err)
	}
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
	if code == "" && j.desc.Kind != protocol.KindStackDeploy {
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
