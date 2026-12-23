package agent

// End-to-end tests of the protocol between a real agent and the real server side, over TLS
// in one process (threat model M-PROTO-01 … M-PROTO-15, M-AVAIL-03, M-REPO-04). They import
// server packages only in tests; the agent program itself never does (M-SUP-04).

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/events"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"

	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/dockerapi"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/commitmsg"
	"github.com/rosdock/rosdock/internal/server/metricsdb"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/store"
	"github.com/rosdock/rosdock/web"
)

type fakeDocker struct {
	mu         sync.Mutex
	host       dockerapi.HostInfo
	down       bool
	containers map[string]container.InspectResponse
	networks   []network.Summary
	volumes    []volume.Volume
	images     []image.Summary
	usage      dockerapi.DiskUsage
	events     chan events.Message
	hang       string         // a container whose inspect waits until it is cancelled
	hanging    atomic.Bool    // an inspect of hang waits
	inspects   map[string]int // inspects per container
	statsCalls int            // stats read so far; the counters grow with them
}

func (f *fakeDocker) Ping(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return errors.New("down")
	}
	return nil
}

func (f *fakeDocker) Host(context.Context) (dockerapi.HostInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return dockerapi.HostInfo{}, errors.New("down")
	}
	return f.host, nil
}

func (f *fakeDocker) Containers(context.Context) ([]container.Summary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []container.Summary
	for id, c := range f.containers {
		var state container.ContainerState
		if c.State != nil {
			state = c.State.Status
		}
		out = append(out, container.Summary{ID: id, Names: []string{c.Name}, Labels: labelsOf(c), Mounts: c.Mounts, State: state})
	}
	return out, nil
}

func labelsOf(c container.InspectResponse) map[string]string {
	if c.Config == nil {
		return nil
	}
	return c.Config.Labels
}

func (f *fakeDocker) Container(ctx context.Context, id string) (container.InspectResponse, error) {
	f.mu.Lock()
	if f.inspects == nil {
		f.inspects = map[string]int{}
	}
	f.inspects[id]++
	c, ok := f.containers[id]
	hang := id == f.hang
	f.mu.Unlock()
	if hang {
		f.hanging.Store(true)
		<-ctx.Done()
		return c, ctx.Err()
	}
	if !ok {
		return c, fmt.Errorf("no such container: %w", dockerapi.ErrNotFound)
	}
	return c, nil
}

func (f *fakeDocker) inspected(id string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inspects[id]
}

func (f *fakeDocker) Networks(context.Context) ([]network.Summary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.networks), nil
}

func (f *fakeDocker) Volumes(context.Context) ([]volume.Volume, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.volumes), nil
}

func (f *fakeDocker) Images(context.Context) ([]image.Summary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.images), nil
}

func (f *fakeDocker) DiskUsage(context.Context) (dockerapi.DiskUsage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.usage, nil
}

// Stats answers like a container that uses a tenth of a CPU and 1 MiB, and receives 1000
// bytes a second, measured at the time of the call.
func (f *fakeDocker) Stats(_ context.Context, id string) (container.StatsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return container.StatsResponse{}, errors.New("down")
	}
	if _, ok := f.containers[id]; !ok {
		return container.StatsResponse{}, fmt.Errorf("no such container: %w", dockerapi.ErrNotFound)
	}
	f.statsCalls++
	now := time.Now()
	var s container.StatsResponse
	s.Read = now
	s.CPUStats.CPUUsage.TotalUsage = uint64(now.UnixNano() / 10)
	s.MemoryStats.Usage = 1 << 20
	s.Networks = map[string]container.NetworkStats{"eth0": {RxBytes: uint64(now.UnixNano() / 1e6)}}
	return s, nil
}

func (f *fakeDocker) Events(ctx context.Context) (<-chan events.Message, <-chan error) {
	errs := make(chan error, 1)
	go func() { <-ctx.Done(); errs <- ctx.Err() }()
	return f.events, errs
}

// event tells the agent that something changed.
func (f *fakeDocker) event() {
	select {
	case f.events <- events.Message{Type: events.ContainerEventType}:
	case <-time.After(time.Second):
	}
}

// setContainer adds or replaces a container.
func (f *fakeDocker) setContainer(c container.InspectResponse) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.containers[c.ID] = c
}

func (f *fakeDocker) removeContainer(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.containers, id)
}

func privDir(t *testing.T) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "d")
	if err := os.Mkdir(d, 0o700); err != nil {
		t.Fatal(err)
	}
	return d
}

type clock struct {
	mu     sync.Mutex
	off    time.Duration
	frozen time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.frozen.IsZero() {
		return c.frozen
	}
	return time.Now().Add(c.off)
}

// freeze stops the clock, so that limits do not refill in slow test runs (race detector).
func (c *clock) freeze(on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if on {
		c.frozen = time.Now().Add(c.off)
	} else {
		c.frozen = time.Time{}
	}
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.off += d
	c.mu.Unlock()
}

// server is the server side: registry, repository, database, behind a TLS test server.
type server struct {
	reg   *agents.Registry
	repo  *repo.Repo
	db    *store.DB
	audit *audit.Log
	key   *protocol.PrivateKey
	srv   *httptest.Server
	ca    string
	clock *clock
	stop  context.CancelFunc
	log   *syncBuffer
	data  string
	// stacksDir is the stacks directory of the agents started next; "" is the default.
	stacksDir string
	// composeCLI is the Compose CLI of the agents started next; "" is the default.
	composeCLI string
	// metricsTick, when set, makes the agents started next measure that often (D-174).
	metricsTick time.Duration
	metrics     *metricsdb.Store // nil unless newServerWith set Options.Metrics
	metricsDown atomic.Bool      // the metrics endpoint answers 503, as a server away
	metricsFull atomic.Bool      // the metrics endpoint answers 429, as a server that throttles
}

func newServer(t *testing.T, poll time.Duration) *server {
	t.Helper()
	return newServerWith(t, poll, nil)
}

