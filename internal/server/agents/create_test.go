package agents

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/secrets"
)

// createWith creates the stack while the host answers the check with d.
func createWith(t *testing.T, e *deployEnv, q CreateRequest, d protocol.CheckData) (CreateResult, map[string]string, error) {
	t.Helper()
	type answer struct {
		res CreateResult
		err error
	}
	got := make(chan answer, 1)
	inner := make(chan saveAnswer, 1)
	go func() {
		res, err := e.r.CreateStack(context.Background(), q)
		got <- answer{res, err}
		inner <- saveAnswer{res.SaveResult, err}
	}()
	_, sent, _ := answerCheck(t, e, inner, d, nil)
	a := <-got
	return a.res, sent, a.err
}

// newStackEnv is an editor with encrypted secrets: the .env of a new stack is the values behind
// the line of fakeEncrypted.
func newStackEnv(t *testing.T) *deployEnv {
	t.Helper()
	e := editorEnv(t)
	e.mode = "encrypted"
	e.r.o.Adopt.AddToEnv = func(_ context.Context, cur []byte, values map[string]string) ([]byte, error) {
		out := fakeEncrypted
		if cur != nil {
			out = string(cur)
		}
		for _, n := range slices.Sorted(maps.Keys(values)) {
			out += n + "=" + values[n] + "\n"
		}
		return []byte(out), nil
	}
	return e
}

// 6.6, D-189: a new stack goes into the repository in one commit after the checks of saving,
// with the values that its Compose files read in its .env, encrypted. What the settings of the
// host held for a removed stack of the name goes; what they hold for another stack stays.
func TestCreateStack(t *testing.T) {
	e := newStackEnv(t)
	ctx := context.Background()
	const canary = "canary-db-5c1e"
	e.commit(t, map[string]string{
		rosdockyml.AgentPath(nas): "moved_secrets:\n  web/compose.yaml: [OLD_PW]\n  shop/compose.yaml: [SHOP_PW]\n" +
			"ignore:\n  files:\n    web/conf.yml: {codes: [repo.secret], reason: an old reason}\n",
		rosdockyml.GlobalPath: "ignore:\n  files:\n    " + nas + "/web/old.conf: {codes: [repo.secret], reason: an old reason}\n" +
			"    " + nas + "/shop/a.conf: {codes: [repo.secret], reason: kept}\n",
		nas + "/shop/compose.yaml": composeText,
	})
	compose := "services:\n  app:\n    image: nginx:${TAG}\n    environment:\n      DB: ${DB_PW:?the password}\n      LANG: ${LANG:-en}\n"
	q := CreateRequest{Host: nas, Stack: "web", Source: SourceTemplate, Actor: "rosdock-user", Files: []SaveFile{
		{Path: "compose.yaml", Content: compose},
		{Path: "notes.md", Content: "SECRET=x\n"},
	}}

	// Without the values nothing goes in and no host is asked: the answer names them.
	head := headOf(e)
	res, err := e.r.CreateStack(ctx, q)
	if err != nil || res.Commit != "" || !slices.Equal(res.Missing, []string{"DB_PW", "TAG"}) {
		t.Fatalf("missing: %+v %v", res, err)
	}
	// A finding without a reason is named, the host still not asked.
	q.Values = map[string]string{"DB_PW": canary, "TAG": "1.27"}
	if res, err = e.r.CreateStack(ctx, q); err != nil || res.Commit != "" || len(res.Leaks) != 1 || res.Leaks[0].Path != "notes.md" {
		t.Fatalf("finding: %+v %v", res, err)
	}
	if headOf(e) != head {
		t.Fatal("a refused create made a commit")
	}
	// The error of Compose saves nothing.
	q.Reasons = map[string]string{"notes.md": "a test value"}
	if res, _, err = createWith(t, e, q, protocol.CheckData{Error: "services.app: bad"}); err != nil || res.Commit != "" || res.Error == "" {
		t.Fatalf("error of Compose: %+v %v", res, err)
	}

	res, sent, err := createWith(t, e, q, protocol.CheckData{})
	if err != nil || res.Commit == "" || res.Commit != headOf(e) || !slices.Equal(res.Saved, []string{"compose.yaml", "notes.md"}) ||
		!slices.Equal(res.Hidden, []string{"notes.md"}) || res.Objects["compose.yaml"] == "" || len(res.Missing) != 0 {
		t.Fatalf("create: %+v %v", res, err)
	}
	// The browser reads missing as a list, empty when nothing is missing.
	if b, _ := json.Marshal(res); !strings.Contains(string(b), `"missing":[]`) {
		t.Errorf("answer: %s", b)
	}
	// The host checked the files with the values, which the .env holds encrypted.
	if !strings.Contains(sent[".env"], "DB_PW="+canary) || sent["compose.yaml"] != compose {
		t.Errorf("check: %v", sent)
	}
	env := readHead(t, e, nas+"/web/.env")
	if !strings.HasPrefix(env, fakeEncrypted) || !strings.Contains(env, "TAG=1.27\n") {
		t.Errorf(".env: %q", env)
	}
	if got := readHead(t, e, nas+"/web/compose.yaml"); got != compose {
		t.Errorf("compose.yaml: %q", got)
	}
	own := readHead(t, e, rosdockyml.AgentPath(nas))
	left, err := rosdockyml.LeftOf([]byte(own), "web")
	if err != nil || len(left.Moved) != 0 || len(left.Hidden) != 1 || left.Hidden["notes.md"].Reason != "a test value" {
		t.Errorf("settings of the host: %+v %v\n%s", left, err, own)
	}
	if shop, _ := rosdockyml.LeftOf([]byte(own), "shop"); !slices.Equal(shop.Moved["compose.yaml"], []string{"SHOP_PW"}) {
		t.Errorf("the other stack lost its names:\n%s", own)
	}
	if global := readHead(t, e, rosdockyml.GlobalPath); strings.Contains(global, "/web/") || !strings.Contains(global, nas+"/shop/a.conf") {
		t.Errorf("the global file:\n%s", global)
	}
	log, err := e.repo.Head().Log(ctx, nas+"/web", 0, 1)
	if err != nil || len(log) != 1 || log[0].Action != ActionCreateStack || log[0].Subject != nas+": stack web created" {
		t.Errorf("commit: %+v %v", log, err)
	}
	p := auditParams(t, e, audit.StackCreated)
	if len(p) != 1 || p[0]["source"] != SourceTemplate || p[0]["values"] != "2" || p[0]["hidden"] != "1" || p[0]["left"] != "true" ||
		p[0]["files"] != "2" || strings.Contains(strings.Join(slices.Collect(maps.Values(p[0])), " "), canary) {
		t.Errorf("audit: %v", p)
	}

	// Now the name is taken in the repository.
	var taken *StackTakenError
	if _, err := e.r.CreateStack(ctx, q); !errors.As(err, &taken) || taken.Where != TakenRepo {
		t.Errorf("taken in the repository: %v", err)
	}
	if got, err := e.r.StackTaken(ctx, nas, "web"); err != nil || got != TakenRepo {
		t.Errorf("StackTaken: %q %v", got, err)
	}
}

