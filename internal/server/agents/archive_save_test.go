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

// A value of the .env counts only where a save makes it stand readable more often than before:
// the name of a database may stand in an image (D-189). A refusal is a warning in the audit log
// with the name, never the value.
func TestArchiveSaveValues(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	compose := "services:\n  db:\n    image: nextcloud:28\n"
	archiveEntryAt(t, e, "old", map[string]string{"compose.yaml": compose, ".env": "MYSQL_DATABASE=nextcloud\nDB_PW=hunter2-long-value\nSHORT=abc12\n"})
	save := func(p, content string) error {
		files, err := e.r.ArchiveFiles(ctx, nas, "old")
		if err != nil {
			t.Fatal(err)
		}
		f := SaveFile{Path: p, Content: content}
		for _, x := range files.Files {
			if x.Path == p {
				f.OID = x.OID
			}
		}
		_, err = e.r.SaveArchived(ctx, SaveRequest{Host: nas, Stack: "old", Base: files.Commit, Actor: "rosdock-user", Files: []SaveFile{f}})
		return err
	}
	if err := save("compose.yaml", compose+"# the database of the old NAS\n"); err != nil {
		t.Errorf("a value that stood there before: %v", err)
	}
	if err := save("notes.md", "abc12 and hunter2 are not whole values\n"); err != nil {
		t.Errorf("a short value or a part of one: %v", err)
	}
	var me *MoveError
	err := save("compose.yaml", compose+"# the database of the old NAS\n    environment:\n      DB: nextcloud\n")
	if !errors.As(err, &me) || me.Name != "MYSQL_DATABASE" || me.Path != "compose.yaml" || me.Line != 6 {
		t.Errorf("one more time than before: %v", err)
	}
	if err := save("notes.md", "url: mysql://u:hunter2%2Dlong-value@db\n"); !errors.As(err, &me) || me.Name != "DB_PW" || me.Line != 1 {
		t.Errorf("written as in an address: %v", err)
	}
	p := auditParams(t, e, audit.StackValueRefused)
	dir := ArchiveFolder(nas, "old")
	if len(p) != 2 || p[0]["name"] != "MYSQL_DATABASE" || p[0]["file"] != dir+"/compose.yaml" || p[1]["name"] != "DB_PW" || p[1]["file"] != dir+"/notes.md" {
		t.Fatalf("audit: %v", p)
	}
	for _, x := range p {
		for _, v := range x {
			if strings.Contains(v, "hunter2-long-value") || v == "nextcloud" {
				t.Errorf("a value in the audit log: %v", x)
			}
		}
	}
}