// newServerWith is newServer with options of the registry changed by edit.
func newServerWith(t *testing.T, poll time.Duration, edit func(s *server, o *agents.Options)) *server {
	t.Helper()
	g, err := exec.LookPath("git")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("git is required in CI")
		}
		t.Skip("git not found")
	}
	data := privDir(t)
	s := &server{clock: &clock{}, log: &syncBuffer{}, data: data}
	log := slog.New(slog.NewTextHandler(s.log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	ctx, cancel := context.WithCancel(context.Background())
	s.stop = cancel
	if s.db, err = store.Open(ctx, data, log); err != nil {
		t.Fatal(err)
	}
	s.audit = audit.New(s.db, log)
	s.key, _ = protocol.NewPrivateKey(protocol.NewSeed())
	msgs, err := commitmsg.Load(web.Locales(), "en")
	if err != nil {
		t.Fatal(err)
	}
	if s.repo, err = repo.Open(ctx, repo.Options{GitPath: g, DataDir: data, Branch: "main", Log: log,
		OnRemote: func(ctx context.Context, u repo.Update) error { return s.reg.OnRemote(ctx, u) }}); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{}, 2)
	go func() { s.repo.Run(ctx); done <- struct{}{} }()
	o := agents.Options{DB: s.db, Audit: s.audit, Repo: s.repo, Msgs: msgs, Key: s.key, Log: log,
		HostName: "rosdock.example.org", DefaultURLs: []string{"https://placeholder.example.org"},
		PollTimeout: poll, StaleAfter: 2 * time.Second, DeadAfter: 4 * time.Second, SnapshotEvery: time.Millisecond, Now: s.clock.now}
	if edit != nil {
		edit(s, &o)
	}
	s.reg, err = agents.New(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	go func() { s.reg.Run(ctx); done <- struct{}{} }()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /agent/v1/server-key", s.reg.ServeServerKey)
	mux.HandleFunc("POST /agent/v1/enroll", s.reg.ServeEnroll)
	mux.HandleFunc("POST /agent/v1/poll", s.reg.ServePoll)
	mux.HandleFunc("POST /agent/v1/state", s.reg.ServeState)
	mux.HandleFunc("POST /agent/v1/metrics", func(w http.ResponseWriter, req *http.Request) {
		if s.metricsDown.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if s.metricsFull.Load() {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		s.reg.ServeMetrics(w, req)
	})
	mux.HandleFunc("POST /agent/v1/jobs/result", s.reg.ServeJobResult)
	mux.HandleFunc("POST /agent/v1/jobs/payload", s.reg.ServeJobPayload)
	mux.HandleFunc("POST /agent/v1/jobs/log", s.reg.ServeJobLog)
	s.srv = httptest.NewTLSServer(mux)
	s.ca = filepath.Join(privDir(t), "ca.pem")
	_ = os.WriteFile(s.ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.srv.Certificate().Raw}), 0o600)
	t.Cleanup(func() {
		s.srv.Close()
		s.reg.Close()
		cancel()
		<-done
		<-done
		_ = s.db.Close()
	})
	return s
}

// syncBuffer holds a log that the programs write while the test reads it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) Bytes() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return bytes.Clone(s.b.Bytes())
}

func (s *syncBuffer) String() string {
	return string(s.Bytes())
}

func (s *server) invite(t *testing.T, name string) string {
	t.Helper()
	inv, err := s.reg.Invite(context.Background(), agents.InviteRequest{Name: name, URLs: []string{s.srv.URL}, Actor: "rosdock-user", Trigger: "rosdock-user"})
	if err != nil {
		t.Fatal(err)
	}
	return inv.Token
}