// hideValues makes the fake encryption hide the values as hex, so that no value stands readable
// in the .env and the checks of D-165 see it only where it was filled in.
func hideValues(e *deployEnv) {
	e.r.o.Adopt.AddToEnv = func(_ context.Context, cur []byte, values map[string]string) ([]byte, error) {
		out := fakeEncrypted + string(bytes.TrimPrefix(cur, []byte(fakeEncrypted)))
		for _, n := range slices.Sorted(maps.Keys(values)) {
			out += n + "=" + hex.EncodeToString([]byte(values[n])) + "\n"
		}
		return []byte(out), nil
	}
	unhex := func(b []byte) []byte {
		var out []string
		for line := range strings.Lines(string(bytes.TrimPrefix(b, []byte(fakeEncrypted)))) {
			if n, v, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "="); ok {
				if d, err := hex.DecodeString(v); err == nil {
					line = n + "=" + string(d) + "\n"
				}
			}
			out = append(out, line)
		}
		return []byte(strings.Join(out, ""))
	}
	e.r.o.Adopt.EnvValues = func(_ context.Context, b []byte) (map[string]string, error) { return secrets.ParseEnv(unhex(b)) }
	e.r.o.Deploy.Plain = func(_ context.Context, b []byte) ([]byte, error) {
		if !bytes.HasPrefix(b, []byte(fakeEncrypted)) {
			return b, nil
		}
		return unhex(b), nil
	}
}

