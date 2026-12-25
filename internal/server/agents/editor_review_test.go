package agents

import (
	"bytes"
	"context"
	"database/sql"
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// The value of the tests below: with a quote and a backslash, as Go and JSON escape them.
const trickyValue = `pa"ss\word-geheim1`

// htmlValue is quoted otherwise by JSON than by Go.
const htmlValue = `a<b&c-geheim2`

// A line of Base64 that ends in =, as in a key.
const base64Line = "QUJDREVGR0hJSktMTU5PUFFSU1RVVg=="

// The error of Compose for a draft comes back with the values of the secret files blacked out, also
// as Go and JSON quote them, and not at all while it still holds a part of one (D-188).
func TestDraftError(t *testing.T) {
	// A quote or a backslash in every few bytes: no part of the raw form is in the quoted one.
	const dense = `a"b\c"d\e"f\g"h\`
	secretFiles := []secretFile{{path: ".env", data: []byte("PW='" + trickyValue + "'\nMAIL='" + htmlValue + "'\nTZ=Europe/Berlin\nKEY2='" + dense + "'\n")},
		{path: "tls/site.key", data: []byte(base64Line + "\n")}}
	quoted := strconv.Quote(trickyValue)
	jsonQuoted, _ := json.Marshal(trickyValue)
	var b bytes.Buffer
	enc := jsonv1.NewEncoder(&b) // as the masker quotes it
	enc.SetEscapeHTML(true)      // < and & as \u003c and \u0026, unlike Go
	if err := enc.Encode(htmlValue); err != nil {
		t.Fatal(err)
	}
	jsonHTML := strings.TrimSuffix(b.String(), "\n")
	if strings.Contains(jsonHTML, "<") {
		t.Fatalf("JSON quotes %s as Go does", jsonHTML)
	}
	for name, c := range map[string]struct {
		in, want string
		hidden   bool
	}{
		"plain":          {"value " + trickyValue + " is bad", "value *** is bad", false},
		"go quoted":      {"environment: " + quoted + " is bad", "environment: *** is bad", false},
		"go inside":      {"x=" + quoted[1:len(quoted)-1] + ";", "x=***;", false},
		"json quoted":    {"field " + string(jsonQuoted), "field ***", false},
		"json html":      {"field " + jsonHTML + ".", "field ***.", false},
		"json inside":    {"x=" + jsonHTML[1:len(jsonHTML)-1] + ";", "x=***;", false},
		"part of it":     {"near ss\\word-geheiX", "", true},
		"part quoted":    {"near " + strconv.Quote(dense)[:14], "", true},
		"other value":    {"TZ Europe/Berlin", "TZ ***", false},
		"names only":     {"services.app.environment.PW: unknown", "services.app.environment.PW: unknown", false},
		"nothing secret": {"yaml: line 3: did not find expected key", "yaml: line 3: did not find expected key", false},
		"key line":       {"bad key " + base64Line + " here", "bad key *** here", false},
	} {
		got, hidden := draftError(c.in, secretFiles)
		if got != c.want || hidden != c.hidden {
			t.Errorf("%s: %q %v, want %q %v", name, got, hidden, c.want, c.hidden)
		}
		if strings.Contains(got, "word-geheim") {
			t.Errorf("%s: a part of the value is left: %q", name, got)
		}
	}
	if got, hidden := draftError("x", nil); got != "x" || hidden {
		t.Errorf("without secret files: %q %v", got, hidden)
	}
}

// A line of a key or token with = or : in it is a value as a whole, not KEY=value; of an
// environment file the names are no part of a value.
func TestSecretValues(t *testing.T) {
	files := []secretFile{{path: ".env", data: []byte("DB_PASSWORD=long-value-1\n")},
		{path: "tls/site.key", data: []byte("-----BEGIN KEY-----\n" + base64Line + "\nname:abcdefgh12345\n")}}
	for _, parts := range []bool{false, true} {
		got := secretValues(files, parts)
		for _, want := range []string{"long-value-1", base64Line, "name:abcdefgh12345", "-----BEGIN KEY-----"} {
			if !slices.Contains(got, want) {
				t.Errorf("parts %v: %q missing in %q", parts, want, got)
			}
		}
		if slices.Contains(got, "DB_PASSWORD=long-value-1") == parts {
			t.Errorf("parts %v: the line of the .env: %q", parts, got)
		}
	}
	// Old texts: the whole line of the key is blacked out.
	if got, _ := newMasker(secretValues(files, false)).apply("k: " + base64Line); got != "k: ***" {
		t.Errorf("masked: %q", got)
	}
}

// Saving hands back the error of Compose for the draft blacked out with the secret files the host
// got, and withholds it while it holds a part of a value.
func TestEditorSaveErrorMasked(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	base := nas + "/shop/"
	e.commit(t, map[string]string{base + "compose.yaml": composeText, base + ".env": "PW='" + trickyValue + "'\n"})
	now, _ := e.r.EditorFiles(ctx, nas, "shop")
	q := SaveRequest{Host: nas, Stack: "shop", Base: now.Commit, Actor: "rosdock-user", Files: []SaveFile{{Path: "app.conf", Content: "a\n"}}}
	res, sent, err := saveWith(t, e, q, protocol.CheckData{Error: "services.app: " + strconv.Quote(trickyValue) + " is not valid"}, nil)
	if err != nil || res.Commit != "" || res.Error != "services.app: *** is not valid" || res.ErrorHidden {
		t.Fatalf("masked: %+v %v", res, err)
	}
	if !strings.Contains(sent[".env"], trickyValue) {
		t.Fatalf("the host did not get the .env: %v", sent)
	}
	res, _, err = saveWith(t, e, q, protocol.CheckData{Error: "near ss\\word-geheiX"}, nil)
	if err != nil || res.Commit != "" || res.Error != "" || !res.ErrorHidden {
		t.Fatalf("withheld: %+v %v", res, err)
	}
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), "word-gehei") {
		t.Errorf("answer: %s", b)
	}
}

// Old texts are shown with the values the secret files of the stack hold now blacked out (D-188):
// a password from before it was moved into the .env is not shown again.
func TestEditorHistoryMasked(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	base := nas + "/shop/"
	const pw = "hunter2-long-value"
	first := e.commit(t, map[string]string{base + "compose.yaml": composeText, base + "conf/app.yml": "pw: " + pw + "\nport: 1\n"})
	second := e.commit(t, map[string]string{base + "conf/app.yml": "pw: ${DB_PW}\nport: 1\n", base + ".env": fakeEncrypted + "DB_PW=" + pw + "\n"})

	old, err := e.r.EditorFile(ctx, nas, "shop", "conf/app.yml", first)
	if err != nil || old.Content != "pw: ***\nport: 1\n" || !old.Masked || old.OID != "" {
		t.Fatalf("old file: %+v %v", old, err)
	}
	cur, err := e.r.EditorFile(ctx, nas, "shop", "conf/app.yml", second)
	if err != nil || cur.Content != "pw: ${DB_PW}\nport: 1\n" || cur.Masked || cur.OID == "" {
		t.Fatalf("file at the head: %+v %v", cur, err)
	}
	c, err := e.r.EditorCommit(ctx, nas, "shop", second)
	if err != nil {
		t.Fatal(err)
	}
	var app *FileChange
	for i := range c.Files {
		if c.Files[i].Path == "conf/app.yml" {
			app = &c.Files[i]
		}
	}
	if app == nil || app.Old == nil || *app.Old != "pw: ***\nport: 1\n" || app.New == nil || *app.New != "pw: ${DB_PW}\nport: 1\n" || !app.Masked ||
		app.OldOID != "" || app.NewOID != "" {
		t.Fatalf("commit: %+v", c.Files)
	}
	c1, err := e.r.EditorCommit(ctx, nas, "shop", first)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []any{old, c, c1} {
		if b, _ := json.Marshal(x); strings.Contains(string(b), pw) {
			t.Errorf("answer holds the value: %s", b)
		}
	}
	// Without the key the values are unknown: old texts are not shown at all.
	e.r.o.Deploy.Plain = nil
	var de *DeployError
	if _, err := e.r.EditorFile(ctx, nas, "shop", "conf/app.yml", first); !errors.As(err, &de) || de.Code != CodeDeployDecrypt {
		t.Errorf("old file without key: %v", err)
	}
	if _, err := e.r.EditorCommit(ctx, nas, "shop", first); !errors.As(err, &de) || de.Code != CodeDeployDecrypt {
		t.Errorf("commit without key: %v", err)
	}
}

// A file and a file below it in one save would leave only one of them: refused.
func TestEditorSaveNested(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	e.commit(t, map[string]string{nas + "/shop/compose.yaml": composeText})
	now, _ := e.r.EditorFiles(ctx, nas, "shop")
	for _, files := range [][]SaveFile{
		{{Path: "x", Content: "1"}, {Path: "x/y", Content: "2"}},
		{{Path: "conf/x/y", Content: "2"}, {Path: "conf/x", Content: "1"}},
	} {
		_, err := e.r.SaveFiles(ctx, SaveRequest{Host: nas, Stack: "shop", Base: now.Commit, Actor: "rosdock-user", Files: files})
		var re *EditRefusedError
		if !errors.As(err, &re) || re.Why != WhyName || !strings.Contains(re.Path, "/y") {
			t.Errorf("%+v: %v", files, err)
		}
	}
	if n := jobCount(t, e.db); n != 0 {
		t.Errorf("%d jobs", n)
	}
}

// The rules of D-165 read the list of Compose files of the new state: a list changed in the same
// save counts.
func TestEditorMovedNewComposeList(t *testing.T) {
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
	_, err = e.r.SaveFiles(ctx, SaveRequest{Host: nas, Stack: "shop", Base: now.Commit, Actor: "rosdock-user", Files: []SaveFile{
		{Path: "_rosdock.yml", Content: "compose_files: [compose.yaml, extra.yaml]\n"},
		// Not like a Compose file by its keys: only the list makes Compose read it.
		{Path: "extra.yaml", Content: "name: ${DB_PW}\n"},
	}})
	var me *MoveError
	if !errors.As(err, &me) || me.Why != MoveUsed || me.Path != "extra.yaml" {
		t.Errorf("new list: %v", err)
	}
}

// A commit made is saved, also when its audit entry cannot be written: a retry would only
// conflict.
func TestEditorSaveAuditFails(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	e.commit(t, map[string]string{nas + "/shop/compose.yaml": composeText})
	now, _ := e.r.EditorFiles(ctx, nas, "shop")
	res, _, err := saveWith(t, e, SaveRequest{Host: nas, Stack: "shop", Base: now.Commit, Actor: "rosdock-user",
		Files: []SaveFile{{Path: "app.conf", Content: "a\n"}}}, protocol.CheckData{}, func() {
		if err := e.db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`ALTER TABLE audit RENAME TO audit_gone`)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	})
	if err != nil || res.Commit == "" || res.Commit != headOf(e) {
		t.Fatalf("save: %+v %v", res, err)
	}
}

// Restoring names what is wrong with the request.
func TestEditorRestoreInvalid(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	var inv *InvalidError
	if _, err := e.r.RestoreFile(ctx, RestoreRequest{Host: nas, Stack: "shop", Path: "a"}); !errors.As(err, &inv) || inv.Msg != "actor missing" {
		t.Errorf("no actor: %v", err)
	}
	if _, err := e.r.RestoreFile(ctx, RestoreRequest{Host: nas, Stack: "shop", Path: "a", Actor: "u", Reasons: map[string]string{"b": "x"}}); !errors.As(err, &inv) ||
		!strings.Contains(inv.Msg, "reasons") {
		t.Errorf("other reason: %v", err)
	}
}

// A file under an ordinary name that sops encrypts in place: the list names the object of the
// encrypted content, which tells nothing; the commit of the change names neither object, as the
// side before is the plaintext (D-188).
func TestEditorEncryptedInPlace(t *testing.T) {
	e := editorEnv(t)
	ctx := context.Background()
	base := nas + "/shop/"
	e.commit(t, map[string]string{base + "compose.yaml": composeText, base + "conf/app.yaml": "port: 8080\n"})
	enc := e.commit(t, map[string]string{base + "conf/app.yaml": "port: ENC[AES256_GCM,data:abc]\n"})
	files, err := e.r.EditorFiles(ctx, nas, "shop")
	if err != nil || oidOf(t, files, "conf/app.yaml") == "" {
		t.Fatalf("list: %+v %v", files, err)
	}
	c, err := e.r.EditorCommit(ctx, nas, "shop", enc)
	if err != nil || len(c.Files) != 1 {
		t.Fatalf("commit: %+v %v", c, err)
	}
	if f := c.Files[0]; f.Why != WhySecret || f.Old != nil || f.New != nil || f.OldOID != "" || f.NewOID != "" {
		t.Errorf("change: %+v", f)
	}
}