func (s *server) info(t *testing.T, name string) agents.Info {
	t.Helper()
	in, err := s.reg.Get(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func (s *server) auditCodes(t *testing.T) []string {
	t.Helper()
	entries, _, err := s.audit.Query(context.Background(), audit.Filter{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Code)
	}
	return out
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	// The most used CI runner is much slower than the other; enrolment with its post-quantum
	// keys took more than 10 seconds there (seen in CI).
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}

// agentEnv starts an agent runner against urls with the invite token.
type testAgent struct {
	r      *runner
	docker *fakeDocker
	data   string
	cancel context.CancelFunc
	done   chan struct{}
	log    *syncBuffer
}

func startAgent(t *testing.T, s *server, token, data string, urls ...string) *testAgent {
	t.Helper()
	return startAgentTick(t, s, token, data, 50*time.Millisecond, urls...)
}

// startAgentTick starts an agent that reads Docker every tick; with 0 at the interval of
// the server's settings, so that changes arrive only through events.
func startAgentTick(t *testing.T, s *server, token, data string, tick time.Duration, urls ...string) *testAgent {
	t.Helper()
	if len(urls) == 0 {
		urls = []string{s.srv.URL}
	}
	if data == "" {
		data = filepath.Join(privDir(t), "data")
	}
	env := []string{"ROSDOCK_CORE_DATA_DIR=" + data, "ROSDOCK_AGENT_SERVER_URLS=" + strings.Join(urls, ","),
		"ROSDOCK_AGENT_SERVER_CA_FILE=" + s.ca}
	if token != "" {
		env = append(env, "ROSDOCK_AGENT_INVITE_TOKEN="+token)
	}
	if s.stacksDir != "" {
		env = append(env, "ROSDOCK_DOCKER_STACKS_DIR="+s.stacksDir)
	}
	cfg, err := config.Load(config.Agent, env, nil)
	if err != nil {
		t.Fatal(err)
	}
	a := &testAgent{docker: &fakeDocker{host: dockerapi.HostInfo{Name: "nas", OperatingSystem: "Debian", OSType: "linux",
		Architecture: "x86_64", CPUs: 4, MemoryBytes: 8 << 30, DockerVersion: "29.0", APIVersion: "1.52", SystemTime: time.Now().Format(time.RFC3339Nano)},
		containers: map[string]container.InspectResponse{}, events: make(chan events.Message)},
		data: data, done: make(chan struct{}), log: &syncBuffer{}}
	log := slog.New(slog.NewTextHandler(a.log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	r, err := newRunner(cfg, log, a.docker)
	if err != nil {
		t.Fatal(err)
	}
	r.sleep = func(ctx context.Context, d time.Duration) bool { return sleepCtx(ctx, min(d, 20*time.Millisecond)) }
	r.composeCLI = s.composeCLI
	r.tick, r.debounce = tick, 10*time.Millisecond
	r.col = r.newCollector()
	if s.metricsTick > 0 && r.buf != nil {
		r.metricsTick = s.metricsTick
		r.met = r.newMetrics()
	}
	var ok atomic.Bool
	ok.Store(true)
	r.dockerOK = &ok
	a.r = r
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	go func() { r.run(ctx); close(a.done) }()
	t.Cleanup(a.stop)
	return a
}

func (a *testAgent) stop() {
	a.cancel()
	<-a.done
	_ = a.r.dd.Close()
}

// M-PROTO-01, M-PROTO-02, M-PROTO-11: enrollment pins the server key from the invite's
// fingerprint; the key file is committed; the state arrives under the agent's name.
func TestEnrollPollState(t *testing.T) {
	s := newServer(t, 300*time.Millisecond)
	tok := s.invite(t, "nas.example.org")
	a := startAgent(t, s, tok, "")
	eventually(t, "state delivered and polled", func() bool {
		in := s.info(t, "nas.example.org")
		return in.Host != nil && in.Host.Name == "nas" && in.Reach == agents.Connected && in.ServerURL != ""
	})
	st, err := a.r.dd.state()
	if err != nil || st.Name != "nas.example.org" || st.ServerKey != s.key.Public().String() {
		t.Fatalf("agent state %+v %v", st, err)
	}
	in := s.info(t, "nas.example.org")
	if in.KeyID != a.r.key.Public().ID().String() || in.Platform == "" || in.ServerURL != s.srv.URL {
		t.Fatalf("server view %+v", in)
	}
	// The key file in the repository mirrors the accepted key (prompt 6.12).
	eventually(t, "key committed", func() bool {
		b, err := s.repo.Head().ReadFile(context.Background(), agents.KeyPath("nas.example.org"))
		return err == nil && strings.TrimSpace(string(b)) == a.r.key.Public().String()
	})
	// The seed of the agent never appears in the server's database or logs (M-PROTO-01).
	seedFile, err := os.ReadFile(filepath.Join(a.data, KeyFile))
	if err != nil {
		t.Fatal(err)
	}
	seed := bytes.TrimSuffix(bytes.TrimPrefix(seedFile, []byte(seedPrefix)), []byte("\n"))
	if bytes.Contains(s.log.Bytes(), seed) || bytes.Contains(a.log.Bytes(), seed) {
		t.Fatal("agent seed in a log")
	}
	// The invite token never reaches a log either (prompt 5.11).
	if strings.Contains(s.log.String(), tok) || strings.Contains(a.log.String(), tok) {
		t.Fatal("invite token in a log")
	}
	// A changed host is delivered as a delta; the poll continues.
	a.docker.mu.Lock()
	a.docker.host.DockerVersion = "29.1"
	a.docker.mu.Unlock()
	eventually(t, "delta delivered", func() bool {
		in := s.info(t, "nas.example.org")
		return in.Host != nil && in.Host.DockerVersion == "29.1"
	})
	codes := s.auditCodes(t)
	for _, c := range []string{audit.AgentCreated, audit.AgentInvited, audit.AgentEnrolled} {
		if !contains(codes, c) {
			t.Errorf("audit lacks %s: %v", c, codes)
		}
	}
	// After a restart the agent uses its stored state: a new full state arrives.
	a.stop()
	before := s.info(t, "nas.example.org").Collected
	startAgent(t, s, tok, a.data)
	eventually(t, "reconnected", func() bool { return s.info(t, "nas.example.org").Collected.After(before) })
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// M-PROTO-14: an address that offers another server's key is skipped; the agent pins the key
// that matches the invite and uses the address that has it.
func TestFingerprintChecked(t *testing.T) {
	s := newServer(t, 300*time.Millisecond)
	other := newServer(t, 300*time.Millisecond) // a server with a valid certificate but another key
	_ = os.WriteFile(s.ca, append(mustRead(t, s.ca), mustRead(t, other.ca)...), 0o600)
	tok := s.invite(t, "a.example.org")
	a := startAgent(t, s, tok, "", other.srv.URL, s.srv.URL)
	eventually(t, "enrolled through the second address", func() bool { return s.info(t, "a.example.org").Reach == agents.Connected })
	a.stop() // the runner's fields are read only after it ended
	if a.r.state.ServerKey != s.key.Public().String() || a.r.conn.inUse() != s.srv.URL {
		t.Fatal("pinned the wrong key or uses the wrong address")
	}
	if !strings.Contains(a.log.String(), "does not match the fingerprint") {
		t.Fatal("no error about the other key")
	}
}

func mustRead(t *testing.T, p string) []byte {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// raw sends a hand-made sealed message and returns status and the opened answer.
func raw(t *testing.T, s *server, path string, from *protocol.PrivateKey, typ, fromName string, body any, at time.Time, flags byte) (int, *protocol.Message) {
	t.Helper()
	payload, nonce, err := protocol.Encode(typ, fromName, protocol.ServerName, at, "", body)
	if err != nil {
		t.Fatal(err)
	}
	if flags&protocol.FlagGzip != 0 {
		payload = protocol.Compress(payload)
	}
	env, err := protocol.Seal(from, s.key.Public(), flags, payload)
	if err != nil {
		t.Fatal(err)
	}
	return post(t, s, path, env, from, nonce)
}

func post(t *testing.T, s *server, path string, env []byte, from *protocol.PrivateKey, nonce string) (int, *protocol.Message) {
	t.Helper()
	resp, err := s.srv.Client().Post(s.srv.URL+path, "application/octet-stream", bytes.NewReader(env))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if len(b) == 0 {
		return resp.StatusCode, nil
	}
	o, err := protocol.Open(from, b)
	if err != nil || o.Verify(s.key.Public()) != nil {
		t.Fatalf("answer not sealed by the server: %v", err)
	}
	p, _ := o.Payload(protocol.MaxPollResponse)
	m, err := protocol.Decode(p)
	if err != nil || m.ReplyTo != nonce {
		t.Fatalf("answer not for this request: %v", err)
	}
	return resp.StatusCode, m
}

func errorCode(m *protocol.Message) string {
	if m == nil || m.Type != protocol.TypeError {
		return ""
	}
	var e protocol.Error
	_ = m.DecodeBody(&e)
	return e.Code
}

// enrollRaw enrolls a key by hand and returns it.
func enrollRaw(t *testing.T, s *server, name string) *protocol.PrivateKey {
	t.Helper()
	k, _ := protocol.NewPrivateKey(protocol.NewSeed())
	tok := s.invite(t, name)
	status, m := raw(t, s, "/agent/v1/enroll", k, protocol.TypeEnroll, "", protocol.Enroll{InviteToken: tok, PublicKey: k.Public().String(),
		Version: "test", Platform: "linux/amd64"}, s.clock.now(), 0)
	if status != http.StatusOK || m.Type != protocol.TypeEnrollOK || m.To != k.Public().ID().String() {
		t.Fatalf("enroll %s: %d %v", name, status, errorCode(m))
	}
	return k
}

func fullState(name string, now time.Time) protocol.State {
	return protocol.State{Mode: protocol.StateFull, Epoch: protocol.NewEpoch(), Seq: 1, Collected: protocol.FormatTime(now),
		Objects: &protocol.StateObjects{Host: &protocol.Host{Name: name}}}
}

// M-PROTO-05, M-PROTO-06: agent B cannot deliver anything in the name of C; the whole message
// is dropped, B gets a security warning, nothing changes at C (prompt 5.3).
func TestSenderBoundToKey(t *testing.T) {
	s := newServer(t, 200*time.Millisecond)
	kb := enrollRaw(t, s, "b.example.org")
	kc := enrollRaw(t, s, "c.example.org")
	now := s.clock.now()
	if status, _ := raw(t, s, "/agent/v1/state", kc, protocol.TypeState, "c.example.org", fullState("c-host", now), now, protocol.FlagGzip); status != http.StatusOK {
		t.Fatal("C's own state")
	}
	before := s.info(t, "c.example.org")
	// B signs with its own key but names C as the sender.
	status, m := raw(t, s, "/agent/v1/state", kb, protocol.TypeState, "c.example.org", fullState("evil", now.Add(time.Second)), now, protocol.FlagGzip)
	if status != http.StatusForbidden || errorCode(m) != protocol.CodeSenderMismatch {
		t.Fatalf("B as C: %d %s", status, errorCode(m))
	}
	// B poses as the server, or as nobody.
	for _, from := range []string{protocol.ServerName, "", "B.EXAMPLE.ORG"} {
		status, m = raw(t, s, "/agent/v1/poll", kb, protocol.TypePoll, from, protocol.Poll{}, now, 0)
		if status != http.StatusForbidden || errorCode(m) != protocol.CodeSenderMismatch {
			t.Fatalf("B as %q: %d %s", from, status, errorCode(m))
		}
	}
	after := s.info(t, "c.example.org")
	if after.Host.Name != before.Host.Name || after.Warning != nil {
		t.Fatal("C changed")
	}
	if b := s.info(t, "b.example.org"); b.Warning == nil || b.Warning.Code != audit.ProtocolSenderBad {
		t.Fatal("no security warning at B")
	}
	if !contains(s.auditCodes(t), audit.ProtocolSenderBad) {
		t.Fatal("no audit entry")
	}
	// The warning stays until a person acknowledges it.
	if err := s.reg.AcknowledgeWarning(context.Background(), "b.example.org", "rosdock-user"); err != nil || s.info(t, "b.example.org").Warning != nil {
		t.Fatal("acknowledge")
	}
	// A message sealed for another server, or with a key nobody accepted, gives nothing.
	stranger, _ := protocol.NewPrivateKey(protocol.NewSeed())
	if status, m := raw(t, s, "/agent/v1/poll", stranger, protocol.TypePoll, "b.example.org", protocol.Poll{}, now, 0); status != http.StatusUnauthorized || m != nil {
		t.Fatalf("unknown key: %d", status)
	}
}

// M-PROTO-04, M-PROTO-09, M-PROTO-13: replays, old times, unknown types, compressed messages of
// a type that must not be, oversized bodies and old states are refused.
func TestRefusals(t *testing.T) {
	s := newServer(t, 200*time.Millisecond)
	k := enrollRaw(t, s, "a.example.org")
	now := s.clock.now()
	payload, nonce, _ := protocol.Encode(protocol.TypeState, "a.example.org", protocol.ServerName, now, "", fullState("first", now))
	env, _ := protocol.Seal(k, s.key.Public(), 0, payload)
	if status, _ := post(t, s, "/agent/v1/state", env, k, nonce); status != http.StatusOK {
		t.Fatal("first delivery")
	}
	if status, m := post(t, s, "/agent/v1/state", env, k, nonce); status != http.StatusConflict || errorCode(m) != protocol.CodeReplay {
		t.Fatalf("replay: %d %s", status, errorCode(m))
	}
	// An old full state, newly signed, changes nothing (replay after a restart).
	if status, _ := raw(t, s, "/agent/v1/state", k, protocol.TypeState, "a.example.org", fullState("old", now.Add(-time.Minute)), now, 0); status != http.StatusOK {
		t.Fatal("old state")
	}
	if s.info(t, "a.example.org").Host.Name != "first" {
		t.Fatal("an old full state replaced a newer one")
	}
	// A delta on another base asks for a full state.
	delta := protocol.State{Mode: protocol.StateDelta, Epoch: protocol.NewEpoch(), BaseSeq: 1, Seq: 2, Collected: protocol.FormatTime(now),
		Upsert: &protocol.StateObjects{Host: &protocol.Host{Name: "delta"}}}
	status, m := raw(t, s, "/agent/v1/state", k, protocol.TypeState, "a.example.org", delta, now, 0)
	var ok protocol.StateOK
	if status != http.StatusOK || m.DecodeBody(&ok) != nil || !ok.Resync || s.info(t, "a.example.org").Host.Name != "first" {
		t.Fatal("delta on another epoch applied")
	}
	// Time ±5 minutes (step 9); the skew is recorded at the agent.
	if status, m := raw(t, s, "/agent/v1/poll", k, protocol.TypePoll, "a.example.org", protocol.Poll{}, now.Add(-6*time.Minute), 0); status != http.StatusBadRequest || errorCode(m) != protocol.CodeClockSkew {
		t.Fatalf("old time: %d %s", status, errorCode(m))
	}
	if s.info(t, "a.example.org").ClockSkew == 0 {
		t.Fatal("clock skew not recorded")
	}
	// Wrong type on an endpoint; a poll that is gzip-compressed (only state may be).
	if status, m := raw(t, s, "/agent/v1/poll", k, protocol.TypeState, "a.example.org", fullState("x", now), now, 0); status != http.StatusBadRequest || errorCode(m) != protocol.CodeType {
		t.Fatalf("wrong type: %d %s", status, errorCode(m))
	}
	if status, m := raw(t, s, "/agent/v1/poll", k, protocol.TypePoll, "a.example.org", protocol.Poll{}, now, protocol.FlagGzip); status != http.StatusBadRequest || errorCode(m) != protocol.CodeType {
		t.Fatalf("compressed poll: %d %s", status, errorCode(m))
	}
	// Unknown fields in the body.
	if status, m := raw(t, s, "/agent/v1/poll", k, protocol.TypePoll, "a.example.org", map[string]any{"extra": 1}, now, 0); status != http.StatusBadRequest || errorCode(m) != protocol.CodeBodyInvalid {
		t.Fatalf("unknown field: %d %s", status, errorCode(m))
	}
	// Oversized body before anything else (step 1).
	resp, err := s.srv.Client().Post(s.srv.URL+"/agent/v1/poll", "application/octet-stream", bytes.NewReader(make([]byte, protocol.MaxSmallRequest+1)))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized: %d", resp.StatusCode)
	}
	_ = resp.Body.Close()
	// Garbage gets no answer body at all.
	resp, _ = s.srv.Client().Post(s.srv.URL+"/agent/v1/poll", "application/octet-stream", strings.NewReader("hello"))
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || len(b) != 0 {
		t.Fatalf("garbage: %d %q", resp.StatusCode, b)
	}
}

// M-PROTO-12, M-PROTO-15: an agent above its limit gets 429; another agent is not affected; a
// flood of invalid messages from one address is turned away early.
func TestLimits(t *testing.T) {
	s := newServer(t, 50*time.Millisecond)
	ka := enrollRaw(t, s, "a.example.org")
	kb := enrollRaw(t, s, "b.example.org")
	s.clock.freeze(true)
	now := s.clock.now()
	limited := false
	for i := 0; i < protocol.AgentRequestBurst+10; i++ {
		status, m := raw(t, s, "/agent/v1/state", ka, protocol.TypeState, "a.example.org", fullState("x", now.Add(time.Duration(i)*time.Millisecond)), now, 0)
		if status == http.StatusTooManyRequests && errorCode(m) == protocol.CodeRateLimited {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("no rate limit per agent")
	}
	s.clock.freeze(false)
	if status, _ := raw(t, s, "/agent/v1/state", kb, protocol.TypeState, "b.example.org", fullState("b", now), now, 0); status != http.StatusOK {
		t.Fatal("B is limited by A")
	}
	turnedAway := false
	for i := 0; i < 300; i++ {
		resp, err := s.srv.Client().Post(s.srv.URL+"/agent/v1/poll", "application/octet-stream", strings.NewReader("x"))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusTooManyRequests {
			turnedAway = true
			break
		}
	}
	if !turnedAway {
		t.Fatal("no limit for failures of one address")
	}
	// The console is not flooded: the logger repeats a line at most once per 10 minutes in
	// production (logx); here the audit log gets at most one entry a minute.
	n := 0
	for _, c := range s.auditCodes(t) {
		if c == audit.ProtocolRefused {
			n++
		}
	}
	if n > 2 {
		t.Fatalf("%d audit entries for one flood", n)
	}
}

// M-PROTO-10: a revocation answers the open long poll at once with 401, and the key is unknown
// from then on.
func TestRevokeDuringPoll(t *testing.T) {
	s := newServer(t, 30*time.Second)
	k := enrollRaw(t, s, "a.example.org")
	type result struct {
		status int
		took   time.Duration
	}
	res := make(chan result, 1)
	go func() {
		start := time.Now()
		// With the current settings, so that the server holds the poll.
		status, _ := raw(t, s, "/agent/v1/poll", k, protocol.TypePoll, "a.example.org",
			protocol.Poll{Platform: "linux/amd64", Settings: s.reg.Settings("a.example.org").Version}, s.clock.now(), 0)
		res <- result{status, time.Since(start)}
	}()
	time.Sleep(300 * time.Millisecond)
	if err := s.reg.Revoke(context.Background(), "a.example.org", "rosdock-user", "rosdock-user", audit.ReasonUI); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-res:
		if r.status != http.StatusUnauthorized || r.took > 5*time.Second {
			t.Fatalf("open poll after revocation: %d after %v", r.status, r.took)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the open poll was not answered")
	}
	if status, _ := raw(t, s, "/agent/v1/poll", k, protocol.TypePoll, "a.example.org", protocol.Poll{}, s.clock.now(), 0); status != http.StatusUnauthorized {
		t.Fatal("revoked key still accepted")
	}
	if in := s.info(t, "a.example.org"); in.Reach != agents.Revoked || in.KeyID != "" {
		t.Fatalf("%+v", in)
	}
	eventually(t, "key file removed", func() bool {
		_, err := s.repo.Head().ReadFile(context.Background(), agents.KeyPath("a.example.org"))
		return errors.Is(err, repo.ErrNotFound)
	})
	// A revoked agent needs a replacement invite; a plain one is refused.
	if _, err := s.reg.Invite(context.Background(), agents.InviteRequest{Name: "a.example.org", URLs: []string{s.srv.URL}, Actor: "x", Trigger: "x"}); !errors.Is(err, agents.ErrNeedsReplace) {
		t.Fatalf("plain invite for a revoked agent: %v", err)
	}
	inv, err := s.reg.Invite(context.Background(), agents.InviteRequest{Name: "a.example.org", URLs: []string{s.srv.URL}, Actor: "x", Trigger: "x", Replace: true})
	if err != nil || inv.Purpose != agents.PurposeReplace {
		t.Fatalf("replace: %v", err)
	}
}

// A change whose request ends meanwhile, because the browser closed the page, still reaches
// the repository: rosdock and the repository must not differ.
func TestCommitOutlivesRequest(t *testing.T) {
	s := newServer(t, 30*time.Second)
	enrollRaw(t, s, "a.example.org")
	eventually(t, "key file written", func() bool {
		_, err := s.repo.Head().ReadFile(context.Background(), agents.KeyPath("a.example.org"))
		return err == nil
	})
	// Keep the repository busy, so that the commit of the revocation waits in its queue.
	busy, release := make(chan struct{}), make(chan struct{})
	go func() {
		_, _ = s.repo.Commit(context.Background(), repo.Change{Action: "test", Author: "test", Trigger: "test",
			Build: func(context.Context, *repo.Snapshot) (repo.Edit, error) {
				close(busy)
				<-release
				return repo.Edit{Subject: "nothing"}, nil
			}})
	}()
	<-busy
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- s.reg.Revoke(ctx, "a.example.org", "rosdock-user", "rosdock-user", audit.ReasonUI) }()
	eventually(t, "revoked", func() bool { return s.info(t, "a.example.org").Reach == agents.Revoked })
	cancel()
	close(release)
	if err := <-errc; err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := s.repo.Head().ReadFile(context.Background(), agents.KeyPath("a.example.org")); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("key file after the revocation: %v", err)
	}
}

// M-PROTO-11: an invite is used once, by one key, within 15 minutes; a repeat with the same key
// succeeds (a lost answer).
func TestInviteRules(t *testing.T) {
	s := newServer(t, 200*time.Millisecond)
	tok := s.invite(t, "a.example.org")
	k1, _ := protocol.NewPrivateKey(protocol.NewSeed())
	k2, _ := protocol.NewPrivateKey(protocol.NewSeed())
	enroll := func(k *protocol.PrivateKey, token string) (int, string) {
		status, m := raw(t, s, "/agent/v1/enroll", k, protocol.TypeEnroll, "", protocol.Enroll{InviteToken: token, PublicKey: k.Public().String(),
			Version: "t", Platform: "linux/amd64"}, s.clock.now(), 0)
		return status, errorCode(m)
	}
	if status, code := enroll(k1, tok); status != http.StatusOK || code != "" {
		t.Fatalf("first: %d %s", status, code)
	}
	if status, _ := enroll(k1, tok); status != http.StatusOK {
		t.Fatal("repeat with the same key refused")
	}
	if status, code := enroll(k2, tok); status != http.StatusUnauthorized || code != protocol.CodeInviteInvalid {
		t.Fatalf("used token with another key: %d %s", status, code)
	}
	// A token of another server (other fingerprint), a forged secret, an expired invite.
	other, _ := protocol.NewPrivateKey(protocol.NewSeed())
	tok2 := s.invite(t, "b.example.org")
	forgedFP := strings.Replace(tok2, strings.Split(tok2, ".")[3], other.Public().Fingerprint().String(), 1)
	if status, code := enroll(k2, forgedFP); status != http.StatusUnauthorized || code != protocol.CodeInviteInvalid {
		t.Fatal("token with another fingerprint accepted")
	}
	parts := strings.Split(tok2, ".")
	parts[2] = strings.Repeat("A", len(parts[2]))
	if status, _ := enroll(k2, strings.Join(parts, ".")); status != http.StatusUnauthorized {
		t.Fatal("token with a forged secret accepted")
	}
	s.clock.add(agents.InviteLifetime + time.Second)
	if status, _ := enroll(k2, tok2); status != http.StatusUnauthorized {
		t.Fatal("expired invite accepted")
	}
	// The enrolled key of agent a cannot enroll as another agent.
	s.clock.add(-agents.InviteLifetime - time.Second)
	tok3 := s.invite(t, "c.example.org")
	if status, code := enroll(k1, tok3); status != http.StatusUnauthorized {
		t.Fatalf("one key enrolled as two agents: %d %s", status, code)
	}
	// A new invite for an agent that never enrolled ends the old one (D-50).
	tok4 := s.invite(t, "c.example.org")
	if status, _ := enroll(k2, tok3); status != http.StatusUnauthorized {
		t.Fatal("older invite still valid")
	}
	if status, _ := enroll(k2, tok4); status != http.StatusOK {
		t.Fatal("new invite refused")
	}
	if _, err := s.reg.Invite(context.Background(), agents.InviteRequest{Name: "c.example.org", URLs: []string{s.srv.URL}, Actor: "x", Trigger: "x"}); !errors.Is(err, agents.ErrExists) {
		t.Fatal("invite for an enrolled agent")
	}
	for _, name := range []string{"server", "rosdock.example.org", "Upper.example.org", "a_b"} {
		if _, err := s.reg.Invite(context.Background(), agents.InviteRequest{Name: name, Actor: "x", Trigger: "x"}); !errors.Is(err, agents.ErrName) {
			t.Errorf("name %q accepted", name)
		}
	}
}

// M-PROTO-02, M-PROTO-04: the agent accepts only answers signed with the pinned key and meant
// for its own request.
func TestAgentChecksAnswers(t *testing.T) {
	s := newServer(t, 200*time.Millisecond)
	a := startAgent(t, s, s.invite(t, "a.example.org"), "")
	eventually(t, "enrolled", func() bool { return s.info(t, "a.example.org").Collected.After(time.Time{}) })
	a.stop()
	c := a.r.conn
	payload, nonce, _ := protocol.Encode(protocol.TypePollOK, protocol.ServerName, "a.example.org", time.Now(), "", protocol.PollOK{})
	signed, _ := protocol.Seal(s.key, a.r.key.Public(), 0, payload)
	if _, err := c.open(signed, s.key.Public(), "a.example.org", NewNonceForTest(), protocol.MaxPollResponse); !errors.Is(err, ErrAnswer) {
		t.Fatal("answer without reply_to accepted")
	}
	_ = nonce
	reply, _, _ := protocol.Encode(protocol.TypePollOK, protocol.ServerName, "a.example.org", time.Now(), "AAAAAAAAAAAAAAAAAAAAAA", protocol.PollOK{})
	forged, _ := protocol.NewPrivateKey(protocol.NewSeed())
	env, _ := protocol.Seal(forged, a.r.key.Public(), 0, reply)
	if _, err := c.open(env, s.key.Public(), "a.example.org", "AAAAAAAAAAAAAAAAAAAAAA", protocol.MaxPollResponse); !errors.Is(err, ErrAnswer) {
		t.Fatal("answer signed with another key accepted")
	}
	env, _ = protocol.Seal(s.key, a.r.key.Public(), 0, reply)
	if _, err := c.open(env, s.key.Public(), "b.example.org", "AAAAAAAAAAAAAAAAAAAAAA", protocol.MaxPollResponse); !errors.Is(err, ErrAnswer) {
		t.Fatal("answer for another agent accepted")
	}
	if m, err := c.open(env, s.key.Public(), "a.example.org", "AAAAAAAAAAAAAAAAAAAAAA", protocol.MaxPollResponse); err != nil || m.Type != protocol.TypePollOK {
		t.Fatal("valid answer refused")
	}
	old, _, _ := protocol.Encode(protocol.TypePollOK, protocol.ServerName, "a.example.org", time.Now().Add(-10*time.Minute), "AAAAAAAAAAAAAAAAAAAAAA", protocol.PollOK{})
	env, _ = protocol.Seal(s.key, a.r.key.Public(), 0, old)
	if _, err := c.open(env, s.key.Public(), "a.example.org", "AAAAAAAAAAAAAAAAAAAAAA", protocol.MaxPollResponse); !errors.Is(err, ErrAnswer) {
		t.Fatal("old answer accepted")
	}
}

// NewNonceForTest returns a fresh nonce.
func NewNonceForTest() string { return protocol.NewNonce() }

// M-PROTO-08: a certificate the agent does not trust is refused; the private CA or the switch
// make it work.
func TestTLS(t *testing.T) {
	s := newServer(t, 200*time.Millisecond)
	tok := s.invite(t, "a.example.org")
	k, _ := protocol.NewPrivateKey(protocol.NewSeed())
	fp, _ := protocol.ParseInviteToken(tok)
	for _, tc := range []struct {
		name     string
		ca       []byte
		insecure bool
		ok       bool
	}{
		{"system roots only", nil, false, false},
		{"private CA", mustRead(t, s.ca), false, true},
		{"check off", nil, true, true},
	} {
		c, err := newConn(connOptions{URLs: []string{s.srv.URL}, CAPEM: tc.ca, InsecureTLS: tc.insecure, Own: k, Log: slog.New(slog.DiscardHandler)})
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.fetchServerKey(context.Background(), fp.Fingerprint)
		if (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

// 6.23, M-AVAIL-03: an agent without contact turns delayed, then unreachable, with entries in
// the audit log; after a restart of the server agents that were reachable get a grace period.
func TestReachability(t *testing.T) {
	s := newServer(t, 100*time.Millisecond)
	k := enrollRaw(t, s, "a.example.org")
	if s.info(t, "a.example.org").Reach != agents.Connected {
		t.Fatal("not connected after enrollment")
	}
	eventually(t, "delayed", func() bool { return s.info(t, "a.example.org").Reach == agents.Delayed })
	eventually(t, "unreachable", func() bool { return s.info(t, "a.example.org").Reach == agents.Unreachable })
	if s.reg.Counts()[string(agents.Unreachable)] != 1 {
		t.Fatal("not counted")
	}
	eventually(t, "audit entry", func() bool { return contains(s.auditCodes(t), audit.AgentUnreachable) })
	if status, _ := raw(t, s, "/agent/v1/poll", k, protocol.TypePoll, "a.example.org", protocol.Poll{DockerOK: true, Platform: "linux/amd64"}, s.clock.now(), 0); status != http.StatusOK {
		t.Fatal("poll")
	}
	eventually(t, "reachable again", func() bool { return contains(s.auditCodes(t), audit.AgentReachable) })
	// Docker missing: connected, but the socket does not answer.
	if status, _ := raw(t, s, "/agent/v1/poll", k, protocol.TypePoll, "a.example.org", protocol.Poll{DockerOK: false, Platform: "linux/amd64"}, s.clock.now(), 0); status != http.StatusOK {
		t.Fatal("poll")
	}
	if s.info(t, "a.example.org").Reach != agents.DockerMissing {
		t.Fatal("docker missing not shown")
	}
	// A restart of the server: the stored state is connected, the last contact old. Within
	// the grace period the agent is not red.
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE agents SET reach_state = 'connected', last_contact = ? WHERE name = ?`, store.Time(time.Now().Add(-time.Hour)), "a.example.org")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	msgs, _ := commitmsg.Load(web.Locales(), "en")
	r2, err := agents.New(context.Background(), agents.Options{DB: s.db, Audit: s.audit, Repo: s.repo, Msgs: msgs, Key: s.key,
		Log: slog.New(slog.DiscardHandler), PollTimeout: time.Second, StaleAfter: 2 * time.Second, DeadAfter: 4 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if in, _ := r2.Get(context.Background(), "a.example.org"); in.Reach == agents.Unreachable || in.Reach == agents.Delayed {
		t.Fatalf("red right after a restart: %s", in.Reach)
	}
	r2.Close()
}

// M-REPO-04, D-2: a key removed in the remote revokes at once; a changed one waits for a
// person; rejecting writes the accepted key back with a commit (O-9).
func TestTrustFromRemote(t *testing.T) {
	s := newServer(t, 200*time.Millisecond)
	k := enrollRaw(t, s, "a.example.org")
	eventually(t, "key committed", func() bool {
		_, err := s.repo.Head().ReadFile(context.Background(), agents.KeyPath("a.example.org"))
		return err == nil
	})
	head := s.repo.Head()
	evil, _ := protocol.NewPrivateKey(protocol.NewSeed())
	// Simulate an update from the remote that swaps the key.
	upd := repo.Update{From: head.Commit, To: head, Changes: []repo.Diff{{Status: repo.Modified, Path: agents.KeyPath("a.example.org")}}}
	if _, err := s.repo.Commit(context.Background(), repo.Change{Action: "test", Author: "remote", Trigger: "remote",
		Build: func(context.Context, *repo.Snapshot) (repo.Edit, error) {
			return repo.Edit{Write: map[string]repo.File{agents.KeyPath("a.example.org"): {Data: []byte(evil.Public().String() + "\n")}}, Subject: "swap"}, nil
		}}); err != nil {
		t.Fatal(err)
	}
	upd.To = s.repo.Head()
	if err := s.reg.OnRemote(context.Background(), upd); err != nil {
		t.Fatal(err)
	}
	if s.info(t, "a.example.org").KeyID != k.Public().ID().String() {
		t.Fatal("the swapped key took effect without a person")
	}
	if status, _ := raw(t, s, "/agent/v1/poll", evil, protocol.TypePoll, "a.example.org", protocol.Poll{}, s.clock.now(), 0); status != http.StatusUnauthorized {
		t.Fatal("swapped key accepted")
	}
	st, err := s.reg.Trust(context.Background())
	if err != nil || len(st.Pending) != 1 || st.Pending[0].NewKeyID != evil.Public().ID().String() {
		t.Fatalf("pending %+v %v", st, err)
	}
	if err := s.reg.Reject(context.Background(), st.Pending[0].ID, "rosdock-user", "rosdock-user"); err != nil {
		t.Fatal(err)
	}
	b, _ := s.repo.Head().ReadFile(context.Background(), agents.KeyPath("a.example.org"))
	if strings.TrimSpace(string(b)) != k.Public().String() {
		t.Fatal("reject did not restore the accepted key")
	}
	if err := s.reg.Accept(context.Background(), st.Pending[0].ID, "rosdock-user"); !errors.Is(err, agents.ErrDecided) {
		t.Fatal("decided twice")
	}
	// Accepting a change: the new key works, the old one is invalid.
	if err := s.reg.OnRemote(context.Background(), upd); err != nil {
		t.Fatal(err)
	}
	st, _ = s.reg.Trust(context.Background())
	if err := s.reg.Accept(context.Background(), st.Pending[0].ID, "rosdock-user"); err != nil {
		t.Fatal(err)
	}
	if status, _ := raw(t, s, "/agent/v1/poll", evil, protocol.TypePoll, "a.example.org", protocol.Poll{Platform: "linux/amd64"}, s.clock.now(), 0); status != http.StatusOK {
		t.Fatal("accepted key refused")
	}
	if status, _ := raw(t, s, "/agent/v1/poll", k, protocol.TypePoll, "a.example.org", protocol.Poll{}, s.clock.now(), 0); status != http.StatusUnauthorized {
		t.Fatal("old key still valid")
	}
	// A removal in the remote revokes at once.
	if err := s.reg.OnRemote(context.Background(), repo.Update{From: head.Commit, To: s.repo.Head(),
		Changes: []repo.Diff{{Status: repo.Deleted, Path: agents.KeyPath("a.example.org")}}}); err != nil {
		t.Fatal(err)
	}
	if s.info(t, "a.example.org").Reach != agents.Revoked {
		t.Fatal("removal from the remote did not revoke")
	}
	// Reserved names (D-55) never become a pending change, and an old pending change for one
	// cannot be accepted (separate review of A3).
	reserved := []string{agents.KeyPath(protocol.ServerName), agents.KeyPath("rosdock.example.org")}
	if _, err := s.repo.Commit(context.Background(), repo.Change{Action: "test", Author: "remote", Trigger: "remote",
		Build: func(context.Context, *repo.Snapshot) (repo.Edit, error) {
			w := map[string]repo.File{}
			for _, p := range reserved {
				w[p] = repo.File{Data: []byte(evil.Public().String() + "\n")}
			}
			return repo.Edit{Write: w, Subject: "reserved"}, nil
		}}); err != nil {
		t.Fatal(err)
	}
	changes := []repo.Diff{}
	for _, p := range reserved {
		changes = append(changes, repo.Diff{Status: repo.Added, Path: p})
	}
	if err := s.reg.OnRemote(context.Background(), repo.Update{From: head.Commit, To: s.repo.Head(), Changes: changes}); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.reg.Trust(context.Background()); len(st.Pending) != 0 {
		t.Fatalf("a reserved name became a pending change: %+v", st.Pending)
	}
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO pending_trust_changes (id, kind, scope, new, commit_id, detected) VALUES ('old', ?, ?, ?, 'x', '2026-12-12T00:00:00.000Z')`,
			agents.KindAgentKey, protocol.ServerName, evil.Public().String())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.reg.Accept(context.Background(), "old", "rosdock-user"); !errors.Is(err, agents.ErrName) {
		t.Fatalf("a pending change for a reserved name was accepted: %v", err)
	}
	if _, err := s.reg.Get(context.Background(), protocol.ServerName); !errors.Is(err, agents.ErrNotFound) {
		t.Fatal("an agent with a reserved name exists")
	}
}
