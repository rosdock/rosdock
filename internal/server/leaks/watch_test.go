package leaks

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// D-161: the watch checks the files of the commit asked for, again only contents it has not
// checked, and tells when the leaks changed.
func TestWatch(t *testing.T) {
	s := scanner(t)
	// A wrapper that counts the files gitleaks gets.
	real := s.Path
	wrapper := filepath.Join(t.TempDir(), "gitleaks")
	if err := os.WriteFile(wrapper, []byte("#!/bin/sh\nfor d in \"$@\"; do :; done\n[ \"${d##*/}\" = plain ] && ls \"$d\" | wc -l >> \""+wrapper+".count\"\nexec "+real+" \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	s.Path = wrapper
	commits := map[string]map[string][]byte{
		"c1": {"nas/shop/compose.yaml": []byte("x:\n  DB_PASSWORD: hunter22secret\n"), "nas/shop/clean.yaml": []byte("a: 1\n")},
		"c2": {"nas/shop/compose.yaml": []byte("x:\n  DB_PASSWORD: hunter22secret\n"), "nas/shop/clean.yaml": []byte("a: 1\n"),
			"docs/notes.md": []byte("x:\n  DB_PASSWORD: hunter22secret\n"), "nas/web/app.env": []byte("A=1\n\nAPI_TOKEN=zz9988776655\n")},
	}
	unread := map[string][]string{"c2": {"nas/huge.sql"}}
	changes := make(chan struct{}, 4)
	w := NewWatch(WatchOptions{Scanner: s, Log: slog.New(slog.DiscardHandler),
		Read: func(_ context.Context, c string) (map[string][]byte, []string, error) {
			return commits[c], unread[c], nil
		},
		OnChange: func() { changes <- struct{}{} }})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)
	wait := func() {
		t.Helper()
		select {
		case <-changes:
		case <-time.After(30 * time.Second):
			t.Fatal("no change")
		}
	}
	w.Update("c1")
	wait()
	if got, want := w.Leaks(), []Leak{{Path: "nas/shop/compose.yaml", Line: 2, Rule: "rosdock-password-assignment"}}; !slices.Equal(got, want) {
		t.Fatalf("c1: %+v", got)
	}
	w.Update("c2")
	wait()
	got := w.Leaks()
	want := []Leak{
		{Path: "docs/notes.md", Line: 2, Rule: "rosdock-password-assignment"},
		{Path: "nas/huge.sql", Line: 1, Rule: RuleUnchecked},
		{Path: "nas/shop/compose.yaml", Line: 2, Rule: "rosdock-password-assignment"},
		{Path: "nas/web/app.env", Line: 3, Rule: "rosdock-password-assignment"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("c2: %+v", got)
	}
	if of := Of(got, "nas"); !slices.Equal(of, []Leak{{Path: "huge.sql", Line: 1, Rule: RuleUnchecked}, {Path: "shop/compose.yaml", Line: 2, Rule: "rosdock-password-assignment"}, {Path: "web/app.env", Line: 3, Rule: "rosdock-password-assignment"}}) {
		t.Errorf("of nas: %+v", of)
	}
	// c1 had two files; c2 brought two new ones. notes.md has the content of compose.yaml, but
	// another name, which some rules look at; app.env is new.
	b, err := os.ReadFile(wrapper + ".count")
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "2\n2\n" {
		t.Errorf("files per call: %q", b)
	}
	// The same commit again checks nothing.
	w.Update("c2")
	w.Update("c1")
	wait()
	if got := w.Leaks(); len(got) != 1 {
		t.Errorf("back to c1: %+v", got)
	}
	if b, _ := os.ReadFile(wrapper + ".count"); string(b) != "2\n2\n" {
		t.Errorf("checked again: %q", b)
	}
}
