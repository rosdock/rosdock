package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/ids"
)

func payloadFile(p, content string) PayloadFile {
	sum := sha256.Sum256([]byte(content))
	return PayloadFile{Path: p, Content: []byte(content), SHA256: hex.EncodeToString(sum[:]), Mode: 0o644}
}

// Threat model A6: a payload is checked before the agent writes anything of it, also though it
// comes from the server: a checksum that does not fit, a path out of the stack or a mode with
// special bits never reaches the disk.
func TestPayloadCheck(t *testing.T) {
	id := ids.New()
	ok := func() Payload {
		env := payloadFile(".env", "A=1\n")
		env.Mode, env.Secret = 0o600, true
		uid := 472
		conf := payloadFile("conf/grafana.ini", "x")
		conf.Attr = &FileAttr{Mode: 0o640, UID: &uid}
		return Payload{Job: id, Commit: strings.Repeat("a", 40), Files: []PayloadFile{payloadFile("compose.yaml", "services: {}\n"), env, conf},
			ComposeFiles: []string{"compose.yaml"}, Allowed: []Access{{Service: "web", Kind: AccessBind, Detail: "/var/run/docker.sock"}},
			Overwrite: []Overwrite{{Path: "conf/grafana.ini", SHA256: strings.Repeat("b", 64)}}}
	}
	p := ok()
	if err := p.Check(); err != nil {
		t.Fatal(err)
	}
	sha256Commit := ok()
	sha256Commit.Commit = strings.Repeat("c", 64)
	if err := sha256Commit.Check(); err != nil {
		t.Errorf("a SHA-256 commit was refused: %v", err)
	}
	many := ok()
	many.Files = nil
	for i := range MaxPayloadFiles {
		many.Files = append(many.Files, payloadFile(fmt.Sprint("f", i), "x"))
	}
	many.ComposeFiles, many.Overwrite = nil, nil
	if err := many.Check(); err != nil {
		t.Errorf("the largest number of files was refused: %v", err)
	}
	neg := -1
	for name, change := range map[string]func(*Payload){
		"job":             func(p *Payload) { p.Job = "x" },
		"commit":          func(p *Payload) { p.Commit = "HEAD" },
		"no files":        func(p *Payload) { p.Files = nil },
		"sum":             func(p *Payload) { p.Files[0].Content = []byte("other") },
		"path":            func(p *Payload) { p.Files[0].Path = "../x" },
		"absolute":        func(p *Payload) { p.Files[0].Path = "/etc/passwd" },
		"twice":           func(p *Payload) { p.Files[1] = p.Files[0] },
		"temporary name":  func(p *Payload) { p.Files[0] = payloadFile("a/.rosdock-tmp-1", "x") },
		"mode":            func(p *Payload) { p.Files[0].Mode = 0o4755 },
		"mode 0777":       func(p *Payload) { p.Files[0].Mode = 0o777 },
		"secret mode":     func(p *Payload) { p.Files[1].Mode = 0o644 },
		"base":            func(p *Payload) { p.Files[0].Base = "x" },
		"attr setuid":     func(p *Payload) { p.Files[2].Attr.Mode = 0o4755 },
		"attr no read":    func(p *Payload) { p.Files[2].Attr.Mode = 0o200 },
		"attr uid":        func(p *Payload) { p.Files[2].Attr.UID = &neg },
		"attr empty":      func(p *Payload) { p.Files[2].Attr = &FileAttr{} },
		"secret readable": func(p *Payload) { p.Files[1].Attr = &FileAttr{Mode: 0o640} },
		"compose file":    func(p *Payload) { p.ComposeFiles = []string{"other.yaml"} },
		"compose twice":   func(p *Payload) { p.ComposeFiles = []string{"compose.yaml", "compose.yaml"} },
		"access kind":     func(p *Payload) { p.Allowed[0].Kind = "root" },
		"access service":  func(p *Payload) { p.Allowed[0].Service = "a b" },
		"overwrite path":  func(p *Payload) { p.Overwrite[0].Path = "missing" },
		"overwrite sum":   func(p *Payload) { p.Overwrite[0].SHA256 = "" },
		"large file":      func(p *Payload) { p.Files[0] = payloadFile("compose.yaml", strings.Repeat("x", MaxPayloadFile+1)) },
	} {
		p := ok()
		change(&p)
		if p.Check() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	large := ok()
	large.Files, large.ComposeFiles, large.Overwrite = nil, nil, nil
	for i := range MaxPayloadBytes/MaxPayloadFile + 1 {
		large.Files = append(large.Files, payloadFile(fmt.Sprint("f", i), strings.Repeat("x", MaxPayloadFile)))
	}
	if large.Check() == nil {
		t.Error("more than MaxPayloadBytes were accepted")
	}
}

func TestAccessCheck(t *testing.T) {
	for _, a := range []Access{
		{Service: "web", Kind: AccessPrivileged},
		{Service: "web", Kind: AccessCapability, Detail: "SYS_ADMIN"},
		{Service: "web.1", Kind: AccessNamespace, Detail: "network_mode=host"},
	} {
		if err := a.Check(); err != nil {
			t.Errorf("%v: %v", a, err)
		}
	}
	for _, a := range []Access{
		{Service: "web", Kind: AccessPrivileged, Detail: "x"},
		{Service: "web", Kind: AccessBind},
		{Service: "", Kind: AccessPrivileged},
		{Service: "web", Kind: AccessBind, Detail: "/a\nb"},
		{Service: "web", Kind: "other", Detail: "x"},
	} {
		if a.Check() == nil {
			t.Errorf("%v: accepted", a)
		}
	}
}

// D-176: only what is new counts, whatever the order.
func TestGainedAccess(t *testing.T) {
	sock := Access{Service: "web", Kind: AccessBind, Detail: "/var/run/docker.sock"}
	priv := Access{Service: "web", Kind: AccessPrivileged}
	other := Access{Service: "db", Kind: AccessBind, Detail: "/var/run/docker.sock"}
	got := GainedAccess([]Access{sock}, []Access{priv, sock, other, priv})
	if len(got) != 2 || got[0] != other || got[1] != priv {
		t.Errorf("got %v", got)
	}
	if got := GainedAccess([]Access{sock, priv}, []Access{sock}); got != nil {
		t.Errorf("losing access counted as gaining: %v", got)
	}
}

func TestJobLogCheck(t *testing.T) {
	id := ids.New()
	ok := JobLog{Job: id, Seq: 1, Stream: StreamStdout, Text: "Pulling web\n\tdone ✓\n"}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	for name, l := range map[string]JobLog{
		"seq":     {Job: id, Stream: StreamStdout, Text: "x"},
		"stream":  {Job: id, Seq: 1, Stream: "other", Text: "x"},
		"empty":   {Job: id, Seq: 1, Stream: StreamStdout},
		"escape":  {Job: id, Seq: 1, Stream: StreamStdout, Text: "\x1b[31mred"},
		"cr":      {Job: id, Seq: 1, Stream: StreamStdout, Text: "a\rb"},
		"utf8":    {Job: id, Seq: 1, Stream: StreamStdout, Text: "\xff"},
		"large":   {Job: id, Seq: 1, Stream: StreamStdout, Text: strings.Repeat("x", MaxJobLogText+1)},
		"job":     {Job: "x", Seq: 1, Stream: StreamStdout, Text: "x"},
		"nel":     {Job: id, Seq: 1, Stream: StreamStdout, Text: "a\u0085b"},
		"bidi":    {Job: id, Seq: 1, Stream: StreamStdout, Text: "a\u202eb"},
		"nul":     {Job: id, Seq: 1, Stream: StreamStdout, Text: "a\x00b"},
		"bell":    {Job: id, Seq: 1, Stream: StreamStdout, Text: "a\ab"},
		"line sp": {Job: id, Seq: 1, Stream: StreamStdout, Text: "a\u2028b"},
	} {
		if l.Check() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// What CleanLog returns is always text a job log takes.
func TestCleanLog(t *testing.T) {
	for in, want := range map[string]string{
		"\x1b[1A\x1b[2K web Pulled\r\n": " web Pulled\n\n",
		"a\x00b\x07c":                   "abc",
		"bad \xff byte":                 "bad \uFFFD byte",
		"\x1b]0;title\x07x":             "x",
		"\x1b]8;;http://a\x1b\\link":    "link",
		"tab\tend\n":                    "tab\tend\n",
		"a\u202eb":                      "ab",
		"trailing \x1b":                 "trailing ",
	} {
		got := CleanLog([]byte(in))
		if got != want {
			t.Errorf("CleanLog(%q) = %q, want %q", in, got, want)
		}
		if got != "" && !LogText(got) {
			t.Errorf("CleanLog(%q) = %q is no log text", in, got)
		}
	}
}

func FuzzCleanLog(f *testing.F) {
	f.Add([]byte("\x1b[31mred\x1b[0m\r\n"))
	f.Add([]byte{0xff, 0x1b})
	f.Fuzz(func(t *testing.T, b []byte) {
		if s := CleanLog(b); s != "" && !LogText(s) {
			t.Fatalf("CleanLog(%q) = %q is no log text", b, s)
		}
	})
}

func TestDeployDataCheck(t *testing.T) {
	ok := DeployData{Conflicts: []Conflict{{Path: "a.conf", SHA256: strings.Repeat("a", 64)}}, Access: []Access{{Service: "web", Kind: AccessPrivileged}},
		Written: 3, Removed: 1, Kept: []string{"old.conf"}, Restarted: []string{"web"}, Stopped: []string{"tool"}}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	for name, d := range map[string]DeployData{
		"conflict": {Conflicts: []Conflict{{Path: "../a", SHA256: strings.Repeat("a", 64)}}},
		"error":    {Error: "a\x1bb"},
		"written":  {Written: -1},
		"service":  {Restarted: []string{"a b"}},
		"kept":     {Kept: []string{"/etc"}},
	} {
		if d.Check() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	c := CheckData{Error: strings.Repeat("x", MaxCheckError+1)}
	if c.Check() == nil {
		t.Error("a long check error was accepted")
	}
	if c := (CheckData{Services: []string{"web", "a b"}}); c.Check() == nil {
		t.Error("a service name out of form was accepted")
	}
	if c := (CheckData{Services: make([]string, MaxStackFiles+1)}); c.Check() == nil {
		t.Error("too many services were accepted")
	}
	if c := (CheckData{Project: "Shop"}); c.Check() == nil {
		t.Error("a project name out of form was accepted")
	}
	if c := (CheckData{Services: []string{"web", "db"}, Project: "shop"}); c.Check() != nil {
		t.Error("services refused")
	}
}

func TestDeployParamsCheck(t *testing.T) {
	p := DeployParams{Commit: strings.Repeat("0", 40)}
	if err := p.Check(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"", "main", strings.Repeat("A", 40), strings.Repeat("0", 41)} {
		p := DeployParams{Commit: c}
		if p.Check() == nil {
			t.Errorf("%q: accepted", c)
		}
	}
}

func TestResultDataOfFailed(t *testing.T) {
	r := JobResult{Job: ids.New(), Status: JobFailed, Code: ResultChangedOnHost, Data: []byte(`{"conflicts":[]}`)}
	if err := r.Check(); err != nil {
		t.Errorf("data of a failed job: %v", err)
	}
	r.Status = JobRejected
	if r.Check() == nil {
		t.Error("data of a rejected job was accepted")
	}
}

func TestPollDeploy(t *testing.T) {
	p := Poll{Version: "1", Platform: "linux/amd64", Deploy: DeployReadOnly}
	if err := p.Check(); err != nil {
		t.Fatal(err)
	}
	p.Deploy = "yes"
	if p.Check() == nil {
		t.Error("an unknown deploy value was accepted")
	}
}

// D-189: the data of a remove and the names of Compose projects.
func TestRemoveData(t *testing.T) {
	for _, ok := range []string{"shop", "my-shop_2", "0x"} {
		if !ValidProject(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", "Shop", "-shop", "_shop", "sh op", "shop/x", strings.Repeat("a", 256)} {
		if ValidProject(bad) {
			t.Errorf("%q taken", bad)
		}
	}
	good := RemoveData{Project: "shop", Removed: 2, Kept: []string{"conf/a.conf"}, Folder: true}
	if err := good.Check(); err != nil {
		t.Fatal(err)
	}
	for _, d := range []RemoveData{{Project: "Bad"}, {Removed: -1}, {Removed: MaxPayloadFiles + 1}, {Kept: []string{"../x"}}, {Kept: make([]string, MaxPayloadFiles+1)}} {
		if d.Check() == nil {
			t.Errorf("%+v taken", d)
		}
	}
}
