package hostrun

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
)

// Link is what a job of a host needs from the server beyond its descriptor: the payload of a
// deploy or check, and a place for the live log (architecture 5.9, 5.12). The agent calls
// the server over its connection; the server answers for its own host in-process.
type Link interface {
	Payload(ctx context.Context, job string) (protocol.Payload, error)
	Log(ctx context.Context, l protocol.JobLog) error
}

// Sending of a job log: a message goes once a chunk is this full or this old.
const (
	logChunk = 48 << 10 // text after JSON escaping, so that the sealed message stays within MaxJobLogRequest
	logEvery = 500 * time.Millisecond
	// logMinSecret is the shortest value that is blacked out of a log: shorter values, such as
	// "true" or a port, would black out half the output and protect nothing.
	logMinSecret = 8
)

// jobLog collects the output of a job and sends it in order, in the background, so that a
// slow server never blocks the program whose output it is. It blacks out the values of the
// secrets of the payload: a job log is stored on the server and must not hold them (D-20).
type jobLog struct {
	link Link
	job  string
	log  *slog.Logger
	mask *strings.Replacer

	mu      sync.Mutex
	partial map[string][]byte // an unfinished line per stream
	queue   []protocol.JobLog
	seq     uint64
	total   int
	cut     bool
	wake    chan struct{}
	done    chan struct{}
	stopped bool
}

// newJobLog starts sending. secrets are the contents of the secret files of the payload.
func newJobLog(ctx context.Context, link Link, job string, log *slog.Logger, secrets [][]byte) *jobLog {
	l := &jobLog{link: link, job: job, log: log, mask: secretMask(secrets), partial: map[string][]byte{},
		wake: make(chan struct{}, 1), done: make(chan struct{})}
	go l.send(ctx)
	return l
}

// secretMask replaces the values of secret files with ***: of an env file each value, of any
// other file each line, longest first, so that a value inside another is not left half.
func secretMask(secrets [][]byte) *strings.Replacer {
	var values []string
	for _, b := range secrets {
		for line := range strings.SplitSeq(string(b), "\n") {
			line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
			if k, v, ok := strings.Cut(line, "="); ok && !strings.ContainsAny(k, " \t\"'") && !strings.HasPrefix(k, "#") {
				v = strings.TrimSpace(v)
				if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
					v = v[1 : len(v)-1]
				}
				line = v
			}
			if len(line) >= logMinSecret {
				values = append(values, line)
			}
		}
	}
	slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) })
	values = slices.Compact(values)
	pairs := make([]string, 0, 2*len(values))
	for _, v := range values {
		pairs = append(pairs, v, "***")
	}
	return strings.NewReplacer(pairs...)
}

// Line adds a line of rosdock itself.
func (l *jobLog) Line(format string, args ...any) {
	l.add(protocol.StreamRosdock, []byte(fmt.Sprintf(format, args...)+"\n"))
}

// Live takes output of a program; it fits execx.Cmd.Live.
func (l *jobLog) Live(stderr bool, p []byte) {
	stream := protocol.StreamStdout
	if stderr {
		stream = protocol.StreamStderr
	}
	l.add(stream, p)
}

func (l *jobLog) add(stream string, p []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped {
		return
	}
	buf := append(l.partial[stream], p...)
	end := bytes.LastIndexByte(buf, '\n')
	if end < 0 && len(buf) < logChunk {
		l.partial[stream] = buf // wait for the end of the line
		return
	}
	if end < 0 {
		end = len(buf) - 1 // a line longer than a chunk goes in parts
	}
	l.partial[stream] = append([]byte(nil), buf[end+1:]...)
	l.enqueue(stream, buf[:end+1])
}

// enqueue cleans and blacks out text and puts it into messages. Callers hold l.mu.
func (l *jobLog) enqueue(stream string, b []byte) {
	if l.cut {
		return
	}
	text := l.mask.Replace(protocol.CleanLog(b))
	for text != "" {
		if l.total+len(text) > protocol.MaxJobLogTotal {
			l.cut = true
			text = text[:max(0, protocol.MaxJobLogTotal-l.total)]
			l.push(stream, text)
			l.push(protocol.StreamRosdock, "… the log is cut here: it reached 16 MiB\n")
			return
		}
		part := text
		if n := splitAt(part, logChunk); n < len(part) {
			part = part[:n]
		}
		l.push(stream, part)
		l.total += len(part)
		text = text[len(part):]
	}
}

// push adds one message, merging it into the last one where it fits. Callers hold l.mu.
func (l *jobLog) push(stream, text string) {
	if text == "" {
		return
	}
	if n := len(l.queue); n > 0 && l.queue[n-1].Stream == stream && escaped(l.queue[n-1].Text)+escaped(text) <= logChunk {
		l.queue[n-1].Text += text
	} else {
		l.seq++
		l.queue = append(l.queue, protocol.JobLog{Job: l.job, Seq: l.seq, Stream: stream, Text: text})
	}
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// escaped is the length of s inside a JSON string. CleanLog leaves no control characters but
// tab and line feed.
func escaped(s string) int {
	return len(s) + strings.Count(s, `"`) + strings.Count(s, `\`) + strings.Count(s, "\t") + strings.Count(s, "\n")
}

// splitAt returns the length of the longest start of s whose escaped length is at most max,
// at a boundary of a character.
func splitAt(s string, limit int) int {
	n := 0
	for i, r := range s {
		w := len(string(r))
		if r == '"' || r == '\\' || r == '\t' || r == '\n' {
			w++
		}
		if n+w > limit {
			return i
		}
		n += w
	}
	return len(s)
}

// send delivers the queue in order until Close, or until ctx ends: then the rest is dropped, as
// the agent stops. A message the server does not take is dropped with a warning; the job goes
// on, as the log only reports.
func (l *jobLog) send(ctx context.Context) {
	defer close(l.done)
	tick := time.NewTicker(logEvery)
	defer tick.Stop()
	for {
		l.mu.Lock()
		batch := l.queue
		l.queue = nil
		stopped := l.stopped
		l.mu.Unlock()
		for _, m := range batch {
			if ctx.Err() != nil {
				break
			}
			if err := l.link.Log(ctx, m); err != nil && ctx.Err() == nil {
				l.log.Warn("a part of the log of a job could not be delivered", logx.KeyArea, "jobs", "job", l.job, "err", err)
			}
		}
		if stopped || ctx.Err() != nil {
			l.mu.Lock()
			l.stopped = true
			l.mu.Unlock()
			return
		}
		select {
		case <-tick.C:
		case <-l.wake:
			select { // wait a moment for more, so that one message carries more lines
			case <-tick.C:
			case <-ctx.Done():
			}
		case <-ctx.Done():
		}
	}
}

// Close sends what is left, ends the sending and waits for it.
func (l *jobLog) Close() {
	l.mu.Lock()
	if l.stopped {
		l.mu.Unlock()
		<-l.done
		return
	}
	for _, s := range []string{protocol.StreamStdout, protocol.StreamStderr, protocol.StreamRosdock} {
		if b := l.partial[s]; len(b) > 0 {
			l.enqueue(s, append(b, '\n'))
		}
	}
	l.partial = nil
	l.stopped = true
	l.mu.Unlock()
	select {
	case l.wake <- struct{}{}:
	default:
	}
	<-l.done
}
