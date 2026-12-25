// Package agents is the server's side of the agents (prompt 5.3, 5.4, 6.12, 6.23,
// architecture 5): invites and enrollment, the long poll, state deliveries, reachability,
// revocation, replacement, muting, and the trust state of the agent keys with the changes
// that come from the Git remote (architecture 6.3).
//
// The server's own host (ROSDOCK_CORE_HOST_NAME) is collected and runs its jobs in-process,
// with the code of the agent (package hostrun, local.go). Its state and jobs live next to
// those of the agents; it has no key, no invite and no long poll.
//
// The database holds the accepted key of every agent; _agents/<agent>.pub in the
// repository mirrors it. Every commit of this package writes the current accepted state,
// whatever action caused it, so that repository and database agree in any order of commits.
package agents

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rosdock/rosdock/internal/hostrun"
	"github.com/rosdock/rosdock/internal/ids"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/safefs"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/commitmsg"
	"github.com/rosdock/rosdock/internal/server/leaks"
	"github.com/rosdock/rosdock/internal/server/metricsdb"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/store"
)

// Reach is the reachability of an agent (prompt 6.23).
type Reach string

// The states of 6.23, plus revoked.
const (
	Never         Reach = "never"          // created, invite not used, or never heard of
	Connected     Reach = "connected"      // contact within ROSDOCK_AGENT_STALE_AFTER_SECONDS
	Delayed       Reach = "delayed"        // older, but within ROSDOCK_AGENT_DEAD_AFTER_SECONDS
	Unreachable   Reach = "unreachable"    // older than that
	DockerMissing Reach = "docker_missing" // connected, but the Docker socket does not answer
	Revoked       Reach = "revoked"        // its key was revoked; it needs a new invite
)

// reachTick is how often reachability is evaluated.
const reachTick = 2 * time.Second

// Options for New.
type Options struct {
	DB       *store.DB
	Audit    *audit.Log
	Repo     *repo.Repo
	Msgs     *commitmsg.Messages
	Key      *protocol.PrivateKey
	Log      *slog.Logger
	HostName string // ROSDOCK_CORE_HOST_NAME: reserved, the server's own host
	// Docker is the Docker client of the server's own host. With it, the server collects
	// that host and runs its jobs in-process (RunLocal); nil leaves the host out.
	Docker hostrun.Docker
	// StacksDir is the stacks directory of the server's own host (ROSDOCK_DOCKER_STACKS_DIR).
	StacksDir string
	// ScanStacks lets the server ask every host for the files of its stacks on its own; without
	// it they are only read on demand.
	ScanStacks  bool
	DefaultURLs []string // the server addresses for invites
	PollTimeout time.Duration
	StaleAfter  time.Duration
	DeadAfter   time.Duration
	// CollectInterval and DiskUsageInterval go to every agent with its settings (D-80).
	CollectInterval   time.Duration
	DiskUsageInterval time.Duration
	// Metrics keeps the metrics (D-174); nil: a server without them, no agent measures.
	// MetricsInterval and MetricsBufferHours go with the settings to every agent that polls
	// with metrics: true, and to the own host.
	Metrics            *metricsdb.Store
	MetricsInterval    time.Duration
	MetricsBufferHours int
	// MetricsRounds is how many current rounds of metrics an agent may send per
	// MetricsInterval (2 when zero); only tests, whose agents measure faster, set more.
	MetricsRounds int
	// SnapshotEvery is the longest a delivered state waits before it is written to the
	// database; the state in memory is always current. Default 10 seconds.
	SnapshotEvery time.Duration
	// JobRetentionDays is how long ended jobs stay in the database; 0 keeps them
	// (ROSDOCK_AUDIT_RETENTION_DAYS: an audit entry names its job).
	JobRetentionDays int
	// HistoryRetentionDays is how long starts and stops of containers are kept
	// (ROSDOCK_CORE_METRICS_RETENTION_DAYS, D-78); 0 means 7.
	HistoryRetentionDays int
	Trusted              []netip.Prefix // ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS, for client addresses
	Version              string
	Now                  func() time.Time
	// OnChange is called after a change of an agent that the UI shows, with "" for a change
	// that may concern every agent. It must not block.
	OnChange func(agent string)
	// OnFresh is called when the data of a host turned out to be still true after a while
	// without a change (the age of the data), so that open pages show it; nothing else
	// changed. It must not block.
	OnFresh func(agent string)
	// OnJob is called when a deploy changed: its status, or a new part of its log, at most once
	// a second (7.5). It must not block.
	OnJob func(JobEvent)
	// Adopt is what taking over stacks needs (D-161).
	Adopt AdoptOptions
	// Deploy is what deploying needs (B2).
	Deploy DeployOptions
	// Data is the data directory of the server (ROSDOCK_CORE_DATA_DIR) and DataPath its path:
	// the logs of jobs (jobs/), and for the own host the manifests and working files of its
	// deploys (manifests/, run/). Without them the own host takes no deploy and logs are not kept.
	Data     *safefs.Dir
	DataPath string
	// DockerHost is the address of Docker for Compose on the own host (ROSDOCK_DOCKER_HOST_URL).
	DockerHost string
}

