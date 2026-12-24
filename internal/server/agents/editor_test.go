package agents

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/commitmsg"
	"github.com/rosdock/rosdock/internal/server/leaks"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// editorEnv is deployEnv with the commit messages and a gitleaks that finds lines with
// "SECRET=".
func editorEnv(t *testing.T) *deployEnv {
	t.Helper()
	e := deployRegistry(t)
	msgs, err := commitmsg.Load(os.DirFS(filepath.Join("..", "..", "..", "web", "src", "locales")), "en")
	if err != nil {
		t.Fatal(err)
	}
	e.r.o.Msgs = msgs
	e.r.leakCheck = func(_ context.Context, files []leaks.File) ([]leaks.Leak, error) {
		var out []leaks.Leak
		for _, f := range files {
			for i, line := range strings.Split(string(f.Data), "\n") {
				if strings.Contains(line, "SECRET=") {
					out = append(out, leaks.Leak{Path: f.Path, Line: i + 1, Rule: "test"})
				}
			}
		}
		return out, nil
	}
	e.heard(nas, e.clk.Now())
	return e
}

// checkJob waits for the check of the host and returns it.
func checkJob(t *testing.T, e *deployEnv) *job {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		e.r.mu.Lock()
		for _, j := range e.r.jobs {
			if j.desc.Kind == protocol.KindStackCheck && j.status == jobReady && !j.final() {
				e.r.mu.Unlock()
				return j
			}
		}
		e.r.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no check job")
	return nil
}

type saveAnswer struct {
	res SaveResult
	err error
}

// saveWith saves q while the host answers the check with d; before runs while the check waits.
// It returns the answer and the files the host got.
func saveWith(t *testing.T, e *deployEnv, q SaveRequest, d protocol.CheckData, before func()) (SaveResult, error, map[string]string) {
	t.Helper()
	got := make(chan saveAnswer, 1)
	go func() {
		res, err := e.r.SaveFiles(context.Background(), q)
		got <- saveAnswer{res, err}
	}()
	return answerCheck(t, e, got, d, before)
}

