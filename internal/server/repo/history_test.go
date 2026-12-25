package repo

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

// The history of a folder: its entries, the commits that changed it with their files and
// trailers, the changes of one commit, the deleted files, and a draft that no ref names (D-188).
func TestHistory(t *testing.T) {
	e := open(t, nil, "")
	ctx := context.Background()
	commit := func(action string, edit Edit) string {
		t.Helper()
		edit.Subject = action + " subject"
		c, err := e.repo.Commit(ctx, Change{Action: action, Author: "Jane Doe", Trigger: "rosdock-user",
			Build: func(context.Context, *Snapshot) (Edit, error) { return edit, nil }})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c1 := commit("one", Edit{Write: map[string]File{"h/s/a.txt": {Data: []byte("a")}, "h/s/b.txt": {Data: []byte("b")},
		"h/s/sub/c.sh": {Data: []byte("c"), Executable: true}, "h/other/x.txt": {Data: []byte("x")}}})
	c2 := commit("two", Edit{Write: map[string]File{"h/other/x.txt": {Data: []byte("x2")}}})
	c3 := commit("three", Edit{Write: map[string]File{"h/s/a.txt": {Data: []byte("a2")}}, Delete: []string{"h/s/b.txt"}})
	head := e.repo.Head()

	tree, err := head.Tree(ctx, "h/s")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, x := range tree {
		paths = append(paths, x.Path)
	}
	if !slices.Equal(paths, []string{"h/s/a.txt", "h/s/sub/c.sh"}) {
		t.Errorf("tree: %v", paths)
	}
	if x, err := head.Entry(ctx, "h/s/sub/c.sh"); err != nil || x.Mode != "100755" || x.Size != 1 {
		t.Errorf("entry: %+v %v", x, err)
	}
	if x, err := head.Entry(ctx, "h/s/sub"); err != nil || x.Type != "tree" {
		t.Errorf("folder: %+v %v", x, err)
	}
	if _, err := head.Entry(ctx, "h/s/b.txt"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted entry: %v", err)
	}
	if b, err := head.ReadEntry(ctx, tree[0]); err != nil || string(b) != "a2" {
		t.Errorf("read entry: %q %v", b, err)
	}
	if _, err := head.ReadEntry(ctx, Entry{Mode: "120000", Type: "blob", OID: tree[0].OID}); !errors.Is(err, ErrNotRegular) {
		t.Errorf("a link was read: %v", err)
	}

	log, err := head.Log(ctx, "h/s", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(log) != 2 || log[0].Commit != c3 || log[1].Commit != c1 || log[0].Parent != c2 || log[1].Parent != "" {
		t.Fatalf("log: %+v", log)
	}
	if l := log[0]; l.Author != "Jane Doe" || l.Subject != "three subject" || l.Action != "three" || l.Trigger != "rosdock-user" || l.At.IsZero() ||
		!slices.Equal(l.Changes, []Diff{{Modified, "h/s/a.txt"}, {Deleted, "h/s/b.txt"}}) {
		t.Errorf("newest: %+v", l)
	}
	if len(log[1].Changes) != 3 {
		t.Errorf("first: %+v", log[1])
	}
	if page, err := head.Log(ctx, "h/s", 1, 1); err != nil || len(page) != 1 || page[0].Commit != c1 {
		t.Errorf("second page: %+v %v", page, err)
	}
	if page, err := head.Log(ctx, "h/s", 5, 1); err != nil || page == nil || len(page) != 0 {
		t.Errorf("past the end: %+v %v", page, err)
	}
	for _, bad := range [][2]int{{-1, 1}, {0, 0}, {0, 101}} {
		if _, err := head.Log(ctx, "h/s", bad[0], bad[1]); err == nil {
			t.Errorf("skip %d limit %d taken", bad[0], bad[1])
		}
	}
	if n, err := head.Count(ctx, "h/s"); err != nil || n != 2 {
		t.Errorf("count: %d %v", n, err)
	}

	ch, err := e.repo.At(c3).Changes(ctx, "h/s")
	if err != nil || ch.Parent != c2 || !slices.Equal(ch.Changes, []Diff{{Modified, "h/s/a.txt"}, {Deleted, "h/s/b.txt"}}) {
		t.Errorf("changes: %+v %v", ch, err)
	}
	if ch, err := e.repo.At(c1).Changes(ctx, "h/s"); err != nil || ch.Parent != "" || len(ch.Changes) != 3 {
		t.Errorf("changes of the first commit: %+v %v", ch, err)
	}
	if ch, err := e.repo.At(c2).Changes(ctx, "h/s"); err != nil || len(ch.Changes) != 0 || ch.Changes == nil {
		t.Errorf("a commit beside the folder: %+v %v", ch, err)
	}
	if _, err := e.repo.At(strings.Repeat("1", 40)).Changes(ctx, "h/s"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown commit: %v", err)
	}
	if d, err := head.Describe(ctx, []string{c1, c3}); err != nil || len(d) != 2 || d[0].Subject != "one subject" || d[1].Action != "three" {
		t.Errorf("describe: %+v %v", d, err)
	}

	del, err := head.Deleted(ctx, "h/s")
	if err != nil || len(del) != 1 || del["h/s/b.txt"] != c3 {
		t.Errorf("deleted: %v %v", del, err)
	}
	c4 := commit("four", Edit{Write: map[string]File{"h/s/b.txt": {Data: []byte("b again")}}})
	if del, err := e.repo.Head().Deleted(ctx, "h/s"); err != nil || len(del) != 0 {
		t.Errorf("deleted after it came back: %v %v", del, err)
	}

	// A draft is a commit on top of the head that no ref names.
	draft, err := e.repo.Draft(ctx, c4, Edit{Write: map[string]File{"h/s/a.txt": {Data: []byte("draft")}}, Delete: []string{"h/s/sub/c.sh"}})
	if err != nil || !ValidOID(draft) {
		t.Fatalf("draft: %q %v", draft, err)
	}
	if e.repo.Status().Head != c4 {
		t.Error("the draft moved the head")
	}
	if ok, _ := e.repo.Adopted(ctx, draft); ok {
		t.Error("a draft counts as taken over")
	}
	if b, err := e.repo.At(draft).ReadFile(ctx, "h/s/a.txt"); err != nil || string(b) != "draft" {
		t.Errorf("draft content: %q %v", b, err)
	}
	if ch, err := e.repo.At(draft).Changes(ctx, "h/s"); err != nil || ch.Parent != c4 || len(ch.Changes) != 2 {
		t.Errorf("draft changes: %+v %v", ch, err)
	}
	if _, err := e.repo.Draft(ctx, "HEAD", Edit{}); err == nil {
		t.Error("a draft on a ref name")
	}
	for _, bad := range []string{"", "../h", "h/.git"} {
		if _, err := head.Tree(ctx, bad); err == nil {
			t.Errorf("tree %q taken", bad)
		}
		if _, err := head.Log(ctx, bad, 0, 1); err == nil {
			t.Errorf("log %q taken", bad)
		}
	}
}
