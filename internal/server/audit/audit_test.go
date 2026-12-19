package audit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/server/store"
)

func newLog(t *testing.T) (*Log, *time.Time) {
	t.Helper()
	// A directory below t.TempDir: rosdock creates it with 0700. t.TempDir itself has 0777 minus
	// the umask, which a runner with umask 0 leaves open to everyone (refused by the store).
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "data"), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	l := New(db, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }
	return l, &now
}

func failed(ip string) Entry {
	return Entry{Level: Warn, Code: LoginFailed, Actor: "unknown", Result: Rejected, Params: map[string]string{"ip": ip, "factor": "password"}}
}

func TestRecordAndQuery(t *testing.T) {
	l, now := newLog(t)
	ctx := context.Background()
	var mu sync.Mutex
	var notified []Entry
	l.Subscribe(func(e Entry) { mu.Lock(); notified = append(notified, e); mu.Unlock() })

	for i := range 5 {
		*now = now.Add(time.Second)
		if err := l.Record(ctx, failed("192.0.2."+strconv.Itoa(i))); err != nil {
			t.Fatal(err)
		}
	}
	*now = now.Add(time.Second)
	if err := l.Record(ctx, Entry{Level: Info, Code: LoginSucceeded, Actor: ActorUser, Result: OK, Params: map[string]string{"ip": "192.0.2.9"}}); err != nil {
		t.Fatal(err)
	}
	got, next, err := l.Query(ctx, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 6 || next != "" {
		t.Fatalf("got %d entries, next %q", len(got), next)
	}
	if got[0].Code != LoginSucceeded || got[0].Actor != ActorUser || got[0].Params["ip"] != "192.0.2.9" || got[0].Result != OK {
		t.Errorf("newest = %+v", got[0])
	}
	if got[5].Params["ip"] != "192.0.2.0" || got[5].Level != Warn || !got[5].Time.Equal(time.Date(2026, 12, 12, 12, 0, 1, 0, time.UTC)) {
		t.Errorf("oldest = %+v", got[5])
	}
	if len(notified) != 6 {
		t.Errorf("notified %d", len(notified))
	}

	// Filters
	cases := []struct {
		f    Filter
		want int
	}{
		{Filter{Levels: []Level{Warn}}, 5},
		{Filter{Levels: []Level{Info, Error}}, 1},
		{Filter{Code: "auth."}, 6},
		{Filter{Code: LoginFailed}, 5},
		{Filter{Code: "auth.login"}, 0},
		{Filter{Actor: ActorUser}, 1},
		{Filter{From: time.Date(2026, 12, 12, 12, 0, 3, 0, time.UTC)}, 4},
		{Filter{To: time.Date(2026, 12, 12, 12, 0, 3, 0, time.UTC)}, 2},
		{Filter{Agent: "web-01"}, 0},
		{Filter{Trigger: TriggerPerson}, 6},
		{Filter{Trigger: TriggerAuto}, 0},
	}
	for _, c := range cases {
		got, _, err := l.Query(ctx, c.f)
		if err != nil || len(got) != c.want {
			t.Errorf("%+v: %d entries, want %d (%v)", c.f, len(got), c.want, err)
		}
	}

	// Pages
	page1, next, err := l.Query(ctx, Filter{Limit: 4})
	if err != nil || len(page1) != 4 || next == "" {
		t.Fatalf("page 1: %d %q %v", len(page1), next, err)
	}
	page2, next2, err := l.Query(ctx, Filter{Limit: 4, Before: next})
	if err != nil || len(page2) != 2 || next2 != "" {
		t.Fatalf("page 2: %d %q %v", len(page2), next2, err)
	}
	if page2[0].ID >= page1[3].ID {
		t.Error("pages overlap")
	}
}

func TestInvalidFilters(t *testing.T) {
	l, _ := newLog(t)
	for _, f := range []Filter{
		{Limit: -1}, {Limit: MaxLimit + 1}, {Levels: []Level{"debug"}}, {Code: "auth.%"}, {Code: "AUTH"},
		{Code: "auth..x"}, {Code: "x' OR '1'='1"}, {Before: "1 OR 1=1"},
	} {
		if _, _, err := l.Query(context.Background(), f); !errors.Is(err, ErrFilter) {
			t.Errorf("%+v: %v", f, err)
		}
	}
}

func TestRecordRefusesUnknown(t *testing.T) {
	l, _ := newLog(t)
	bad := []Entry{
		{Level: Info, Code: "auth.unknown", Actor: "a", Result: OK},
		{Level: Info, Code: LoginSucceeded, Actor: "a", Result: OK, Params: map[string]string{"password": "x"}},
		{Level: "debug", Code: LoginSucceeded, Actor: "a", Result: OK},
		{Level: Info, Code: LoginSucceeded, Actor: "a", Result: "maybe"},
		{Level: Info, Code: LoginSucceeded, Result: OK},
	}
	for _, e := range bad {
		if err := l.Record(context.Background(), e); err == nil {
			t.Errorf("%+v accepted", e)
		}
	}
}

func TestCountErrors(t *testing.T) {
	l, now := newLog(t)
	ctx := context.Background()
	// No event of stage A2 has level error yet; the count works on any code.
	e := failed("192.0.2.1")
	e.Level = Error
	for range 3 {
		if err := l.Record(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	*now = now.Add(25 * time.Hour)
	if err := l.Record(ctx, e); err != nil {
		t.Fatal(err)
	}
	n, err := l.CountErrors(ctx, now.Add(-24*time.Hour))
	if err != nil || n != 1 {
		t.Errorf("errors in 24 h = %d %v", n, err)
	}
}

// A cleanup that the end of the server cuts short reports no error (seen in CI: the
// start-up cleanup ran at shutdown on a slow runner and logged "context canceled").
func TestCleanupCanceledLogsNothing(t *testing.T) {
	l, now := newLog(t)
	var out bytes.Buffer
	l.log = slog.New(slog.NewTextHandler(&out, nil))
	if err := l.Record(context.Background(), failed("192.0.2.1")); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(8 * 24 * time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := l.Cleanup(ctx, 7); err == nil {
		t.Fatal("cleanup with an ended context gave no error")
	}
	if out.Len() != 0 {
		t.Errorf("logged: %s", out.String())
	}
}

func TestCleanupClosedLogsNothing(t *testing.T) {
	l, now := newLog(t)
	var out bytes.Buffer
	l.log = slog.New(slog.NewTextHandler(&out, nil))
	if err := l.Record(context.Background(), failed("192.0.2.1")); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(8 * 24 * time.Hour)
	if err := l.db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Cleanup(context.Background(), 7); !errors.Is(err, store.ErrClosed) {
		t.Fatalf("err = %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("logged: %s", out.String())
	}
}

func TestEnded(t *testing.T) {
	for err, want := range map[error]bool{
		context.Canceled:                          true,
		context.DeadlineExceeded:                  true,
		store.ErrClosed:                           true,
		fmt.Errorf("write: %w", context.Canceled): true,
		errors.New("disk I/O error"):              false,
	} {
		if got := ended(err); got != want {
			t.Errorf("ended(%v) = %v", err, got)
		}
	}
}

func TestCleanup(t *testing.T) {
	l, now := newLog(t)
	ctx := context.Background()
	for range 3 {
		if err := l.Record(ctx, failed("192.0.2.1")); err != nil {
			t.Fatal(err)
		}
	}
	*now = now.Add(6 * 24 * time.Hour)
	if err := l.Record(ctx, failed("192.0.2.2")); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(2 * 24 * time.Hour) // the first three are 8 days old, the fourth 2 days

	if n, err := l.Cleanup(ctx, 0); err != nil || n != 0 {
		t.Errorf("retention 0 removed %d (%v)", n, err)
	}
	n, err := l.Cleanup(ctx, 7)
	if err != nil || n != 3 {
		t.Fatalf("removed %d (%v)", n, err)
	}
	got, _, _ := l.Query(ctx, Filter{})
	if len(got) != 2 || got[0].Code != Cleaned || got[0].Params["count"] != "3" || got[0].Actor != ActorBot || got[1].Params["ip"] != "192.0.2.2" {
		t.Errorf("after cleanup: %+v", got)
	}
	// Nothing to remove: no further entry.
	if n, err := l.Cleanup(ctx, 7); err != nil || n != 0 {
		t.Errorf("second cleanup removed %d (%v)", n, err)
	}
	got, _, _ = l.Query(ctx, Filter{})
	if len(got) != 2 {
		t.Errorf("second cleanup recorded itself: %d entries", len(got))
	}
}

func TestCodesHaveParameters(t *testing.T) {
	for code, params := range Codes {
		if !codeFilter.MatchString(code) || code[len(code)-1] == '.' {
			t.Errorf("%s: invalid code", code)
		}
		for _, p := range params {
			if p == "" {
				t.Errorf("%s: empty parameter name", code)
			}
		}
	}
}