// A file deleted by an edit in the archive comes back with a restore; a file of an entry that
// was deleted for good before, under the same name, is not offered (D-189).
func TestArchiveRestore(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	archiveEntryAt(t, e, "old", map[string]string{"compose.yaml": composeText, "first.txt": "of the first entry\n"})
	if err := e.r.DeleteArchived(ctx, nas, "old", "rosdock-user"); err != nil {
		t.Fatal(err)
	}
	archived := archiveEntryAt(t, e, "old", map[string]string{"compose.yaml": composeText, "app.conf": "a=1\n", ".env": "DB_PW=hunter2-long-value\n"})
	files, err := e.r.ArchiveFiles(ctx, nas, "old")
	if err != nil || len(files.Deleted) != 0 {
		t.Fatalf("files: %+v %v", files, err)
	}
	list, err := e.r.Archive(ctx)
	if err != nil || len(list.Items) != 1 || list.Items[0].Commit != archived || list.Items[0].Changed != nil {
		t.Fatalf("untouched entry: %+v %v", list, err)
	}
	if _, err := e.r.RestoreArchived(ctx, RestoreRequest{Host: nas, Stack: "old", Path: "first.txt", Actor: "rosdock-user"}); !errors.Is(err, ErrNotDeleted) {
		t.Errorf("a file of the entry before: %v", err)
	}
	if _, err := e.r.SaveArchived(ctx, SaveRequest{Host: nas, Stack: "old", Base: files.Commit, Actor: "rosdock-user",
		Files: []SaveFile{{Path: "app.conf", OID: oidOf(t, files, "app.conf"), Delete: true}}}); err != nil {
		t.Fatal(err)
	}
	files, err = e.r.ArchiveFiles(ctx, nas, "old")
	if err != nil || len(files.Deleted) != 1 || files.Deleted[0].Path != "app.conf" || files.Deleted[0].At.IsZero() {
		t.Fatalf("deleted: %+v %v", files, err)
	}
	var inv *InvalidError
	if _, err := e.r.RestoreArchived(ctx, RestoreRequest{Host: nas, Stack: "old", Path: "app.conf", Actor: "rosdock-user",
		Reasons: map[string]string{"app.conf": "a test value"}}); !errors.As(err, &inv) {
		t.Errorf("reasons: %v", err)
	}
	if _, err := e.r.RestoreArchived(ctx, RestoreRequest{Host: nas, Stack: "old", Path: "compose.yaml", Actor: "rosdock-user"}); !errors.Is(err, ErrNotDeleted) {
		t.Errorf("a file the entry has: %v", err)
	}
	res, err := e.r.RestoreArchived(ctx, RestoreRequest{Host: nas, Stack: "old", Path: "app.conf", Actor: "rosdock-user"})
	if err != nil || res.Commit == "" || len(res.Saved) != 1 {
		t.Fatalf("restore: %+v %v", res, err)
	}
	dir := ArchiveFolder(nas, "old")
	if got := readHead(t, e, dir+"/app.conf"); got != "a=1\n" {
		t.Errorf("app.conf: %q", got)
	}
	log, err := e.repo.Head().Log(ctx, dir, 0, 1)
	if err != nil || log[0].Action != ActionEditArchivedStack || log[0].Subject != "Archive: app.conf of "+dir+" restored" {
		t.Errorf("commit: %+v %v", log, err)
	}
	if p := auditParams(t, e, audit.StackArchiveRestored); len(p) != 1 || p[0]["file"] != "app.conf" || p[0]["folder"] != dir {
		t.Errorf("audit: %v", p)
	}
	// The host settings stay as they were: nothing of the archive goes there.
	if _, err := e.repo.Head().ReadFile(ctx, nas+"/_rosdock.yml"); !errors.Is(err, repo.ErrNotFound) {
		t.Errorf("_rosdock.yml of the host: %v", err)
	}
	list, err = e.r.Archive(ctx)
	if err != nil || list.Items[0].Commit != archived || list.Items[0].Changed == nil {
		t.Errorf("entry: %+v %v", list, err)
	}
}

// A file that an edit deleted from an entry later deleted for good is not offered to the entry
// of the same name that came after it.
func TestArchiveRestoreOldEntry(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	archiveEntryAt(t, e, "old", map[string]string{"compose.yaml": composeText, "first.txt": "of the first entry\n"})
	files, err := e.r.ArchiveFiles(ctx, nas, "old")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.r.SaveArchived(ctx, SaveRequest{Host: nas, Stack: "old", Base: files.Commit, Actor: "rosdock-user",
		Files: []SaveFile{{Path: "first.txt", OID: oidOf(t, files, "first.txt"), Delete: true}}}); err != nil {
		t.Fatal(err)
	}
	if err := e.r.DeleteArchived(ctx, nas, "old", "rosdock-user"); err != nil {
		t.Fatal(err)
	}
	archiveEntryAt(t, e, "old", map[string]string{"compose.yaml": composeText})
	if files, err = e.r.ArchiveFiles(ctx, nas, "old"); err != nil || len(files.Deleted) != 0 {
		t.Errorf("deleted: %+v %v", files, err)
	}
	if _, err := e.r.RestoreArchived(ctx, RestoreRequest{Host: nas, Stack: "old", Path: "first.txt", Actor: "rosdock-user"}); !errors.Is(err, ErrNotDeleted) {
		t.Errorf("restore: %v", err)
	}
}

// An entry made by hand after one was deleted for good dates from the commit that made it,
// not from the archiving of the entry before.
func TestArchiveEntryByHand(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	archiveEntryAt(t, e, "old", map[string]string{"compose.yaml": composeText})
	if err := e.r.DeleteArchived(ctx, nas, "old", "rosdock-user"); err != nil {
		t.Fatal(err)
	}
	byHand, err := e.repo.Commit(ctx, repo.Change{Action: "edit-stack", Author: "someone", Trigger: "someone", Build: func(context.Context, *repo.Snapshot) (repo.Edit, error) {
		return repo.Edit{Write: map[string]repo.File{ArchiveFolder(nas, "old") + "/compose.yaml": {Data: []byte(composeText)}}, Subject: "by hand"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	list, err := e.r.Archive(ctx)
	if err != nil || len(list.Items) != 1 || list.Items[0].Commit != byHand || list.Items[0].WithoutVolumes {
		t.Errorf("entry: %+v %v", list, err)
	}
}
