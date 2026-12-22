package updates

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/buildbase"
	"github.com/rosdock/rosdock/internal/server/imageupd"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/store"
)

var (
	d1  = "sha256:" + strings.Repeat("1", 64)
	d2  = "sha256:" + strings.Repeat("2", 64)
	d3  = "sha256:" + strings.Repeat("3", 64)
	id1 = "sha256:" + strings.Repeat("a", 64)
	id2 = "sha256:" + strings.Repeat("b", 64)
	idA = "sha256:" + strings.Repeat("c", 64)
	ctr = func(id, image, imageID string) protocol.Container {
		return protocol.Container{ID: strings.Repeat(id, 64), Name: id, Image: image, ImageID: imageID}
	}
)

type fakeReg struct {
	mu      sync.Mutex
	digests map[string]string // full reference -> digest
	tags    []string
	calls   atomic.Int32
}

func (f *fakeReg) Digest(_ context.Context, r imageupd.Ref) (string, error) {
	f.calls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if d, ok := f.digests[r.String()]; ok {
		return d, nil
	}
	return "", &imageupd.Error{Code: imageupd.ErrNotFound}
}

func (f *fakeReg) Tags(context.Context, imageupd.Ref) ([]string, error) { return f.tags, nil }

func (f *fakeReg) Created(context.Context, imageupd.Ref, string, imageupd.Platform) (time.Time, error) {
	return time.Time{}, &imageupd.Error{Code: imageupd.ErrNoCreated}
}

type world struct {
	mu    sync.Mutex
	hosts []HostImages
	cfg   *rosdockyml.Config
}

func (w *world) get() []HostImages {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.hosts
}

func (w *world) config() *rosdockyml.Config {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg
}

// fast is a clock that runs 1000 times faster than the real one, so that the pause between
// requests (at least one second) passes in a millisecond.
func fast() func() time.Time {
	start := time.Now()
	base := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	return func() time.Time { return base.Add(time.Since(start) * 1000) }
}

func setup(t *testing.T) (*store.DB, *world, *fakeReg, Options) {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "data"), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cfg, err := rosdockyml.FromFiles(map[string]string{rosdockyml.GlobalPath: "updates: {request_pause_seconds: 1}\n"})
	if err != nil {
		t.Fatal(err)
	}
	w := &world{cfg: cfg, hosts: []HostImages{{
		Name: "nas", Arch: "x86_64",
		Containers: []protocol.Container{ctr("1", "nginx", id1), ctr("2", "ghcr.io/goauthentik/proxy:2025.10.1", idA), ctr("3", "meinbau:latest", id2)},
		Images: []protocol.Image{
			{ID: id1, Tags: []string{"nginx:latest"}, Digests: []string{"nginx@" + d1}},
			{ID: idA, Tags: []string{"ghcr.io/goauthentik/proxy:2025.10.1"}, Digests: []string{"ghcr.io/goauthentik/proxy@" + d3}},
			{ID: id2, Tags: []string{"meinbau:latest"}},
		},
	}}}
	reg := &fakeReg{digests: map[string]string{
		"docker.io/library/nginx:latest":      d2,
		"ghcr.io/goauthentik/proxy:2025.10.1": d3,
		"ghcr.io/goauthentik/proxy:2025.12.0": d1,
	}, tags: []string{"2025.10.1", "2025.12.0", "latest"}}
	o := Options{DB: db, Log: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), Now: fast(), Hosts: w.get, Config: w.config,
		NewRegistry: func([]string) (imageupd.Registry, error) { return reg, nil }, Tick: time.Millisecond, FirstDelay: time.Millisecond}
	return db, w, reg, o
}

