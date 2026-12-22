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
}
