package tasks

import (
	"context"
	"errors"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/commitmsg"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/store"
	"github.com/rosdock/rosdock/web"
)

func service(t *testing.T, now time.Time) (*Service, *repo.Repo, *store.DB) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not found")
	}
	dir := filepath.Join(t.TempDir(), "data")
	log := slog.New(slog.DiscardHandler)
	ctx, cancel := context.WithCancel(context.Background())
	db, err := store.Open(ctx, dir, log)
	if err != nil {
		t.Fatal(err)
	}
	r, err := repo.Open(ctx, repo.Options{GitPath: git, DataDir: dir, Branch: "main", Log: log})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; _ = db.Close() })
	msgs, err := commitmsg.Load(web.Locales(), "en")
	if err != nil {
		t.Fatal(err)
	}
	berlin, _ := time.LoadLocation("Europe/Berlin")
	return New(Options{Repo: r, Audit: audit.New(db, log), Msgs: msgs, Zone: berlin, Now: func() time.Time { return now }, Log: log}), r, db
}

func TestService(t *testing.T) {
	ctx := context.Background()
	// 23:30 UTC is already the next day in Berlin.
	s, r, _ := service(t, time.Date(2027, 3, 9, 23, 30, 0, 0, time.UTC))
	l, err := s.List(ctx)
	if err != nil || len(l.Tasks) != 0 || l.Today != "2027-03-10" {
		t.Fatalf("%+v %v", l, err)
	}
	f := Fields{Title: "Backups prüfen", Priority: PriorityNormal, Tags: []string{"Wartung"}, Due: "2027-03-01", Repeat: RepeatMonthly,
		Links: []Link{{Host: "nas", Volume: "data"}}}
	id, err := s.Create(ctx, f, "- [ ] Snapshot\n- [x] Restore\n", FromUI, "admin")
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.Get(ctx, id)
	if err != nil || task.Created.By != "admin" || task.Body != "- [ ] Snapshot\n- [x] Restore" {
		t.Fatalf("%+v %v", task, err)
	}
	if l, _ = s.List(ctx); len(l.Tasks) != 1 || l.Tasks[0].Body != "" {
		t.Fatalf("%+v", l.Tasks)
	}

	// A change that did not see the last one is refused.
	if err := s.Check(ctx, id, task.Version, 0, false, true, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(ctx, id, task.Version, f, "x", "admin"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale version: %v", err)
	}
	task, _ = s.Get(ctx, id)
	if !strings.HasPrefix(task.Body, "- [x] Snapshot") {
		t.Fatalf("%q", task.Body)
	}
	if err := s.Check(ctx, id, task.Version, 0, false, false, "admin"); !errors.Is(err, ErrConflict) {
		t.Fatalf("box in another state: %v", err)
	}

	// Done: the next task comes in the same commit, with empty boxes, and the done one stops repeating.
	next, err := s.SetDone(ctx, id, task.Version, true, "bob")
	if err != nil || next == "" {
		t.Fatalf("%q %v", next, err)
	}
	done, _ := s.Get(ctx, id)
	n, _ := s.Get(ctx, next)
	if done.Status != StatusDone || done.Done.By != "bob" || done.Repeat != "" || n.Status != StatusOpen || n.Due != "2027-04-01" ||
		n.Repeat != RepeatMonthly || strings.Contains(n.Body, "[x]") || len(n.Links) != 1 {
		t.Fatalf("%+v\n%+v", done, n)
	}
	if _, err := s.Next(ctx, id, done.Version, "bob"); !errors.Is(err, ErrNoRepeat) {
		t.Fatalf("next of a task that no longer repeats: %v", err)
	}
	if _, err := s.SetDone(ctx, id, done.Version, false, "bob"); err != nil {
		t.Fatal(err)
	}
	if reopened, _ := s.Get(ctx, id); reopened.Status != StatusOpen || reopened.Done != nil {
		t.Fatalf("%+v", reopened)
	}

	// Done by hand in the repository: no next task, until somebody asks for it.
	hand := "---\ntitle: Zertifikat\nstatus: done\ndue: 2027-01-05\nrepeat: weekly\ncreated: {at: 2027-01-01T00:00:00Z, by: x}\n" +
		"done: {at: 2027-01-06T00:00:00Z, by: x}\n---\n"
	commit(t, r, map[string]string{"_tasks/zertifikat.md": hand, "_tasks/Kaputt.md": hand, "_tasks/bad.md": "nope", "_tasks/sub/x.md": hand})
	l, _ = s.List(ctx)
	if len(l.Tasks) != 3 || len(l.Problems) != 2 || l.Problems[0].Path != "_tasks/Kaputt.md" || l.Problems[1].Path != "_tasks/bad.md" {
		t.Fatalf("%+v %+v", l.Tasks, l.Problems)
	}
	z, _ := s.Get(ctx, "zertifikat")
	nz, err := s.Next(ctx, "zertifikat", z.Version, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if t2, _ := s.Get(ctx, nz); t2.Due != "2027-03-16" {
		t.Fatalf("%+v", t2)
	}
	if z, _ = s.Get(ctx, "zertifikat"); z.Repeat != "" {
		t.Fatalf("%+v", z)
	}

	// Rules and deletion.
	if _, err := s.Create(ctx, Fields{Title: " ", Priority: PriorityLow}, "", FromUI, "admin"); !isInvalid(err) {
		t.Fatalf("empty title: %v", err)
	}
	if _, err := s.Create(ctx, Fields{Title: "x", Priority: PriorityLow}, strings.Repeat("a", MaxBodyBytes+1), FromUI, "admin"); !isInvalid(err) {
		t.Fatalf("long text: %v", err)
	}
	if err := s.Delete(ctx, "zertifikat", "old", "admin"); !errors.Is(err, ErrConflict) {
		t.Fatalf("delete with an old version: %v", err)
	}
	if err := s.Delete(ctx, "zertifikat", z.Version, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, "zertifikat"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted: %v", err)
	}
	if err := s.Delete(ctx, "../x", "v", "admin"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bad id: %v", err)
	}
}

func isInvalid(err error) bool {
	var inv *InvalidError
	return errors.As(err, &inv)
}

func commit(t *testing.T, r *repo.Repo, files map[string]string) {
	t.Helper()
	e := repo.Edit{Subject: "test", Write: map[string]repo.File{}}
	for p, c := range files {
		e.Write[p] = repo.File{Data: []byte(c)}
	}
	if _, err := r.Commit(context.Background(), repo.Change{Action: "test", Author: "a", Trigger: "a",
		Build: func(context.Context, *repo.Snapshot) (repo.Edit, error) { return e, nil }}); err != nil {
		t.Fatal(err)
	}
}