// Registry knows every agent.
type Registry struct {
	o     Options
	log   *slog.Logger
	start time.Time

	mu     sync.Mutex
	byName map[string]*agent
	byKey  map[protocol.KeyID]*agent
	config *rosdockyml.Config
	jobs   map[string]*job // open jobs, and ended ones until their result is fetched

	nonces   *nonceCache
	failures *failureLimit
	throttle *throttle
	loader   configLoader
	stop     chan struct{}
	stopOnce sync.Once
	commits  sync.WaitGroup

	// The server's own host; nil without Options.Docker. It is not in byName: the actions on
	// agents (invite, revoke, replace, mute, trust) do not apply to it.
	local     *agent
	collector *hostrun.Collector
	metrics   *hostrun.Metrics // of the own host; nil without Options.Metrics
	// metricSlots bounds the deliveries of metrics stored at once (metricsWriters).
	metricSlots chan struct{}
	backfilling int // agents that backfill metrics now, counted every reachTick
	// downtimeRecorded: the start marked the downtime before it, so Close may stamp; a server
	// stopped before that keeps the old stamp, and the next start marks from it.
	downtimeRecorded atomic.Bool
	localSlots       chan struct{} // bounds its jobs that run at once
	renders          chan struct{} // bounds the payloads rendered at once
	logReads         chan struct{} // bounds the logs read at once for the browser
	// unrecorded are stacks (host/stack) whose last deploy could not be recorded, with the time
	// that deploy was queued (store.Time): until a deploy queued after it is recorded, every
	// access of the next counts as new (D-176). Guarded by mu.
	unrecorded map[string]string
	// reservedHook, only in tests, runs when Deploy has reserved the stack for a job.
	reservedHook func(j *job)
	// leakCheck, only in tests, stands in for gitleaks when the editor saves.
	leakCheck  func(ctx context.Context, files []leaks.File) ([]leaks.Leak, error)
	localJobs  sync.WaitGroup  // its running jobs; Close waits for them
	stopCtx    context.Context // ends with Close
	cancelStop context.CancelFunc
	closed     bool         // guarded by mu: no new jobs for the own host
	queue      []*job       // deploys in the order they came, until they end (D-175); guarded by mu
	localBusy  hostrun.Busy // the stacks of the own host with a deploy or check running
}

