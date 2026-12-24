// Package agent runs rosdock-agent: it enrolls with its invite, holds the long poll to the
// server, delivers the state of its host, runs the jobs of the server and writes the
// heartbeat for the container health check (architecture 4, 5, D-33). It opens every connection itself and no port (prompt 3).
package agent

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rosdock/rosdock/internal/agent/health"
	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/dockerapi"
	"github.com/rosdock/rosdock/internal/hostrun"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/metrics"
	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/safefs"
	"github.com/rosdock/rosdock/internal/version"
)

// Timing of the main loop.
const (
	Interval        = 30 * time.Second
	PingTimeout     = 10 * time.Second
	insecureWarning = time.Hour // warnings about insecure settings repeat this often
	requestTimeout  = 60 * time.Second
)

// Pinger is the part of the Docker client the heartbeat needs.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Docker is the part of the Docker client the agent needs: read calls only (prompt 6.18).
type Docker interface {
	Pinger
	hostrun.Docker
}

// Run runs the agent until ctx ends. Errors are logged here; the caller only exits.
func Run(ctx context.Context, cfg *config.Config, log *slog.Logger) error {
	dir, err := safefs.PrivateDir(health.Dir())
	if err != nil {
		log.Error("cannot create the state directory; mount a writable tmpfs at /tmp", logx.KeyArea, "core", "err", err)
		return err
	}
	defer dir.Close()
	socket := cfg.String(config.DockerHostURL)
	docker, err := dockerapi.New(socket)
	if err != nil {
		log.Error("cannot set up the Docker client; check ROSDOCK_DOCKER_HOST_URL", logx.KeyArea, "docker", "err", err)
		return err
	}
	defer docker.Close()
	r, err := newRunner(cfg, log, docker)
	if err != nil {
		return err
	}
	defer r.dd.Close()
	logx.Start(log, "rosdock-agent started",
		logx.KeyArea, "core",
		"version", version.Version,
		"commit", version.Commit,
		"agent", r.state.Name,
		"public_id", r.key.Public().ID().String(),
		"server_fingerprint", r.pinnedFingerprint(),
		"docker", socket,
		"stacks_dir", cfg.String(config.DockerStacksDir),
		"log_level", cfg.String(config.LogLevel),
	)
	if r.state.Name != "" && cfg.Mentioned(config.AgentInviteToken) {
		log.Warn("the agent is enrolled; the invite token is no longer used. Delete its file and remove ROSDOCK_AGENT_INVITE_TOKEN_FILE",
			logx.KeyArea, "config")
	}
	var dockerOK atomic.Bool
	dockerOK.Store(true)
	go Loop(ctx, log, docker, dir, time.Now, Interval, &dockerOK)
	r.dockerOK = &dockerOK
	r.run(ctx)
	log.Info("rosdock-agent stopping", logx.KeyArea, "core")
	return nil
}

// runner is the connection to the server. The poll loop (run) handles settings, resyncs
// and jobs; the collector (package hostrun) delivers the state; jobs run on their own.
type runner struct {
	cfg    *config.Config
	log    *slog.Logger
	docker Docker
	// stacksDir is the folder of the stacks on this host (ROSDOCK_DOCKER_STACKS_DIR).
	stacksDir string
	dd        *dataDir
	key       *protocol.PrivateKey
	state     State
	conn      *conn
	invite    string
	dockerOK  *atomic.Bool
	now       func() time.Time
	sleep     func(context.Context, time.Duration) bool
	jobs      *jobStore

	lastNotice time.Time
	backoff    int
	acks       []string // received jobs not acknowledged yet; only the poll loop touches them

	// Tests shorten these and build the collector again; zero means the server's settings
	// and one second.
	tick        time.Duration
	debounce    time.Duration
	metricsTick time.Duration

	col      *hostrun.Collector // holds the settings of the server, from the first poll.ok on
	buf      *metrics.Buffer    // the measured values until the server has them (D-126); nil without metrics
	met      *hostrun.Metrics   // nil without metrics
	send     *sender            // what the measuring hands to the sending
	jobSlots chan struct{}      // bounds the jobs that run at once
	running  sync.WaitGroup
	busy     *hostrun.Busy // the stacks with a deploy or check running (B2)
	// composeCLI is the Docker CLI with Compose; compose.DockerCLI when "". Tests set another.
	composeCLI string
}