// D-165: a copy takes along the names that rosdock moved out of the files of its source into
// the .env, for the files that still read them, so that the check of the host and deploying fill
// them in; their values are asked for like those of the Compose files.
func TestCreateStackCopyMoved(t *testing.T) {
	e := newStackEnv(t)
	hideValues(e)
	ctx := context.Background()
	const canary = "canary-app-7d2a"
	e.commit(t, map[string]string{
		rosdockyml.AgentPath(nas):  "moved_secrets:\n  shop/config.yml: [APP_PW, GONE_PW]\n  shop/other.yml: [OTHER_PW]\n",
		nas + "/shop/compose.yaml": composeText,
	})
	config := "db:\n  password: ${APP_PW}\n"
	q := CreateRequest{Host: nas, Stack: "shop2", Source: SourceCopy, From: &CopyFrom{Host: nas, Stack: "shop"}, Actor: "rosdock-user",
		Files: []SaveFile{{Path: "compose.yaml", Content: composeText}, {Path: "config.yml", Content: config}}}

	// Only the names its files still read are asked for: GONE_PW was edited away, other.yml
	// was not copied.
	res, err := e.r.CreateStack(ctx, q)
	if err != nil || res.Commit != "" || !slices.Equal(res.Missing, []string{"APP_PW"}) {
		t.Fatalf("missing: %+v %v", res, err)
	}
	q.Values = map[string]string{"APP_PW": canary}
	res, sent, err := createWith(t, e, q, protocol.CheckData{})
	if err != nil || res.Commit == "" {
		t.Fatalf("create: %+v %v", res, err)
	}
	// The host checked the file with the value in it, as deploying writes it.
	if !strings.Contains(sent["config.yml"], "password: "+canary) {
		t.Errorf("check: %q", sent["config.yml"])
	}
	// The repository keeps the placeholder; the file of the host names it for the new stack.
	if got := readHead(t, e, nas+"/shop2/config.yml"); got != config {
		t.Errorf("config.yml: %q", got)
	}
	own := readHead(t, e, rosdockyml.AgentPath(nas))
	left, err := rosdockyml.LeftOf([]byte(own), "shop2")
	if err != nil || len(left.Moved) != 1 || !slices.Equal(left.Moved["config.yml"], []string{"APP_PW"}) {
		t.Errorf("settings of the host: %+v %v\n%s", left, err, own)
	}
	if src, _ := rosdockyml.LeftOf([]byte(own), "shop"); len(src.Moved) != 2 {
		t.Errorf("the source lost its names:\n%s", own)
	}
	p := auditParams(t, e, audit.StackCreated)
	if len(p) != 1 || p[0]["from"] != nas+"/shop" || p[0]["moved"] != "1" || p[0]["values"] != "1" {
		t.Errorf("audit: %v", p)
	}

	// From another host to a host without a file of its own yet: the file is made for it. A
	// name in a subfolder goes along; one that a Compose file reads too is asked once; what the
	// file held for a removed stack of the name goes.
	const pi = "pi.example.org"
	e.commit(t, map[string]string{
		rosdockyml.AgentPath(pi):  "moved_secrets:\n  web/conf/app.yml: [WEB_PW, TAG]\n",
		rosdockyml.AgentPath(nas): "moved_secrets:\n  web/old.yml: [OLD_PW]\n  shop/config.yml: [APP_PW]\n",
	})
	web := CreateRequest{Host: nas, Stack: "web", Source: SourceCopy, From: &CopyFrom{Host: pi, Stack: "web"}, Actor: "rosdock-user",
		Files: []SaveFile{{Path: "compose.yaml", Content: "services:\n  app:\n    image: nginx:${TAG}\n"},
			{Path: "conf/app.yml", Content: "pw: ${WEB_PW}\ntag: ${TAG}\n"}}}
	if res, err := e.r.CreateStack(ctx, web); err != nil || !slices.Equal(res.Missing, []string{"TAG", "WEB_PW"}) {
		t.Fatalf("another host: %+v %v", res, err)
	}
	web.Files[0].Content = composeText
	web.Values = map[string]string{"WEB_PW": "canary-web-1b9e", "TAG": "canary-tag-6f3d"}
	if res, _, err := createWith(t, e, web, protocol.CheckData{}); err != nil || res.Commit == "" {
		t.Fatalf("create web: %+v %v", res, err)
	}
	own = readHead(t, e, rosdockyml.AgentPath(nas))
	if left, err := rosdockyml.LeftOf([]byte(own), "web"); err != nil || len(left.Moved) != 1 || !slices.Equal(left.Moved["conf/app.yml"], []string{"TAG", "WEB_PW"}) {
		t.Errorf("web in the settings of the host: %+v %v\n%s", left, err, own)
	}
	if strings.Contains(own, "OLD_PW") || !strings.Contains(own, "shop/config.yml") {
		t.Errorf("the old entry of web or that of shop:\n%s", own)
	}
	e.commit(t, map[string]string{rosdockyml.AgentPath(nas): ""})
	web.Stack = "web2"
	if res, _, err := createWith(t, e, web, protocol.CheckData{}); err != nil || res.Commit == "" {
		t.Fatalf("create web2: %+v %v", res, err)
	}
	own = readHead(t, e, rosdockyml.AgentPath(nas))
	if left, err := rosdockyml.LeftOf([]byte(own), "web2"); err != nil || len(left.Moved["conf/app.yml"]) != 2 {
		t.Errorf("a new file of the host: %+v %v\n%s", left, err, own)
	}

	// A file of the source host that cannot be read is refused: the copy would write ${NAME}.
	e.commit(t, map[string]string{rosdockyml.AgentPath(pi): "moved_secrets: [\n"})
	var invalid *InvalidError
	web.Stack = "web3"
	if _, err := e.r.CreateStack(ctx, web); !errors.As(err, &invalid) {
		t.Errorf("an unreadable file of the source host: %v", err)
	}
	e.commit(t, map[string]string{rosdockyml.AgentPath(pi): ""})

	// A copy without its source, a source without a file of its host, and from with another
	// source take nothing along or are refused.
	plain := CreateRequest{Host: nas, Stack: "shop3", Source: SourceCopy, Actor: "rosdock-user",
		Files: []SaveFile{{Path: "compose.yaml", Content: composeText}, {Path: "config.yml", Content: config}}}
	if moved, err := e.r.copiedMoved(ctx, plain); err != nil || len(moved) != 0 {
		t.Errorf("without from: %v %v", moved, err)
	}
	plain.From = &CopyFrom{Host: pi, Stack: "shop"}
	if moved, err := e.r.copiedMoved(ctx, plain); err != nil || len(moved) != 0 {
		t.Errorf("a host without a file: %v %v", moved, err)
	}
	for _, from := range []*CopyFrom{{Host: nas, Stack: "Bad"}, {Host: "", Stack: "shop"}} {
		bad := plain
		bad.From = from
		if _, err := e.r.CreateStack(ctx, bad); !errors.As(err, &invalid) {
			t.Errorf("from %+v: %v", from, err)
		}
	}
	tpl := plain
	tpl.Source = SourceTemplate
	tpl.From = &CopyFrom{Host: nas, Stack: "shop"}
	if _, err := e.r.CreateStack(ctx, tpl); !errors.As(err, &invalid) {
		t.Errorf("from with a template: %v", err)
	}
}

