package tokens

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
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

// At most maxTokens tokens that still work: revoked and expired ones do not count.
func TestLimitCountsWorkingTokens(t *testing.T) {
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
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	create := func(name string, days int) (*Token, error) {
		_, tok, err := s.Create(ctx, CreateRequest{Name: name, Rights: Rights, All: true, ExpiresDays: days}, "rosdock-user")
		return tok, err
	}
	tooMany := func(err error) bool {
		var re *RequestError
		return errors.As(err, &re) && re.Code == CodeTooMany
	}

	short, err := create("short", 1)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < maxTokens; i++ {
		if _, err := create(fmt.Sprintf("t%d", i), 90); err != nil {
			t.Fatalf("token %d: %v", i, err)
		}
	}
	if _, err := create("over", 90); !tooMany(err) {
		t.Fatalf("token %d: %v", maxTokens+1, err)
	}
	// One expires: there is room for one more.
	now = short.Expires
	if _, err := create("after-expiry", 90); err != nil {
		t.Fatalf("after one expired: %v", err)
	}
	if _, err := create("over2", 90); !tooMany(err) {
		t.Fatalf("again full: %v", err)
	}
	// One is revoked: room again.
	list, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list, func(tok Token) bool { return tok.Name == "t1" })
	if i < 0 {
		t.Fatal("t1 not listed")
	}
	if err := s.Revoke(ctx, list[i].ID, "rosdock-user"); err != nil {
		t.Fatal(err)
	}
	if _, err := create("after-revoke", 90); err != nil {
		t.Fatalf("after one revoked: %v", err)
	}
}
