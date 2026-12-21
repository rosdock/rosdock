package rosdockyml

import (
	"slices"
	"strings"
	"testing"
)

func TestSetMoved(t *testing.T) {
	src := []byte("# Settings of nas\ntimezone: Europe/Berlin\n")
	out, err := AddMoved(src, "paperless", "compose.yaml", "DB_PASSWORD")
	if err != nil {
		t.Fatal(err)
	}
	if out, err = AddMoved(out, "paperless", "compose.yaml", "API_KEY"); err != nil {
		t.Fatal(err)
	}
	if again, err := AddMoved(out, "paperless", "compose.yaml", "API_KEY"); err != nil || string(again) != string(out) {
		t.Fatalf("adding a name twice changed the file: %v\n%s", err, again)
	}
	if out, err = AddMoved(out, "paperless", "config/app.yaml", "TOKEN"); err != nil {
		t.Fatal(err)
	}
	c := configOf(t, map[string]string{AgentPath("nas"): string(out)})
	if got := c.Moved("nas", "paperless", "compose.yaml"); !slices.Equal(got, []string{"API_KEY", "DB_PASSWORD"}) {
		t.Fatalf("%v\n%s", got, out)
	}
	if got := c.MovedOfStack("nas", "paperless"); len(got) != 2 || !slices.Equal(got["config/app.yaml"], []string{"TOKEN"}) {
		t.Fatalf("%v", got)
	}
	if c.Moved("nas", "other", "compose.yaml") != nil || c.MovedOfStack("other", "paperless") != nil {
		t.Fatal("names of another stack or host")
	}
	if !strings.HasPrefix(string(out), "# Settings of nas") || !strings.Contains(string(out), "timezone: Europe/Berlin") {
		t.Fatalf("%s", out)
	}

	if out, err = SetMoved(out, "paperless", "compose.yaml", nil); err != nil {
		t.Fatal(err)
	}
	if out, err = SetMoved(out, "paperless", "config/app.yaml", nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "moved_secrets") || !strings.Contains(string(out), "timezone") {
		t.Fatalf("%s", out)
	}
	if same, err := SetMoved(out, "paperless", "compose.yaml", nil); err != nil || string(same) != string(out) {
		t.Fatalf("removing what is not there: %v\n%s", err, same)
	}
}

func TestSetMovedRefuses(t *testing.T) {
	for _, c := range []struct{ stack, file, name string }{
		{"Paperless", "compose.yaml", "A"},
		{"paperless", "", "A"},
		{"paperless", "../compose.yaml", "A"},
		{"paperless", "/etc/passwd", "A"},
		{"paperless", "a/../b", "A"},
		{"paperless", "a\\b", "A"},
		{"paperless", "a\nb", "A"},
		{"paperless", "compose.yaml", "1A"},
		{"paperless", "compose.yaml", "SOPS_KEY"},
		{"paperless", "compose.yaml", "A B"},
		{"paperless", "compose.yaml", "${A}"},
	} {
		if _, err := AddMoved(nil, c.stack, c.file, c.name); err == nil {
			t.Errorf("%q %q %q taken", c.stack, c.file, c.name)
		}
	}
	many := make([]string, MaxMovedPerFile+1)
	for i := range many {
		many[i] = "N" + strings.Repeat("A", i)
	}
	if _, err := SetMoved(nil, "paperless", "compose.yaml", many); err == nil {
		t.Error("too many names taken")
	}
}

func TestParseMoved(t *testing.T) {
	for src, ok := range map[string]bool{
		"moved_secrets:\n  paperless/compose.yaml: [DB_PASSWORD]\n":             true,
		"moved_secrets:\n  paperless/compose.yaml: []\n":                        false,
		"moved_secrets:\n  paperless/compose.yaml: [A, A]\n":                    false,
		"moved_secrets:\n  paperless/compose.yaml: [\"a b\"]\n":                 false,
		"moved_secrets:\n  paperless/compose.yaml: {A: secret}\n":               false,
		"moved_secrets:\n  compose.yaml: [A]\n":                                 false,
		"moved_secrets:\n  paperless/../x: [A]\n":                               false,
		"moved_secrets:\n  paperless/compose.yaml: [A_unencrypted]\n":           false,
		"moved_secrets:\n  paperless/compose.yaml: A\n":                         false,
		"moved_secrets:\n  paperless/dir/compose.override.yaml: [A, B_2, _C]\n": true,
	} {
		_, err := parseAgent([]byte(src))
		if (err == nil) != ok {
			t.Errorf("%q: %v", src, err)
		}
	}
}