// A name is taken by a folder of the host, and a request that is no new stack is refused.
func TestCreateStackRefusals(t *testing.T) {
	e := newStackEnv(t)
	ctx := context.Background()
	// A file where the folder of the stack would be takes the name: writing the stack would
	// replace it.
	e.commit(t, map[string]string{nas + "/shop/compose.yaml": composeText, nas + "/notes": "a note\n"})
	e.r.mu.Lock()
	e.r.byName[nas].stacks.last.Scan = &protocol.StackScan{Stacks: []protocol.StackFolder{{Name: "media"}}}
	e.r.mu.Unlock()
	for name, want := range map[string]string{"media": TakenHost, "free": "", "notes": TakenRepo} {
		if got, err := e.r.StackTaken(ctx, nas, name); err != nil || got != want {
			t.Errorf("StackTaken(%s): %q %v, want %q", name, got, err, want)
		}
	}
	if _, err := e.r.StackTaken(ctx, "nope.example.org", "free"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown host: %v", err)
	}
	head := headOf(e)
	ok := CreateRequest{Host: nas, Stack: "free", Source: SourceEmpty, Actor: "rosdock-user", Files: []SaveFile{{Path: "compose.yaml", Content: composeText}}}
	var taken *StackTakenError
	media := ok
	media.Stack = "media"
	if _, err := e.r.CreateStack(ctx, media); !errors.As(err, &taken) || taken.Where != TakenHost {
		t.Errorf("taken on the host: %v", err)
	}
	notes := ok
	notes.Stack = "notes"
	if _, err := e.r.CreateStack(ctx, notes); !errors.As(err, &taken) || taken.Where != TakenRepo {
		t.Errorf("a file at the path of the stack: %v", err)
	}
	if got := readHead(t, e, nas+"/notes"); got != "a note\n" {
		t.Errorf("the file: %q", got)
	}
	// A job of the name still open, such as a remove that has yet to commit.
	e.r.mu.Lock()
	e.r.jobs["open-remove"] = &job{agent: nas, status: jobQueued, remove: &removeJob{archive: true},
		desc: protocol.Job{ID: "open-remove", Kind: protocol.KindStackRemove, Stack: "free"}}
	e.r.mu.Unlock()
	_, err := e.r.CreateStack(ctx, ok)
	e.r.mu.Lock()
	delete(e.r.jobs, "open-remove")
	e.r.mu.Unlock()
	if !errors.Is(err, ErrStackBusy) {
		t.Errorf("an open job: %v", err)
	}
	var inv *InvalidError
	var ref *EditRefusedError
	var many strings.Builder
	many.WriteString("services:\n  a:\n    environment:\n")
	for i := range MaxNewValues + 1 {
		many.WriteString(fmt.Sprintf("      V%d: ${V%d}\n", i, i))
	}
	big := ok
	big.Files = []SaveFile{{Path: "compose.yaml", Content: many.String()}}
	if _, err := e.r.CreateStack(ctx, big); !errors.As(err, &inv) {
		t.Errorf("more variables than values: %v", err)
	}
	for name, change := range map[string]func(q *CreateRequest){
		"source":     func(q *CreateRequest) { q.Source = "git" },
		"stack name": func(q *CreateRequest) { q.Stack = "_templates" },
		"oid":        func(q *CreateRequest) { q.Files[0].OID = strings.Repeat("a", 40) },
		"delete":     func(q *CreateRequest) { q.Files[0].Delete = true },
		"no files":   func(q *CreateRequest) { q.Files = nil },
		"value name": func(q *CreateRequest) { q.Values = map[string]string{"COMPOSE_FILE": "x"} },
		"no actor":   func(q *CreateRequest) { q.Actor = "" },
	} {
		q := ok
		q.Files = slices.Clone(ok.Files)
		change(&q)
		if _, err := e.r.CreateStack(ctx, q); !errors.As(err, &inv) {
			t.Errorf("%s: %v", name, err)
		}
	}
	var me *MoveError
	for _, v := range []string{"", "two words", "a$b", strings.Repeat("x", MaxNewValue+1)} {
		q := ok
		q.Values = map[string]string{"A": v}
		if _, err := e.r.CreateStack(ctx, q); !errors.As(err, &me) || me.Why != MoveNoSpot || me.Name != "A" {
			t.Errorf("value %.10q: %v", v, err)
		}
	}
	env := ok
	env.Files = append(slices.Clone(ok.Files), SaveFile{Path: ".env", Content: "A=1\n"})
	if _, err := e.r.CreateStack(ctx, env); !errors.As(err, &ref) || ref.Why != WhySecret {
		t.Errorf("a .env among the files: %v", err)
	}
	// Without a key a value never goes in.
	e.r.o.Adopt.AddToEnv = nil
	withValue := ok
	withValue.Values = map[string]string{"A": "a-value"}
	if _, err := e.r.CreateStack(ctx, withValue); !errors.As(err, &me) || me.Why != MoveNoKey {
		t.Errorf("no key: %v", err)
	}
	if headOf(e) != head {
		t.Fatal("a refused create made a commit")
	}
}

