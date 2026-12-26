package secretmove

import (
	"strings"
	"testing"
)

const compose = `services:
  db:
    image: postgres:17
    environment:
      POSTGRES_PASSWORD: s3cr3t-Value_1   # the password
      POSTGRES_USER: app
  app:
    environment:
      - DB_PASS=hunter2hunter2
      - "API_KEY=aaaabbbb1111"
      - DATABASE_URL=postgres://app:pw0rd99@db:5432/app
    labels:
      backup.url: "https://user:topsecret7@backup.example.org/x"
    command: ["--token", "tok123tok123"]
  web:
    environment: {A: one1one1, B: two2two2}
    x-twice: same same
  dollar:
    environment:
      PRICE: "a$b"
      X: $${Y}abc
  multi:
    environment:
      CERT: |
        line1
`

func TestFind(t *testing.T) {
	data := []byte(compose)
	for _, c := range []struct {
		line        int
		value, name string
	}{
		{5, "s3cr3t-Value_1", "POSTGRES_PASSWORD"},
		{6, "app", "POSTGRES_USER"},
		{9, "hunter2hunter2", "DB_PASS"},
		{10, "aaaabbbb1111", "API_KEY"},
		{11, "pw0rd99", "DATABASE_URL_PASSWORD"},
		{13, "topsecret7", "BACKUP_URL_PASSWORD"},
	} {
		s, err := Find(data, c.line)
		if err != nil {
			t.Errorf("line %d: %v", c.line, err)
			continue
		}
		if got := string(data[s.Start:s.End]); got != c.value || s.Name != c.name {
			t.Errorf("line %d: %q %q, want %q %q", c.line, got, s.Name, c.value, c.name)
		}
	}
	// Nothing to offer: two values on the line, a list item that is no NAME=value, a $ that
	// Compose reads, a block over several lines, a key, a line beyond the end.
	for _, line := range []int{1, 2, 14, 16, 17, 20, 21, 23, 24, 99, 0, -1} {
		if s, err := Find(data, line); err == nil {
			t.Errorf("line %d: %+v", line, s)
		}
	}
	if _, err := Find([]byte("a: [\n"), 1); err == nil {
		t.Error("broken YAML")
	}
	if _, err := Find([]byte("a: b1b1b1b1\n---\nc: d\n"), 1); err == nil {
		t.Error("two documents")
	}
	// The value stands twice on the line: which one gitleaks meant is not clear.
	if _, err := Find([]byte("pw2pw2pw2: pw2pw2pw2\n"), 1); err == nil {
		t.Error("value twice on the line")
	}
	// Windows line ends and a quoted value.
	crlf := []byte("x:\r\n  KEY: 'q9q9q9q9'\r\n")
	if s, err := Find(crlf, 2); err != nil || string(crlf[s.Start:s.End]) != "q9q9q9q9" {
		t.Errorf("crlf: %+v %v", s, err)
	}
}

func TestReplaceInsert(t *testing.T) {
	data := []byte(compose)
	s, err := Find(data, 5)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Replace(data, s, s.Name)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "POSTGRES_PASSWORD: ${POSTGRES_PASSWORD}   # the password\n") {
		t.Errorf("replaced:\n%s", out)
	}
	if back := Insert(out, map[string]string{"POSTGRES_PASSWORD": "s3cr3t-Value_1"}); string(back) != compose {
		t.Errorf("back:\n%s", back)
	}
	// $$ stays, other variables stay, and an unknown name stays.
	in := "a: $${P} ${P} ${Q} $P ${P"
	if got := string(Insert([]byte(in), map[string]string{"P": "v"})); got != "a: $${P} v ${Q} $P ${P" {
		t.Errorf("insert: %q", got)
	}
	for _, name := range []string{"", "1A", "A-B", "sops_X", "X_unencrypted", strings.Repeat("A", MaxName+1)} {
		if _, err := Replace(data, s, name); err == nil {
			t.Errorf("name %q taken", name)
		}
	}
}

