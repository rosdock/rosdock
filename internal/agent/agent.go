// Package agent runs rosdock-agent: it enrolls with its invite, holds the long poll to the
// server, delivers the state of its host and writes the heartbeat for the container health
// check (architecture 4, 5, D-33). It opens every connection itself and no port (prompt 3).
package agent

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rosdock/rosdock/internal/agent/health"
	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/dockerapi"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/safefs"
	"github.com/rosdock/rosdock/internal/version"
)

// Timing of the main loop.
const (
	Interval        = 30 * time.Second
	PingTimeout     = 10 * time.Second
	HostRefresh     = 5 * time.Minute // how often the host data is read again
	insecureWarning = time.Hour       // warnings about insecure settings repeat this often
	requestTimeout  = 60 * time.Second
)

// Pinger is the part of the Docker client the heartbeat needs.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Docker is the part of the Docker client the agent needs.
type Docker interface {
	Pinger
	Host(ctx context.Context) (dockerapi.HostInfo, error)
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

// runner is the connection to the server.
type runner struct {
	cfg      *config.Config
	log      *slog.Logger
	docker   Docker
	dd       *dataDir
	key      *protocol.PrivateKey
	state    State
	conn     *conn
	invite   string
	dockerOK *atomic.Bool
	now      func() time.Time
	sleep    func(context.Context, time.Duration) bool

	epoch       string
	seq         uint64
	host        *protocol.Host
	hostRead    time.Time
	hostRefresh time.Duration
	needFull    bool
	lastNotice  time.Time
	backoff     int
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
	r := &runner{cfg: cfg, log: log, docker: docker, dd: dd, key: key, state: st, conn: c, now: time.Now, sleep: sleepCtx, needFull: true,
		hostRefresh: HostRefresh}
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
		InviteToken: r.invite, PublicKey: r.key.Public().String(), Version: version.Version, Platform: platform(),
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

// round delivers the state if needed and holds one long poll.
func (r *runner) round(ctx context.Context) error {
	if err := r.refreshHost(ctx); err != nil {
		return err
	}
	if r.needFull {
		if err := r.deliver(ctx, true); err != nil {
			return err
		}
	}
	timeout := time.Duration(r.state.PollTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = protocol.DefaultPollTimeout
	}
	var ok protocol.PollOK
	err := r.conn.exchange(ctx, "/agent/v1/poll", protocol.TypePoll, protocol.Poll{
		Version: version.Version, Platform: platform(), ServerURL: r.conn.inUse(), DockerOK: r.dockerOK.Load(),
		State: protocol.StateRef{Epoch: r.epoch, Seq: r.seq},
	}, false, timeout+protocol.ClientTimeoutExtra, &ok)
	if err != nil {
		return err
	}
	if ok.PollTimeoutSeconds > 0 && ok.PollTimeoutSeconds != r.state.PollTimeoutSeconds {
		r.state.PollTimeoutSeconds = ok.PollTimeoutSeconds
		_ = r.dd.saveState(r.state)
	}
	if ok.ResyncState {
		r.needFull = true
	}
	return nil
}

// refreshHost reads the host data every HostRefresh and sends a change as a delta.
func (r *runner) refreshHost(ctx context.Context) error {
	if !r.hostRead.IsZero() && r.now().Sub(r.hostRead) < r.hostRefresh {
		return nil
	}
	hctx, cancel := context.WithTimeout(ctx, PingTimeout)
	h, err := r.docker.Host(hctx)
	cancel()
	r.hostRead = r.now()
	if err != nil {
		r.log.Warn("cannot read the host data from Docker", logx.KeyArea, "docker", "err", err)
		return nil
	}
	next := hostOf(h)
	if r.host != nil && sameHost(r.host, next) {
		return nil
	}
	r.host = next
	if r.needFull || r.epoch == "" {
		r.needFull = true
		return nil
	}
	if err := r.deliver(ctx, false); err != nil {
		// The change may not have arrived, and the next read finds nothing new: the next
		// round sends the whole state.
		r.needFull = true
		return err
	}
	return nil
}

// deliver sends the state: a full one with a new epoch, or the change to the last one.
func (r *runner) deliver(ctx context.Context, full bool) error {
	if r.host == nil {
		return nil // nothing read yet; the next round tries again
	}
	s := protocol.State{Collected: protocol.FormatTime(r.now())}
	if full {
		s.Mode, s.Epoch, s.Seq = protocol.StateFull, protocol.NewEpoch(), 1
		s.Objects = &protocol.StateObjects{Host: r.host}
	} else {
		s.Mode, s.Epoch, s.BaseSeq, s.Seq = protocol.StateDelta, r.epoch, r.seq, r.seq+1
		s.Upsert = &protocol.StateObjects{Host: r.host}
	}
	var ok protocol.StateOK
	if err := r.conn.exchange(ctx, "/agent/v1/state", protocol.TypeState, s, true, requestTimeout, &ok); err != nil {
		return err
	}
	if ok.Resync {
		r.needFull = true
		return nil
	}
	r.epoch, r.seq, r.needFull = s.Epoch, s.Seq, false
	return nil
}

// hostOf turns Docker's answer into the protocol's host object; texts are cut and made
// printable, so that a strange daemon cannot make the server refuse the delivery.
func hostOf(h dockerapi.HostInfo) *protocol.Host {
	return &protocol.Host{
		Name: text(h.Name), OperatingSystem: text(h.OperatingSystem), OSType: text(h.OSType),
		KernelVersion: text(h.KernelVersion), Architecture: text(h.Architecture),
		CPUs: max(h.CPUs, 0), MemoryBytes: max(h.MemoryBytes, 0),
		DockerVersion: text(h.DockerVersion), APIVersion: text(h.APIVersion), SystemTime: text(h.SystemTime),
	}
}

// sameHost compares host data without the clock: only the UTC offset of SystemTime counts.
func sameHost(a, b *protocol.Host) bool {
	x, y := *a, *b
	x.SystemTime, y.SystemTime = offset(x.SystemTime), offset(y.SystemTime)
	return x == y
}

func offset(t string) string {
	p, err := time.Parse(time.RFC3339Nano, t)
	if err != nil {
		return t
	}
	return p.Format("-07:00")
}

func text(s string) string {
	out := make([]rune, 0, len(s))
	for _, c := range s {
		if len(string(out)) >= 250 {
			break
		}
		if c < 0x20 || c == 0x7f || (c >= 0x80 && c < 0xa0) || c == '\u200b' || c == '\ufeff' {
			c = '?'
		}
		out = append(out, c)
	}
	return string(out)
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

// platform is the platform of this build, as in linux/arm/v7 (prompt 4.1).
func platform() string {
	p := runtime.GOOS + "/" + runtime.GOARCH
	if runtime.GOARCH != "arm" {
		return p
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "GOARM" && s.Value != "" {
				return p + "/v" + strings.SplitN(s.Value, ",", 2)[0]
			}
		}
	}
	return p + "/v7"
}
