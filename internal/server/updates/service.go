// Package updates checks the images of all hosts for updates at their registries (D-64,
// D-75, D-129). The rules come from package imageupd; this package decides when which
// reference is checked, keeps the results in memory and in the table image_checks, and
// gives the state of every container.
package updates

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/buildbase"
	"github.com/rosdock/rosdock/internal/server/imageupd"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/store"
)

const (
	// manualGap is the shortest time between two checks started by hand.
	manualGap = 10 * time.Minute
	// recheckGap is the shortest time between two checks of a reference a host has just
	// updated (NeedsRecheck).
	recheckGap = 5 * time.Second
	// wantedEvery is how often the references in use are collected again.
	wantedEvery = 5 * time.Second
	// keep is how long the result of a reference no host uses any more is kept.
	keep = 30 * 24 * time.Hour
	// cleanEvery is how often unused results are deleted.
	cleanEvery = time.Hour
	// checkTimeout bounds one check (several requests, tag pages included).
	checkTimeout = 2 * time.Minute
	// saveTimeout bounds storing one result.
	saveTimeout = 10 * time.Second
	// askedMax is how many references may wait for a check asked by hand (CheckRefs).
	askedMax = 64
	// askedGap: a reference checked less than this ago is not asked again.
	askedGap = time.Minute
	// kvRound keeps the last round over a restart, so that one round per interval is enough.
	kvRound = "update-round"
)

// What started a round or a check (D-143): in Meta.Trigger and in the log.
const (
	TriggerManual   = "manual"   // "Check now", for everything, a stack or an image
	TriggerSchedule = "schedule" // the check interval has passed
	triggerNew      = "new"      // an image not checked before
	triggerUpdated  = "updated"  // a host has just updated the image (NeedsRecheck)
)

// round is the last round of all references, kept in the table kv. Without Finished it was
// cut off and goes on after a restart.
type round struct {
	Started  time.Time `json:"started,omitzero"`
	Finished time.Time `json:"finished,omitzero"`
	Trigger  string    `json:"trigger,omitempty"`
	ManualAt time.Time `json:"manual_at,omitzero"`
}

// Errors of CheckNow.
var (
	ErrOff     = errors.New("the update check is off")
	ErrRunning = errors.New("a check is already running")
	ErrTooSoon = errors.New("at most one check by hand every 10 minutes")
)

// HostImages is what the service reads of one host.
type HostImages struct {
	Name       string
	Arch       string // as Docker reports it, for the platform of a base
	Containers []protocol.Container
	Images     []protocol.Image // nil if the host has not delivered its images
	StacksDir  string           // the folder of the stacks, "" if unknown
}

// Options are what the service needs from the rest of the server.
type Options struct {
	DB     *store.DB
	Log    *slog.Logger
	Now    func() time.Time
	Hosts  func() []HostImages
	Config func() *rosdockyml.Config
	// Bases finds the base of a self-built image in the repository (D-130), nil for none.
	Bases func(host, stacksDir string, c protocol.Container) (buildbase.Base, bool)
	// OnChange is called after results changed or a run started or ended.
	OnChange func()
	// NewRegistry builds the client for the allowed registries; nil for imageupd.NewClient.
	NewRegistry func(registries []string) (imageupd.Registry, error)
	// Tick is the step of the loop (default 1 s); FirstDelay waits for the agents to
	// deliver before the first run (default 20 s).
	Tick, FirstDelay time.Duration
	// Zone is the server's time zone, for the time of day of the checks (D-166); nil is UTC.
	Zone *time.Location
}

