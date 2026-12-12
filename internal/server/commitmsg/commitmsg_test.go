package commitmsg

import (
	"errors"
	"testing"
	"testing/fstest"

	"github.com/rosdock/rosdock/web"
)

func TestLoadAndFormat(t *testing.T) {
	langs, err := Languages(web.Locales())
	if err != nil || len(langs) < 2 {
		t.Fatalf("languages %v %v", langs, err)
	}
	de, err := Load(web.Locales(), "de")
	if err != nil {
		t.Fatal(err)
	}
	if got := de.Must("commit.agent.createdSite", map[string]string{"agent": "nas.example.org", "site": "zingst"}); got != "nas.example.org: Agent im Standort zingst angelegt" {
		t.Fatalf("de: %q", got)
	}
	en, _ := Load(web.Locales(), "en")
	if got := en.Must("commit.agent.revoked", map[string]string{"agent": "a"}); got != "a: agent revoked" {
		t.Fatalf("en: %q", got)
	}
	if _, err := Load(web.Locales(), "xx"); err == nil {
		t.Fatal("unknown language accepted")
	}
	if _, err := en.Format("commit.nope", nil); !errors.Is(err, ErrMissing) {
		t.Fatal("missing key")
	}
}

func TestFormatValues(t *testing.T) {
	fs := fstest.MapFS{
		"en.json": {Data: []byte(`{"commit":{"a":"{x}: {y} {missing}","b":"only en","c":"{"}}`)},
		"xy.json": {Data: []byte(`{"commit":{"a":"[{x}]"}}`)},
	}
	m, err := Load(fs, "xy")
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Must("commit.a", map[string]string{"x": "line\nbreak\r\n  and\tspace"}); got != "[line break and space]" {
		t.Fatalf("%q", got)
	}
	if got := m.Must("commit.b", nil); got != "only en" {
		t.Fatalf("fallback: %q", got)
	}
	en, _ := Load(fs, "en")
	if got := en.Must("commit.a", map[string]string{"x": "{y}", "y": "v"}); got != "{y}: v {missing}" {
		t.Fatalf("placeholders: %q", got)
	}
	if got := en.Must("commit.c", nil); got != "{" {
		t.Fatalf("unclosed: %q", got)
	}
	if _, err := Load(fstest.MapFS{"en.json": {Data: []byte(`{"commit":{"a":1}}`)}}, "en"); err == nil {
		t.Fatal("number accepted")
	}
}