func answerCheck(t *testing.T, e *deployEnv, got chan saveAnswer, d protocol.CheckData, before func()) (SaveResult, error, map[string]string) {
	t.Helper()
	var j *job
	deadline := time.Now().Add(20 * time.Second)
	for j == nil && time.Now().Before(deadline) {
		select {
		case a := <-got: // refused before the check
			return a.res, a.err, nil
		default:
		}
		e.r.mu.Lock()
		for _, x := range e.r.jobs {
			if x.desc.Kind == protocol.KindStackCheck && x.status == jobReady && !x.final() {
				j = x
			}
		}
		e.r.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	if j == nil {
		t.Fatal("no check job")
	}
	sent := map[string]string{}
	e.r.mu.Lock()
	for _, f := range j.check.Files {
		sent[f.Path] = string(f.Content)
	}
	e.r.mu.Unlock()
	if before != nil {
		before()
	}
	data, _ := json.Marshal(d)
	if !e.r.finish(context.Background(), j, protocol.JobResult{Job: j.desc.ID, Status: protocol.JobSucceeded, Data: data}) {
		t.Fatal("check result refused")
	}
	a := <-got
	return a.res, a.err, sent
}

func headOf(e *deployEnv) string { return e.repo.Status().Head }

func readHead(t *testing.T, e *deployEnv, p string) string {
	t.Helper()
	b, err := e.repo.Head().ReadFile(context.Background(), p)
	if err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	return string(b)
}

func oidOf(t *testing.T, files *StackFiles, p string) string {
	t.Helper()
	for _, f := range files.Files {
		if f.Path == p {
			return f.OID
		}
	}
	t.Fatalf("%s not listed", p)
	return ""
}

// The editor lists the files of a stack without their content and opens only text that holds
// no secrets (6.5, D-188).
func TestEditorFilesAndRead(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	base := nas + "/shop/"
	c1 := e.commit(t, map[string]string{
		base + "compose.yaml":      composeText,
		base + "conf/app.conf":     "a = 1\n",
		base + "conf/old.conf":     "old\n",
		base + ".env":              fakeEncrypted + "A=1\n",
		base + "db.key":            "key\n",
		base + "_rosdock.yml":      "compose_files: [compose.yaml]\n",
		base + ".rosdockignore":    "data/\n",
		base + ".sops.yaml":        "creation_rules: []\n",
		base + "sub/_rosdock.yml":  "x: 1\n",
		base + "bin.dat":           "a\x00b",
		base + "conf/enc.yaml":     "pw: ENC[AES256_GCM,data:abc]\n",
		base + "run.sh":            "#!/bin/sh\n",
		nas + "/other/compose.yml": composeText,
	})
	c2 := e.commit(t, map[string]string{base + "conf/old.conf": "", base + "conf/app.conf": "a = 2\n"})
	files, err := e.r.EditorFiles(ctx, nas, "shop")
	if err != nil {
		t.Fatal(err)
	}
	if files.Commit != c2 {
		t.Errorf("commit %s, want %s", files.Commit, c2)
	}
	want := map[string]string{ // path → why; "" editable
		"compose.yaml": "", "conf/app.conf": "", ".env": WhySecret, "db.key": WhySecret, "_rosdock.yml": "", ".rosdockignore": "",
		".sops.yaml": WhyReserved, "sub/_rosdock.yml": WhyReserved, "bin.dat": "", "conf/enc.yaml": "", "run.sh": "",
	}
	if len(files.Files) != len(want) {
		t.Fatalf("files: %+v", files.Files)
	}
	for _, f := range files.Files {
		w, ok := want[f.Path]
		if !ok || f.Why != w || f.Editable != (w == "") {
			t.Errorf("%s: editable %v why %q, want %q", f.Path, f.Editable, f.Why, w)
		}
		if (f.OID == "") != (w == WhySecret) {
			t.Errorf("%s: oid %q", f.Path, f.OID)
		}
		if f.Settings != (f.Path == "_rosdock.yml" || f.Path == ".rosdockignore") || f.Executable != (f.Path == "run.sh") {
			t.Errorf("%s: %+v", f.Path, f)
		}
	}
	if len(files.Deleted) != 1 || files.Deleted[0].Path != "conf/old.conf" || files.Deleted[0].Commit != c2 || files.Deleted[0].At.IsZero() {
		t.Errorf("deleted: %+v", files.Deleted)
	}

	fc, err := e.r.EditorFile(ctx, nas, "shop", "conf/app.conf", "")
	if err != nil || fc.Content != "a = 2\n" || fc.Commit != c2 || fc.OID != oidOf(t, files, "conf/app.conf") {
		t.Fatalf("file: %+v %v", fc, err)
	}
	if fc, err := e.r.EditorFile(ctx, nas, "shop", "conf/app.conf", c1); err != nil || fc.Content != "a = 1\n" || fc.Commit != c1 {
		t.Errorf("at the first commit: %+v %v", fc, err)
	}
	if fc, err := e.r.EditorFile(ctx, nas, "shop", "conf/old.conf", c1); err != nil || fc.Content != "old\n" {
		t.Errorf("deleted file at the first commit: %+v %v", fc, err)
	}
	for p, w := range map[string]string{".env": WhySecret, "db.key": WhySecret, "conf/enc.yaml": WhySecret, "bin.dat": WhyBinary,
		".sops.yaml": WhyReserved, "../x": WhyName, "sub/../compose.yaml": WhyName} {
		var re *EditRefusedError
		if _, err := e.r.EditorFile(ctx, nas, "shop", p, ""); !errors.As(err, &re) || re.Why != w {
			t.Errorf("%s: %v, want %s", p, err, w)
		}
	}
	for name, c := range map[string]struct {
		host, stack, path, commit string
		want                      error
	}{
		"gone":         {nas, "shop", "conf/old.conf", "", ErrFileGone},
		"folder":       {nas, "shop", "conf", "", ErrFileGone},
		"other host":   {"nope.example.org", "shop", "compose.yaml", "", ErrNotFound},
		"no stack":     {nas, "none", "compose.yaml", "", ErrFileGone},
		"not taken":    {nas, "shop", "compose.yaml", strings.Repeat("a", 40), ErrCommitUnknown},
		"short commit": {nas, "shop", "compose.yaml", c1[:12], nil},
	} {
		_, err := e.r.EditorFile(ctx, c.host, c.stack, c.path, c.commit)
		var inv *InvalidError
		if c.want == nil && !errors.As(err, &inv) || c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if _, err := e.r.EditorFiles(ctx, nas, "none"); !errors.Is(err, ErrStackNotFound) {
		t.Errorf("a stack without files: %v", err)
	}
}

// Entries the repository may hold besides regular files are never editable.
func TestEntryWhy(t *testing.T) {
	for _, c := range []struct {
		rel  string
		e    repo.Entry
		want string
	}{
		{"a.yml", repo.Entry{Mode: "100644", Type: "blob", Size: 10}, ""},
		{"a.sh", repo.Entry{Mode: "100755", Type: "blob", Size: 10}, ""},
		{"a.yml", repo.Entry{Mode: "120000", Type: "blob", Size: 10}, WhyLink},
		{"lib", repo.Entry{Mode: "160000", Type: "commit", Size: -1}, WhySubmodule},
		{"big.txt", repo.Entry{Mode: "100644", Type: "blob", Size: protocol.MaxPayloadFile + 1}, WhyTooLarge},
		{".env.production", repo.Entry{Mode: "100644", Type: "blob"}, WhySecret},
		{"certs/site.pem", repo.Entry{Mode: "100644", Type: "blob"}, WhySecret},
		{".env.example", repo.Entry{Mode: "100644", Type: "blob"}, ""},
		{"x/.gitattributes", repo.Entry{Mode: "100644", Type: "blob"}, WhyReserved},
		{".rosdock-new", repo.Entry{Mode: "100644", Type: "blob"}, WhyName},
	} {
		if got := entryWhy(c.rel, c.e); got != c.want {
			t.Errorf("%s %+v: %q, want %q", c.rel, c.e, got, c.want)
		}
	}
}

// Saving writes the text exactly as typed, several files in one commit, after the host checked
// the new state; it keeps the mode of a file, deletes, and records an audit entry (6.5, D-183).
func TestEditorSave(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	base := nas + "/shop/"
	e.commit(t, map[string]string{base + "compose.yaml": composeText, base + "run.sh": "#!/bin/sh\n", base + "old.txt": "old\n",
		base + ".env": fakeEncrypted + "A=1\n"})
	files, err := e.r.EditorFiles(ctx, nas, "shop")
	if err != nil {
		t.Fatal(err)
	}
	typed := "services:\r\n  app:\r\n    image: nginx:1.29 # ünïcode\r\n    command: [\"sh\", \"-c\", \"echo $$A\"]" // CRLF, no newline at the end
	res, err, sent := saveWith(t, e, SaveRequest{Host: nas, Stack: "shop", Base: files.Commit, Actor: "rosdock-user", Files: []SaveFile{
		{Path: "compose.yaml", OID: oidOf(t, files, "compose.yaml"), Content: typed},
		{Path: "run.sh", OID: oidOf(t, files, "run.sh"), Content: "#!/bin/sh\necho hi\n"},
		{Path: "conf/new.conf", Content: "n\n"},
		{Path: "old.txt", OID: oidOf(t, files, "old.txt"), Delete: true},
	}}, protocol.CheckData{}, nil)
	if err != nil || res.Commit == "" || res.Commit != headOf(e) {
		t.Fatalf("save: %+v %v", res, err)
	}
	if !slices.Equal(res.Saved, []string{"compose.yaml", "run.sh", "conf/new.conf"}) || !slices.Equal(res.Deleted, []string{"old.txt"}) {
		t.Errorf("result: %+v", res)
	}
	// The host checked the new state, with the .env decrypted.
	if sent["compose.yaml"] != typed || sent["conf/new.conf"] != "n\n" || sent["old.txt"] != "" || sent[".env"] != "A=1\n" {
		t.Errorf("checked: %q", sent)
	}
	if got := readHead(t, e, base+"compose.yaml"); got != typed {
		t.Errorf("saved %q, want %q", got, typed)
	}
	if _, err := e.repo.Head().ReadFile(ctx, base+"old.txt"); !errors.Is(err, repo.ErrNotFound) {
		t.Errorf("old.txt: %v", err)
	}
	after, err := e.r.EditorFiles(ctx, nas, "shop")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range after.Files {
		if f.Path == "run.sh" && !f.Executable {
			t.Error("run.sh lost its mode")
		}
	}
	h, err := e.r.EditorHistory(ctx, nas, "shop", 0, 10)
	if err != nil || h.Total != 2 || len(h.Items) != 2 || h.Items[0].Commit != res.Commit || h.Items[0].Action != "edit-stack" ||
		h.Items[0].Author != "rosdock-user" || h.Items[0].Subject != nas+": files of stack shop changed" {
		t.Fatalf("history: %+v %v", h, err)
	}
	changed := map[string]string{}
	for _, c := range h.Items[0].Changes {
		changed[c.Path] = c.Status
	}
	if len(changed) != 4 || changed["compose.yaml"] != repo.Modified || changed["conf/new.conf"] != repo.Added || changed["old.txt"] != repo.Deleted {
		t.Errorf("changes: %v", changed)
	}
	if p := auditParams(t, e, audit.StackFilesSaved); len(p) != 1 || p[0]["files"] != "3" || p[0]["deleted"] != "1" || p[0]["hidden"] != "0" ||
		!strings.Contains(p[0]["paths"], "old.txt") {
		t.Errorf("audit: %v", p)
	}
	// The same text again changes nothing and asks no host.
	again, err := e.r.EditorFiles(ctx, nas, "shop")
	if err != nil {
		t.Fatal(err)
	}
	res, err = e.r.SaveFiles(ctx, SaveRequest{Host: nas, Stack: "shop", Base: again.Commit, Actor: "rosdock-user",
		Files: []SaveFile{{Path: "compose.yaml", OID: oidOf(t, again, "compose.yaml"), Content: typed}}})
	if err != nil || !res.Unchanged || res.Commit != "" {
		t.Errorf("unchanged: %+v %v", res, err)
	}
}

// Nothing is saved when a file changed in the repository since it was read, when gitleaks finds
// something without a reason, when Compose refuses the new state, or when the stack changes while
// the host checks it (D-188, M-REPO-06).
func TestEditorSaveRefusals(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	base := nas + "/shop/"
	e.commit(t, map[string]string{base + "compose.yaml": composeText, base + "app.conf": "a\n", base + ".env": fakeEncrypted + "A=1\n",
		base + "enc.yaml": "pw: ENC[AES256_GCM,data:abc]\n", base + "bin.dat": "a\x00b"})
	read, err := e.r.EditorFiles(ctx, nas, "shop")
	if err != nil {
		t.Fatal(err)
	}
	conf := oidOf(t, read, "app.conf")
	e.commit(t, map[string]string{base + "app.conf": "changed elsewhere\n"})
	start := headOf(e)
	q := func(files ...SaveFile) SaveRequest {
		return SaveRequest{Host: nas, Stack: "shop", Base: read.Commit, Actor: "rosdock-user", Files: files}
	}

	// A conflict: the file changed since; a new file that exists by now. The host is not asked.
	res, err := e.r.SaveFiles(ctx, q(SaveFile{Path: "app.conf", OID: conf, Content: "mine\n"}, SaveFile{Path: "compose.yaml", Content: "x"}))
	if err != nil || res.Commit != "" || len(res.Conflicts) != 2 || res.Conflicts[0].Path != "app.conf" || res.Conflicts[0].OID == "" ||
		res.Conflicts[0].OID == conf || len(res.Saved) != 0 {
		t.Fatalf("conflict: %+v %v", res, err)
	}
	if n := jobCount(t, e.db); n != 0 {
		t.Errorf("%d jobs for a conflict", n)
	}

	// Refused before anything else.
	now, _ := e.r.EditorFiles(ctx, nas, "shop")
	for name, c := range map[string]struct {
		f   SaveFile
		why string
	}{
		"env":          {SaveFile{Path: ".env", OID: oidOf(t, now, "compose.yaml"), Content: "A=2\n"}, WhySecret},
		"new env":      {SaveFile{Path: "db.env", Content: "A=2\n"}, WhySecret},
		"key":          {SaveFile{Path: "tls/site.key", Content: "k\n"}, WhySecret},
		"sops":         {SaveFile{Path: ".sops.yaml", Content: "x\n"}, WhyReserved},
		"encrypted":    {SaveFile{Path: "enc.yaml", OID: oidOf(t, now, "enc.yaml"), Content: "pw: plain\n"}, WhySecret},
		"to encrypted": {SaveFile{Path: "new.yaml", Content: "sops_version=3\n"}, WhySecret},
		"nul":          {SaveFile{Path: "new.txt", Content: "a\x00b"}, WhyBinary},
		"binary":       {SaveFile{Path: "bin.dat", OID: oidOf(t, now, "bin.dat"), Content: "text\n"}, WhyBinary},
		"dot dot":      {SaveFile{Path: "../other/compose.yaml", Content: composeText}, WhyName},
		"git":          {SaveFile{Path: ".git/config", Content: "x"}, WhyName},
		"under a file": {SaveFile{Path: "compose.yaml/x", Content: "x"}, WhyName},
		"own name":     {SaveFile{Path: ".rosdock-tmp", Content: "x"}, WhyName},
		"too large":    {SaveFile{Path: "big.txt", Content: strings.Repeat("x", protocol.MaxPayloadFile+1)}, WhyTooLarge},
	} {
		qq := q(c.f)
		qq.Base = now.Commit
		_, err := e.r.SaveFiles(ctx, qq)
		var re *EditRefusedError
		if !errors.As(err, &re) || re.Why != c.why {
			t.Errorf("%s: %v, want %s", name, err, c.why)
		}
	}
	for name, qq := range map[string]SaveRequest{
		"no files":     {Host: nas, Stack: "shop", Base: now.Commit, Actor: "a"},
		"twice":        q(SaveFile{Path: "a", Content: "1"}, SaveFile{Path: "a", Content: "2"}),
		"bad base":     {Host: nas, Stack: "shop", Base: "HEAD", Actor: "a", Files: []SaveFile{{Path: "a", Content: "1"}}},
		"bad oid":      q(SaveFile{Path: "a", OID: "x", Content: "1"}),
		"delete+text":  q(SaveFile{Path: "a", OID: conf, Content: "1", Delete: true}),
		"delete new":   q(SaveFile{Path: "a", Delete: true}),
		"stray reason": {Host: nas, Stack: "shop", Base: now.Commit, Actor: "a", Files: []SaveFile{{Path: "a", Content: "1"}}, Reasons: map[string]string{"b": "x"}},
		"bad stack":    {Host: nas, Stack: "../x", Base: now.Commit, Actor: "a", Files: []SaveFile{{Path: "a", Content: "1"}}},
	} {
		var inv *InvalidError
		if _, err := e.r.SaveFiles(ctx, qq); !errors.As(err, &inv) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.r.SaveFiles(ctx, SaveRequest{Host: nas, Stack: "none", Base: now.Commit, Actor: "a",
		Files: []SaveFile{{Path: "compose.yaml", Content: composeText}}}); !errors.Is(err, ErrStackNotFound) {
		t.Errorf("a stack the repository does not have: %v", err)
	}
	if _, err := e.r.SaveFiles(ctx, SaveRequest{Host: nas, Stack: "shop", Base: strings.Repeat("b", 40), Actor: "a",
		Files: []SaveFile{{Path: "a", Content: "1"}}}); !errors.Is(err, ErrCommitUnknown) {
		t.Errorf("unknown base: %v", err)
	}

	// gitleaks finds something: nothing saved, the host not asked.
	res, err = e.r.SaveFiles(ctx, SaveRequest{Host: nas, Stack: "shop", Base: now.Commit, Actor: "rosdock-user",
		Files: []SaveFile{{Path: "app.conf", OID: oidOf(t, now, "app.conf"), Content: "x\nSECRET=1\n"}}})
	if err != nil || res.Commit != "" || len(res.Leaks) != 1 || res.Leaks[0] != (leaks.Leak{Path: "app.conf", Line: 2, Rule: "test"}) {
		t.Fatalf("leaks: %+v %v", res, err)
	}
	// A Compose file that is no YAML is refused by the server before the host is asked; one that
	// Compose refuses on the host is not saved, with its message in the answer.
	_, err = e.r.SaveFiles(ctx, SaveRequest{Host: nas, Stack: "shop", Base: now.Commit, Actor: "rosdock-user",
		Files: []SaveFile{{Path: "compose.yaml", OID: oidOf(t, now, "compose.yaml"), Content: "services: [\n"}}})
	if CodeOf(err) != protocol.ResultComposeRefused {
		t.Errorf("no YAML: %v", err)
	}
	res, err, _ = saveWith(t, e, SaveRequest{Host: nas, Stack: "shop", Base: now.Commit, Actor: "rosdock-user",
		Files: []SaveFile{{Path: "compose.yaml", OID: oidOf(t, now, "compose.yaml"), Content: composeText + "    restart: sometimes\n"}}},
		protocol.CheckData{Error: "services.app.restart: invalid restart policy"}, nil)
	if err != nil || res.Commit != "" || !strings.Contains(res.Error, "restart") || len(res.Saved) != 0 {
		t.Fatalf("check error: %+v %v", res, err)
	}
	// A _rosdock.yml of the stack that rosdock cannot read is refused before the host is asked.
	_, err = e.r.SaveFiles(ctx, SaveRequest{Host: nas, Stack: "shop", Base: now.Commit, Actor: "rosdock-user",
		Files: []SaveFile{{Path: "_rosdock.yml", Content: "files:\n  app.conf: {mode: \"0999\"}\n"}}})
	if code := CodeOf(err); code != CodeDeploySettings {
		t.Errorf("settings: %v", err)
	}
	if headOf(e) != start {
		t.Fatal("something was saved")
	}
	// The stack changes in the repository while the host checks: nothing saved.
	_, err, _ = saveWith(t, e, SaveRequest{Host: nas, Stack: "shop", Base: now.Commit, Actor: "rosdock-user",
		Files: []SaveFile{{Path: "compose.yaml", OID: oidOf(t, now, "compose.yaml"), Content: composeText + "# mine\n"}}},
		protocol.CheckData{}, func() { e.commit(t, map[string]string{base + "other.conf": "o\n"}) })
	if !errors.Is(err, ErrEditorChanged) {
		t.Fatalf("changed meanwhile: %v", err)
	}
	if got := readHead(t, e, base+"compose.yaml"); got != composeText {
		t.Errorf("compose.yaml: %q", got)
	}
	// A change elsewhere in the repository meanwhile does not matter.
	now, _ = e.r.EditorFiles(ctx, nas, "shop")
	res, err, _ = saveWith(t, e, SaveRequest{Host: nas, Stack: "shop", Base: now.Commit, Actor: "rosdock-user",
		Files: []SaveFile{{Path: "compose.yaml", OID: oidOf(t, now, "compose.yaml"), Content: composeText + "# mine\n"}}},
		protocol.CheckData{}, func() { e.commit(t, map[string]string{pi + "/x/compose.yaml": composeText}) })
	if err != nil || res.Commit == "" {
		t.Fatalf("change elsewhere: %+v %v", res, err)
	}
}

// A file with a finding of gitleaks is saved with a reason, which hides the finding in the file of
// the host as at a takeover (D-118); a deleted file comes back as it was (6.5).
func TestEditorReasonsAndRestore(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	base := nas + "/shop/"
	e.commit(t, map[string]string{base + "compose.yaml": composeText, base + "conf/run.sh": "#!/bin/sh\nSECRET=x\n"})
	now, _ := e.r.EditorFiles(ctx, nas, "shop")
	res, err, _ := saveWith(t, e, SaveRequest{Host: nas, Stack: "shop", Base: now.Commit, Actor: "rosdock-user",
		Files:   []SaveFile{{Path: "app.conf", Content: "SECRET=1\n"}},
		Reasons: map[string]string{"app.conf": "Nur ein Testwert"}}, protocol.CheckData{}, nil)
	if err != nil || res.Commit == "" || !slices.Equal(res.Hidden, []string{"app.conf"}) {
		t.Fatalf("with a reason: %+v %v", res, err)
	}
	if got := readHead(t, e, rosdockyml.AgentPath(nas)); !strings.Contains(got, "shop/app.conf:") || !strings.Contains(got, "Nur ein Testwert") {
		t.Errorf("host file:\n%s", got)
	}

	// Deleted, then restored with its mode; a file that exists cannot be restored.
	now, _ = e.r.EditorFiles(ctx, nas, "shop")
	deleted := e.commit(t, map[string]string{base + "conf/run.sh": ""})
	if _, err := e.r.RestoreFile(ctx, RestoreRequest{Host: nas, Stack: "shop", Path: "compose.yaml", Actor: "rosdock-user"}); !errors.Is(err, ErrNotDeleted) {
		t.Errorf("restore of a file that exists: %v", err)
	}
	if _, err := e.r.RestoreFile(ctx, RestoreRequest{Host: nas, Stack: "shop", Path: "never.txt", Actor: "rosdock-user"}); !errors.Is(err, ErrNotDeleted) {
		t.Errorf("restore of a file never there: %v", err)
	}
	got := make(chan saveAnswer, 1)
	go func() {
		res, err := e.r.RestoreFile(ctx, RestoreRequest{Host: nas, Stack: "shop", Path: "conf/run.sh", Actor: "rosdock-user"})
		got <- saveAnswer{res, err}
	}()
	// The old content has a finding: without a reason nothing is restored.
	if a := <-got; a.err != nil || a.res.Commit != "" || len(a.res.Leaks) != 1 {
		t.Fatalf("restore with a finding: %+v %v", a.res, a.err)
	}
	go func() {
		res, err := e.r.RestoreFile(ctx, RestoreRequest{Host: nas, Stack: "shop", Path: "conf/run.sh", Actor: "rosdock-user",
			Reasons: map[string]string{"conf/run.sh": "Testwert"}})
		got <- saveAnswer{res, err}
	}()
	res, err, _ = answerCheck(t, e, got, protocol.CheckData{}, nil)
	if err != nil || res.Commit == "" || !slices.Equal(res.Saved, []string{"conf/run.sh"}) {
		t.Fatalf("restore: %+v %v", res, err)
	}
	if got := readHead(t, e, base+"conf/run.sh"); got != "#!/bin/sh\nSECRET=x\n" {
		t.Errorf("restored %q", got)
	}
	files, _ := e.r.EditorFiles(ctx, nas, "shop")
	for _, f := range files.Files {
		if f.Path == "conf/run.sh" && !f.Executable {
			t.Error("the restored file lost its mode")
		}
	}
	if len(files.Deleted) != 0 {
		t.Errorf("still deleted: %+v", files.Deleted)
	}
	p := auditParams(t, e, audit.StackFileRestored)
	if len(p) != 1 || p[0]["file"] != "conf/run.sh" || p[0]["hidden"] != "1" {
		t.Errorf("audit: %v", p)
	}
	info, err := e.r.EditorHistory(ctx, nas, "shop", 0, 1)
	if err != nil || len(info.Items) != 1 || info.Items[0].Action != "restore-file" || info.Total != 4 {
		t.Errorf("history: %+v %v", info, err)
	}
	if _, err := e.r.EditorHistory(ctx, nas, "shop", 0, 101); err == nil {
		t.Error("a page of 101")
	}
	// The change of the deletion, read only.
	c, err := e.r.EditorCommit(ctx, nas, "shop", deleted)
	if err != nil || len(c.Files) != 1 || c.Files[0].Status != repo.Deleted || c.Files[0].Old == nil || *c.Files[0].Old != "#!/bin/sh\nSECRET=x\n" ||
		c.Files[0].New != nil || c.Parent == "" {
		t.Fatalf("commit: %+v %v", c, err)
	}
	_ = now
}

// The changes of a commit show old and new text, never that of a file with secrets, and only of
// commits rosdock took over.
func TestEditorCommit(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	base := nas + "/shop/"
	first := e.commit(t, map[string]string{base + "compose.yaml": composeText, base + ".env": fakeEncrypted + "A=1\n", nas + "/other/a.txt": "a\n"})
	second := e.commit(t, map[string]string{base + "compose.yaml": composeText + "# 2\n", base + ".env": fakeEncrypted + "A=2\n",
		base + "bin.dat": "\x00", nas + "/other/a.txt": "b\n"})
	c, err := e.r.EditorCommit(ctx, nas, "shop", second)
	if err != nil || c.Commit != second || c.Parent != first || c.Subject != "test" {
		t.Fatalf("commit: %+v %v", c, err)
	}
	by := map[string]FileChange{}
	for _, f := range c.Files {
		by[f.Path] = f
	}
	if len(by) != 3 {
		t.Fatalf("files: %+v", c.Files)
	}
	if f := by["compose.yaml"]; f.Status != repo.Modified || f.Old == nil || *f.Old != composeText || f.New == nil || *f.New != composeText+"# 2\n" ||
		f.OldOID == "" || f.NewOID == "" {
		t.Errorf("compose.yaml: %+v", f)
	}
	if f := by[".env"]; f.Why != WhySecret || f.Old != nil || f.New != nil || f.OldOID != "" || f.NewOID != "" {
		t.Errorf(".env: %+v", f)
	}
	if f := by["bin.dat"]; f.Why != WhyBinary || f.Status != repo.Added || f.New != nil {
		t.Errorf("bin.dat: %+v", f)
	}
	if c, err := e.r.EditorCommit(ctx, nas, "shop", first); err != nil || len(c.Files) != 2 || c.Parent != "" {
		t.Errorf("first commit: %+v %v", c, err)
	}
	// A folder or a commit with more files than a stack deploys is shown in part.
	defer func(l, d int) { maxListFiles, maxDiffFiles = l, d }(maxListFiles, maxDiffFiles)
	maxListFiles, maxDiffFiles = 2, 1
	if files, err := e.r.EditorFiles(ctx, nas, "shop"); err != nil || len(files.Files) != 2 || !files.Truncated {
		t.Errorf("list in part: %+v %v", files, err)
	}
	if c, err := e.r.EditorCommit(ctx, nas, "shop", second); err != nil || len(c.Files) != 3 || c.Files[2].Why != WhyTooLarge || c.Files[2].New != nil {
		t.Errorf("commit in part: %+v %v", c, err)
	}
	if _, err := e.r.EditorCommit(ctx, nas, "shop", strings.Repeat("c", 40)); !errors.Is(err, ErrCommitUnknown) {
		t.Errorf("unknown commit: %v", err)
	}
	b, _ := json.Marshal(c)
	if strings.Contains(string(b), "A=2") {
		t.Errorf("answer: %s", b)
	}
}

// While values of the stack were moved into its .env (D-165), a file saved must not hold one of
// them readable, and a Compose file must not read the .env or use a name moved out of another file.
func TestEditorMovedValues(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	base := nas + "/shop/"
	agentFile, err := rosdockyml.SetMoved(rosdockyml.NewAgentFile(nas), "shop", "conf/app.yml", []string{"DB_PW"})
	if err != nil {
		t.Fatal(err)
	}
	e.commit(t, map[string]string{base + "compose.yaml": composeText, base + "conf/app.yml": "pw: ${DB_PW}\n",
		base + ".env": "DB_PW=hunter2-long-value\n", rosdockyml.AgentPath(nas): string(agentFile)})
	now, _ := e.r.EditorFiles(ctx, nas, "shop")
	for name, c := range map[string]struct {
		f   SaveFile
		why string
	}{
		"readable": {SaveFile{Path: "notes.txt", Content: "the password is hunter2-long-value\n"}, MoveElsewhere},
		"env_file": {SaveFile{Path: "compose.yaml", OID: oidOf(t, now, "compose.yaml"), Content: composeText + "    env_file: .env\n"}, MoveEnvFile},
		"used":     {SaveFile{Path: "compose.yaml", OID: oidOf(t, now, "compose.yaml"), Content: composeText + "    environment: [\"X=${DB_PW}\"]\n"}, MoveUsed},
	} {
		_, err := e.r.SaveFiles(ctx, SaveRequest{Host: nas, Stack: "shop", Base: now.Commit, Actor: "rosdock-user", Files: []SaveFile{c.f}})
		var me *MoveError
		if !errors.As(err, &me) || me.Why != c.why || me.Path != c.f.Path {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The file the value came from keeps using its name.
	res, err, _ := saveWith(t, e, SaveRequest{Host: nas, Stack: "shop", Base: now.Commit, Actor: "rosdock-user",
		Files: []SaveFile{{Path: "conf/app.yml", OID: oidOf(t, now, "conf/app.yml"), Content: "pw: ${DB_PW}\nport: 1\n"}}}, protocol.CheckData{}, nil)
	if err != nil || res.Commit == "" {
		t.Fatalf("own file: %+v %v", res, err)
	}
}
