package findings

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/store"
)

type fakeHosts struct {
	mu      sync.Mutex
	objs    map[string]*protocol.StateObjects
	cfg     *rosdockyml.Config
	changed []string
}

func (f *fakeHosts) options(db *store.DB, now *time.Time) ServiceOptions {
	return ServiceOptions{
		DB: db, Log: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), Now: func() time.Time { return *now },
		Input: func(agent string) (Input, bool) {
			f.mu.Lock()
			defer f.mu.Unlock()
			o, ok := f.objs[agent]
			return Input{Agent: agent, Objects: o, Config: f.cfg}, ok
		},
		Hosts: func() []string {
			f.mu.Lock()
			defer f.mu.Unlock()
			var out []string
			for a := range f.objs {
				out = append(out, a)
			}
			return out
		},
		Config:   func() *rosdockyml.Config { return f.cfg },
		OnChange: func(agent string) { f.changed = append(f.changed, agent) },
	}
}

// D-120: the table holds the current findings; first_seen survives changes and restarts; a
// finding that is gone and a host that is gone lose their rows.
func TestService(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "data"), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cfg, err := rosdockyml.FromFiles(map[string]string{rosdockyml.GlobalPath: "machines:\n  pve1: {}\nsites:\n  a:\n    machines:\n      pve1: {}\n"})
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeHosts{cfg: cfg, objs: map[string]*protocol.StateObjects{
		"nas": {Containers: []protocol.Container{socket(ctr("watch", "w", nil))}},
		"pi":  {Networks: []protocol.Network{network("spare", "", "", false)}},
	}}
	t0 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	now := t0
	s, err := NewService(ctx, f.options(db, &now))
	if err != nil {
		t.Fatal(err)
	}
	s.Changed("")
	s.Flush(ctx)
	if got := lines(s.All()); len(got) != 3 || got[0] != "error machine.duplicate machine pve1" {
		t.Fatalf("%v", got)
	}
	if c := s.Counts()["nas"]; c.Warnings != 1 || c.Errors != 0 {
		t.Errorf("counts: %+v", c)
	}

	// Later, a second finding: the first keeps its first_seen.
	now = t0.Add(time.Hour)
	f.mu.Lock()
	f.objs["nas"].Containers[0].Privileged = true
	f.mu.Unlock()
	f.changed = nil
	s.Changed("nas")
	s.Flush(ctx)
	if len(f.changed) != 1 || f.changed[0] != "nas" {
		t.Errorf("changed: %v", f.changed)
	}
	w, _ := s.Get(Key{Agent: "nas", Code: CodeSocketMounted, Kind: KindContainer, Object: "watch"})
	p, _ := s.Get(Key{Agent: "nas", Code: CodePrivileged, Kind: KindContainer, Object: "watch"})
	if !w.FirstSeen.Equal(t0) || !w.LastSeen.Equal(t0.Add(time.Hour)) || !p.FirstSeen.Equal(t0.Add(time.Hour)) {
		t.Errorf("times: %+v %+v", w, p)
	}

	// Nothing changed: no event; last_seen is written again only after refresh.
	f.changed = nil
	now = t0.Add(time.Hour + time.Minute)
	s.Changed("nas")
	s.Flush(ctx)
	if len(f.changed) != 0 {
		t.Errorf("event without change: %v", f.changed)
	}

	// A restart reads the table.
	s2, err := NewService(ctx, f.options(db, &now))
	if err != nil {
		t.Fatal(err)
	}
	if w2, ok := s2.Get(w.Key()); !ok || !w2.FirstSeen.Equal(t0) || len(s2.All()) != 4 {
		t.Errorf("after restart: %+v %v", w2, lines(s2.All()))
	}

	// The host pi is gone, the privilege too.
	f.mu.Lock()
	delete(f.objs, "pi")
	f.objs["nas"].Containers[0].Privileged = false
	f.mu.Unlock()
	s2.Changed("")
	s2.Flush(ctx)
	if got := lines(s2.All()); len(got) != 2 {
		t.Errorf("%v", got)
	}
	var n int
	if err := db.Read().QueryRow(`SELECT count(*) FROM findings`).Scan(&n); err != nil || n != 2 {
		t.Errorf("rows: %d %v", n, err)
	}
}

// TB6: a host keeps at most MaxPerHost findings, the worst ones; an error is never cut for hints.
func TestServiceCap(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "data"), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	objs := &protocol.StateObjects{}
	for i := range 1_800 {
		// Three findings each: all rights, all processes, no Compose.
		c := ctr(fmt.Sprintf("c%04d", i), "", nil)
		c.Privileged, c.PidMode = true, "host"
		objs.Containers = append(objs.Containers, c)
	}
	objs.Containers = append(objs.Containers, socket(publish(ctr("zz-last", "z", nil), "", 2375, 2375)))
	f := &fakeHosts{cfg: rosdockyml.Empty(), objs: map[string]*protocol.StateObjects{"nas": objs}}
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	s, err := NewService(ctx, f.options(db, &now))
	if err != nil {
		t.Fatal(err)
	}
	s.Changed("nas")
	s.Flush(ctx)
	got := s.Of("nas")
	if len(got) != MaxPerHost {
		t.Fatalf("%d findings", len(got))
	}
	if got[0].Level != Error || got[0].Code != CodeSocketPublic || got[len(got)-1].Level != Info {
		t.Errorf("first %s %s, last %s", got[0].Level, got[0].Code, got[len(got)-1].Level)
	}
	var n int
	if err := db.Read().QueryRow(`SELECT count(*) FROM findings`).Scan(&n); err != nil || n != MaxPerHost {
		t.Errorf("rows: %d %v", n, err)
	}
}
