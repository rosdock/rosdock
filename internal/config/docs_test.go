package config

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the generated table in docs/configuration*.md")

// TestDocs checks that the tables in docs/configuration.md and docs/configuration.de.md
// match vars.go (prompt 4.4, rule 13). With -update it rewrites them.
func TestDocs(t *testing.T) {
	for lang, file := range map[string]string{"en": "configuration.md", "de": "configuration.de.md"} {
		p := filepath.Join("..", "..", "docs", file)
		b, err := os.ReadFile(p) // #nosec G304 -- fixed path inside the repository
		if err != nil {
			t.Fatal(err)
		}
		doc := string(b)
		before, rest, ok1 := strings.Cut(doc, DocsBegin)
		_, after, ok2 := strings.Cut(rest, DocsEnd)
		if !ok1 || !ok2 {
			t.Fatalf("%s: markers missing", p)
		}
		want := before + DocsBegin + "\n\n" + RenderTable(lang) + "\n" + DocsEnd + after
		if doc == want {
			continue
		}
		if *update {
			if err := os.WriteFile(p, []byte(want), 0o600); err != nil {
				t.Fatal(err)
			}
			continue
		}
		t.Errorf("%s is out of date; run: go test ./internal/config -run TestDocs -update", p)
	}
}