// A settings file of the host that cannot be read refuses the new stack with the code of a
// deploy, which names the file, as the deploy would; dropping what it holds does not fail first.
func TestCreateStackUnreadableSettings(t *testing.T) {
	e := newStackEnv(t)
	broken := "moved_secrets: [not, a, mapping\n"
	e.commit(t, map[string]string{rosdockyml.AgentPath(nas): broken, nas + "/shop/compose.yaml": composeText})
	head := headOf(e)
	_, err := e.r.CreateStack(context.Background(), CreateRequest{Host: nas, Stack: "web", Source: SourceEmpty, Actor: "rosdock-user",
		Files: []SaveFile{{Path: "compose.yaml", Content: composeText}}})
	var de *DeployError
	if !errors.As(err, &de) || de.Code != "deploy.settings_invalid" {
		t.Fatalf("create: %v", err)
	}
	if headOf(e) != head {
		t.Fatal("a refused create made a commit")
	}
}

// The variables needed are those of the Compose files: of compose_files, or of YAML files that
// read like one; a value given counts also when empty, which the check of values refuses.
func TestMissingValues(t *testing.T) {
	files := []write{
		{rel: "compose.yaml", data: []byte("services:\n  a:\n    image: x:${TAG}\n")},
		{rel: "conf/app.yml", data: []byte("url: ${NOT_COMPOSE}\n")},
		{rel: "run.sh", data: []byte("echo ${NOR_THIS}\n")},
	}
	if got, n := missingValues(files, map[string]string{"TAG": ""}); len(got) != 0 || n != 1 {
		t.Errorf("an empty value: %v", got)
	}
	if got, _ := missingValues(files, nil); !slices.Equal(got, []string{"TAG"}) {
		t.Errorf("%v", got)
	}
	// A file named in compose_files counts also when it does not read like one by itself.
	named := append(slices.Clone(files), write{rel: rosdockyml.FileName, data: []byte("compose_files: [compose.yaml, base.yaml]\n")},
		write{rel: "base.yaml", data: []byte("x-common:\n  image: y:${OTHER}\n")})
	if got, _ := missingValues(named, nil); !slices.Equal(got, []string{"OTHER", "TAG"}) {
		t.Errorf("compose_files: %v", got)
	}
	// Names read as well, such as those a copy takes along, count once with the variables.
	if got, n := missingValues(files, map[string]string{"APP_PW": "x"}, "TAG", "APP_PW", "DB_PW", "DB_PW"); !slices.Equal(got, []string{"DB_PW", "TAG"}) || n != 3 {
		t.Errorf("also: %v %d", got, n)
	}
	broken := append(slices.Clone(files), write{rel: rosdockyml.FileName, data: []byte("compose_files: {\n")})
	if got, n := missingValues(broken, nil); len(got) != 0 || n != 0 {
		t.Errorf("settings that cannot be read: %v %d", got, n)
	}
}