// agent is the state of one agent in memory. Fields are guarded by Registry.mu.
type agent struct {
	name      string
	created   time.Time
	createdBy string
	key       *protocol.PublicKey
	enrolled  time.Time
	revoked   time.Time

	reach       Reach // as last recorded
	reachSince  time.Time
	lastContact time.Time
	polls       int     // open long polls
	waiter      *waiter // the current open poll

	serverURL, version, platform string
	dockerOK, dockerKnown        bool
	clockSkew                    time.Duration // non-zero while off by more than 5 minutes
	warningCode                  string
	warningTime                  time.Time

	epoch     string
	seq       uint64
	collected time.Time
	told      time.Time              // the time of the data that open pages last heard of
	objects   *protocol.StateObjects // the last state; never changed in place, replaced as a whole
	dirty     bool                   // objects not written to the database yet
	stacks    stackScan              // the files of its stacks (D-150)
	settings  string                 // version of the settings the agent reported in its last poll
	metrics   bool                   // it polled with metrics: true, so it takes their settings
	deploy    string                 // whether it can deploy, from its last poll (D-184); "" before B2
	watch     bool                   // it watches after a deploy, from its last poll (D-187)

	liveBucket, backfillBucket bucket    // deliveries of metrics: the current round, from the buffer
	backfilled                 time.Time // the last delivery of metrics from its buffer
	sendingMetrics             bool      // a delivery of metrics of it is being stored

	jobs []*job // open jobs of this agent, in the order they were created

	bucket bucket
}

// New loads the agents from the database. The grace period of 6.23 starts now: agents that
// were reachable before count as in contact at the start, so that a restart of the server
// does not turn them red.
func New(ctx context.Context, o Options) (*Registry, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.SnapshotEvery <= 0 {
		o.SnapshotEvery = 10 * time.Second
	}
	if o.MetricsInterval <= 0 {
		o.MetricsInterval = time.Minute
	}
	if o.MetricsBufferHours <= 0 {
		o.MetricsBufferHours = 24
	}
	if o.MetricsRounds <= 0 {
		o.MetricsRounds = 2
	}
	if o.CollectInterval <= 0 {
		o.CollectInterval = 30 * time.Second
	}
	if o.DiskUsageInterval <= 0 {
		o.DiskUsageInterval = time.Hour
	}
	r := &Registry{
		o: o, log: o.Log.With(logx.KeyArea, "agents"), start: o.Now(),
		byName: map[string]*agent{}, byKey: map[protocol.KeyID]*agent{}, config: rosdockyml.Empty(), jobs: map[string]*job{},
		nonces: newNonceCache(), failures: newFailureLimit(), throttle: newThrottle(), stop: make(chan struct{}), renders: make(chan struct{}, maxRenders),
		logReads: make(chan struct{}, maxLogReads), unrecorded: map[string]string{},
		loader: configLoader{dirty: make(chan struct{}, 1)}, metricSlots: make(chan struct{}, metricsWriters),
	}
	r.stopCtx, r.cancelStop = context.WithCancel(context.Background())
	if o.Docker != nil && o.HostName != "" {
		r.newLocal()
	}
	rows, err := o.DB.Read().QueryContext(ctx, `SELECT name, created, created_by, public_key, enrolled, revoked,
		reach_state, reach_since, last_contact, server_url, version, platform, docker_ok, clock_skew_ms, warning_code, warning_time
		FROM agents`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a agent
		var created, reach string
		var key, enrolled, revoked, since, contact, url, version, platform, wcode, wtime sql.NullString
		var docker, skew sql.NullInt64
		if err := rows.Scan(&a.name, &created, &a.createdBy, &key, &enrolled, &revoked, &reach, &since, &contact,
			&url, &version, &platform, &docker, &skew, &wcode, &wtime); err != nil {
			return nil, err
		}
		a.created = parseTime(created)
		if key.Valid {
			pk, err := protocol.ParsePublicKey(key.String)
			if err != nil {
				return nil, fmt.Errorf("agents: stored key of %s: %w", a.name, err)
			}
			a.key = pk
			r.byKey[pk.ID()] = &a
		}
		a.enrolled, a.revoked = parseTime(enrolled.String), parseTime(revoked.String)
		a.reach, a.reachSince, a.lastContact = Reach(reach), parseTime(since.String), parseTime(contact.String)
		a.serverURL, a.version, a.platform = url.String, version.String, platform.String
		a.dockerOK, a.dockerKnown = docker.Int64 == 1, docker.Valid
		a.clockSkew = time.Duration(skew.Int64) * time.Millisecond
		a.warningCode, a.warningTime = wcode.String, parseTime(wtime.String)
		switch a.reach {
		case Connected, Delayed, DockerMissing:
			if a.lastContact.Before(r.start) {
				a.lastContact = r.start
			}
		}
		r.byName[a.name] = &a
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := r.loadSnapshots(ctx); err != nil {
		return nil, err
	}
	if err := r.loadJobs(ctx); err != nil {
		return nil, err
	}
	if err := r.prepareLogs(ctx); err != nil {
		return nil, fmt.Errorf("the logs of jobs in the data directory: %w", err)
	}
	if o.Data != nil {
		// What the deploys of the own host left in run/ goes at the start (6.5).
		if err := hostrun.CleanRuns(o.Data); err != nil {
			return nil, fmt.Errorf("the working files of jobs in the data directory: %w", err)
		}
	}
	return r, nil
}

func parseTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := store.ParseTime(s)
	if err != nil {
		return time.Time{}
	}
	return t
}

func dbTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return store.Time(t)
}

// Close answers every open poll, writes the states not yet stored and waits for commits in
// flight.
func (r *Registry) Close() {
	r.stopOnce.Do(func() {
		r.mu.Lock()
		r.closed = true
		r.mu.Unlock()
		close(r.stop)
		r.cancelStop()
		r.localJobs.Wait()
		r.flushSnapshots(context.Background())
		if r.downtimeRecorded.Load() {
			r.stampAlive(context.Background(), r.o.Now())
		}
	})
	r.commits.Wait()
}

// SetConfig sets the settings from the repository (sites, mutes, redact_patterns). An
// agent whose settings change gets them at once.
func (r *Registry) SetConfig(c *rosdockyml.Config) {
	r.mu.Lock()
	r.config = c
	var wake []*waiter
	for _, a := range r.byName {
		if a.waiter != nil && a.settings != r.settingsFor(a.name).Version {
			wake = append(wake, a.waiter)
		}
	}
	r.mu.Unlock()
	for _, w := range wake {
		w.send(sigWake)
	}
	if r.collector != nil {
		r.collector.SetSettings(r.Settings(r.local.name))
	}
	r.changed("")
}

// Settings returns the settings the agent gets with every poll.ok (D-80).
func (r *Registry) Settings(name string) protocol.Settings {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.settingsFor(name)
}

// settingsFor returns the settings of an agent (D-80). Callers hold r.mu.
func (r *Registry) settingsFor(name string) protocol.Settings {
	s := protocol.Settings{
		CollectIntervalSeconds:   int(r.o.CollectInterval / time.Second),
		DiskUsageIntervalSeconds: int(r.o.DiskUsageInterval / time.Second),
		RedactPatterns:           r.config.RedactPatterns(name),
	}
	// Both sides refuse unknown members: only an agent that told it measures gets the
	// metrics settings (D-174); an older one gets the settings as before.
	if a := r.host(name); r.o.Metrics != nil && a != nil && (a.metrics || a == r.local) {
		s.MetricsIntervalSeconds = int(r.o.MetricsInterval / time.Second)
		s.MetricsBufferHours = r.o.MetricsBufferHours
	}
	return s.WithVersion()
}

// Config returns the settings from the repository.
func (r *Registry) Config() *rosdockyml.Config {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.config
}

// ServerKey returns the server's public key.
func (r *Registry) ServerKey() *protocol.PublicKey {
	return r.o.Key.Public()
}

// writeFailed logs a failed write of the database, unless ctx ended: a write that the
// shutdown of the server cut off is no error.
func (r *Registry) writeFailed(ctx context.Context, msg string, args ...any) {
	if ctx.Err() != nil {
		return
	}
	r.log.Error(msg, args...)
}

func (r *Registry) changed(name string) {
	if r.o.OnChange != nil {
		r.o.OnChange(name)
	}
}