func newRunner(cfg *config.Config, log *slog.Logger, docker Docker) (*runner, error) {
	dd, err := openDataDir(cfg.String(config.CoreDataDir))
	if err != nil {
		log.Error("cannot use the data directory; mount a volume at ROSDOCK_CORE_DATA_DIR", logx.KeyArea, "core", "err", err)
		return nil, err
	}
	fail := func(msg string, err error) (*runner, error) {
		_ = dd.Close()
		log.Error(msg, logx.KeyArea, "core", "err", err)
		return nil, err
	}
	key, created, err := dd.key()
	if err != nil {
		return fail("cannot read the agent's key", err)
	}
	if created {
		log.Info("new key created", logx.KeyArea, "core", "public_id", key.Public().ID().String())
	}
	st, err := dd.state()
	if err != nil {
		return fail("cannot read the agent's state", err)
	}
	if st.Name != "" && names.Agent(st.Name) != nil {
		return fail("the agent's state holds an invalid name", errors.New(StateFile))
	}
	if st.Name == "" && !cfg.IsSet(config.AgentInviteToken) {
		return fail("the agent is not enrolled yet and has no invite: create the agent in the rosdock UI and set ROSDOCK_AGENT_INVITE_TOKEN_FILE",
			errors.New("no invite"))
	}
	var ca []byte
	if cfg.IsSet(config.AgentServerCAFile) {
		ca, err = readSmall(cfg.String(config.AgentServerCAFile))
		if err != nil {
			return fail("cannot read ROSDOCK_AGENT_SERVER_CA_FILE", err)
		}
	}
	c, err := newConn(connOptions{
		URLs: cfg.URLs(config.AgentServerURLs), CAPEM: ca,
		InsecureHTTP: cfg.Bool(config.AgentInsecureHTTP), InsecureTLS: cfg.Bool(config.AgentInsecureTLS),
		Own: key, Log: log.With(logx.KeyArea, "server"),
	})
	if err != nil {
		return fail("cannot set up the connection to the server", err)
	}
	jobs, err := dd.jobs()
	if err != nil {
		return fail("cannot read the agent's jobs", err)
	}
	r := &runner{cfg: cfg, log: log, docker: docker, stacksDir: cfg.String(config.DockerStacksDir), dd: dd, key: key, state: st, conn: c, now: time.Now, sleep: sleepCtx, jobs: jobs,
		jobSlots: make(chan struct{}, hostrun.MaxRunningJobs), busy: &hostrun.Busy{}}
	// What jobs left in run/ (the registry login of a deploy, the files of a check) goes at the
	// start (6.6): a job that was running then is reported as interrupted and not repeated.
	if err := hostrun.CleanRuns(dd.d); err != nil {
		log.Warn("cannot remove the working files of earlier jobs from the data directory", logx.KeyArea, "jobs", "err", err)
	}
	r.col = r.newCollector()
	if r.buf, err = metrics.OpenBuffer(dd.d, bufferHours(st), r.now); err != nil {
		// The metrics are no reason to stop managing the host.
		log.Error("cannot open the buffer of the metrics in the data directory; the agent runs without metrics", logx.KeyArea, "metrics", "err", err)
		r.buf = nil
	}
	r.send = newSender()
	r.met = r.newMetrics()
	if cfg.IsSet(config.AgentInviteToken) {
		r.invite = cfg.String(config.AgentInviteToken)
	}
	if st.ServerKey != "" {
		pk, _ := protocol.ParsePublicKey(st.ServerKey) // checked in state()
		c.setIdentity(pk, st.Name)
	}
	return r, nil
}

func readSmall(path string) ([]byte, error) {
	f, err := os.Open(path) // #nosec G304 -- the operator's own ROSDOCK_AGENT_SERVER_CA_FILE
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, config.MaxFileBytes))
}

func (r *runner) pinnedFingerprint() string {
	if r.state.ServerKey == "" {
		return ""
	}
	pk, err := protocol.ParsePublicKey(r.state.ServerKey)
	if err != nil {
		return ""
	}
	return pk.Fingerprint().String()
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// wait sleeps with growing backoff and full jitter: up to 2 seconds the first time, then up to
// 4, 8 and so on, at most 60 (prompt 3).
func (r *runner) wait(ctx context.Context) bool {
	r.backoff = min(r.backoff+1, 7)
	limit := min(time.Second<<r.backoff, protocol.MaxBackoff)
	return r.sleep(ctx, jitter(limit)+100*time.Millisecond)
}

// jitter returns a random duration below limit. It uses crypto/rand, so that the agent has
// only one source of randomness.
func jitter(limit time.Duration) time.Duration {
	if limit <= 0 {
		return 0
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(limit)))
	if err != nil {
		return limit / 2
	}
	return time.Duration(n.Int64())
}

