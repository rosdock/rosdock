package agents

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/secrets"
)

// unarchiveWith restores while the host answers the check with d.
func unarchiveWith(t *testing.T, e *deployEnv, q UnarchiveRequest, d protocol.CheckData) (CreateResult, map[string]string, error) {
	t.Helper()
	type answer struct {
		res CreateResult
		err error
	}
	got := make(chan answer, 1)
	inner := make(chan saveAnswer, 1)
	go func() {
		res, err := e.r.Unarchive(context.Background(), q)
		got <- answer{res, err}
		inner <- saveAnswer{res.SaveResult, err}
	}()
	_, sent, _ := answerCheck(t, e, inner, d, nil)
	a := <-got
	return a.res, sent, a.err
}

// D-189: an entry of the archive comes back as a stack, to another host and under another name,
// in one commit: its files moved as they are, its .env with the values given added, what the
// archive kept for it in the file of the new host, and what that file and the global file held
// for a removed stack of the new name gone.
func TestUnarchive(t *testing.T) {
	e := newStackEnv(t)
	e.heard(pi, e.clk.Now())
	e.r.o.Adopt.EnvValues = func(_ context.Context, b []byte) (map[string]string, error) {
		return secrets.ParseEnv(bytes.TrimPrefix(b, []byte(fakeEncrypted)))
	}
	ctx := context.Background()
	entry := "web-2026-12-01"
	src := ArchiveFolder(nas, entry)
	compose := "services:\n  app:\n    image: nginx:${TAG}\n"
	e.commit(t, map[string]string{
		src + "/compose.yaml":                       compose,
		src + "/.env":                               fakeEncrypted + "DB_PW=geheim-1\n",
		src + "/config/app.yaml":                    "db: ${DB_PW}\n",
		src + "/notes.md":                           "SECRET=x\n",
		ArchiveFolder(nas, "old") + "/compose.yaml": composeText,
		ArchiveKeptPath(nas): keptHeader + "moved_secrets:\n  " + entry + "/config/app.yaml: [DB_PW]\n  old/compose.yaml: [OLD_PW]\n" +
			"ignore:\n  files:\n    " + entry + "/notes.md: {codes: [repo.secret], reason: a kept reason}\n",
		rosdockyml.AgentPath(pi):   "moved_secrets:\n  app/gone.yaml: [GONE]\n  db/compose.yaml: [DB_PW]\n",
		rosdockyml.GlobalPath:      "ignore:\n  files:\n    " + pi + "/app/gone.conf: {codes: [repo.secret], reason: gone}\n",
		nas + "/shop/compose.yaml": composeText,
	})
	head := headOf(e)
	q := UnarchiveRequest{From: nas, Entry: entry, Host: pi, Stack: "app", Actor: "rosdock-user"}

	// The value the .env lacks is asked for, and nothing moves.
	res, err := e.r.Unarchive(ctx, q)
	if err != nil || res.Commit != "" || !slices.Equal(res.Missing, []string{"TAG"}) {
		t.Fatalf("missing: %+v %v", res, err)
	}
	set := q
	set.Values = map[string]string{"DB_PW": "other"}
	if _, err := e.r.Unarchive(ctx, set); !errors.As(err, new(*InvalidError)) {
		t.Fatalf("a value the .env sets: %v", err)
	}
	taken := q
	taken.Host, taken.Stack = nas, "shop"
	if _, err := e.r.Unarchive(ctx, taken); !errors.As(err, new(*StackTakenError)) {
		t.Fatalf("taken: %v", err)
	}
	none := q
	none.Entry = "nope"
	if _, err := e.r.Unarchive(ctx, none); !errors.Is(err, ErrArchiveNotFound) {
		t.Fatalf("no such entry: %v", err)
	}
	bad := q
	bad.Values = map[string]string{"TAG": "a b"}
	var me *MoveError
	if _, err := e.r.Unarchive(ctx, bad); !errors.As(err, &me) || me.Why != MoveNoSpot {
		t.Fatalf("a value the .env cannot hold: %v", err)
	}

	// The error of Compose comes back, and nothing moves.
	q.Values = map[string]string{"TAG": "1.27"}
	res, _, err = unarchiveWith(t, e, q, protocol.CheckData{Error: "service app: invalid"})
	if err != nil || res.Commit != "" || !strings.Contains(res.Error, "invalid") {
		t.Fatalf("error of Compose: %+v %v", res, err)
	}
	if headOf(e) != head {
		t.Fatal("a refused restore made a commit")
	}

	res, sent, err := unarchiveWith(t, e, q, protocol.CheckData{})
	if err != nil || res.Commit == "" || res.Commit != headOf(e) || len(res.Missing) != 0 ||
		!slices.Equal(res.Saved, []string{".env", "compose.yaml", "config/app.yaml", "notes.md"}) {
		t.Fatalf("restore: %+v %v", res, err)
	}
	// The objects of the files, as for a save: the editor goes on from them.
	if oid, err := oidAt(ctx, e.repo.Head(), StackDir(pi, "app")+"/compose.yaml"); err != nil || oid == "" || res.Objects["compose.yaml"] != oid || len(res.Objects) != 4 {
		t.Fatalf("objects: %v %v", res.Objects, err)
	}
	// The host checked the files at their new place, with the values.
	if !strings.Contains(sent["compose.yaml"], "${TAG}") || !strings.Contains(sent[".env"], "TAG=1.27") || !strings.Contains(sent[".env"], "DB_PW=geheim-1") {
		t.Fatalf("checked: %v", sent)
	}
	at := e.repo.Head()
	if files, err := at.Tree(ctx, src); err != nil || len(files) != 0 {
		t.Fatalf("still in the archive: %v %v", files, err)
	}
	if got := readHead(t, e, StackDir(pi, "app")+"/config/app.yaml"); got != "db: ${DB_PW}\n" {
		t.Fatalf("moved file: %q", got)
	}
	left := func(p, stack string) rosdockyml.StackLeft {
		t.Helper()
		l, err := rosdockyml.LeftOf([]byte(readHead(t, e, p)), stack)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	if l := left(rosdockyml.AgentPath(pi), "app"); !slices.Equal(l.Moved["config/app.yaml"], []string{"DB_PW"}) ||
		l.Hidden["notes.md"].Reason != "a kept reason" || l.Moved["gone.yaml"] != nil {
		t.Fatalf("the file of the host: %+v", l)
	}
	if l := left(rosdockyml.AgentPath(pi), "db"); !slices.Equal(l.Moved["compose.yaml"], []string{"DB_PW"}) {
		t.Fatalf("another stack lost its names: %+v", l)
	}
	if l := left(ArchiveKeptPath(nas), entry); !l.Empty() {
		t.Fatalf("still kept: %+v", l)
	}
	if l := left(ArchiveKeptPath(nas), "old"); !slices.Equal(l.Moved["compose.yaml"], []string{"OLD_PW"}) {
		t.Fatalf("another entry lost what is kept: %+v", l)
	}
	if strings.Contains(readHead(t, e, rosdockyml.GlobalPath), "gone.conf") {
		t.Fatal("the global file still hides a finding of the removed stack")
	}
	if log, err := at.Log(ctx, StackDir(pi, "app"), 0, 1); err != nil || len(log) != 1 || log[0].Action != ActionUnarchiveStack {
		t.Fatalf("commit: %+v %v", log, err)
	}
	all := auditParams(t, e, audit.StackUnarchived)
	if len(all) != 1 {
		t.Fatalf("audit: %v", all)
	}
	if p := all[0]; p["folder"] != src || p["files"] != "4" || p["values"] != "1" || p["kept"] != "true" {
		t.Fatalf("audit: %v", p)
	}
	if list, err := e.r.Archive(ctx); err != nil || len(list.Items) != 1 || list.Items[0].Name != "old" {
		t.Fatalf("archive: %+v %v", list, err)
	}
	if _, err := e.r.Unarchive(ctx, q); !errors.Is(err, ErrArchiveNotFound) {
		t.Fatalf("restored twice: %v", err)
	}

	// The last entry of a host takes the kept file with it; one without a .env goes to the host
	// it was on, under its name, once the name its kept part moved has a value.
	old := UnarchiveRequest{From: nas, Entry: "old", Host: nas, Stack: "old", Actor: "rosdock-user"}
	if res, err := e.r.Unarchive(ctx, old); err != nil || !slices.Equal(res.Missing, []string{"OLD_PW"}) {
		t.Fatalf("the moved name of the kept part: %+v %v", res, err)
	}
	old.Values = map[string]string{"OLD_PW": "geheim-2"}
	res, sent, err = unarchiveWith(t, e, old, protocol.CheckData{})
	if err != nil || res.Commit == "" || !strings.Contains(sent[".env"], "OLD_PW=geheim-2") {
		t.Fatalf("second: %+v %v", res, err)
	}
	if _, err := e.repo.Head().ReadFile(ctx, ArchiveKeptPath(nas)); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("the kept file stayed: %v", err)
	}
	if l := left(rosdockyml.AgentPath(nas), "old"); !slices.Equal(l.Moved["compose.yaml"], []string{"OLD_PW"}) {
		t.Fatalf("the file of the old host: %+v", l)
	}
}

