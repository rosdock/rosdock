package rosdockyml

import (
	"errors"
	"strings"
	"testing"
)

func TestParseSSH(t *testing.T) {
	const c = "cd '/opt/web' && docker compose up -d"
	for in, want := range map[string]string{
		"root@192.168.9.1":         `ssh root@192.168.9.1 "` + c + `"`,
		"192.168.9.1":              `ssh 192.168.9.1 "` + c + `"`,
		"nas":                      `ssh nas "` + c + `"`,
		"admin@nas.example.org:22": `ssh -p 22 admin@nas.example.org "` + c + `"`,
		"root@192.168.9.1:2222":    `ssh -p 2222 root@192.168.9.1 "` + c + `"`,
		"root@fd00::5":             `ssh root@fd00::5 "` + c + `"`,
		"root@[fd00::5]:2222":      `ssh -p 2222 root@fd00::5 "` + c + `"`,
		"root@[fd00::5]":           `ssh root@fd00::5 "` + c + `"`,
	} {
		a, err := ParseSSH(in)
		if err != nil || a.Command(c) != want {
			t.Errorf("%s: %q %v, want %q", in, a.Command(c), err, want)
		}
	}
	for _, bad := range []string{"", "@", "root@", "@nas", "root@192.1768.9.1", "192.168.9", "-oProxyCommand=x", "root@-oProxyCommand=x", "-l@nas",
		"root@nas; id", "root@nas id", "root@$(id)", "root@`id`", "ro'ot@nas", "root@nas\"", "root@nas\nid", "a@b@c", "nas:", "nas:0", "nas:022", "nas:65536",
		"nas:22:22", "nas:+22", "ssh://nas", "[nas]:22", "[fd00::5", "[fd00::5]x", "fe80::1%eth0", "[fe80::1%eth0]:22", strings.Repeat("a", 254)} {
		if a, err := ParseSSH(bad); err == nil {
			t.Errorf("%q passes: %+v", bad, a)
		}
	}
}

// The folder of a stack comes from a label: the shell of the person must not read it.
func TestSSHCommandQuotes(t *testing.T) {
	a := SSH{User: "root", Host: "nas"}
	for in, want := range map[string]string{
		"cd '/srv/a b' && x":    `ssh root@nas "cd '/srv/a b' && x"`,
		"cd '/srv/$(id)' && x":  `ssh root@nas 'cd '\''/srv/$(id)'\'' && x'`,
		"cd '/srv/`id`' && x":   "ssh root@nas 'cd '\\''/srv/`id`'\\'' && x'",
		"cd '/srv/\"a' && x":    `ssh root@nas 'cd '\''/srv/"a'\'' && x'`,
		"cd '/srv/%PATH%' && x": `ssh root@nas 'cd '\''/srv/%PATH%'\'' && x'`,
	} {
		if got := a.Command(in); got != want {
			t.Errorf("%s:\n got %s\nwant %s", in, got, want)
		}
	}
}

func TestSSHURL(t *testing.T) {
	for in, want := range map[string]string{"root@192.168.9.1": "ssh://root@192.168.9.1", "nas": "ssh://nas", "root@nas:2222": "ssh://root@nas:2222",
		"root@[fd00::5]:22": "ssh://root@[fd00::5]:22", "fd00::5": "ssh://[fd00::5]"} {
		if a, err := ParseSSH(in); err != nil || a.URL() != want {
			t.Errorf("%s: %q %v", in, a.URL(), err)
		}
	}
}

func TestSetAccess(t *testing.T) {
	want := Access{SSH: "root@192.168.9.1", URL: "https://mesh.example.org/?viewmode=12#x", Command: "./update.sh {stack}"}
	file, err := SetAccess([]byte("# mine\ntimezone: Europe/Berlin\n"), want)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := FromFiles(map[string]string{AgentPath("nas"): string(file)})
	if err != nil || cfg.Access["nas"] != want || !strings.Contains(string(file), "# mine") {
		t.Fatalf("%v %v\n%s", cfg.Access, err, file)
	}
	if r := cfg.CommandRules(); len(r) != 1 || r[0].Host != "nas" || !r[0].EveryStack || r[0].Command != want.Command || len(cfg.UpdateCommands()) != 0 {
		t.Errorf("rules %+v", r)
	}
	// Only what is set is written.
	if file, err = SetAccess(file, Access{URL: "http://mesh.lan"}); err != nil || strings.Contains(string(file), "ssh") || !strings.Contains(string(file), "http://mesh.lan") {
		t.Fatalf("one key: %v\n%s", err, file)
	}
	if file, err = SetAccess(file, Access{}); err != nil || strings.Contains(string(file), "access") || !strings.Contains(string(file), "Europe/Berlin") {
		t.Fatalf("removed: %v\n%s", err, file)
	}
	for _, c := range []struct {
		a    Access
		want error
		yaml string
	}{
		{Access{SSH: "root@nas; id"}, ErrSSH, "ssh: 'root@nas; id'"},
		{Access{URL: "javascript:alert(1)"}, ErrAccessURL, "url: 'javascript:alert(1)'"},
		{Access{URL: "https://me:secret@mesh.example.org"}, ErrAccessURL, "url: 'https://me:secret@mesh.example.org'"},
		{Access{Command: "a\nb"}, ErrAccessCommand, "command: \"a\\nb\""},
	} {
		if _, err := SetAccess(nil, c.a); !errors.Is(err, c.want) {
			t.Errorf("%+v: %v", c.a, err)
		}
		if cfg, err := FromFiles(map[string]string{AgentPath("nas"): "access: {" + c.yaml + "}\n"}); err == nil && cfg.Access["nas"] != (Access{}) {
			t.Errorf("%s is read: %+v", c.yaml, cfg.Access)
		}
	}
}