// run connects until ctx ends.
func (r *runner) run(ctx context.Context) {
	defer r.running.Wait()
	// With the settings of its last run the agent measures before it reaches the server.
	if r.met != nil {
		r.running.Go(func() { r.met.Run(ctx) })
	}
	// Not all agents at once after an outage of the server (prompt 7).
	if !r.sleep(ctx, jitter(protocol.MaxStartDelay)) {
		return
	}
	for r.state.Name == "" {
		if err := r.enroll(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			r.explain(err, "the agent cannot enroll yet")
			if !r.wait(ctx) {
				return
			}
			continue
		}
		r.backoff = 0
	}
	r.lastNotice = r.now()
	r.running.Go(func() { r.col.Run(ctx) })
	if r.met != nil {
		r.running.Go(func() { r.sendMetrics(ctx) })
	}
	r.reportInterrupted(ctx)
	for ctx.Err() == nil {
		r.insecureNotices()
		if err := r.round(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			var rl *RateLimited
			if errors.As(err, &rl) {
				if !r.sleep(ctx, rl.RetryAfter) {
					return
				}
				continue
			}
			r.explain(err, "the connection to the server failed; the agent tries again")
			if !r.wait(ctx) {
				return
			}
			continue
		}
		r.backoff = 0
	}
}

// explain logs an error with what to do about it.
func (r *runner) explain(err error, msg string) {
	var re *RemoteError
	switch {
	case errors.Is(err, ErrUnauthorized):
		r.log.Error("the server does not accept this agent's key: it was revoked or replaced. Create a new invite (replace) and start the agent with an empty data volume",
			logx.KeyArea, "server")
	case errors.As(err, &re) && re.Code == protocol.CodeInviteInvalid:
		r.log.Error("the invite token is unknown, used or expired; create a new invite in the rosdock UI", logx.KeyArea, "server")
	case errors.As(err, &re) && re.Code == protocol.CodeClockSkew:
		r.log.Error("the clock of this host differs from the server's by more than 5 minutes; set up NTP", logx.KeyArea, "server",
			"server_time", re.Params["server_time"])
	case errors.As(err, &re) && re.Code == protocol.CodeSenderMismatch:
		r.log.Error("the server refused a message in another agent's name; this is a bug in rosdock or a tampered agent", logx.KeyArea, "server")
	default:
		r.log.Warn(msg, logx.KeyArea, "server", "err", err)
	}
}

func (r *runner) insecureNotices() {
	if r.now().Sub(r.lastNotice) < insecureWarning {
		return
	}
	r.lastNotice = r.now()
	for _, n := range r.cfg.Notices() {
		if n.Code == "config.agent_insecure_http" || n.Code == "config.agent_insecure_tls" {
			r.log.Warn(n.Text, logx.KeyArea, "config")
		}
	}
}

// enroll pins the server key from the invite's fingerprint and enrolls (architecture 5.6).
func (r *runner) enroll(ctx context.Context) error {
	tok, err := protocol.ParseInviteToken(r.invite)
	if err != nil {
		return err
	}
	var server *protocol.PublicKey
	if r.state.ServerKey != "" {
		server, _ = protocol.ParsePublicKey(r.state.ServerKey)
		if server.Fingerprint() != tok.Fingerprint {
			return errors.New("the invite is for another server key than the pinned one; use an invite of this server, or an empty data volume")
		}
	} else {
		if server, err = r.conn.fetchServerKey(ctx, tok.Fingerprint); err != nil {
			return err
		}
		// Pinned before the key is used (architecture 5.6).
		r.state.ServerKey = server.String()
		if err := r.dd.saveState(r.state); err != nil {
			return err
		}
		r.log.Info("server key pinned", logx.KeyArea, "server", "fingerprint", server.Fingerprint().String())
	}
	r.conn.setIdentity(server, "")
	var ok protocol.EnrollOK
	err = r.conn.exchange(ctx, "/agent/v1/enroll", protocol.TypeEnroll, protocol.Enroll{
		InviteToken: r.invite, PublicKey: r.key.Public().String(), Version: version.Version, Platform: hostrun.Platform(),
	}, false, requestTimeout, &ok)
	if err != nil {
		return err
	}
	if names.Agent(ok.Agent) != nil || ok.KeyID != r.key.Public().ID().String() {
		return ErrAnswer
	}
	r.state.Name, r.state.Enrolled, r.state.PollTimeoutSeconds = ok.Agent, r.now().UTC(), ok.PollTimeoutSeconds
	if err := r.dd.saveState(r.state); err != nil {
		return err
	}
	r.conn.setIdentity(server, ok.Agent)
	r.log.Info("enrolled", logx.KeyArea, "server", "agent", ok.Agent)
	return nil
}