// A stack archived, its name used by a new stack, archived again: the list of the archive and
// its deleted files begin after the restore, as after deleting for good.
func TestUnarchiveEndsTheEntry(t *testing.T) {
	e := newStackEnv(t)
	ctx := context.Background()
	src := ArchiveFolder(nas, "web")
	e.commit(t, map[string]string{src + "/compose.yaml": composeText, src + "/notes.md": "a\n"})
	before, err := e.r.ArchiveFiles(ctx, nas, "web")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := e.r.SaveArchived(ctx, SaveRequest{Host: nas, Stack: "web", Base: headOf(e), Actor: "rosdock-user",
		Files: []SaveFile{{Path: "notes.md", OID: oidOf(t, before, "notes.md"), Delete: true}}})
	if err != nil || saved.Commit == "" {
		t.Fatalf("edit in the archive: %+v %v", saved, err)
	}
	if res, _, err := unarchiveWith(t, e, UnarchiveRequest{From: nas, Entry: "web", Host: nas, Stack: "web", Actor: "rosdock-user"}, protocol.CheckData{}); err != nil || res.Commit == "" {
		t.Fatalf("restore: %+v %v", res, err)
	}
	// The stack comes into the archive again under the same name, by a commit as removing makes.
	_, err = e.repo.Commit(ctx, repo.Change{Action: ActionArchiveStack, Author: "rosdock-user", Trigger: "rosdock-user",
		Build: func(context.Context, *repo.Snapshot) (repo.Edit, error) {
			return repo.Edit{Move: map[string]string{StackDir(nas, "web"): src}, Subject: "archived again"}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	files, err := e.r.ArchiveFiles(ctx, nas, "web")
	if err != nil {
		t.Fatal(err)
	}
	if len(files.Deleted) != 0 {
		t.Fatalf("a file deleted from the entry before it was restored: %+v", files.Deleted)
	}
}

// Restoring keeps the rules of D-165 for the names its kept part moved, as a save in the editor
// of the stack does (editing in the archive knows no moved names, and checks only values from 8
// bytes); it asks for a moved name its .env lacks, and refuses a kept file or a file of the host
// it cannot read and an entry larger than a deploy carries.
func TestUnarchiveChecks(t *testing.T) {
	e := newStackEnv(t)
	e.heard(pi, e.clk.Now())
	e.r.o.Adopt.EnvValues = func(_ context.Context, b []byte) (map[string]string, error) {
		return secrets.ParseEnv(bytes.TrimPrefix(b, []byte(fakeEncrypted)))
	}
	ctx := context.Background()
	files := map[string]string{
		// A value shorter than 8 bytes, written readable while it was in the archive.
		ArchiveFolder(nas, "plain") + "/compose.yaml":    composeText,
		ArchiveFolder(nas, "plain") + "/.env":            fakeEncrypted + "DB_PW=hunter2\n",
		ArchiveFolder(nas, "plain") + "/config/app.yaml": "password: hunter2\n",
		// A Compose file that reads the .env.
		ArchiveFolder(nas, "envf") + "/compose.yaml":    "services:\n  app:\n    image: nginx\n    env_file: .env\n",
		ArchiveFolder(nas, "envf") + "/.env":            fakeEncrypted + "DB_PW=geheim-12\n",
		ArchiveFolder(nas, "envf") + "/config/app.yaml": "db: ${DB_PW}\n",
		// A Compose file that uses a name moved out of another file.
		ArchiveFolder(nas, "used") + "/compose.yaml":    "services:\n  app:\n    image: nginx\n    environment:\n      DB: ${DB_PW}\n",
		ArchiveFolder(nas, "used") + "/.env":            fakeEncrypted + "DB_PW=geheim-12\n",
		ArchiveFolder(nas, "used") + "/config/app.yaml": "db: ${DB_PW}\n",
		// A moved name the .env does not set.
		ArchiveFolder(nas, "lack") + "/compose.yaml":    composeText,
		ArchiveFolder(nas, "lack") + "/config/app.yaml": "pw: ${APP_PW}\n",
		ArchiveKeptPath(nas): keptHeader + "moved_secrets:\n  plain/config/app.yaml: [DB_PW]\n  envf/config/app.yaml: [DB_PW]\n" +
			"  used/config/app.yaml: [DB_PW]\n  lack/config/app.yaml: [APP_PW]\n",
		ArchiveFolder("box", "web") + "/compose.yaml": composeText,
		ArchiveKeptPath("box"):                        "moved_secrets: [\n",
	}
	for i := range maxEditFiles {
		files[ArchiveFolder(nas, "big")+"/f"+strings.Repeat("0", 3-len(strconv.Itoa(i)))+strconv.Itoa(i)+".txt"] = "x\n"
	}
	files[ArchiveFolder(nas, "big")+"/compose.yaml"] = composeText
	e.commit(t, files)
	head := headOf(e)
	q := func(entry string) UnarchiveRequest {
		return UnarchiveRequest{From: nas, Entry: entry, Host: pi, Stack: "app", Actor: "rosdock-user"}
	}
	for entry, why := range map[string]string{"plain": MoveElsewhere, "envf": MoveEnvFile, "used": MoveUsed} {
		var me *MoveError
		if _, err := e.r.Unarchive(ctx, q(entry)); !errors.As(err, &me) || me.Why != why {
			t.Fatalf("%s: %v", entry, err)
		}
	}
	if res, err := e.r.Unarchive(ctx, q("lack")); err != nil || !slices.Equal(res.Missing, []string{"APP_PW"}) {
		t.Fatalf("a moved name the .env lacks: %+v %v", res, err)
	}
	if _, err := e.r.Unarchive(ctx, UnarchiveRequest{From: "box", Entry: "web", Host: pi, Stack: "app", Actor: "rosdock-user"}); !errors.As(err, new(*InvalidError)) {
		t.Fatalf("a kept file that cannot be read: %v", err)
	}
	var de *DeployError
	if _, err := e.r.Unarchive(ctx, q("big")); !errors.As(err, &de) || de.Code != CodeDeployTooLarge {
		t.Fatalf("too large: %v", err)
	}
	// A file of the host that cannot take the kept part.
	e.commit(t, map[string]string{rosdockyml.AgentPath(pi): "moved_secrets: [\n"})
	lack := q("lack")
	lack.Values = map[string]string{"APP_PW": "geheim-12"}
	if _, err := e.r.Unarchive(ctx, lack); !errors.As(err, new(*InvalidError)) {
		t.Fatalf("a file of the host that cannot be read: %v", err)
	}
	if headOf(e) == head {
		t.Fatal("the test made no commit of its own") // the commit of the broken file
	}
	if log, err := e.repo.Head().Log(ctx, StackDir(pi, "app"), 0, 1); err != nil || len(log) != 0 {
		t.Fatalf("a refused restore made a commit: %+v %v", log, err)
	}
}
