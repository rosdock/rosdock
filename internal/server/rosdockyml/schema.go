package rosdockyml

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"strings"
)

// The JSON Schemas of the settings files (D-168), for editors such as VS Code: a line
//
//	# yaml-language-server: $schema=<address>
//
// at the top of a file makes them suggest the keys while typing and mark mistakes at once.
// They are made from the types the server reads the files into, so they allow exactly what
// the server allows; schemaText gives each key its description, and a key without one fails
// the tests. docs/schemas holds them as files (TestSchemaFiles).

// The kinds of settings file with a schema.
const (
	SchemaGlobal = "global" // /_rosdock.yml
	SchemaAgent  = "agent"  // <agent>/_rosdock.yml
	SchemaStack  = "stack"  // <agent>/<stack>/_rosdock.yml (D-169)
)

// SchemaKinds are the kinds of settings file with a schema, in a fixed order.
var SchemaKinds = []string{SchemaGlobal, SchemaAgent, SchemaStack}

// SchemaFile is the name of the schema of a kind of settings file.
func SchemaFile(kind string) string { return "rosdock-" + kind + ".schema.json" }

// SchemaURL is where the schema of a kind lies in the public repository, for the version ref
// (a tag such as v0.2.0, or main).
func SchemaURL(kind, ref string) string {
	return "https://raw.githubusercontent.com/rosdock/rosdock/" + ref + "/docs/schemas/" + SchemaFile(kind)
}

// release is the version of a release, whose tag holds the schemas that fit it.
var release = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+$`)

// SchemaRef is the ref of the public repository whose schemas fit the version v: the tag of a
// release, else main, where the tested state of the development lies (D-134).
func SchemaRef(v string) string {
	if release.MatchString(v) {
		return "v" + strings.TrimPrefix(v, "v")
	}
	return "main"
}

// SchemaLine is the line that tells an editor the schema of a settings file.
func SchemaLine(kind, ref string) string {
	return "# yaml-language-server: $schema=" + SchemaURL(kind, ref)
}

var schemaRoots = map[string]struct {
	t     reflect.Type
	title string
}{
	SchemaGlobal: {reflect.TypeFor[global](), "rosdock: global settings (/_rosdock.yml)"},
	SchemaAgent:  {reflect.TypeFor[agentFile](), "rosdock: settings of a host (<agent>/_rosdock.yml)"},
	SchemaStack:  {reflect.TypeFor[stackFile](), "rosdock: settings of a stack (<agent>/<stack>/_rosdock.yml)"},
}

// Schema returns the JSON Schema (draft 2020-12) of a kind of settings file.
func Schema(kind string) ([]byte, error) {
	root, ok := schemaRoots[kind]
	if !ok {
		return nil, fmt.Errorf("rosdockyml: no schema for %q", kind)
	}
	s := schemaOf(root.t, "", false)
	for _, p := range schemaDrop[kind] {
		drop(s, p)
	}
	s["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	s["title"] = root.title
	s["description"] = "Keys as in docs/architecture.md, section 6.2. rosdock refuses every other key, with its line."
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(s); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// drop takes the key at path out of the schema s.
func drop(s map[string]any, path string) {
	parent, key, found := strings.Cut(path, ".")
	props, _ := s["properties"].(map[string]any)
	if !found {
		delete(props, parent)
		return
	}
	if sub, ok := props[parent].(map[string]any); ok {
		drop(sub, key)
	}
}

// schemaKeys returns the paths of all keys of a kind of settings file, as schemaText names
// them: "updates.check_at", "sites.*.agents" for a key under any name.
func schemaKeys(kind string) []string {
	var out []string
	var walk func(t reflect.Type, path string)
	walk = func(t reflect.Type, path string) {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
			t = t.Elem()
		}
		switch t.Kind() {
		case reflect.Map:
			walk(t.Elem(), join(path, "*"))
		case reflect.Struct:
			for _, f := range reflect.VisibleFields(t) {
				if name := keyName(f); name != "" {
					out = append(out, join(path, name))
					walk(f.Type, join(path, name))
				}
			}
		}
	}
	walk(schemaRoots[kind].t, "")
	return out
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

// keyName is the key of a field in YAML; "" for a field that has none.
func keyName(f reflect.StructField) string {
	if !f.IsExported() || f.Anonymous {
		return ""
	}
	name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
	switch name {
	case "-":
		return ""
	case "":
		return strings.ToLower(f.Name)
	}
	return name
}

// schemaOf is the schema of a type at path; item is an item of the list at path, which takes
// no description of its own and the rules of "path[]". A key may stand empty (null) where the
// server takes that as missing: for a pointer, a map and a list.
func schemaOf(t reflect.Type, path string, item bool) map[string]any {
	empty := false
	for t.Kind() == reflect.Pointer {
		t, empty = t.Elem(), true
	}
	var s map[string]any
	switch t.Kind() {
	case reflect.Struct:
		props := map[string]any{}
		for _, f := range reflect.VisibleFields(t) {
			if name := keyName(f); name != "" {
				props[name] = schemaOf(f.Type, join(path, name), false)
			}
		}
		s = map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	case reflect.Map:
		s = map[string]any{"type": "object", "additionalProperties": schemaOf(t.Elem(), join(path, "*"), false)}
		empty = true
	case reflect.Slice:
		s = map[string]any{"type": "array", "items": schemaOf(t.Elem(), path, true)}
		empty = true
	case reflect.String:
		s = map[string]any{"type": "string"}
	case reflect.Bool:
		s = map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		s = map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		s = map[string]any{"type": "number"}
	default:
		panic("rosdockyml: no schema for " + t.String() + " at " + path)
	}
	rules := path
	if item {
		rules += "[]"
	} else if d, ok := byPath(schemaText, path); ok {
		s["description"] = d
	}
	if r, ok := byPath(schemaRules, rules); ok {
		maps.Copy(s, r)
	}
	if empty {
		s["type"] = []any{s["type"], "null"}
	}
	return s
}
