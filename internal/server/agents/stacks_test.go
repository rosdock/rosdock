package agents

import (
	"testing"
	"time"
)

// Containers that change while a scan runs are read again a moment later, not after an hour.
func TestSoon(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	s := stackScan{next: now.Add(time.Hour)}
	s.soon(now)
	if !s.next.Equal(now.Add(scanSettle)) || s.again {
		t.Errorf("next %v, again %v", s.next, s.again)
	}
	s.soon(now.Add(time.Second)) // does not move on with every further change
	if !s.next.Equal(now.Add(scanSettle)) {
		t.Errorf("next %v", s.next)
	}
	s.done = make(chan struct{})
	if s.soon(now); !s.again {
		t.Error("a change during a scan is forgotten")
	}
}
