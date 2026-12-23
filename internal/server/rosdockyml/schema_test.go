package rosdockyml

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v4"
)

// The schemas come from the types of the files (D-168); these tests make sure that each key
// has a text, that the files in docs/schemas are those the code makes, and that the schema
// allows what the server reads and refuses what it refuses, also in the examples of the docs.
// The library is used only in tests.

var docs = filepath.Join("..", "..", "..", "docs")

func compiled(t *testing.T, kind string) *jsonschema.Schema {
	t.Helper()
	raw, err := Schema(kind)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	if err := c.AddResource(SchemaFile(kind), doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile(SchemaFile(kind))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// validate checks a YAML file against the schema of its kind, as an editor does.
func validate(t *testing.T, s *jsonschema.Schema, data string) error {
	t.Helper()
	var v any
	if err := yaml.Unmarshal([]byte(data), &v); err != nil {
		t.Fatal(err)
	}
	if v == nil {
		v = map[string]any{}
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return s.Validate(doc)
}

func parse(kind, data string) error {
	switch kind {
	case SchemaGlobal:
		_, err := parseGlobal([]byte(data))
		return err
	case SchemaStack:
		_, err := parseStack([]byte(data))
		return err
	}
	_, err := parseAgent([]byte(data))
	return err
}

func TestSchemaTexts(t *testing.T) {
	used := map[string]bool{}
	for _, kind := range SchemaKinds {
		for _, p := range schemaKeys(kind) {
			if _, ok := byPath(schemaText, p); !ok {
				t.Errorf("%s: %s has no text in schemaText", kind, p)
			}
			for k := range schemaText {
				if p == k || strings.HasSuffix(p, "."+k) {
					used[k] = true
				}
			}
		}
	}
	for k := range schemaText {
		if !used[k] {
			t.Errorf("schemaText names %s, which no file has", k)
		}
	}
	for k := range schemaRules {
		// The rules of the items of a list ([]) and of the values of a map (.*) count for its key.
		if !used[strings.TrimSuffix(strings.TrimSuffix(k, "[]"), ".*")] {
			t.Errorf("schemaRules names %s, which no file has", k)
		}
	}
}

// The files in docs/schemas are those the code makes; ROSDOCK_UPDATE_SCHEMAS=1 writes them.
func TestSchemaFiles(t *testing.T) {
	for _, kind := range SchemaKinds {
		want, err := Schema(kind)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(docs, "schemas", SchemaFile(kind))
		if os.Getenv("ROSDOCK_UPDATE_SCHEMAS") == "1" {
			if err := os.WriteFile(path, want, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		have, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(have, want) {
			t.Errorf("%s is not what the code makes (%v); run the tests with ROSDOCK_UPDATE_SCHEMAS=1", path, err)
		}
	}
}

const globalExample = `
sites:
  home:
    agents: [nas, pi]
    timezone: Europe/Berlin
    internet: {inbound: forwarded, outbound: direct}
    vpn_cidrs: [10.8.0.0/24]
    machines:
      pve:
        guests:
          - {name: nas, kind: vm, vmid: 101}
redact_patterns: ['*apikey*']
network_colors: {proxy: "#3b82f6"}
ignore:
  networks:
    bridge: {codes: [net.default-bridge], reason: old network}
registries: [docker.io, ghcr.io]
updates:
  check_interval_hours: 24
  check_at: "03:00"
changelogs:
  - {image: ghcr.io/owner/app, url: https://github.com/owner/app/releases}
update_commands:
  - {host: nas, stack: wiki, command: ./update.sh}
integrations: {sablier: false}
dns_check:
  enabled: true
  interval: 1h
  servers: [{name: router, address: 192.168.1.1}]
`

const agentExample = `
timezone: Europe/Berlin
mute: {until: 2027-01-31T18:00:00Z, reason: moving}
machine: {name: pve, kind: lxc, vmid: 105}
proxies:
  traefik: {kind: traefik, entrypoints: {websecure: internet}}
ignore:
  containers:
    old: {codes: [ct.no-restart], reason: test}
access: {ssh: admin@nas.example.org}
integrations: {dnsweaver: true}
dns_check: {enabled: false}
moved_secrets:
  app/compose.yaml: [DB_PASSWORD]
`

// What the server reads, the schema allows; what the schema refuses, the server refuses too.
func TestSchemaAgreesWithTheServer(t *testing.T) {
	cases := []struct {
		kind, data string
		ok         bool
	}{
		{SchemaGlobal, globalExample, true},
		{SchemaAgent, agentExample, true},
		{SchemaGlobal, "", true},
		{SchemaGlobal, "sites:\n", true},
		{SchemaGlobal, "updates:\n  check_at: \"\"\n", true},
		{SchemaGlobal, "colour: red\n", false},
		{SchemaGlobal, "updates:\n  check_at_time: \"03:00\"\n", false},
		{SchemaGlobal, "updates:\n  check_at: \"3:00\"\n", false},
		{SchemaGlobal, "sites:\n  home:\n    internet: {inbound: open}\n", false},
		{SchemaGlobal, "ignore:\n  containers:\n    a: {codes: [x], reason: y}\n", false},
		{SchemaGlobal, "dns_check:\n  servers: [{name: a, address: 1.1.1.1}, {name: b, address: 'tls://9.9.9.9', target: 192.0.2.1, findings: false}]\n", true},
		{SchemaGlobal, "dns_check:\n  servers: [{name: a, address: 1.1.1.1}, {name: b, address: 1.1.1.2}, {name: c, address: 1.1.1.3}, {name: d, address: 1.1.1.4}, {name: e, address: 1.1.1.5}, {name: f, address: 1.1.1.6}]\n", false},
		{SchemaAgent, "dns_check:\n  skip: [a]\n", true},
		{SchemaAgent, "mute:\n  until: 2027-01-31T18:00:00Z\n  why: x\n", false},
		{SchemaAgent, "proxies:\n  p: {kind: apache}\n", false},
		{SchemaAgent, "ignore:\n  volumes:\n    v: {codes: [], reason: y}\n", false},
		{SchemaAgent, "sites: {}\n", false},
		{SchemaStack, "compose_files: [compose.yaml, deploy/credentials.YML]\n", true},
		{SchemaStack, "", true},
		{SchemaStack, "compose_files: []\n", false},
		{SchemaStack, "compose_files: [compose.yaml, compose.yaml]\n", false},
		{SchemaStack, "compose_files: [/etc/compose.yaml]\n", false},
		{SchemaStack, "compose_files: [compose.json]\n", false},
		{SchemaStack, "compose_files: ['${APP}.yaml']\n", false},
		{SchemaStack, "compose_files: ['a/${APP}.yaml']\n", false},
		{SchemaStack, "compose_files: [compose.yaml]\ndeploy: {}\n", false},
		{SchemaAgent, "compose_files: [compose.yaml]\n", false},
		{SchemaGlobal, "metrics:\n  threshold_minutes: 10\n  thresholds:\n    host_cpu_percent: {warning: 85, error: 95.5}\n    docker_disk_bytes: {warning: 200GB, error: 1.5 TiB}\n", true},
		{SchemaGlobal, "sites:\n  home:\n    metrics:\n      thresholds:\n        host_cpu_percent: {}\n", true},
		{SchemaAgent, "metrics:\n  thresholds:\n    container_memory_percent_of_limit: {error: 98}\n    docker_disk_growth_per_day_bytes: {warning: 20GiB}\n", true},
		{SchemaGlobal, "metrics:\n  threshold_minutes: 0\n", false},
		{SchemaGlobal, "metrics:\n  thresholds:\n    host_cpu_percent: {warning: 100}\n", false},
		{SchemaGlobal, "metrics:\n  thresholds:\n    host_cpu_percent: {warning: '85'}\n", false},
		{SchemaGlobal, "metrics:\n  thresholds:\n    docker_disk_bytes: {warning: 200 GBs}\n", false},
		{SchemaGlobal, "metrics:\n  thresholds:\n    docker_disk_bytes: {warning: ' 200GB'}\n", false},
		{SchemaGlobal, "metrics:\n  thresholds:\n    docker_disk_bytes: {warning: 200}\n", false},
		{SchemaGlobal, "metrics:\n  thresholds:\n    docker_disk_bytes: {warning: '200'}\n", false},
		{SchemaAgent, "metrics:\n  thresholds:\n    host_cpu_percent:\n", true},
		{SchemaAgent, "metrics:\n  thresholds:\n    disk_free_percent: {warning: 10}\n", false},
		{SchemaStack, "metrics: {}\n", false},
	}
	schemas := map[string]*jsonschema.Schema{}
	for _, kind := range SchemaKinds {
		schemas[kind] = compiled(t, kind)
	}
	for _, c := range cases {
		schemaErr := validate(t, schemas[c.kind], c.data)
		parseErr := parse(c.kind, c.data)
		if c.ok && (schemaErr != nil || parseErr != nil) {
			t.Errorf("%s %q: schema %v, server %v; want both to read it", c.kind, c.data, schemaErr, parseErr)
		}
		if !c.ok && (schemaErr == nil || parseErr == nil) {
			t.Errorf("%s %q: schema %v, server %v; want both to refuse it", c.kind, c.data, schemaErr, parseErr)
		}
	}
}

var schemaLine = regexp.MustCompile(`(?m)^# yaml-language-server: \$schema=\S*/(rosdock-(global|agent|stack)\.schema\.json)$`)

// docFile tells the kind of an example in the docs by its first line: "# _rosdock.yml",
// "# nas/_rosdock.yml", "# nas/app/_rosdock.yml" or the line of a schema.
var docFile = regexp.MustCompile(`^# (?:(_rosdock\.yml)|[a-z0-9.-]+/(?:([a-z0-9_.-]+)/)?_rosdock\.yml)\b`)

// Every example of a settings file in the docs is read by the server and allowed by the
// schema; one with the line of a schema names the right one.
func TestSchemaDocExamples(t *testing.T) {
	block := regexp.MustCompile("(?s)```yaml\n(.*?)```")
	n, lines := 0, 0
	for _, name := range []string{"repository.md", "repository.de.md"} {
		b, err := os.ReadFile(filepath.Join(docs, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range block.FindAllStringSubmatch(string(b), -1) {
			var kind string
			if l := schemaLine.FindStringSubmatch(m[1]); l != nil {
				lines++
				kind = l[2]
				if !slices.Contains(SchemaKinds, kind) || !strings.HasSuffix(SchemaLine(kind, "main"), l[1]) {
					t.Fatalf("%s: unknown schema %s", name, l[1])
				}
			} else if f := docFile.FindStringSubmatch(m[1]); f != nil {
				kind = SchemaAgent
				switch {
				case f[1] != "":
					kind = SchemaGlobal
				case f[2] != "":
					kind = SchemaStack
				}
			} else {
				continue
			}
			n++
			if err := validate(t, compiled(t, kind), m[1]); err != nil {
				t.Errorf("%s: the schema refuses an example: %v\n%s", name, err, m[1])
			}
			if err := parse(kind, m[1]); err != nil {
				t.Errorf("%s: the server refuses an example: %v\n%s", name, err, m[1])
			}
		}
	}
	if n < 20 || lines < 4 {
		t.Errorf("%d examples, %d with the line of a schema; want them all, and both kinds with the line in both languages", n, lines)
	}
}

func TestSchemaLine(t *testing.T) {
	for v, want := range map[string]string{"0.2.0": "v0.2.0", "v1.10.3": "v1.10.3", "dev": "main", "0.2.0-rc.1": "main", "": "main"} {
		if got := SchemaRef(v); got != want {
			t.Errorf("ref of %q: %s, want %s", v, got, want)
		}
	}
	// New files name their schema, and the server reads them.
	for kind, data := range map[string][]byte{SchemaGlobal: NewGlobalFile(), SchemaAgent: NewAgentFile("nas"), SchemaStack: NewStackFile()} {
		if !strings.Contains(string(data), "\n"+SchemaLine(kind, "main")+"\n") {
			t.Errorf("new %s file without its schema:\n%s", kind, data)
		}
		if err := parse(kind, string(data)); err != nil {
			t.Errorf("new %s file: %v", kind, err)
		}
	}
	if got := SchemaLine(SchemaAgent, "v0.2.0"); got != "# yaml-language-server: $schema=https://raw.githubusercontent.com/rosdock/rosdock/v0.2.0/docs/schemas/rosdock-agent.schema.json" {
		t.Errorf("line: %s", got)
	}
	if _, err := Schema("site"); err == nil {
		t.Error("a schema for an unknown kind")
	}
}
