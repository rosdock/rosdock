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

func TestCheckRepoCompose(t *testing.T) {
	moved := []MovedSecret{{Path: "compose.yaml", Name: "PW"}}
	var me *MoveError
	if err := checkRepoCompose(map[string][]byte{"compose.override.yaml": []byte("services:\n  a:\n    environment:\n      - X=${PW:-1}\n")}, moved); !errors.As(err, &me) || me.Why != MoveUsed {
		t.Errorf("used: %v", err)
	}
	if err := checkRepoCompose(map[string][]byte{"compose.override.yaml": []byte("services:\n  a:\n    env_file: .env\n")}, moved); !errors.As(err, &me) || me.Why != MoveEnvFile {
		t.Errorf("env_file: %v", err)
	}
	if err := checkRepoCompose(map[string][]byte{"compose.override.yaml": []byte("services:\n  a:\n    image: x\n")}, moved); err != nil {
		t.Errorf("clean: %v", err)
	}
	for p, want := range map[string]bool{"compose.yaml": true, "docker-compose.override.yml": true, "sub/Compose.prod.yaml": true, "app.yaml": false, "compose.json": false} {
		if composeName(p) != want {
			t.Errorf("%s", p)
		}
	}
}