// oneRegistry puts the second image on docker.io too, as traefik after nginx, so that the
// pause between requests keeps it waiting.
func oneRegistry(w *world, reg *fakeReg) {
	w.hosts[0].Containers[1] = ctr("2", "traefik:3", idA)
	w.hosts[0].Images[1] = protocol.Image{ID: idA, Tags: []string{"traefik:3"}, Digests: []string{"traefik@" + d3}}
	reg.digests["docker.io/library/traefik:3"] = d3
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for range 500 {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func states(s *Service, w *world) map[string]string {
	out := map[string]string{}
	for id, st := range s.Statuses(w.get()[0], w.config()) {
		out[id[:1]] = st.State
	}
	return out
}

func TestServiceChecks(t *testing.T) {
	_, w, reg, o := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, err := New(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	if st := states(s, w); st["1"] != imageupd.StatePending || st["3"] != imageupd.StateLocal {
		t.Errorf("before the first run: %v", st)
	}
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	waitFor(t, "results", func() bool {
		st := states(s, w)
		return st["1"] == imageupd.StateUpdate && st["2"] == imageupd.StateNewer
	})
	if n := Count(s.Statuses(w.get()[0], w.config())); n != (Counts{Update: 1, Newer: 1}) {
		t.Errorf("counts: %+v", n)
	}
	waitFor(t, "end of the run", func() bool { m := s.Meta(); return !m.Running && !m.Finished.IsZero() })
	if m := s.Meta(); !m.Enabled || m.Total != 2 || m.Done != 2 || m.Next.IsZero() || m.Trigger != TriggerSchedule {
		t.Errorf("meta: %+v", m)
	}

	// Upstream publishes a newer nginx after the check, and the host pulls it: the host runs
	// a digest the check did not know, so it is checked again at once.
	d4, idN := "sha256:"+strings.Repeat("4", 64), "sha256:"+strings.Repeat("f", 64)
	reg.mu.Lock()
	reg.digests["docker.io/library/nginx:latest"] = d4
	reg.mu.Unlock()
	before := reg.calls.Load()
	w.mu.Lock()
	h := w.hosts[0]
	h.Containers = []protocol.Container{ctr("1", "nginx", idN), h.Containers[1], h.Containers[2]}
	h.Images = append([]protocol.Image{{ID: idN, Tags: []string{"nginx:latest"}, Digests: []string{"nginx@" + d4}}}, h.Images[1:]...)
	w.hosts = []HostImages{h}
	w.mu.Unlock()
	waitFor(t, "state ok after the update", func() bool { return states(s, w)["1"] == imageupd.StateOK })
	r, _ := s.Result("docker.io/library/nginx:latest")
	if reg.calls.Load() == before || len(r.Seen) != 1 || r.Seen[0] != d4 || r.Digest != d4 {
		t.Errorf("no recheck: calls %d, %+v", reg.calls.Load(), r)
	}
	cancel()
	<-done

	// After a restart the results come from the table.
	s2, err := New(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if st := states(s2, w); st["1"] != imageupd.StateOK || st["2"] != imageupd.StateNewer {
		t.Errorf("after restart: %v", st)
	}
	if r2, _ := s2.Result("ghcr.io/goauthentik/proxy:2025.10.1"); r2.Newer != "2025.12.0" || r2.NewerSince.IsZero() {
		t.Errorf("stored result: %+v", r2)
	}
}

func TestCheckNow(t *testing.T) {
	_, w, _, o := setup(t)
	o.FirstDelay = time.Hour // only by hand
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, err := New(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CheckNow(); !errors.Is(err, ErrOff) {
		t.Errorf("before the loop knows the settings: %v", err) // Enabled comes from the first tick
	}
	go s.Run(ctx)
	waitFor(t, "enabled", func() bool { return s.Meta().Enabled })
	if err := s.CheckNow(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "end of the manual run", func() bool { m := s.Meta(); return !m.Running && !m.Finished.IsZero() })
	if st := states(s, w); st["1"] != imageupd.StateUpdate {
		t.Errorf("after the manual run: %v", st)
	}
	if err := s.CheckNow(); !errors.Is(err, ErrTooSoon) {
		t.Errorf("second run at once: %v", err)
	}
	// switched off in the settings
	cfg, _ := rosdockyml.FromFiles(map[string]string{rosdockyml.GlobalPath: "updates: {check_interval_hours: 0}\n"})
	w.mu.Lock()
	w.cfg = cfg
	w.mu.Unlock()
	waitFor(t, "disabled", func() bool { return !s.Meta().Enabled })
	if st := states(s, w); st["2"] != imageupd.StateNoCheck {
		t.Errorf("off: %v", st)
	}
}

// D-141: references asked by hand are checked before the queue, even outside a run; one no
// host uses is dropped without a request, and one checked a moment ago is not asked again.
func TestCheckRefs(t *testing.T) {
	_, w, reg, o := setup(t)
	var mu sync.Mutex
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	o.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	// No run; new references are checked once as they appear, one per pause of their registry,
	// and the clock stands: only the first (nginx) is checked before the clock moves. The second
	// comes from the same registry here (traefik), so it waits.
	o.FirstDelay = time.Hour
	oneRegistry(w, reg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, err := New(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CheckRefs([]string{"docker.io/library/nginx:latest"}); !errors.Is(err, ErrOff) {
		t.Errorf("before the loop knows the settings: %v", err)
	}
	go s.Run(ctx)
	waitFor(t, "the first check", func() bool {
		_, ok := s.Result("docker.io/library/nginx:latest")
		return ok && s.Meta().Enabled
	})
	before := reg.calls.Load()
	mu.Lock()
	now = now.Add(2 * time.Minute)
	later := now
	mu.Unlock()
	n, err := s.CheckRefs([]string{"docker.io/library/nginx:latest", "docker.io/library/gone:1", "docker.io/library/nginx:latest"})
	if err != nil || n != 2 {
		t.Fatalf("asked: %d %v", n, err)
	}
	waitFor(t, "the asked check", func() bool {
		r, _ := s.Result("docker.io/library/nginx:latest")
		return r.Checked.Equal(later) && len(s.Meta().Asked) == 0
	})
	// The asked one comes before traefik waiting in the queue; the gone one costs no request.
	if _, ok := s.Result("docker.io/library/traefik:3"); ok || reg.calls.Load() != before+1 {
		t.Errorf("only nginx is checked: %d calls, traefik checked %v", reg.calls.Load()-before, ok)
	}
	if m := s.Meta(); m.Running {
		t.Errorf("a check by hand is no run: %+v", m)
	}
	if n, err := s.CheckRefs([]string{"docker.io/library/nginx:latest"}); err != nil || n != 0 {
		t.Errorf("checked a moment ago: %d %v", n, err)
	}
	if st := states(s, w); st["1"] != imageupd.StateUpdate {
		t.Errorf("state after the check: %v", st)
	}
}

// The pause between requests holds per registry: with the clock standing, a reference of
// another registry is checked without waiting, a second one of the same registry is not, and
// one asked by hand goes past it to a registry that is free.
func TestPausePerRegistry(t *testing.T) {
	_, w, reg, o := setup(t)
	var mu sync.Mutex
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	o.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	o.FirstDelay = time.Hour
	idR, idH := "sha256:"+strings.Repeat("d", 64), "sha256:"+strings.Repeat("e", 64)
	w.hosts[0].Containers = append(w.hosts[0].Containers, ctr("4", "redis:7", idR), ctr("5", "ghcr.io/home-assistant/home-assistant:2026.12", idH))
	w.hosts[0].Images = append(w.hosts[0].Images,
		protocol.Image{ID: idR, Tags: []string{"redis:7"}, Digests: []string{"redis@" + d1}},
		protocol.Image{ID: idH, Tags: []string{"ghcr.io/home-assistant/home-assistant:2026.12"}, Digests: []string{"ghcr.io/home-assistant/home-assistant@" + d1}})
	reg.digests["docker.io/library/redis:7"] = d1
	reg.digests["ghcr.io/home-assistant/home-assistant:2026.12"] = d1
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, err := New(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	go s.Run(ctx)
	// docker.io (nginx first) and ghcr.io (the proxy first) are each asked once.
	waitFor(t, "one check per registry", func() bool {
		_, nginx := s.Result("docker.io/library/nginx:latest")
		_, proxy := s.Result("ghcr.io/goauthentik/proxy:2025.10.1")
		return nginx && proxy
	})
	time.Sleep(50 * time.Millisecond) // many ticks with the clock standing
	if _, ok := s.Result("docker.io/library/redis:7"); ok {
		t.Error("a second reference of docker.io was checked without the pause")
	}
	if _, ok := s.Result("ghcr.io/home-assistant/home-assistant:2026.12"); ok {
		t.Error("a second reference of ghcr.io was checked without the pause")
	}
	if got := reg.calls.Load(); got != 2 {
		t.Errorf("%d requests, want 2", got)
	}
	// Asked by hand: redis waits for docker.io, home-assistant for ghcr.io; nothing is free.
	if n, err := s.CheckRefs([]string{"docker.io/library/redis:7", "ghcr.io/home-assistant/home-assistant:2026.12"}); err != nil || n != 2 {
		t.Fatalf("asked: %d %v", n, err)
	}
	time.Sleep(50 * time.Millisecond)
	if got := len(s.Meta().Asked); got != 2 {
		t.Errorf("checked before the pause of their registry: %d waiting, want 2", got)
	}
	mu.Lock()
	now = now.Add(2 * time.Second)
	mu.Unlock()
	waitFor(t, "both asked ones once the pause is over", func() bool { return len(s.Meta().Asked) == 0 })
}

func TestRegistryNotAllowed(t *testing.T) {
	_, w, _, o := setup(t)
	cfg, _ := rosdockyml.FromFiles(map[string]string{rosdockyml.GlobalPath: "registries: [docker.io]\n"})
	w.cfg = cfg
	s, err := New(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	st := s.Statuses(w.get()[0], cfg)
	if g := st[strings.Repeat("2", 64)]; g.State != imageupd.StateSkip || g.Registry != "ghcr.io" {
		t.Errorf("ghcr not allowed: %+v", g)
	}
	if wanted := s.wanted(cfg); len(wanted) != 1 || wanted["docker.io/library/nginx:latest"] == nil {
		t.Errorf("wanted: %v", wanted)
	}
}

// clock is a clock that a test moves.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) get() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// run starts the service; the returned function stops it and waits for its end.
func run(t *testing.T, o Options) (*Service, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s, err := New(ctx, o)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	return s, func() { cancel(); <-done }
}

// ended moves the clock second by second until the round is over.
func ended(t *testing.T, s *Service, c *clock) {
	t.Helper()
	waitFor(t, "end of the round", func() bool {
		if m := s.Meta(); !m.Running && !m.Finished.IsZero() {
			return true
		}
		c.add(time.Second)
		return false
	})
}

// D-143: one round per interval, also when the server restarts in between.
func TestOneRoundPerInterval(t *testing.T) {
	_, _, reg, o := setup(t)
	c := &clock{now: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
	o.Now, o.FirstDelay = c.get, time.Nanosecond
	s, stop := run(t, o)
	ended(t, s, c)
	first, calls := s.Meta(), reg.calls.Load()
	if first.Trigger != TriggerSchedule || !first.Next.Equal(first.Started.Add(24*time.Hour)) || calls != 2 {
		t.Fatalf("first round: %+v, %d calls", first, calls)
	}
	// Below the interval nothing is asked, neither in the same process nor after a restart.
	c.add(5 * time.Minute)
	time.Sleep(50 * time.Millisecond)
	stop()
	s, stop = run(t, o)
	c.add(23 * time.Hour)
	waitFor(t, "the first tick", func() bool { return !s.Meta().Next.IsZero() })
	time.Sleep(50 * time.Millisecond)
	m := s.Meta()
	if got := reg.calls.Load(); got != calls || m.Running || !m.Started.Equal(first.Started) || !m.Next.Equal(first.Next) || m.Finished.IsZero() {
		t.Errorf("checked again below the interval: %d calls, %+v", got-calls, m)
	}
	// After the interval the next round runs.
	c.add(time.Hour)
	waitFor(t, "the second round", func() bool { c.add(time.Second); return s.Meta().Started.After(first.Started) })
	ended(t, s, c)
	if got := reg.calls.Load(); got != calls+2 {
		t.Errorf("second round: %d calls", got-calls)
	}
	stop()
}

// A round that a restart cut off goes on with what it had left.
func TestRoundGoesOn(t *testing.T) {
	_, w, reg, o := setup(t)
	oneRegistry(w, reg) // the pause holds per registry
	c := &clock{now: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
	o.Now, o.FirstDelay = c.get, time.Nanosecond
	s, stop := run(t, o)
	// The clock moves only until the round has started: the pause keeps the second reference.
	waitFor(t, "the first check", func() bool {
		if s.Meta().Started.IsZero() {
			c.add(time.Nanosecond)
		}
		return s.Meta().Done == 1
	})
	stop()
	if m := s.Meta(); !m.Running || reg.calls.Load() != 1 {
		t.Fatalf("not cut off: %+v", m)
	}
	s, stop = run(t, o)
	ended(t, s, c)
	if m := s.Meta(); reg.calls.Load() != 2 || m.Total != 2 || m.Done != 2 || m.Trigger != TriggerSchedule {
		t.Errorf("after the restart: %d calls, %+v", reg.calls.Load(), m)
	}
	stop()
}

// A round by hand says so, and does not repeat what was checked a moment ago.
func TestManualRound(t *testing.T) {
	_, _, reg, o := setup(t)
	c := &clock{now: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
	o.Now, o.FirstDelay = c.get, time.Nanosecond
	s, stop := run(t, o)
	defer stop()
	ended(t, s, c)
	c.add(time.Hour)
	if n, err := s.CheckRefs([]string{"docker.io/library/nginx:latest"}); err != nil || n != 1 {
		t.Fatalf("asked: %d %v", n, err)
	}
	waitFor(t, "the asked check", func() bool { return len(s.Meta().Asked) == 0 })
	calls := reg.calls.Load()
	if err := s.CheckNow(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the manual round", func() bool { return s.Meta().Trigger == TriggerManual })
	ended(t, s, c)
	if got := reg.calls.Load(); got != calls+1 {
		t.Errorf("the manual round asked %d references, want only the other one", got-calls)
	}
}

// Times stored while the clock of the server was years ahead stop nothing once it is right:
// neither the rounds nor a check by hand, of everything or of one image.
func TestClockWasAhead(t *testing.T) {
	_, _, reg, o := setup(t)
	right := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	c := &clock{now: right.AddDate(10, 0, 0)}
	o.Now, o.FirstDelay = c.get, time.Nanosecond
	s, stop := run(t, o)
	ended(t, s, c)
	if err := s.CheckNow(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the manual round", func() bool { return s.Meta().Trigger == TriggerManual })
	ended(t, s, c)
	stop()

	c.mu.Lock()
	c.now = right
	c.mu.Unlock()
	// Before the first round: by hand both work at once.
	s, err := New(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	s.setMeta(func(m *Meta) { m.Enabled = true })
	if n, err := s.CheckRefs([]string{"docker.io/library/nginx:latest"}); err != nil || n != 1 {
		t.Errorf("one image by hand: %d %v", n, err)
	}
	if err := s.CheckNow(); err != nil {
		t.Errorf("everything by hand: %v", err)
	}
	// By itself: a whole round, and the next one after the interval.
	calls := reg.calls.Load()
	s, stop = run(t, o)
	defer stop()
	waitFor(t, "a round", func() bool {
		c.add(time.Second)
		m := s.Meta()
		return !m.Running && m.Finished.After(right) && m.Finished.Before(right.AddDate(1, 0, 0))
	})
	if m := s.Meta(); reg.calls.Load() != calls+2 || m.Trigger != TriggerSchedule || !m.Next.Equal(m.Started.Add(24*time.Hour)) {
		t.Errorf("after the clock was right: %d checks, %+v", reg.calls.Load()-calls, m)
	}
}

// D-130: the base that the Dockerfile in the repository names is asked for like a label.
func TestBaseFromDockerfile(t *testing.T) {
	_, w, reg, o := setup(t)
	w.hosts[0].StacksDir = "/opt/docker"
	reg.digests["docker.io/library/python:3.13"] = d1
	o.Bases = func(host, dir string, c protocol.Container) (buildbase.Base, bool) {
		if host != "nas" || dir != "/opt/docker" || c.Name != "3" {
			return buildbase.Base{}, false
		}
		return buildbase.Base{Image: "python:3.13", File: "nas/shop/Dockerfile"}, true
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, err := New(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	waitFor(t, "the result of the base", func() bool { r, ok := s.Result("docker.io/library/python:3.13"); return ok && r.Digest == d1 })
	cancel()
	<-done
	if st := s.Statuses(w.get()[0], w.config())[strings.Repeat("3", 64)]; st.Base != "docker.io/library/python:3.13" || st.BaseFrom != imageupd.FromDockerfile || st.BaseFile != "nas/shop/Dockerfile" {
		t.Errorf("status: %+v", st)
	}
}