// reachOf computes the reachability at now. Callers hold r.mu.
func (r *Registry) reachOf(a *agent, now time.Time) Reach {
	if a.key == nil {
		if !a.revoked.IsZero() {
			return Revoked
		}
		return Never
	}
	if a.lastContact.IsZero() {
		return Never
	}
	age := now.Sub(a.lastContact)
	if a.polls > 0 {
		age = 0 // an open long poll is a live connection
	}
	switch {
	case age < r.o.StaleAfter:
		if a.dockerKnown && !a.dockerOK {
			return DockerMissing
		}
		return Connected
	case age < r.o.DeadAfter:
		return Delayed
	}
	return Unreachable
}

// contact records a verified message of a (prompt 6.23: every long poll counts). Callers
// hold r.mu.
func (r *Registry) contact(a *agent, now time.Time) {
	a.lastContact = now
}

// Run evaluates reachability until ctx ends: a change is written to the database, recorded
// in the audit log with the length of the outage, and shown in the UI. It also ends expired
// jobs, writes delivered states, stamps the time the server runs at and removes old jobs once
// a day; at its start it marks the downtime of the server as unknown (D-126 (5)).
func (r *Registry) Run(ctx context.Context) {
	t := time.NewTicker(reachTick)
	defer t.Stop()
	r.recordDowntime(ctx)
	r.cleanJobs(ctx)
	r.cleanHistory(ctx)
	lastFlush, lastClean, lastAlive := r.o.Now(), r.o.Now(), r.o.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.evaluate(ctx)
			r.countBackfill(r.o.Now())
			r.expireJobs(ctx)
			r.scanDue(ctx)
			now := r.o.Now()
			if now.Sub(lastFlush) >= r.o.SnapshotEvery {
				r.flushSnapshots(ctx)
				lastFlush = now
			}
			if now.Sub(lastAlive) >= aliveEvery {
				r.stampAlive(ctx, now)
				lastAlive = now
			}
			if now.Sub(lastClean) >= 24*time.Hour {
				r.cleanJobs(ctx)
				r.cleanHistory(ctx)
				lastClean = now
			}
		}
	}
}

// lookupJobsKept is how long ended jobs of the DNS check by the agents stay at least (D-171),
// at most a day more, as cleanJobs runs once a day: a check
// makes some every interval and changes nothing, so they do not wait for JobRetentionDays.
const lookupJobsKept = 24 * time.Hour

// cleanJobs removes ended jobs older than JobRetentionDays, and ended jobs of the DNS check
// older than lookupJobsKept, also when JobRetentionDays keeps all others.
func (r *Registry) cleanJobs(ctx context.Context) {
	now := r.o.Now()
	var logs []string
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM jobs WHERE kind = ? AND finished IS NOT NULL AND finished < ?`,
			protocol.KindDNSLookup, store.Time(now.Add(-lookupJobsKept))); err != nil {
			return err
		}
		if r.o.JobRetentionDays <= 0 {
			return nil
		}
		before := store.Time(now.AddDate(0, 0, -r.o.JobRetentionDays))
		rows, err := tx.Query(`SELECT log_file FROM jobs WHERE finished IS NOT NULL AND finished < ? AND log_file IS NOT NULL`, before)
		if err != nil {
			return err
		}
		for rows.Next() {
			var f string
			if rows.Scan(&f) == nil {
				logs = append(logs, f)
			}
		}
		if err := rows.Close(); err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM jobs WHERE finished IS NOT NULL AND finished < ?`, before)
		return err
	}); err != nil {
		r.writeFailed(ctx, "cannot remove old jobs; check the data directory", "err", err)
		return
	}
	// The logs go with their jobs: an audit entry names the job, and its log is kept as long.
	for _, f := range logs {
		name, ok := strings.CutPrefix(f, JobsDir+"/")
		id := strings.TrimSuffix(strings.TrimSuffix(name, ".gz"), ".log")
		if r.o.Data == nil || !ok || !ids.Valid(id) || (name != id+".log" && name != id+".log.gz") {
			continue // only the names the server gives
		}
		if err := r.o.Data.Remove(f); err != nil && !errors.Is(err, fs.ErrNotExist) {
			r.log.Warn("cannot remove the log of an old job", "file", f, "err", err)
		}
	}
}

