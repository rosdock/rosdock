package agents

import (
	"errors"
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
		if got := composeFile(offer([]protocol.StackFile{c.f}, c.marks)[c.p]); got != c.want {
			t.Errorf("%s %+v marks %v: %v, want %v", c.p, c.f, c.marks, got, c.want)
		}
	}
}
