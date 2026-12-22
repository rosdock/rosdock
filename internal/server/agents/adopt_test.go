package agents

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
)

// D-161: the server decides by the name what holds secrets, so that an agent that calls a .env
// or a key an ordinary file does not get it into the repository readable.
func TestCheckAdoptKinds(t *testing.T) {
	offered := map[string]protocol.StackFile{}
	for _, p := range []string{".env", "conf/db.ENV", "id_rsa.key", "db_password.txt", ".env.bak", ".sops.yaml", "app.conf"} {
		offered[p] = protocol.StackFile{Path: p, Kind: protocol.FileOther, Size: 3, SHA256: "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"}
	}
	_, envs, err := checkAdopt(AdoptRequest{Paths: []string{".env", "conf/db.ENV", "app.conf"}}, offered)
	if err != nil || !envs[".env"] || !envs["conf/db.ENV"] || envs["app.conf"] {
		t.Fatalf("%v %v", err, envs)
	}
	for _, p := range []string{"id_rsa.key", "db_password.txt", ".env.bak", ".sops.yaml"} {
		var inv *InvalidError
		if _, _, err := checkAdopt(AdoptRequest{Paths: []string{p}}, offered); !errors.As(err, &inv) {
			t.Errorf("%s: %v", p, err)
		}
	}
}

// A secret file counts as Compose by the mark of the agent, or by its name when the agent sends
// no marks, as an older one (security review of the COMPOSE_FILE change).
func TestComposeFile(t *testing.T) {
	cases := []struct {
		p     string
		f     protocol.StackFile
		marks bool
		want  bool
	}{
		{"compose.yaml", protocol.StackFile{Kind: protocol.FileCompose}, true, true},
		{"compose.yaml", protocol.StackFile{Kind: protocol.FileCompose}, false, true},
		{"app.yaml", protocol.StackFile{Kind: protocol.FileConfig}, false, false},
		// An agent with marks: only the mark counts, a YAML file with passwords is no Compose file.
		{"passwords", protocol.StackFile{Kind: protocol.FileSecret, Compose: true}, true, true},
		{"credentials.yaml", protocol.StackFile{Kind: protocol.FileSecret}, true, false},
		// An older agent: the name counts.
		{"secrets.compose.yaml", protocol.StackFile{Kind: protocol.FileSecret}, false, true},
		{"credentials.yml", protocol.StackFile{Kind: protocol.FileSecret}, false, true},
		{"passwords", protocol.StackFile{Kind: protocol.FileSecret}, false, false},
	}
	for _, c := range cases {
		c.f.Path = c.p
		if got := composeFile(offer([]protocol.StackFile{c.f}, c.marks, nil)[c.p]); got != c.want {
			t.Errorf("%s %+v marks %v: %v, want %v", c.p, c.f, c.marks, got, c.want)
		}
	}
}

// A file that compose_files names counts as a Compose file (D-169): a secret one keeps its kind,
// so that it is still never read, and so does a mounted configuration file.
func TestComposeFileListed(t *testing.T) {
	files := []protocol.StackFile{{Path: "credentials.yaml", Kind: protocol.FileSecret}, {Path: "prod.yaml", Kind: protocol.FileOther, SHA256: "x"},
		{Path: "other.yaml", Kind: protocol.FileOther}, {Path: "app.yaml", Kind: protocol.FileConfig, SHA256: "x"}}
	got := offer(files, true, []string{"credentials.yaml", "prod.yaml", "gone.yaml", "app.yaml"})
	if f := got["credentials.yaml"]; !composeFile(f) || f.Kind != protocol.FileSecret || f.Readable() {
		t.Errorf("credentials.yaml: %+v", f)
	}
	if f := got["prod.yaml"]; !composeFile(f) || f.Kind != protocol.FileCompose {
		t.Errorf("prod.yaml: %+v", f)
	}
	// A mounted configuration file that the list names (written by hand): Compose reads it, so
	// its checks count, and rosdock does not fill it in on deploy (security review of D-165).
	if f := got["app.yaml"]; !composeFile(f) || f.Kind != protocol.FileConfig || OnDeploy(f) {
		t.Errorf("app.yaml: %+v", f)
	}
	if composeFile(got["other.yaml"]) || len(got) != 4 {
		t.Errorf("%+v", got)
	}
	if err := checkComposeAdd([]string{"app.yaml"}, got); err == nil {
		t.Error("a mounted configuration file was named as a Compose file")
	}
	if err := checkComposeAdd([]string{"other.yaml"}, got); err != nil {
		t.Error(err)
	}
	if s := suggestCompose(protocol.StackFolder{Compose: []string{"b.yaml", "a.yaml", "x.json", "${A}.yaml"}}); !slices.Equal(s, []string{"b.yaml", "a.yaml"}) {
		t.Errorf("from the host: %q", s)
	}
	old := protocol.StackFolder{Files: []protocol.StackFile{{Path: "docker-compose.yml", Kind: protocol.FileCompose}, {Path: "compose.yaml", Kind: protocol.FileCompose},
		{Path: "compose.override.yaml", Kind: protocol.FileCompose}, {Path: "inc.yaml", Kind: protocol.FileCompose}}}
	if s := suggestCompose(old); !slices.Equal(s, []string{"compose.yaml", "compose.override.yaml"}) {
		t.Errorf("from an older host: %q", s)
	}
	out, list, err := withCompose([]byte("# mine\ncompose_files: [b.yaml]\n"), []string{"x.yaml"}, []string{"c.yaml", "b.yaml"})
	if err != nil || !slices.Equal(list, []string{"b.yaml", "c.yaml"}) || !strings.HasPrefix(string(out), "# mine\n") {
		t.Errorf("%q %v\n%s", list, err, out)
	}
}