func TestPropose(t *testing.T) {
	for in, want := range map[string]string{
		"POSTGRES_PASSWORD":        "POSTGRES_PASSWORD",
		"traefik.http.basic.users": "TRAEFIK_HTTP_BASIC_USERS",
		"db-pass":                  "DB_PASS",
		"1key":                     "_1KEY",
		"äöü":                      "SECRET",
		"":                         "SECRET",
		"sops_key":                 "SECRET",
		"compose_file":             "SECRET",
		"docker_host":              "SECRET",
		"path":                     "SECRET",
		strings.Repeat("ab_", 40):  strings.TrimRight(strings.Repeat("AB_", 40)[:MaxName], "_"),
	} {
		if got := Propose(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func FuzzFind(f *testing.F) {
	f.Add([]byte(compose), 5)
	f.Add([]byte("a: [x, y]\n"), 1)
	f.Fuzz(func(t *testing.T, data []byte, line int) {
		s, err := Find(data, line)
		if err != nil {
			return
		}
		if s.Start < 0 || s.End > len(data) || s.Start >= s.End {
			t.Fatalf("spot %+v of %d bytes", s, len(data))
		}
		value := string(data[s.Start:s.End])
		out, err := Replace(data, s, s.Name)
		if err != nil {
			t.Fatal(err)
		}
		if back := Insert(out, map[string]string{s.Name: value}); string(back) != string(data) && !strings.Contains(string(data), "${"+s.Name+"}") {
			t.Fatalf("no way back:\n%q\n%q", data, back)
		}
	})
}

func TestUses(t *testing.T) {
	for src, want := range map[string]bool{
		"a: $DB":           true,
		"a: ${DB}":         true,
		"a: ${DB:-x}":      true,
		"a: ${DB-x}":       true,
		"a: ${DB?err}":     true,
		"a: ${DB:+x}":      true,
		"a: $DB/x":         true,
		"a: $$DB":          false,
		"a: $DBX":          false,
		"a: ${DBX}":        false,
		"a: ${DB_2}":       false,
		"a: DB":            false,
		"a: $$${DB}":       true,
		"a: ${DB":          false,
		"a: x$DB":          true,
		"a: $":             false,
		"a: ${OTHER} $DB2": false,
	} {
		if got := Uses([]byte(src), "DB"); got != want {
			t.Errorf("%q: %v", src, got)
		}
	}
}

// Found by the security review: values whose file would mean something else with ${NAME}.
func TestFindRefusesOtherMeaning(t *testing.T) {
	for _, src := range []string{
		"a:\n  environment: {PW: Xk93jfLq2}\n",
		"a:\n  environment: [PW=Xk93jfLq2]\n",
		"a:\n  x: {url: postgres://u:pw0rd99@h/db}\n",
		"a:\n  PIN: 0042\n",
		"a:\n  PIN: 0x1F\n",
		"a:\n  PW: null\n",
		"a:\n  PW: true\n",
		"a:\n  PW: !!binary aGVsbG8gd29ybGQ=\n",
		"a:\n  PW: !secret Xk93jfLq2\n",
		"a:\n  PW: abc\u00a0\n",
		"a:\n  PW: pässwort1\n",
	} {
		if s, err := Find([]byte(src), 2); err == nil {
			t.Errorf("%q: found %+v", src, s)
		}
	}
	// Quoted, the same text stays a text.
	if _, err := Find([]byte("a:\n  PIN: \"0042\"\n"), 2); err != nil {
		t.Error("a quoted number is a text")
	}
	if _, err := Find([]byte("a:\n  environment: {PW: \"Xk93jfLq2\"}\n"), 2); err != nil {
		t.Error("a quoted value in a flow mapping can move")
	}
}

func TestSameMeaning(t *testing.T) {
	v := map[string]string{"PW": "x1"}
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"a: x1\n", "a: ${PW}\n", true},
		{"a: x1\nb: x1\n", "a: ${PW}\nb: x1\n", true},
		{"a: {b: x1}\n", "a: {b: ${PW}}\n", false},
		{"a: x1\n", "a: ${PW}\nb: 1\n", false},
		{"a: x1\n", "a: \"${PW}\"\n", false},
		{"a: &x x1\n", "a: ${PW}\n", false},
		// The text of a comment, the value written with an escape.
		{"a: \"x\\x31\" # x1\n", "a: \"x\\x31\" # ${PW}\n", false},
		// $${PW} is a literal text for Compose, not the value.
		{"a: \"x\\x31\" # x1\nb: $${PW}\n", "a: \"x\\x31\" # ${PW}\nb: $${PW}\n", false},
	} {
		if got := SameMeaning([]byte(c.a), []byte(c.b), v); got != c.want {
			t.Errorf("%q → %q: %v", c.a, c.b, got)
		}
	}
}

func TestReadsEnv(t *testing.T) {
	for src, want := range map[string]bool{
		"services:\n  a:\n    image: x\n":                           false,
		"services:\n  a:\n    env_file: .env\n":                     true,
		"services:\n  a:\n    env_file: ./.env\n":                   true,
		"services:\n  a:\n    env_file: [app.env, .env]\n":          true,
		"services:\n  a:\n    env_file:\n      - path: ./.env\n":    true,
		"services:\n  a:\n    env_file: app.env\n":                  false,
		"services:\n  a:\n    env_file: ${FILE}\n":                  true,
		"services:\n  a:\n    env_file:\n      - required: false\n": true,
		"services: [\n": true,
		"services:\n  a:\n    env_file: config/.env\n":            true,
		"services:\n  a:\n    env_file: /opt/app/.ENV\n":          true,
		"services:\n  a:\n    env_file: ../.env\n":                true,
		"services:\n  a:\n    env_file: .env.app\n":               false,
		"services:\n  a:\n    volumes: [./.env:/app/.env]\n":      true,
		"services:\n  a:\n    volumes: ['./.env${X}:/app/env']\n": true,
		"services:\n  a:\n    volumes: ['./.env$X:/app/env']\n":   true,
		"secrets:\n  s:\n    file: ./.env\n":                      true,
		// Merge keys and aliases, as Compose reads them.
		"x-c: &c\n  env_file: .env\nservices:\n  a:\n    <<: *c\n    image: x\n": true,
		"x-c: &c\n  env_file: [.env]\nservices:\n  a: *c\n":                      true,
		"x-s: &s\n  a:\n    env_file: .env\nservices: *s\n":                      true,
		"x-c: &c\n  env_file: ${F}\nservices:\n  a:\n    <<: *c\n":               true,
		"x-c: &c\n  restart: always\nservices:\n  a:\n    <<: *c\n":              false,
		"": false,
		// Keys that are no text, variables in the paths of files, .env as a default.
		"services: {1: {image: a}, web: {env_file: ${E}}}\n":            true,
		"~: 1\nservices:\n  a:\n    image: x\n":                         true,
		"secrets:\n  s:\n    file: ${F}\n":                              true,
		"secrets:\n  s:\n    file: ${F:-.env}\n":                        true,
		"configs:\n  c:\n    file: ./app.conf\n":                        false,
		"services:\n  a:\n    volumes: [\"${C:-./.env}:/c/app.env\"]\n": true,
		"services:\n  a:\n    label_file: ${L}\n":                       true,
		"services:\n  a:\n    env_file: ${F:+.env}\n":                   true,
		"- name: a\n- url: x\n":                                         false,
		"services:\n  a:\n    env_file: app.env\n    image: x\n":        false,
		"a: 1\n---\nb: [\n":                                             true,
		"services:\n  a:\n    volumes: [\"${X}.env:/app/cfg\"]\n":       true,
		"services:\n  a:\n    volumes: [$X.env:/app/cfg]\n":             true,
		"services:\n  a:\n    volumes:\n      - source: ${Y:-}.env\n":   true,
		"services:\n  a:\n    volumes: [\"${DATA}:/data\"]\n":           false,
		"services:\n  a:\n    volumes: [./app.env:/app/.env.d]\n":       false,
	} {
		if got := ReadsEnv([]byte(src)); got != want {
			t.Errorf("%q: %v", src, got)
		}
	}
}

func TestIsCompose(t *testing.T) {
	for src, want := range map[string]bool{
		"services:\n  a:\n    image: x\n": true,
		"include: [web.yaml]\n":           true,
		"volumes:\n  data: {}\n":          true,
		"1: x\n":                          true,
		"- name: a\n":                     false,
		"title: Homepage\nlayout: {}\n":   false,
		"":                                false,
		"a: [\n":                          true,
		"x-note: hi\n---\nservices: {a: {env_file: .env}}\n": true,
		// Several documents: one that reads like Compose is enough, plain YAML stays plain.
		"name: x\n---\n":                         false,
		"kind: Service\n---\nkind: Deployment\n": false,
		"name: x\n---\nnetworks: {}\n":           true,
		"name: x\n---\na: [\n":                   true,
	} {
		if got := IsCompose([]byte(src)); got != want {
			t.Errorf("%q: %v", src, got)
		}
	}
}

func TestRequired(t *testing.T) {
	file := `services:
  app:
    image: ${IMAGE}:${TAG:-latest}
    environment:
      DB_PASS: ${DB_PASS:?the password of the database}
      PLAIN: $PLAIN_NAME/x
      LIST: ${A-x} ${B:+y} ${C+z} ${D?}
      NESTED: ${OUTER:-${INNER}} ${AFTER}
      ESCAPED: $${NOT_ME} $$ALSO_NOT
      DIGIT: $1abc
      COMPOSE: ${COMPOSE_PROJECT_NAME} ${HOME}
      ${KEY_NAME}: value
    command: ["--x", "${IN_LIST}"]
---
services:
  second:
    image: ${SECOND}
`
	got := strings.Join(Required([]byte(file)), ",")
	if want := "AFTER,D,DB_PASS,IMAGE,IN_LIST,PLAIN_NAME,SECOND"; got != want {
		t.Fatalf("Required = %s, want %s", got, want)
	}
	for _, s := range []string{"", "not: [yaml", "${", "x: ${UNCLOSED", "x: ${}"} {
		if got := Required([]byte(s)); len(got) != 0 {
			t.Fatalf("Required(%q) = %v, want none", s, got)
		}
	}
}
