package agents

import (
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
)

// The age of the data: the agent sends only changes, so the time of a read that found its
// state unchanged (StateRef.Read) becomes the time of the data, for the state the server
// has only, never earlier and never in the future; open pages hear of it only after a while.
func TestStillTrue(t *testing.T) {
	clk := &clock{now: t0}
	r, _ := testRegistry(t, clk)
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.byName["nas.example.org"]
	if r.stillTrue(a, "", 0, t0) {
		t.Fatal("fresh before any state")
	}
	if applied, _, _ := r.applyState(a, protocol.State{Mode: protocol.StateFull, Epoch: "e", Seq: 3, Objects: &protocol.StateObjects{}}, t0); !applied {
		t.Fatal("state not applied")
	}
	clk.set(t0.Add(3 * time.Minute))
	for _, c := range []struct {
		name  string
		epoch string
		seq   uint64
		read  time.Time
	}{
		{"another epoch", "f", 3, t0.Add(time.Minute)},
		{"another delivery", "e", 2, t0.Add(time.Minute)},
		{"not later", "e", 3, t0},
		{"in the future", "e", 3, t0.Add(3*time.Minute + protocol.MaxClockSkew + time.Second)},
	} {
		if r.stillTrue(a, c.epoch, c.seq, c.read) || !a.collected.Equal(t0) {
			t.Errorf("%s: taken, collected %v", c.name, a.collected)
		}
	}
	if r.stillTrue(a, "e", 3, t0.Add(30*time.Second)) || !a.collected.Equal(t0.Add(30*time.Second)) {
		t.Errorf("30 seconds later: collected %v, or the pages were told", a.collected)
	}
	if !r.stillTrue(a, "e", 3, t0.Add(3*time.Minute)) || !a.collected.Equal(t0.Add(3*time.Minute)) {
		t.Errorf("after a while: collected %v, or the pages were not told", a.collected)
	}
	// Reads every 30 seconds, as the agent does (KI review of the fresh event): each moves the
	// time of the data, and the pages hear of it every 2 minutes, not never.
	told := 0
	for i := 1; i <= 8; i++ {
		at := t0.Add(3*time.Minute + time.Duration(i)*30*time.Second)
		clk.set(at)
		if r.stillTrue(a, "e", 3, at) {
			told++
		}
		if !a.collected.Equal(at) {
			t.Fatalf("read %d: collected %v", i, a.collected)
		}
	}
	if told != 2 {
		t.Errorf("reads every 30 seconds for 4 minutes told the pages %d times, want 2", told)
	}
	// A delivery counts as heard of: the next read within 2 minutes tells nothing.
	clk.set(t0.Add(8 * time.Minute))
	if applied, _, _ := r.applyState(a, protocol.State{Mode: protocol.StateFull, Epoch: "e", Seq: 4, Objects: &protocol.StateObjects{}}, t0.Add(8*time.Minute)); !applied {
		t.Fatal("second state not applied")
	}
	if r.stillTrue(a, "e", 4, t0.Add(9*time.Minute)) {
		t.Error("a read a minute after a delivery told the pages")
	}
}
