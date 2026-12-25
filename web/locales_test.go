package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/findings"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// code is the form of every code the server sends to the UI (prompt 8, 6.14).
var code = regexp.MustCompile(`^(http|auth|events|audit|config|agent|token|trust|repo|host|list|reveal|settings|machine|site|network|finding|updates|export|deploy|editor|stack|stacks|job)(\.[a-z_]+)+$`)

// commitKey is the form of a commit message key (internal/server/commitmsg).
// The first part is lowercase, which keeps out git settings such as commit.gpgSign.
var commitKey = regexp.MustCompile(`^commit\.[a-z]+(\.[a-z][a-zA-Z]*)*$`)

// serverCodes collects the string literals of the form of a code from the Go source of a
// directory, so that a new code anywhere needs a translation.
func serverCodes(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		if filepath.Base(filepath.Dir(path)) == "imageupd" {
			return nil // the table of registries names hosts such as auth.docker.io, no codes
		}
		if filepath.Base(path) == "schematext.go" {
			return nil // the texts of the schemas name keys such as machine.kind, no codes
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if s, err := strconv.Unquote(lit.Value); err == nil && (code.MatchString(s) || commitKey.MatchString(s)) && !slices.Contains(out, s) {
					out = append(out, s)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

func locales(t *testing.T) map[string]map[string]any {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("src", "locales", "*.json"))
	if err != nil || len(files) < 2 {
		t.Fatalf("locale files: %v %v", files, err)
	}
	out := map[string]map[string]any{}
	for _, f := range files {
		b, err := os.ReadFile(f) // #nosec G304 -- files of this repository
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		out[strings.TrimSuffix(filepath.Base(f), ".json")] = m
	}
	return out
}

// message returns the message at the dotted key, or "".
func message(m map[string]any, key string) string {
	var cur any = m
	for part := range strings.SplitSeq(key, ".") {
		obj, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = obj[part]
	}
	s, _ := cur.(string)
	return s
}

// icuArgs returns the argument names of an ICU message (src/i18n.ts): {name} and
// {name, type, ...} at any depth, but not the texts of plural and select branches such as
// {# entries}. Apostrophes do not occur (scripts/check-i18n.mjs), so there is no quoting.
func icuArgs(msg string) ([]string, error) {
	var args []string
	i := 0
	var text func(inBranch bool) error
	arg := func() error {
		start := i
		for i < len(msg) && msg[i] != ',' && msg[i] != '}' {
			i++
		}
		if i == len(msg) {
			return fmt.Errorf("unclosed argument at %d", start)
		}
		args = append(args, strings.TrimSpace(msg[start:i]))
		if msg[i] == '}' {
			i++
			return nil
		}
		i++ // ','
		start = i
		for i < len(msg) && msg[i] != ',' && msg[i] != '}' {
			i++
		}
		if i == len(msg) {
			return fmt.Errorf("unclosed argument at %d", start)
		}
		switch strings.TrimSpace(msg[start:i]) {
		case "plural", "select", "selectordinal":
		default: // number, date, time with an optional style without braces
			for i < len(msg) && msg[i] != '}' {
				i++
			}
			if i == len(msg) {
				return fmt.Errorf("unclosed argument at %d", start)
			}
			i++
			return nil
		}
		if msg[i] != ',' {
			return fmt.Errorf("no branches at %d", i)
		}
		i++
		for {
			for i < len(msg) && msg[i] != '{' && msg[i] != '}' {
				i++ // selector such as one, other, =0 or offset:1
			}
			if i == len(msg) {
				return fmt.Errorf("unclosed argument at %d", start)
			}
			if msg[i] == '}' {
				i++
				return nil
			}
			i++ // '{' of a branch
			if err := text(true); err != nil {
				return err
			}
		}
	}
	text = func(inBranch bool) error {
		for i < len(msg) {
			switch msg[i] {
			case '{':
				i++
				if err := arg(); err != nil {
					return err
				}
			case '}':
				if !inBranch {
					return fmt.Errorf("unexpected } at %d", i)
				}
				i++
				return nil
			default:
				i++
			}
		}
		if inBranch {
			return errors.New("unclosed branch")
		}
		return nil
	}
	return args, text(false)
}

func TestICUArgs(t *testing.T) {
	for msg, want := range map[string][]string{
		"Signed in from {ip}": {"ip"},
		"{count, plural, one {# entry} other {# entries}} older than {days}": {"count", "days"},
		"{n, plural, =0 {none} other {# of {total, number}}}":                {"n", "total"},
		"{kind, select, agent {Agent {name}} other {{name}}}":                {"kind", "name", "name"},
		"no arguments": nil,
	} {
		got, err := icuArgs(msg)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("icuArgs(%q) = %v, %v; want %v", msg, got, err, want)
		}
	}
	for _, bad := range []string{"{ip", "{n, plural, one {x}", "a } b", "{n, plural}"} {
		if _, err := icuArgs(bad); err == nil {
			t.Errorf("icuArgs(%q): no error", bad)
		}
	}
}

// argsWithin reports the arguments of the message at key that are not in params.
func argsWithin(t *testing.T, lang string, m map[string]any, key string, params []string) {
	t.Helper()
	msg := message(m, key)
	if msg == "" {
		t.Errorf("%s: no message %s", lang, key)
		return
	}
	args, err := icuArgs(msg)
	if err != nil {
		t.Errorf("%s: %s: %v", lang, key, err)
	}
	for _, a := range args {
		if !slices.Contains(params, a) {
			t.Errorf("%s: %s uses {%s}, which the code does not have", lang, key, a)
		}
	}
}

// Every error code, audit event, note and configuration notice of the server has a message
// in every language. Audit messages and notes use only the parameters of their code
// (prompt 6.14).
func TestServerCodesTranslated(t *testing.T) {
	langs := locales(t)
	errorCodes := serverCodes(t, filepath.Join("..", "internal", "server"))
	noticeCodes := serverCodes(t, filepath.Join("..", "internal", "config"))
	if len(errorCodes) < 20 || len(noticeCodes) < 3 {
		t.Fatalf("too few codes found: %d errors, %d notices", len(errorCodes), len(noticeCodes))
	}
	// The codes a reveal passes on from the job, which are defined outside internal/server.
	errorCodes = append(errorCodes, api.RevealCodes...)
	for lang, m := range langs {
		for _, c := range errorCodes {
			if commitKey.MatchString(c) {
				if message(m, c) == "" {
					t.Errorf("%s: no commit message %s", lang, c)
				}
				continue
			}
			if _, isEvent := audit.Codes[c]; isEvent && message(m, "errors."+c) == "" {
				continue // an audit code that is not also an error code
			}
			if _, isNote := rosdockyml.NoteCodes[c]; isNote && message(m, "errors."+c) == "" {
				continue // a note code that is not also an error code: checked below
			}
			if _, isFinding := findings.Codes[c]; isFinding && message(m, "errors."+c) == "" {
				continue // the code of a finding: checked below
			}
			if message(m, "errors."+c) == "" {
				t.Errorf("%s: no message errors.%s", lang, c)
			}
		}
		for _, c := range noticeCodes {
			if message(m, "notices."+c) == "" {
				t.Errorf("%s: no message notices.%s", lang, c)
			}
		}
		for _, c := range audit.Causes {
			if message(m, "audit.causes."+c) == "" {
				t.Errorf("%s: the cause %s of the audit log has no text", lang, c)
			}
		}
		for c, params := range audit.Codes {
			argsWithin(t, lang, m, "events."+c, params)
		}
		for c, params := range rosdockyml.NoteCodes {
			argsWithin(t, lang, m, "notes."+c, params)
		}
		// Every finding has a title, a text and a suggestion how to fix it (6.19).
		for c, params := range findings.Codes {
			for _, part := range []string{"title", "text", "fix"} {
				key := "findings.codes." + c + "." + part
				if message(m, key) == "" {
					t.Errorf("%s: no message %s", lang, key)
					continue
				}
				argsWithin(t, lang, m, key, append([]string{"object", "host"}, params...))
			}
		}
	}
}

// avoided reads the words of the section "Nicht verwenden" of the German glossary: the first
// cell of each row of its table.
func avoided(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "docs", "i18n", "glossary.de.md")) // #nosec G304 -- a file of this repository
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(b), "\n## Nicht verwenden\n")
	if !ok {
		t.Fatal("glossary.de.md has no section \"Nicht verwenden\"")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	var out []string
	for line := range strings.SplitSeq(section, "\n") {
		cells := strings.Split(line, "|")
		if len(cells) < 3 || !strings.HasPrefix(line, "|") {
			continue
		}
		word := strings.Trim(strings.TrimSpace(cells[1]), "„“\"`")
		if word == "" || word == "Nicht" || strings.Trim(word, "-") == "" {
			continue // the head and the line below it
		}
		out = append(out, word)
	}
	return out
}

// messages walks the messages of a locale with their keys.
func messages(m map[string]any, prefix string, yield func(key, msg string)) {
	for k, v := range m {
		key := k
		if prefix != "" {
			key = prefix + "." + k
		}
		switch v := v.(type) {
		case string:
			yield(key, v)
		case map[string]any:
			messages(v, key, yield)
		}
	}
}

// A term once decided stays: the words the German glossary lists under "Nicht verwenden" do
// not occur in the German UI, in any form ("Netzplan", not "Graph").
func TestGermanAvoidedWords(t *testing.T) {
	words := avoided(t)
	if len(words) < 3 {
		t.Fatalf("too few words in the glossary: %v", words)
	}
	var patterns []*regexp.Regexp
	for _, w := range words {
		patterns = append(patterns, regexp.MustCompile(`(?i)\b`+regexp.QuoteMeta(w)))
	}
	messages(locales(t)["de"], "", func(key, msg string) {
		for i, p := range patterns {
			if p.MatchString(msg) {
				t.Errorf("de: %s uses %q (glossary: not to be used): %s", key, words[i], msg)
			}
		}
	})
}
