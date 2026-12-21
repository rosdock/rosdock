package agents

import (
	"errors"
	"testing"
)

func TestCheckElsewhere(t *testing.T) {
	files := map[string]adoptFile{
		"compose.yaml": {data: []byte("a: ${PW}\nb: [x, pw-123]\n")},
		".env":         {data: []byte("PW=pw-123\n"), env: true},
		"app.conf":     {data: []byte("x\n")},
	}
	var me *MoveError
	err := checkElsewhere([]string{".env", "app.conf", "compose.yaml"}, files, map[string]string{"PW": "pw-123"})
	if !errors.As(err, &me) || me.Why != MoveElsewhere || me.Path != "compose.yaml" || me.Line != 2 || me.Name != "PW" {
		t.Errorf("%+v", err)
	}
	if err := checkElsewhere([]string{".env", "app.conf"}, files, map[string]string{"PW": "pw-123"}); err != nil {
		t.Errorf("the .env counts: %v", err)
	}
}

func TestCheckRepoFiles(t *testing.T) {
	moved := []MovedSecret{{Path: "compose.yaml", Name: "PW"}}
	values := map[string]string{"PW": "p@ss-123"}
	const base = "h/app/"
	for _, c := range []struct {
		path, data, why string
		line            int
	}{
		{"compose.override.yaml", "services:\n  a:\n    environment:\n      - X=${PW:-1}\n", MoveUsed, 0},
		{"common.yml", "services:\n  a:\n    env_file: .env\n", MoveEnvFile, 0},
		{"healthcheck.sh", "#!/bin/sh\ncurl -u x:p@ss-123 y\n", MoveElsewhere, 2},
		{"app.conf", "url=postgres://u:p%40ss-123@db/x\n", MoveElsewhere, 1},
		{"app2.conf", "x\nurl=postgres://u:p%40ss%2d123@db/x\n", MoveElsewhere, 2},
		{"app3.conf", "a%0Ab%0Ac\nurl=postgres://u:p%40ss-123@db/x\n", MoveElsewhere, 2}, // the line in the file, not decoded
		{"compose.prod.yaml", "services:\n  a:\n    image: x\n", "", 0},
		{"notes.txt", "env_file: .env ${PW}\n", "", 0},                       // not YAML: only the value counts
		{"web.inc", "services:\n  a:\n    env_file: .env\n", MoveEnvFile, 0}, // included: the scan says compose
		{"bookmarks.yaml", "- href: ./.env\n- name: a\n", "", 0},             // a list is no Compose file
	} {
		var me *MoveError
		err := checkRepoFiles(base, map[string][]byte{base + c.path: []byte(c.data)}, moved, values, map[string]bool{"web.inc": true})
		if c.why == "" {
			if err != nil {
				t.Errorf("%s: %v", c.path, err)
			}
			continue
		}
		if !errors.As(err, &me) || me.Why != c.why || me.Path != c.path || me.Line != c.line {
			t.Errorf("%s: %+v", c.path, err)
		}
	}
}
