package server

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/store"
)

// A count cut off by the shutdown logs nothing: at log level warn the server writes only its
// start line (TestRunAndHealthcheck), and the findings ask for a count right at the start.
func TestNavCountAtShutdown(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelWarn}))
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "data"), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	n := newNav(audit.New(db, log), log)
	n.findings = func() int { return 2 }

	if info, err := n.count(context.Background()); err != nil || info.Findings != 2 {
		t.Fatalf("%+v %v", info, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := n.count(ctx); err == nil {
		t.Fatal("no error after cancel")
	}
	n.changed()
	n.run(ctx) // returns at once and counts nothing
	if out.Len() != 0 {
		t.Errorf("log: %s", out.String())
	}
}
