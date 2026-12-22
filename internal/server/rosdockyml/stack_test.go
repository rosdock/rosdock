package rosdockyml

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// compose_files of a stack (D-169): read from <agent>/<stack>/_rosdock.yml, checked, and set
// with the comments of the file kept.
func TestComposeFiles(t *testing.T) {
	c, err := FromFiles(map[string]string{
		"nas/_rosdock.yml":     "timezone: Europe/Berlin\n",
		"nas/app/_rosdock.yml": "# mine\ncompose_files: [compose.yaml, credentials.yaml]\n",
		"nas/web/_rosdock.yml": "# nothing yet\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.ComposeFiles("nas", "app"); !slices.Equal(got, []string{"compose.yaml", "credentials.yaml"}) {
		t.Errorf("app: %q", got)
	}
	if got := c.ComposeFiles("nas", "web"); got != nil {
		t.Errorf("web: %q", got)
	}
	if got := c.ComposeFiles("nas", "none"); got != nil {
		t.Errorf("a stack without a file: %q", got)
	}
	for _, bad := range []string{
		"compose_files: []\n", "compose_files: [a.yaml, a.yaml]\n", "compose_files: [../a.yaml]\n", "compose_files: [a.json]\n",
		"compose_files: ['${X}.yaml']\n", "compose_files: [.git/a.yaml]\n", "compose_files: [sub/.git/a.yaml]\n", "compose_files: ['sub/.GIT. /a.yaml']\n", "compose_files: [_rosdock.yml]\n", "compose_files: [.sops.yaml]\n",
		"compose_files: ['a\\\\b.yaml']\n", "compose_files: [a.yaml]\nmute: {until: 2027-01-01T00:00:00Z}\n",
		"compose_files: [" + strings.Repeat("a.yaml, ", MaxComposeFiles) + "b.yaml]\n",
	} {
		if _, err := FromFiles(map[string]string{"nas/app/_rosdock.yml": bad}); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
	// Set keeps the comment and replaces the list; a new file names its schema.
	out, err := SetComposeFiles([]byte("# mine\ncompose_files: [compose.yaml]\n"), []string{"compose.yaml", "credentials.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "# mine\ncompose_files:\n- compose.yaml\n- credentials.yaml\n"; string(out) != want {
		t.Errorf("set:\n%s\nwant:\n%s", out, want)
	}
	out, err = SetComposeFiles(NewStackFile(), []string{"compose.yaml"})
	if err != nil || !strings.Contains(string(out), SchemaLine(SchemaStack, "main")) || !strings.HasSuffix(string(out), "compose_files:\n- compose.yaml\n") {
		t.Errorf("new file: %v\n%s", err, out)
	}
	if _, err := SetComposeFiles(nil, []string{"a.txt"}); err == nil {
		t.Error("a file not named like YAML was set")
	}
	if _, err := SetComposeFiles([]byte("compose_files: [a.json]\n"), []string{"a.yaml"}); err == nil || errors.Is(err, ErrUnreadableEdit) {
		t.Errorf("a file that cannot be read was changed: %v", err)
	}
}

func TestStackOf(t *testing.T) {
	for p, want := range map[string]bool{
		"nas/app/_rosdock.yml": true, "nas/_rosdock.yml": false, "_rosdock.yml": false, "nas/app/x/_rosdock.yml": false,
		"nas/App/_rosdock.yml": false, "nas/app/_rosdock.yaml": false,
	} {
		if _, _, ok := stackOf(p); ok != want {
			t.Errorf("%s: %v", p, ok)
		}
	}
}