// Meta is the state of the checks, for the UI.
type Meta struct {
	Enabled  bool      `json:"enabled"`
	Running  bool      `json:"running"`
	Done     int       `json:"done"`
	Total    int       `json:"total"`
	Queue    int       `json:"queue"`
	Started  time.Time `json:"started,omitzero"`
	Finished time.Time `json:"finished,omitzero"`
	Next     time.Time `json:"next,omitzero"`
	ManualAt time.Time `json:"manual_at,omitzero"`
	// Trigger says what started the running or the last round: manual or schedule.
	Trigger string `json:"trigger,omitempty"`
	// Asked are the references waiting for a check asked by hand (CheckRefs), next first.
	Asked    []string                  `json:"asked,omitzero"`
	Settings rosdockyml.UpdateSettings `json:"settings"`
}

// Service checks the images.
type Service struct {
	o Options

	mu         sync.Mutex
	results    map[string]imageupd.Result
	lastWanted map[string]time.Time
	meta       Meta
	manual     bool
	asked      []string // references asked by hand, checked before the queue
	wake       chan struct{}
}

// New loads the stored results.
func New(ctx context.Context, o Options) (*Service, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Tick <= 0 {
		o.Tick = time.Second
	}
	if o.FirstDelay <= 0 {
		o.FirstDelay = 20 * time.Second
	}
	if o.NewRegistry == nil {
		o.NewRegistry = func(r []string) (imageupd.Registry, error) { return imageupd.NewClient(r, nil) }
	}
	if o.OnChange == nil {
		o.OnChange = func() {}
	}
	s := &Service{o: o, results: map[string]imageupd.Result{}, lastWanted: map[string]time.Time{}, wake: make(chan struct{}, 1)}
	rows, err := o.DB.Read().QueryContext(ctx, `SELECT ref, digest, digest_since, newer, newer_since, checked, error,
		created, created_for, created_error, seen, last_wanted FROM image_checks`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var r imageupd.Result
		var digestSince, newerSince, created sql.NullString
		var checked, seen, lastWanted string
		if err := rows.Scan(&r.Ref, &r.Digest, &digestSince, &r.Newer, &newerSince, &checked, &r.Error,
			&created, &r.CreatedFor, &r.CreatedError, &seen, &lastWanted); err != nil {
			return nil, err
		}
		r.DigestSince = optTime(digestSince)
		r.NewerSince = optTime(newerSince)
		r.Created = optTime(created)
		r.Checked, _ = store.ParseTime(checked)
		_ = json.Unmarshal([]byte(seen), &r.Seen)
		s.results[r.Ref] = r
		s.lastWanted[r.Ref], _ = store.ParseTime(lastWanted)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var value string
	switch err := o.DB.Read().QueryRowContext(ctx, `SELECT value FROM kv WHERE key = ?`, kvRound).Scan(&value); {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return nil, err
	default:
		var last round
		if err := json.Unmarshal([]byte(value), &last); err != nil {
			o.Log.Warn("the time of the last image update check is unreadable; rosdock checks again", logx.KeyArea, "update", "err", err)
			break
		}
		s.meta.Started, s.meta.Finished, s.meta.Trigger, s.meta.ManualAt = last.Started, last.Finished, last.Trigger, last.ManualAt
	}
	return s, nil
}

// saveRound stores the round over a restart.
func (s *Service) saveRound(ctx context.Context) {
	m := s.Meta()
	value, err := json.Marshal(round{Started: m.Started, Finished: m.Finished, Trigger: m.Trigger, ManualAt: m.ManualAt})
	if err == nil {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
		defer cancel()
		err = s.o.DB.Write(sctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(sctx, `INSERT INTO kv (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, kvRound, string(value))
			return err
		})
	}
	if err != nil {
		s.o.Log.Error("cannot store the time of the image update check", logx.KeyArea, "update", "err", err)
	}
}

func optTime(s sql.NullString) time.Time {
	if !s.Valid {
		return time.Time{}
	}
	t, _ := store.ParseTime(s.String)
	return t
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return store.Time(t)
}

// Result returns the last check of a reference.
func (s *Service) Result(ref string) (imageupd.Result, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.results[ref]
	return r, ok
}

// Rules returns the rules of the settings in effect.
func Rules(cfg *rosdockyml.Config) imageupd.Rules {
	regs := cfg.Registries()
	return imageupd.Rules{Enabled: cfg.Updates().CheckIntervalHours > 0, Allowed: func(r string) bool { return slices.Contains(regs, r) }}
}

// Statuses returns the update state of every container of a host, by container ID.
func (s *Service) Statuses(h HostImages, cfg *rosdockyml.Config) map[string]imageupd.Status {
	idx := imageupd.NewIndex(h.Images)
	rules, now, changelogs := Rules(cfg), s.o.Now(), cfg.Changelogs()
	out := make(map[string]imageupd.Status, len(h.Containers))
	for _, c := range h.Containers {
		info := s.infoOf(h, c, idx, now)
		st := imageupd.StatusOf(info, rules, s.Result)
		st.Changelog = imageupd.Changelog(labelsOf(c, idx), info.Ref, st.Local, changelogs)
		out[c.ID] = st
	}
	return out
}

// infoOf is what the check needs of a container, with its base from the repository.
func (s *Service) infoOf(h HostImages, c protocol.Container, idx *imageupd.Index, now time.Time) imageupd.Info {
	info := imageupd.InfoOf(c, idx, now)
	if s.o.Bases != nil {
		if b, ok := s.o.Bases(h.Name, h.StacksDir, c); ok {
			info = info.UseDockerfile(b)
		}
	}
	return info
}

// labelsOf returns the labels of a container over those of its image. Docker already copies
// the labels of the image into the container; the image list fills in what an agent leaves out.
func labelsOf(c protocol.Container, idx *imageupd.Index) map[string]string {
	img := idx.Labels(c.ImageID)
	if len(img) == 0 {
		return c.Labels
	}
	out := maps.Clone(img)
	maps.Copy(out, c.Labels)
	return out
}

// Counts are the open updates of a host.
type Counts struct {
	Update int `json:"update"` // new image under the tag
	Newer  int `json:"newer"`  // higher tag
	Moved  int `json:"moved"`  // pulled, container not recreated
}

// Count counts the states that need an action.
func Count(st map[string]imageupd.Status) Counts {
	var n Counts
	for _, s := range st {
		switch s.State {
		case imageupd.StateUpdate:
			n.Update++
		case imageupd.StateNewer:
			n.Newer++
		case imageupd.StateMoved:
			n.Moved++
		}
	}
	return n
}

// Meta returns the state of the checks.
func (s *Service) Meta() Meta {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.meta
}

// CheckNow starts a run at once, at most every 10 minutes.
func (s *Service) CheckNow() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case !s.meta.Enabled:
		return ErrOff
	case s.meta.Running || s.manual:
		return ErrRunning
	case recent(s.meta.ManualAt, s.o.Now(), manualGap):
		return ErrTooSoon
	}
	s.manual, s.meta.ManualAt = true, s.o.Now()
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return nil
}

// CheckRefs puts references at the head of the queue: a stack or an image checked by hand.
// A reference already waiting or checked in the last minute is left out, and at most 64
// wait; one no host uses is dropped without a request. It returns how many were added.
func (s *Service) CheckRefs(refs []string) (int, error) {
	s.mu.Lock()
	if !s.meta.Enabled {
		s.mu.Unlock()
		return 0, ErrOff
	}
	now, n := s.o.Now(), 0
	for _, ref := range refs {
		if len(s.asked) >= askedMax || slices.Contains(s.asked, ref) {
			continue
		}
		if r, ok := s.results[ref]; ok && recent(r.Checked, now, askedGap) {
			continue
		}
		s.asked = append(s.asked, ref)
		n++
	}
	s.meta.Asked = slices.Clone(s.asked)
	s.mu.Unlock()
	if n > 0 {
		s.o.OnChange() // the pages show what waits
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	return n, nil
}

// nextAsked returns the first reference asked by hand that a host still uses and whose
// registry may be asked now (free); those no host uses are dropped.
func (s *Service) nextAsked(wanted map[string]*imageupd.Want, free func(string) bool) (string, *imageupd.Want) {
	s.mu.Lock()
	n := len(s.asked)
	s.asked = slices.DeleteFunc(s.asked, func(ref string) bool { return wanted[ref] == nil })
	dropped := len(s.asked) != n
	if dropped {
		s.meta.Asked = slices.Clone(s.asked)
	}
	ref, w := "", (*imageupd.Want)(nil)
	for _, r := range s.asked {
		if free(r) {
			ref, w = r, wanted[r]
			break
		}
	}
	s.mu.Unlock()
	if dropped {
		s.o.OnChange() // the pages stop showing them as waiting
	}
	return ref, w
}

// registryOf is the registry of a reference, the key of the pause between requests.
func registryOf(ref string) string {
	r, _ := imageupd.ParseRef(ref)
	return r.Registry
}

// doneAsked takes a checked reference off the list of those asked by hand.
func (s *Service) doneAsked(ref string) {
	s.mu.Lock()
	s.asked = slices.DeleteFunc(s.asked, func(r string) bool { return r == ref })
	s.meta.Asked = slices.Clone(s.asked)
	s.mu.Unlock()
	s.o.OnChange()
}

// wanted collects what to check over all hosts.
func (s *Service) wanted(cfg *rosdockyml.Config) map[string]*imageupd.Want {
	rules, now := Rules(cfg), s.o.Now()
	out := map[string]*imageupd.Want{}
	for _, h := range s.o.Hosts() {
		idx := imageupd.NewIndex(h.Images)
		plat := imageupd.HostPlatform(h.Arch)
		for _, c := range h.Containers {
			imageupd.AddWanted(out, s.infoOf(h, c, idx, now), rules, plat)
		}
	}
	return out
}

// Run checks the references in use: all of them every interval, new ones as they appear,
// one that a host has just updated at once, until ctx ends. The interval counts from the
// start of the last round, also over a restart; a round that the restart cut off goes on
// with the references it had left.
func (s *Service) Run(ctx context.Context) {
	var (
		client     imageupd.Registry
		clientFor  string
		queue      []string
		last       = map[string]time.Time{} // per registry: when it was last asked
		wanted     map[string]*imageupd.Want
		wantedAt   time.Time
		cleanedAt  time.Time
		firstRun   = s.o.Now().Add(s.o.FirstDelay)
		resumed    bool // the round of before a restart was looked at
		wasEnabled bool
	)
	// left takes a checked reference out of the queue: once per round is enough.
	left := func(ref string) {
		if i := slices.Index(queue, ref); i >= 0 {
			queue = slices.Delete(queue, i, i+1)
			s.setMeta(func(m *Meta) {
				if m.Running {
					m.Done = min(m.Total, m.Done+1)
				}
			})
		}
	}
	t := time.NewTicker(s.o.Tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
		cfg := s.o.Config()
		u := cfg.Updates()
		enabled := u.CheckIntervalHours > 0
		s.mu.Lock()
		s.meta.Enabled, s.meta.Settings = enabled, u
		s.mu.Unlock()
		if enabled != wasEnabled {
			wasEnabled = enabled
			s.o.OnChange()
		}
		if !enabled {
			s.mu.Lock()
			s.asked, s.meta.Asked = nil, nil
			s.mu.Unlock()
			resumed = false // switched on again, a round that was cut off goes on
			if queue != nil {
				queue = nil
				s.setMeta(func(m *Meta) { m.Running, m.Queue, m.Next = false, 0, time.Time{} })
			}
			continue
		}
		if key := strings.Join(cfg.Registries(), ","); client == nil || key != clientFor {
			c, err := s.o.NewRegistry(cfg.Registries())
			if err != nil {
				s.o.Log.Error("cannot build the registry client; check the key registries in _rosdock.yml", logx.KeyArea, "registry", "err", err)
				continue
			}
			client, clientFor = c, key
		}
		now := s.o.Now()
		if wanted == nil || now.Sub(wantedAt) >= wantedEvery {
			wanted, wantedAt = s.wanted(cfg), now
			s.mu.Lock()
			for ref := range wanted {
				s.lastWanted[ref] = now
			}
			s.mu.Unlock()
		}
		s.mu.Lock()
		if s.meta.Started.After(now) {
			// Stored while the clock of the server was wrong: without this no round would start
			// before that time.
			s.meta.Started, s.meta.Finished = time.Time{}, time.Time{}
		}
		manual, last0 := s.manual, s.meta
		s.mu.Unlock()
		ready := !now.Before(firstRun) // the agents had time to deliver
		next := s.nextRound(last0.Started, u)
		if last0.Started.IsZero() || next.Before(firstRun) {
			next = firstRun
		}
		if manual || ready && !now.Before(next) {
			trigger := TriggerSchedule
			if manual {
				trigger = TriggerManual
			}
			queue, resumed = s.unchecked(wanted, now, now), true
			next = s.nextRound(now, u)
			s.setMeta(func(m *Meta) {
				m.Running, m.Done, m.Total = true, len(wanted)-len(queue), len(wanted)
				m.Started, m.Finished, m.Trigger = now, time.Time{}, trigger
			})
			s.mu.Lock()
			s.manual = false
			s.mu.Unlock()
			s.saveRound(ctx)
			s.o.Log.Info("checking the images for updates", logx.KeyArea, "update", "trigger", trigger, "references", len(queue),
				"interval_hours", u.CheckIntervalHours)
			s.o.OnChange()
		} else if ready && !resumed {
			resumed = true
			if last0.Finished.IsZero() {
				queue = s.unchecked(wanted, last0.Started, now)
				s.setMeta(func(m *Meta) {
					m.Running, m.Done, m.Total = true, len(wanted)-len(queue), len(wanted)
				})
				s.o.Log.Info("going on with the check of the images that a restart cut off", logx.KeyArea, "update",
					"trigger", last0.Trigger, "references", len(queue))
				s.o.OnChange()
			}
		} else {
			// References that appeared since go to the end, also outside a run.
			added := 0
			for _, ref := range s.order(wanted) {
				if _, ok := s.Result(ref); !ok && !slices.Contains(queue, ref) {
					queue = append(queue, ref)
					added++
				}
			}
			if added > 0 {
				s.setMeta(func(m *Meta) {
					if m.Running {
						m.Total += added
					}
				})
			}
		}
		// The pause holds per registry: a reference of another one does not wait for it.
		pause := time.Duration(u.RequestPauseSeconds) * time.Second
		free := func(ref string, gap time.Duration) bool { return now.Sub(last[registryOf(ref)]) >= gap }
		mark := func(ref string) {
			last[registryOf(ref)] = s.o.Now()
		}
		if prio := s.recheck(wanted); prio != "" && free(prio, recheckGap) {
			s.check(ctx, client, prio, wanted[prio], u.Platform, triggerUpdated)
			mark(prio)
			left(prio)
		} else if ref, w := s.nextAsked(wanted, func(ref string) bool { return free(ref, pause) }); ref != "" {
			// Asked by hand: before the queue, and not a second time in the same run.
			s.check(ctx, client, ref, w, u.Platform, TriggerManual)
			mark(ref)
			left(ref)
			s.doneAsked(ref)
		} else if i := slices.IndexFunc(queue, func(ref string) bool { return wanted[ref] == nil || free(ref, pause) }); i >= 0 {
			ref := queue[i]
			queue = slices.Delete(queue, i, i+1)
			if w, ok := wanted[ref]; ok { // a reference that is gone is skipped without a request
				trigger := s.Meta().Trigger
				if _, known := s.Result(ref); !known {
					trigger = triggerNew
				}
				s.check(ctx, client, ref, w, u.Platform, trigger)
				mark(ref)
			}
			s.setMeta(func(m *Meta) { m.Done = min(m.Total, m.Done+1) })
		}
		ended := false
		s.setMeta(func(m *Meta) {
			m.Queue, m.Next = len(queue), next
			if m.Running && len(queue) == 0 {
				m.Running, m.Finished, ended = false, s.o.Now(), true
			}
		})
		if ended {
			s.saveRound(ctx)
			s.o.OnChange()
		}
		if now.Sub(cleanedAt) >= cleanEvery {
			cleanedAt = now
			s.clean(ctx, wanted, now)
		}
	}
}

func (s *Service) setMeta(f func(*Meta)) {
	s.mu.Lock()
	f(&s.meta)
	s.mu.Unlock()
}

// order returns the references, those never checked first.
func (s *Service) order(wanted map[string]*imageupd.Want) []string {
	var fresh, known []string
	s.mu.Lock()
	for ref := range wanted {
		if _, ok := s.results[ref]; ok {
			known = append(known, ref)
		} else {
			fresh = append(fresh, ref)
		}
	}
	s.mu.Unlock()
	slices.Sort(fresh)
	slices.Sort(known)
	return append(fresh, known...)
}

// unchecked returns what a round started at start has still to check. What was checked in
// the minute before it counts as checked, such as a new image or a stack asked for by hand;
// a check after now was stored while the clock was wrong and does not count.
func (s *Service) unchecked(wanted map[string]*imageupd.Want, start, now time.Time) []string {
	return slices.DeleteFunc(s.order(wanted), func(ref string) bool {
		r, ok := s.Result(ref)
		return ok && start.Sub(r.Checked) < askedGap && !r.Checked.After(now)
	})
}

// recent says whether at is less than gap ago. A time after now is not: it was stored while
// the clock of the server was wrong, and would otherwise hold for as long as that was.
func recent(at, now time.Time, gap time.Duration) bool {
	return !at.After(now) && now.Sub(at) < gap
}

// recheck returns a reference that a host has just updated, if any.
func (s *Service) recheck(wanted map[string]*imageupd.Want) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var refs []string
	for ref, w := range wanted {
		if r, ok := s.results[ref]; ok && imageupd.NeedsRecheck(r, w) {
			refs = append(refs, ref)
		}
	}
	slices.Sort(refs)
	if len(refs) == 0 {
		return ""
	}
	return refs[0]
}

func (s *Service) check(ctx context.Context, client imageupd.Registry, ref string, w *imageupd.Want, platform, trigger string) {
	r, ok := imageupd.ParseRef(ref)
	if !ok {
		return
	}
	prev, _ := s.Result(ref)
	cctx, cancel := context.WithTimeout(ctx, checkTimeout)
	res, err := imageupd.Check(cctx, client, r, w, prev, s.o.Now(), platform)
	cancel()
	if ctx.Err() != nil {
		return // shutting down: the result is incomplete
	}
	if err != nil {
		s.o.Log.Warn("image update check failed", logx.KeyArea, "update", "ref", ref, "trigger", trigger, "code", res.Error, "err", err)
	} else {
		s.o.Log.Debug("image update checked", logx.KeyArea, "update", "ref", ref, "trigger", trigger, "digest", res.Digest, "newer", res.Newer)
	}
	s.mu.Lock()
	lw := s.lastWanted[ref]
	s.mu.Unlock()
	if lw.IsZero() {
		lw = s.o.Now()
	}
	// Stored before it is shown, and also while the server shuts down: a finished check is
	// not lost, and what a page shows is in the table after a restart.
	sctx, scancel := context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
	if err := s.save(sctx, res, lw); err != nil {
		s.o.Log.Error("cannot store the result of an image update check", logx.KeyArea, "update", "ref", ref, "err", err)
	}
	scancel()
	s.mu.Lock()
	s.results[ref] = res
	s.mu.Unlock()
	s.o.OnChange()
}

func (s *Service) save(ctx context.Context, r imageupd.Result, lastWanted time.Time) error {
	seen, err := json.Marshal(r.Seen)
	if err != nil {
		return err
	}
	if r.Seen == nil {
		seen = []byte("[]")
	}
	return s.o.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO image_checks (ref, digest, digest_since, newer, newer_since, checked, error,
			created, created_for, created_error, seen, last_wanted) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (ref) DO UPDATE SET digest = excluded.digest, digest_since = excluded.digest_since, newer = excluded.newer,
			newer_since = excluded.newer_since, checked = excluded.checked, error = excluded.error, created = excluded.created,
			created_for = excluded.created_for, created_error = excluded.created_error, seen = excluded.seen, last_wanted = excluded.last_wanted`,
			r.Ref, r.Digest, nullTime(r.DigestSince), r.Newer, nullTime(r.NewerSince), store.Time(r.Checked), r.Error,
			nullTime(r.Created), r.CreatedFor, r.CreatedError, string(seen), store.Time(lastWanted))
		return err
	})
}

// clean writes when the references in use were last wanted and deletes the results of
// references no host has used for 30 days.
func (s *Service) clean(ctx context.Context, wanted map[string]*imageupd.Want, now time.Time) {
	s.mu.Lock()
	var gone []string
	for ref, lw := range s.lastWanted {
		if _, ok := wanted[ref]; !ok && now.Sub(lw) > keep {
			gone = append(gone, ref)
			delete(s.results, ref)
			delete(s.lastWanted, ref)
		}
	}
	s.mu.Unlock()
	err := s.o.DB.Write(ctx, func(tx *sql.Tx) error {
		for ref := range wanted {
			if _, err := tx.ExecContext(ctx, `UPDATE image_checks SET last_wanted = ? WHERE ref = ?`, store.Time(now), ref); err != nil {
				return err
			}
		}
		for _, ref := range gone {
			if _, err := tx.ExecContext(ctx, `DELETE FROM image_checks WHERE ref = ?`, ref); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil && ctx.Err() == nil {
		s.o.Log.Error("cannot clean up the image update checks", logx.KeyArea, "update", "err", err)
	}
}

// nextRound is when the round after one started at started begins: an interval later, or with
// a time of day (D-166) the first slot after a margin. The slots are that time and, for an
// interval shorter than a day, each interval after it within the day. The margin is an hour,
// at most half an interval: a round asked by hand passes over only a slot within the hour after
// it, and a round late at its slot does not run twice. For N whole days it is N-1 days more, so
// every third day is not every day. An old start (the server was off) gives a slot in the past,
// so the round starts at once.
func (s *Service) nextRound(started time.Time, u rosdockyml.UpdateSettings) time.Time {
	interval := time.Duration(u.CheckIntervalHours) * time.Hour
	hour, minute, ok := rosdockyml.ParseClock(u.CheckAt)
	if !ok || !rosdockyml.SlotHours(u.CheckIntervalHours) {
		return started.Add(interval)
	}
	loc := s.o.Zone
	if loc == nil {
		loc = time.UTC
	}
	margin := min(interval/2, time.Hour)
	if u.CheckIntervalHours >= 24 {
		margin = interval - 23*time.Hour
	}
	return nextSlot(started.Add(margin), hour, minute, u.CheckIntervalHours, loc)
}

// nextSlot is the first slot after after: hour:minute in loc and, for hours below a day, each
// hours after it, every day. A time that a change of the clock skips moves as time.Date moves it.
func nextSlot(after time.Time, hour, minute, hours int, loc *time.Location) time.Time {
	step := hours
	if step <= 0 || step >= 24 {
		step = 24
	}
	a := after.In(loc)
	var best time.Time
	for d := -1; d <= 2; d++ {
		for k := 0; k*step < 24; k++ {
			mins := (hour*60 + minute + k*step*60) % (24 * 60)
			t := time.Date(a.Year(), a.Month(), a.Day()+d, 0, mins, 0, 0, loc)
			if t.After(after) && (best.IsZero() || t.Before(best)) {
				best = t
			}
		}
	}
	return best
}
