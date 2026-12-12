package tokens

import (
	"context"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/store"
)

// A flood of requests without a token from many addresses keeps the table of refusals
// bounded: IPv6 addresses count per /64, and beyond maxRefused new addresses share one entry.
func TestRefusalsBounded(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "d")
	if err := os.Mkdir(dir, 0o700); err != nil { // t.TempDir may follow a umask of 0000
		t.Fatal(err)
	}
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	db, err := store.Open(ctx, dir, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s := New(db, audit.New(db, log), log, nil)
	s.maxRefused = 50 // every new address writes an audit entry
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	// One /64 is one sender, whatever address it uses.
	for i := range 300 {
		s.refuse(ctx, netip.AddrFrom16([16]byte{0x20, 0x01, 0x0d, 0xb8, 15: byte(i)}))
	}
	if len(s.refused) != 1 {
		t.Fatalf("one /64 gave %d entries", len(s.refused))
	}

	// Many senders: the table stops growing at maxRefused.
	for i := range s.maxRefused + 20 {
		s.refuse(ctx, netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)}))
	}
	if n := len(s.refused); n > s.maxRefused+1 {
		t.Fatalf("%d entries, at most %d expected", n, s.maxRefused+1)
	}
	if s.refused["*"] == nil {
		t.Fatal("no shared entry for the addresses beyond the limit")
	}

	// A minute later the old entries are swept.
	now = now.Add(time.Minute)
	s.refuse(ctx, netip.MustParseAddr("192.0.2.1"))
	if n := len(s.refused); n != 1 {
		t.Fatalf("%d entries after the sweep, 1 expected", n)
	}
}
