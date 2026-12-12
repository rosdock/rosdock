package agents

import (
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
)

// The nonce cache refuses a replay within the window and forgets what is older: many
// senders that sent once (enroll attempts with fresh keys) and the old nonces of an agent do
// not stay in memory.
func TestNonceCacheSweeps(t *testing.T) {
	c := newNonceCache()
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	agent := protocol.KeyID{1}
	if !c.add(agent, "n1", now) || c.add(agent, "n1", now.Add(time.Minute)) {
		t.Fatal("replay within the window accepted, or first message refused")
	}
	for i := range 1000 {
		if !c.add(protocol.KeyID{2, byte(i >> 8), byte(i)}, "x", now) {
			t.Fatal("first message of a sender refused")
		}
	}
	if len(c.senders) != 1001 {
		t.Fatalf("%d senders", len(c.senders))
	}

	later := now.Add(protocol.NonceWindow + time.Minute)
	if !c.add(agent, "n2", later) {
		t.Fatal("new nonce refused")
	}
	if len(c.senders) != 1 || len(c.senders[agent]) != 1 {
		t.Fatalf("after the window: %d senders, %d nonces of the agent", len(c.senders), len(c.senders[agent]))
	}
	if !c.add(agent, "n1", later) {
		t.Fatal("a nonce older than the window still refused")
	}
}
