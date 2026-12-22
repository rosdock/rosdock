package hostrun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/dockerapi"
	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/protocol"
)

// recorded returns the real Docker client for a daemon that replays rec.
func recorded(t *testing.T, rec dockertest.Recording) (*dockertest.Daemon, *dockerapi.Client) {
	t.Helper()
	d := dockertest.Start(t, rec)
	c, err := dockerapi.New("unix://" + d.Socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return d, c
}

func settings(patterns ...string) protocol.Settings {
	return protocol.Settings{CollectIntervalSeconds: 3600, DiskUsageIntervalSeconds: 3600, RedactPatterns: patterns}.WithVersion()
}

// sink takes the deliveries of a collector.
type sink struct {
	ch chan protocol.State

	mu     sync.Mutex
	fail   error // the next delivery fails with it
	resync bool  // the next delivery asks for a full state
}

func newSink() *sink { return &sink{ch: make(chan protocol.State, 16)} }

func (s *sink) deliver(_ context.Context, st protocol.State) (bool, error) {
	s.mu.Lock()
	fail, resync := s.fail, s.resync
	s.fail, s.resync = nil, false
	s.mu.Unlock()
	if fail != nil {
		return false, fail
	}
	s.ch <- st
	return resync, nil
}

func (s *sink) next(t *testing.T) protocol.State {
	t.Helper()
	select {
	case st := <-s.ch:
		return st
	case <-time.After(10 * time.Second):
		t.Fatal("no delivery")
		return protocol.State{}
	}
}

// quiet returns the deliveries until none came for a moment.
func (s *sink) quiet() []protocol.State {
	var out []protocol.State
	for {
		select {
		case st := <-s.ch:
			out = append(out, st)
		case <-time.After(200 * time.Millisecond):
			return out
		}
	}
}

func (s *sink) none(t *testing.T) {
	t.Helper()
	select {
	case st := <-s.ch:
		t.Fatalf("unexpected delivery %s %s/%d", st.Mode, st.Epoch, st.Seq)
	case <-time.After(100 * time.Millisecond):
	}
}

// Architecture 5.10, D-80: nothing before the first settings; then a full state of what
// Docker holds, without a secret; a full state again with a new epoch for new settings
// and when the server asks for it, but not for a request the last full state answered.
func TestCollector(t *testing.T) {
	for _, rec := range dockertest.Recordings {
		t.Run(string(rec), func(t *testing.T) {
			d, docker := recorded(t, rec)
			out := newSink()
			var statusMu sync.Mutex
			var status []bool
			record := func(ok bool) {
				statusMu.Lock()
				defer statusMu.Unlock()
				status = append(status, ok)
			}
			c := NewCollector(Options{Docker: docker, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Deliver: out.deliver,
				DockerStatus: record, Tick: time.Hour, Debounce: 10 * time.Millisecond})
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { c.Run(ctx); close(done) }()
			defer func() { cancel(); <-done }()

			out.none(t)
			if got := d.Requests(); len(got) != 0 {
				t.Fatalf("Docker read before the settings: %v", got)
			}
			if !c.SetSettings(settings()) || c.SetSettings(settings()) {
				t.Fatal("SetSettings does not report the change alone")
			}
			first := out.next(t)
			if first.Mode != protocol.StateFull || first.Seq != 1 || first.Check() != nil {
				t.Fatalf("first delivery: %s %d %v", first.Mode, first.Seq, first.Check())
			}
			if n := len(first.Objects.Containers); n != 3 {
				t.Fatalf("%d containers", n)
			}
			b, _ := json.Marshal(first)
			if bytes.Contains(b, []byte(dockertest.Canary)) {
				t.Fatal("the canary left the host")
			}
			// The disk usage and the recorded events make the collector read again: at most
			// the disk usage changed, sent as a change.
			seq := uint64(1)
			for _, st := range out.quiet() {
				if st.Mode != protocol.StateDelta || st.Epoch != first.Epoch || st.BaseSeq != seq || st.Check() != nil {
					t.Fatalf("after the first: %s %s %d→%d %v", st.Mode, st.Epoch, st.BaseSeq, st.Seq, st.Check())
				}
				seq = st.Seq
			}
			if e, s := c.Position(); e != first.Epoch || s != seq {
				t.Fatalf("position %s/%d, want %d", e, s, seq)
			}

			c.Resync("another epoch")
			if len(c.resyncCh) != 0 {
				t.Fatal("a request for an older epoch asks for a full state")
			}
			c.Resync(first.Epoch)
			second := out.next(t)
			if second.Mode != protocol.StateFull || second.Epoch == first.Epoch {
				t.Fatalf("after Resync: %s %s", second.Mode, second.Epoch)
			}
			c.SetSettings(settings("*sample*"))
			third := out.next(t)
			if third.Mode != protocol.StateFull || third.Epoch == second.Epoch {
				t.Fatalf("after new settings: %s %s", third.Mode, third.Epoch)
			}
			if s, rules := c.Current(); s == nil || rules == nil || len(s.RedactPatterns) != 1 {
				t.Fatalf("current settings %+v", s)
			}
			statusMu.Lock()
			defer statusMu.Unlock()
			if len(status) != 1 || !status[0] {
				t.Fatalf("Docker status reported %v", status)
			}
		})
	}
}

// A change that could not be delivered is not lost: the next delivery sends the whole
// state. A delivery the server answers with resync is followed by a full state as well.
func TestChangeNotLost(t *testing.T) {
	_, docker := recorded(t, dockertest.LXCFS)
	out := newSink()
	c := NewCollector(Options{Docker: docker, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Deliver: out.deliver})
	c.SetSettings(settings())
	c.epoch, c.seq = "e", 1 // as after a delivered full state
	cs := &collectState{sent: &protocol.StateObjects{Host: &protocol.Host{Name: "nas"}}}
	out.fail = errors.New("the server is gone")
	if err := c.collectOnce(context.Background(), cs); err == nil || !cs.needFull || cs.failures != 1 {
		t.Fatalf("failed delivery: %v, need full %v, failures %d", err, cs.needFull, cs.failures)
	}
	if err := c.collectOnce(context.Background(), cs); err != nil {
		t.Fatal(err)
	}
	if st := out.next(t); st.Mode != protocol.StateFull {
		t.Fatalf("after a failed delivery: %s", st.Mode)
	}
	if cs.needFull || cs.failures != 0 {
		t.Fatal("the full state did not count")
	}
	out.resync = true
	cs.sent = &protocol.StateObjects{Host: &protocol.Host{Name: "nas"}}
	if err := c.collectOnce(context.Background(), cs); err != nil {
		t.Fatal(err)
	}
	if st := out.next(t); st.Mode != protocol.StateDelta {
		t.Fatalf("a change: %s", st.Mode)
	}
	if !cs.needFull {
		t.Fatal("the server asked for a full state; the collector ignored it")
	}
}

// A failed delivery is retried after the wait that Retry returns.
func TestRetry(t *testing.T) {
	_, docker := recorded(t, dockertest.LXCFS)
	out := newSink()
	out.fail = errors.New("the server is gone")
	waits := make(chan time.Duration, 4)
	c := NewCollector(Options{Docker: docker, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Deliver: out.deliver,
		Retry: func(err error, wait time.Duration) time.Duration {
			if err == nil {
				t.Error("Retry without the error")
			}
			waits <- wait
			return time.Millisecond
		}, Tick: time.Hour})
	c.SetSettings(settings())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	if w := <-waits; w != 2*time.Second {
		t.Fatalf("first wait %v", w)
	}
	if st := out.next(t); st.Mode != protocol.StateFull {
		t.Fatalf("after the retry: %s", st.Mode)
	}
}

// Without Docker nothing is delivered; the status says so, and the log once.
func TestDockerUnreadable(t *testing.T) {
	docker, err := dockerapi.New("unix://" + t.TempDir() + "/missing.sock")
	if err != nil {
		t.Fatal(err)
	}
	defer docker.Close()
	out := newSink()
	var logs bytes.Buffer
	var mu sync.Mutex
	status := make(chan bool, 4)
	c := NewCollector(Options{Docker: docker, Log: slog.New(slog.NewTextHandler(&lockedWriter{w: &logs, mu: &mu}, nil)),
		Deliver: out.deliver, DockerStatus: func(ok bool) { status <- ok }, Tick: 5 * time.Millisecond,
		Sleep: func(ctx context.Context, d time.Duration) bool { return Sleep(ctx, min(d, 5*time.Millisecond)) }})
	c.SetSettings(settings())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	if ok := <-status; ok {
		t.Fatal("Docker reported as readable")
	}
	time.Sleep(50 * time.Millisecond) // several reads
	cancel()
	<-done
	out.none(t)
	if len(status) != 0 {
		t.Fatal("the status was reported again without a change")
	}
	mu.Lock()
	defer mu.Unlock()
	if n := bytes.Count(logs.Bytes(), []byte("cannot read the state from Docker")); n != 1 {
		t.Fatalf("logged %d times:\n%s", n, logs.String())
	}
}

type lockedWriter struct {
	w  io.Writer
	mu *sync.Mutex
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// A read that finds nothing changed delivers nothing, but tells when the state of the server
// was last found true: to Unchanged (the own host of the server) and in Ref (the poll).
func TestUnchangedRead(t *testing.T) {
	_, docker := recorded(t, dockertest.Recordings[0])
	out := newSink()
	type seen struct {
		epoch string
		seq   uint64
		at    time.Time
	}
	got := make(chan seen, 100)
	c := NewCollector(Options{Docker: docker, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Deliver: out.deliver,
		Unchanged: func(epoch string, seq uint64, at time.Time) { got <- seen{epoch, seq, at} },
		Tick:      20 * time.Millisecond, Debounce: 10 * time.Millisecond})
	if ref := c.Ref(); ref.Epoch != "" || ref.Read != "" {
		t.Fatalf("before the first state: %+v", ref)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	c.SetSettings(settings())
	first := out.next(t)
	var s seen
	select {
	case s = <-got:
	case <-time.After(10 * time.Second):
		t.Fatal("no unchanged read")
	}
	epoch, seq := c.Position()
	if s.epoch != first.Epoch || s.epoch != epoch || s.seq != seq || s.at.IsZero() {
		t.Fatalf("unchanged %+v, position %s/%d", s, epoch, seq)
	}
	ref := c.Ref()
	if ref.Epoch != epoch || ref.Read == "" {
		t.Fatalf("ref %+v", ref)
	}
	if read, err := protocol.ParseTime(ref.Read); err != nil || read.Before(s.at.Truncate(time.Millisecond)) {
		t.Fatalf("read %q %v, unchanged at %v", ref.Read, err, s.at)
	}
}