// round holds one long poll: it sends the acknowledgements and the state reached, and
// takes settings, resync requests and jobs from the answer.
func (r *runner) round(ctx context.Context) error {
	timeout := time.Duration(r.state.PollTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = protocol.DefaultPollTimeout
	}
	acks := r.acks[:min(len(r.acks), protocol.MaxAcks)]
	ref := r.col.Ref()
	settings := ""
	if s, _ := r.col.Current(); s != nil {
		settings = s.Version
	}
	var ok protocol.PollOK
	err := r.conn.exchange(ctx, "/agent/v1/poll", protocol.TypePoll, protocol.Poll{
		Version: version.Version, Platform: hostrun.Platform(), ServerURL: r.conn.inUse(), DockerOK: r.dockerOK.Load(),
		State: ref, Acks: acks, Settings: settings, Metrics: r.met != nil, Deploy: hostrun.DeployState(r.stacksDir),
		Watch: true,
	}, false, timeout+protocol.ClientTimeoutExtra, &ok)
	if err != nil {
		return err
	}
	if ok.Check() != nil {
		return ErrAnswer
	}
	r.acks = r.acks[len(acks):]
	if ok.PollTimeoutSeconds > 0 && ok.PollTimeoutSeconds != r.state.PollTimeoutSeconds {
		r.state.PollTimeoutSeconds = ok.PollTimeoutSeconds
		_ = r.dd.saveState(r.state)
	}
	if ok.Settings != nil {
		r.applySettings(*ok.Settings)
	}
	r.send.setBackfill(ok.MetricsBackfill)
	if ok.ResyncState {
		r.col.Resync(ref.Epoch) // a full state delivered while the poll was open answers it already
	}
	r.receiveJobs(ctx, ok.Jobs)
	return nil
}

// applySettings takes the settings of the server (D-80); a change of the patterns makes
// the collector send everything again, hidden by the new rules.
func (r *runner) applySettings(s protocol.Settings) {
	prev, _ := r.col.Current()
	if r.col.SetSettings(s) && prev != nil {
		r.log.Info("new settings from the server", logx.KeyArea, "server", "collect_interval_seconds", s.CollectIntervalSeconds,
			"disk_usage_interval_seconds", s.DiskUsageIntervalSeconds, "redact_patterns", len(s.RedactPatterns),
			"metrics_interval_seconds", s.MetricsIntervalSeconds, "metrics_buffer_hours", s.MetricsBufferHours)
	}
	r.applyMetrics(s)
}

// Loop pings Docker every interval and writes the heartbeat, until ctx ends. status, if not
// nil, holds whether Docker answered last.
func Loop(ctx context.Context, log *slog.Logger, docker Pinger, dir *safefs.Dir, now func() time.Time, interval time.Duration, status *atomic.Bool) {
	dlog := log.With(logx.KeyArea, "docker")
	hlog := log.With(logx.KeyArea, "health")
	t := time.NewTicker(interval)
	defer t.Stop()
	dockerOK := true // the first failure is an error, the first success says nothing
	for {
		start := now()
		pctx, cancel := context.WithTimeout(ctx, PingTimeout)
		err := docker.Ping(pctx)
		cancel()
		if ctx.Err() != nil {
			return
		}
		switch {
		case err != nil:
			dlog.Error("Docker does not answer; check that the Docker socket is mounted and the daemon runs", "err", err)
		case !dockerOK:
			dlog.Info("Docker answers again")
		default:
			dlog.Debug("Docker answers", "duration", now().Sub(start))
		}
		dockerOK = err == nil
		if status != nil {
			status.Store(dockerOK)
		}
		if err := health.Write(dir, health.Heartbeat{Time: now(), DockerOK: dockerOK}); err != nil {
			hlog.Error("cannot write the heartbeat; check that /tmp is a writable tmpfs", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Healthcheck reports whether the agent in this container is healthy.
func Healthcheck(now time.Time) error {
	dir, err := safefs.PrivateDir(health.Dir())
	if err != nil {
		return err
	}
	defer dir.Close()
	return health.Check(dir, now)
}
