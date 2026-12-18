package export

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// The schema in docs/export.schema.json is written by hand (D-140). Every export the tests
// make is checked against it, plain and anonymised, so that the schema and the code cannot
// drift apart. The library is used only here.
func schema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	path := filepath.Join("..", "..", "..", "docs", "export.schema.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	if err := c.AddResource("export.schema.json", doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile("export.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func validate(t *testing.T, s *jsonschema.Schema, e *Export) {
	t.Helper()
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(v); err != nil {
		t.Fatalf("anonymized=%v: %v", e.Anonymized, err)
	}
}

func TestExportsMatchTheSchema(t *testing.T) {
	s := schema(t)
	in := input(t)
	for seed := range uint64(5) {
		for _, o := range []Options{{}, {Anonymize: true}, {Anonymize: true, StackNames: true}} {
			validate(t, s, Make(in, o, seeded(seed)))
		}
	}
	// A host without a state yet, and no hosts at all.
	in.Hosts = append(in.Hosts, HostInput{Name: "neu.mueller.lan"})
	validate(t, s, Make(in, Options{}, seeded(1)))
	in.Hosts, in.Scope = nil, ScopeAll
	validate(t, s, Make(in, Options{Anonymize: true}, seeded(1)))
}

// The schema refuses what the format does not allow, so that the test above means something.
func TestSchemaRefuses(t *testing.T) {
	s := schema(t)
	good, err := json.Marshal(Make(input(t), Options{Anonymize: true}, seeded(1)))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []struct{ from, to string }{
		{`"format":"rosdock-export/2"`, `"format":"rosdock-export/1"`},
		{`"instance":"rosdock"`, `"instance":"rosdock.example.org"`},
		{`"anonymized":true`, `"anonymized":true,"extra":1`},
		{`"created":"2026-12-18T08:30:00Z"`, `"created":"2026-12-18T09:30:00+01:00"`},
		{`"exposure":"internet"`, `"exposure":"world"`},
	} {
		doc := strings.Replace(string(good), bad.from, bad.to, 1)
		if doc == string(good) {
			t.Fatalf("%s not in the export", bad.from)
		}
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(doc))
		if err != nil {
			t.Fatal(err)
		}
		if s.Validate(v) == nil {
			t.Errorf("schema accepts %s", bad.to)
		}
	}
}