type transition struct {
	name        string
	from, to    Reach
	since       time.Time // start of the old state
	lastContact time.Time
	muted       bool
}

func (r *Registry) evaluate(ctx context.Context) {
	now := r.o.Now()
	var changes []transition
	r.mu.Lock()
	for _, a := range r.byName {
		to := r.reachOf(a, now)
		if to == a.reach {
			continue
		}
		mute, muted := r.config.Mutes[a.name]
		changes = append(changes, transition{name: a.name, from: a.reach, to: to, since: a.reachSince, lastContact: a.lastContact,
			muted: muted && mute.Active(now)})
		a.reach, a.reachSince = to, now
	}
	r.mu.Unlock()
	sort.Slice(changes, func(i, j int) bool { return changes[i].name < changes[j].name })
	for _, c := range changes {
		err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
			if _, err := tx.Exec(`UPDATE agents SET reach_state = ?, reach_since = ?, last_contact = ? WHERE name = ?`,
				string(c.to), store.Time(now), dbTime(c.lastContact), c.name); err != nil {
				return err
			}
			return gapTx(tx, c, now) // D-78: the time without contact is unknown
		})
		if err != nil {
			r.writeFailed(ctx, "cannot store the reachability of an agent; check the data directory", "agent", c.name, "err", err)
		}
		r.recordTransition(ctx, c, now)
		r.changed(c.name)
	}
}

func (r *Registry) recordTransition(ctx context.Context, c transition, now time.Time) {
	switch {
	case c.to == Unreachable:
		level := audit.Warn
		if c.muted {
			level = audit.Info
		}
		r.log.Warn("an agent is not reachable; check the host and its network", "agent", c.name, "last_contact", c.lastContact, "muted", c.muted)
		_ = r.o.Audit.Record(ctx, audit.Entry{Level: level, Code: audit.AgentUnreachable, Agent: c.name, Actor: audit.ActorBot, Result: audit.Failed,
			Params: map[string]string{"since": store.Time(c.lastContact)}})
	case c.from == Unreachable && (c.to == Connected || c.to == DockerMissing || c.to == Delayed):
		secs := int(now.Sub(c.since).Seconds())
		r.log.Info("an agent is reachable again", "agent", c.name, "seconds", secs)
		_ = r.o.Audit.Record(ctx, audit.Entry{Level: audit.Info, Code: audit.AgentReachable, Agent: c.name, Actor: audit.ActorBot, Result: audit.OK,
			Params: map[string]string{"seconds": strconv.Itoa(secs)}})
	}
}

// Counts returns the number of agents per reachability, for the navigation and for
// monitoring (GET /api/v1/health/agents). Muted agents are counted as muted, not as
// unreachable.
func (r *Registry) Counts() map[string]int {
	now := r.o.Now()
	out := map[string]int{string(Never): 0, string(Connected): 0, string(Delayed): 0, string(Unreachable): 0,
		string(DockerMissing): 0, string(Revoked): 0, "muted": 0}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.byName {
		reach := r.reachOf(a, now)
		if m, ok := r.config.Mutes[a.name]; ok && m.Active(now) && reach != Connected {
			out["muted"]++
			continue
		}
		out[string(reach)]++
	}
	return out
}

