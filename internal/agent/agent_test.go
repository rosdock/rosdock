package agent

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/agent/health"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/safefs"
)

// script answers pings with a fixed sequence of results and stops the loop at the end.
type script struct {
	mu      sync.Mutex
	results []error
	calls   int
	stop    context.CancelFunc
	check   func(call int)
}

func (s *script) Ping(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.check != nil {
		s.check(s.calls)
	}
	if s.calls >= len(s.results) {
		s.stop()
		return nil
	}
	err := s.results[s.calls]
	s.calls++
	return err
}

func TestLoop(t *testing.T) {
	d, err := safefs.PrivateDir(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var out bytes.Buffer
	log, h, _ := logx.New(logx.Options{Level: "info", Format: "text", Out: &out})
	ctx, cancel := context.WithCancel(context.Background())
	down := errors.New("connection refused")
	var states []error
	s := &script{results: []error{nil, down, down, down, nil, nil}, stop: cancel}
	s.check = func(call int) {
		// The heartbeat written after the previous round.
		if call > 0 {
			states = append(states, health.Check(d, time.Now()))
		}
	}
	Loop(ctx, log, s, d, time.Now, time.Millisecond, nil)
	h.Close()

	want := []bool{true, false, false, false, true, true} // healthy after each round
	if len(states) != len(want) {
		t.Fatalf("%d states: %v", len(states), states)
	}
	for i, ok := range want {
		if (states[i] == nil) != ok {
			t.Errorf("round %d: health %v, want healthy=%v", i, states[i], ok)
		}
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	// One error (three failures, suppressed repetitions counted at close), one recovery.
	var errorsSeen, recovered int
	for _, l := range lines {
		if strings.Contains(l, "level=error") && strings.Contains(l, "Docker does not answer") {
			errorsSeen++
		}
		if strings.Contains(l, "Docker answers again") {
			recovered++
		}
	}
	if errorsSeen != 2 || recovered != 1 { // the first error, and the count of the two repeats
		t.Errorf("log:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "repeated=2") {
		t.Errorf("no repetition count:\n%s", out.String())
	}
}
