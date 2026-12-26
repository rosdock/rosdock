package agents

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/repo"
)

// archiveEntryAt commits files into the archive entry name of nas, with the action of a remove
// into the archive without volumes, and returns the commit.
func archiveEntryAt(t *testing.T, e *deployEnv, name string, files map[string]string) string {
	t.Helper()
	edit := repo.Edit{Write: map[string]repo.File{}, Subject: "test"}
	for p, c := range files {
		edit.Write[ArchiveFolder(nas, name)+"/"+p] = repo.File{Data: []byte(c)}
	}
	c, err := e.repo.Commit(context.Background(), repo.Change{Action: ActionArchiveStackNoData, Author: "remover", Trigger: "remover",
		Build: func(context.Context, *repo.Snapshot) (repo.Edit, error) { return edit, nil }})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// D-189: the files of an archived stack are saved in one commit without asking a host, and the
// archive still names the commit that archived the entry, with its mark without volumes.
func TestArchiveSave(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	archived := archiveEntryAt(t, e, "old", map[string]string{"compose.yaml": composeText, "app.conf": "a\n", ".env": "DB_PW=hunter2-long-value\n"})
	files, err := e.r.ArchiveFiles(ctx, nas, "old")
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.r.SaveArchived(ctx, SaveRequest{Host: nas, Stack: "old", Base: files.Commit, Actor: "rosdock-user", Files: []SaveFile{
		{Path: "compose.yaml", OID: oidOf(t, files, "compose.yaml"), Content: composeText + "# changed\n"},
		{Path: "notes.md", Content: "moved to the new NAS\n"},
		{Path: "app.conf", OID: oidOf(t, files, "app.conf"), Delete: true},
	}})
	if err != nil || res.Commit == "" || res.Commit != headOf(e) || len(res.Saved) != 2 || len(res.Deleted) != 1 || res.Objects["notes.md"] == "" {
		t.Fatalf("save: %+v %v", res, err)
	}
	dir := ArchiveFolder(nas, "old")
	if got := readHead(t, e, dir+"/compose.yaml"); got != composeText+"# changed\n" {
		t.Errorf("compose.yaml: %q", got)
	}
	if _, err := e.repo.Head().ReadFile(ctx, dir+"/app.conf"); !errors.Is(err, repo.ErrNotFound) {
		t.Errorf("app.conf: %v", err)
	}
	log, err := e.repo.Head().Log(ctx, dir, 0, 1)
	if err != nil || len(log) != 1 || log[0].Action != ActionEditArchivedStack || log[0].Subject != "Archive: files of "+dir+" changed" {
		t.Errorf("commit: %+v %v", log, err)
	}
	if p := auditParams(t, e, audit.StackArchiveSaved); len(p) != 1 || p[0]["stack"] != "old" || p[0]["folder"] != dir || p[0]["files"] != "2" ||
		p[0]["deleted"] != "1" || !strings.Contains(p[0]["paths"], "notes.md") {
		t.Errorf("audit: %v", p)
	}
	// No host was asked to check, and no job is left.
	e.r.mu.Lock()
	jobs := len(e.r.jobs)
	e.r.mu.Unlock()
	if jobs != 0 {
		t.Errorf("%d jobs", jobs)
	}
	list, err := e.r.Archive(ctx)
	if err != nil || len(list.Items) != 1 {
		t.Fatalf("archive: %+v %v", list, err)
	}
	it := list.Items[0]
	if it.Commit != archived || it.Actor != "remover" || !it.WithoutVolumes || it.Changed == nil || it.Files != 3 {
		t.Errorf("entry: %+v", it)
	}
}

// Saving into the archive refuses what saving a stack refuses, and more: a finding cannot be
// saved on purpose, and no value of the .env of the entry may stand readable in a file.
func TestArchiveSaveRefusals(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	archiveEntryAt(t, e, "old", map[string]string{"compose.yaml": composeText, ".env": "DB_PW=hunter2-long-value\n"})
	archiveEntryAt(t, e, "bare", map[string]string{"compose.yaml": composeText, "app.conf": "a\n"})
	files, err := e.r.ArchiveFiles(ctx, nas, "old")
	if err != nil {
		t.Fatal(err)
	}
	head := headOf(e)
	save := func(f SaveFile, reasons map[string]string) (SaveResult, error) {
		return e.r.SaveArchived(ctx, SaveRequest{Host: nas, Stack: "old", Base: files.Commit, Actor: "rosdock-user", Files: []SaveFile{f}, Reasons: reasons})
	}
	var inv *InvalidError
	if _, err := save(SaveFile{Path: "notes.md", Content: "SECRET=x\n"}, map[string]string{"notes.md": "a test value"}); !errors.As(err, &inv) {
		t.Errorf("reasons: %v", err)
	}
	if res, err := save(SaveFile{Path: "notes.md", Content: "SECRET=x\n"}, nil); err != nil || len(res.Leaks) != 1 || res.Commit != "" {
		t.Errorf("finding: %+v %v", res, err)
	}
	if res, err := save(SaveFile{Path: "compose.yaml", OID: strings.Repeat("a", 40), Content: "x\n"}, nil); err != nil || len(res.Conflicts) != 1 || res.Commit != "" {
		t.Errorf("conflict: %+v %v", res, err)
	}
	var me *MoveError
	if _, err := save(SaveFile{Path: "notes.md", Content: "the password is hunter2-long-value\n"}, nil); !errors.As(err, &me) || me.Why != MoveElsewhere || me.Name != "DB_PW" {
		t.Errorf("readable value: %v", err)
	}
	var ref *EditRefusedError
	if _, err := save(SaveFile{Path: ".env", OID: strings.Repeat("b", 40), Content: "DB_PW=x\n"}, nil); !errors.As(err, &ref) || ref.Why != WhySecret {
		t.Errorf("the .env: %v", err)
	}
	if _, err := e.r.SaveArchived(ctx, SaveRequest{Host: nas, Stack: "gone", Base: files.Commit, Actor: "rosdock-user",
		Files: []SaveFile{{Path: "a.txt", Content: "a\n"}}}); !errors.Is(err, ErrArchiveNotFound) {
		t.Errorf("no entry: %v", err)
	}
	if _, err := e.r.SaveArchived(ctx, SaveRequest{Host: nas, Stack: "old", Base: strings.Repeat("c", 40), Actor: "rosdock-user",
		Files: []SaveFile{{Path: "a.txt", Content: "a\n"}}}); !errors.Is(err, ErrCommitUnknown) {
		t.Errorf("unknown base: %v", err)
	}
	// Deleting every file is deleting the entry for good, which has its own route; one file
	// written in their place keeps it.
	bare, err := e.r.ArchiveFiles(ctx, nas, "bare")
	if err != nil {
		t.Fatal(err)
	}
	var all []SaveFile
	for _, f := range bare.Files {
		all = append(all, SaveFile{Path: f.Path, OID: f.OID, Delete: true})
	}
	if _, err := e.r.SaveArchived(ctx, SaveRequest{Host: nas, Stack: "bare", Base: bare.Commit, Actor: "rosdock-user", Files: all}); !errors.As(err, &inv) {
		t.Errorf("deleting every file: %v", err)
	}
	if headOf(e) != head {
		t.Error("a refused save made a commit")
	}
	res, err := e.r.SaveArchived(ctx, SaveRequest{Host: nas, Stack: "bare", Base: bare.Commit, Actor: "rosdock-user",
		Files: append(all, SaveFile{Path: "README.md", Content: "kept for later\n"})})
	if err != nil || res.Commit == "" {
		t.Fatalf("replacing every file: %+v %v", res, err)
	}
}