// Info is what the UI and the machine API show about an agent.
type Info struct {
	Name        string           `json:"name"`
	Site        string           `json:"site,omitempty"`
	ScopeSite   string           `json:"-"` // the site for the scope of machine tokens (D-98)
	Reach       Reach            `json:"reach"`
	Since       time.Time        `json:"since,omitzero"`
	LastContact time.Time        `json:"last_contact,omitzero"`
	Muted       *rosdockyml.Mute `json:"muted,omitempty"`
	Created     time.Time        `json:"created"`
	CreatedBy   string           `json:"created_by"`
	KeyID       string           `json:"key_id,omitempty"`
	Enrolled    time.Time        `json:"enrolled,omitzero"`
	Revoked     time.Time        `json:"revoked,omitzero"`
	ServerURL   string           `json:"server_url,omitempty"`
	Version     string           `json:"version,omitempty"`
	Platform    string           `json:"platform,omitempty"`
	ClockSkew   int              `json:"clock_skew_seconds,omitempty"`
	Warning     *Warning         `json:"security_warning,omitempty"`
	Host        *protocol.Host   `json:"host,omitempty"`
	Collected   time.Time        `json:"collected,omitzero"` // time of the host data
	Timezone    string           `json:"timezone,omitempty"` // from _rosdock.yml (prompt 8.1)
	Invite      *InviteInfo      `json:"invite,omitempty"`
}

// Warning is a security warning at an agent (prompt 5.3).
type Warning struct {
	Code string    `json:"code"`
	Time time.Time `json:"time"`
}

// InviteInfo describes the open invite of an agent; never the token.
type InviteInfo struct {
	Purpose string    `json:"purpose"`
	Expires time.Time `json:"expires"`
}

// ErrNotFound is returned for an unknown agent.
var ErrNotFound = errors.New("agents: no such agent")

func (r *Registry) info(a *agent, now time.Time) Info {
	in := Info{
		Name: a.name, Site: r.config.SiteOf[a.name], ScopeSite: r.config.ScopeSite(a.name), Reach: r.reachOf(a, now), Since: a.reachSince, LastContact: a.lastContact,
		Created: a.created, CreatedBy: a.createdBy, Enrolled: a.enrolled, Revoked: a.revoked,
		ServerURL: a.serverURL, Version: a.version, Platform: a.platform, ClockSkew: int(a.clockSkew.Seconds()),
		Collected: a.collected, Timezone: r.config.Timezone(a.name),
	}
	if a.objects != nil {
		in.Host = a.objects.Host
	}
	if a.key != nil {
		in.KeyID = a.key.ID().String()
	}
	if m, ok := r.config.Mutes[a.name]; ok {
		mm := m
		in.Muted = &mm
	}
	if a.warningCode != "" {
		in.Warning = &Warning{Code: a.warningCode, Time: a.warningTime}
	}
	return in
}

// List returns every agent: unreachable ones first, then by name (prompt 6.23).
func (r *Registry) List(ctx context.Context) ([]Info, error) {
	now := r.o.Now()
	invites, err := r.openInvites(ctx, now)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	out := make([]Info, 0, len(r.byName))
	for _, a := range r.byName {
		in := r.info(a, now)
		in.Invite = invites[a.name]
		out = append(out, in)
	}
	r.mu.Unlock()
	rank := func(in Info) int {
		if in.Reach == Unreachable && (in.Muted == nil || !in.Muted.Active(now)) {
			return 0
		}
		return 1
	}
	sort.Slice(out, func(i, j int) bool {
		if ri, rj := rank(out[i]), rank(out[j]); ri != rj {
			return ri < rj
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// Get returns one agent.
func (r *Registry) Get(ctx context.Context, name string) (Info, error) {
	now := r.o.Now()
	invites, err := r.openInvites(ctx, now)
	if err != nil {
		return Info{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	a, ok := r.byName[name]
	if !ok {
		return Info{}, ErrNotFound
	}
	in := r.info(a, now)
	in.Invite = invites[name]
	return in, nil
}

func (r *Registry) openInvites(ctx context.Context, now time.Time) (map[string]*InviteInfo, error) {
	rows, err := r.o.DB.Read().QueryContext(ctx, `SELECT agent, purpose, expires FROM invites
		WHERE used IS NULL AND invalidated IS NULL AND expires > ?`, store.Time(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*InviteInfo{}
	for rows.Next() {
		var name, purpose, expires string
		if err := rows.Scan(&name, &purpose, &expires); err != nil {
			return nil, err
		}
		out[name] = &InviteInfo{Purpose: purpose, Expires: parseTime(expires)}
	}
	return out, rows.Err()
}