// Templates are folders of _templates/, read like an entry of the archive: a file with secrets
// is listed, never sent.
func TestTemplates(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	if list, err := e.r.Templates(ctx); err != nil || len(list.Items) != 0 {
		t.Fatalf("no commit yet: %+v %v", list, err)
	}
	e.commit(t, map[string]string{
		TemplatesDir + "/web/compose.yaml": composeText,
		TemplatesDir + "/web/conf/a.conf":  "a\n",
		TemplatesDir + "/web/.env":         "A=1\n",
		TemplatesDir + "/Bad Name/x.yaml":  "x\n",
		TemplatesDir + "/README.md":        "templates\n",
	})
	list, err := e.r.Templates(ctx)
	if err != nil || len(list.Items) != 1 || list.Items[0] != (Template{Name: "web", Files: 3}) || list.Commit != headOf(e) {
		t.Fatalf("list: %+v %v", list, err)
	}
	files, err := e.r.TemplateFiles(ctx, "web")
	if err != nil || len(files.Files) != 3 || oidOf(t, files, "conf/a.conf") == "" || oidOf(t, files, ".env") != "" {
		t.Fatalf("files: %+v %v", files, err)
	}
	if f, err := e.r.TemplateFile(ctx, "web", "conf/a.conf"); err != nil || f.Content != "a\n" {
		t.Errorf("file: %+v %v", f, err)
	}
	var ref *EditRefusedError
	if _, err := e.r.TemplateFile(ctx, "web", ".env"); !errors.As(err, &ref) || ref.Why != WhySecret {
		t.Errorf(".env: %v", err)
	}
	if _, err := e.r.TemplateFile(ctx, "web", "none.txt"); !errors.Is(err, ErrFileGone) {
		t.Errorf("no file: %v", err)
	}
	if _, err := e.r.TemplateFiles(ctx, "none"); !errors.Is(err, ErrTemplateNotFound) {
		t.Errorf("no template: %v", err)
	}
	var inv *InvalidError
	if _, err := e.r.TemplateFiles(ctx, "../web"); !errors.As(err, &inv) {
		t.Errorf("a path: %v", err)
	}
}
