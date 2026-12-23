package rosdockyml

import (
	"errors"
	"slices"
	"strconv"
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

// files of a stack (D-177): mode and owner of files that rosdock writes, checked when read.
func TestFileSettings(t *testing.T) {
	c, err := FromFiles(map[string]string{
		"nas/app/_rosdock.yml": "files:\n  conf/app.conf: {mode: \"0640\", owner: \"1000:1001\"}\n  run.sh: {mode: 0750}\n  data.txt: {owner: \"0:0\"}\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	got := c.FileSettings("nas", "app")
	want := map[string]FileAttr{
		"conf/app.conf": {Mode: 0o640, UID: 1000, GID: 1001},
		"run.sh":        {Mode: 0o750, UID: -1, GID: -1},
		"data.txt":      {UID: 0, GID: 0},
	}
	if len(got) != len(want) {
		t.Fatalf("files: %+v", got)
	}
	for p, w := range want {
		if got[p] != w {
			t.Errorf("%s: %+v, want %+v", p, got[p], w)
		}
	}
	if c.FileSettings("nas", "web") != nil {
		t.Error("a stack without settings has files")
	}
	for _, bad := range []string{
		"files:\n  a.conf: {}\n", "files:\n  a.conf: {mode: \"0999\"}\n", "files:\n  a.conf: {mode: \"0200\"}\n", "files:\n  a.conf: {mode: \"01777\"}\n",
		"files:\n  a.conf: {mode: rw}\n", "files:\n  a.conf: {owner: root}\n", "files:\n  a.conf: {owner: \"1000\"}\n", "files:\n  a.conf: {owner: \"-1:0\"}\n",
		"files:\n  a.conf: {owner: \"4294967295:0\"}\n", "files:\n  a.conf: {mode: \"0640\", user: x}\n", "files:\n  ../a.conf: {mode: \"0640\"}\n",
		"files:\n  /etc/a.conf: {mode: \"0640\"}\n", "files:\n  _rosdock.yml: {mode: \"0640\"}\n", "files:\n  sub/.SOPS.yaml: {mode: \"0640\"}\n",
		"files:\n  .rosdockignore: {mode: \"0640\"}\n", "files:\n  'a\\\\b': {mode: \"0640\"}\n",
	} {
		if _, err := FromFiles(map[string]string{"nas/app/_rosdock.yml": bad}); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
	many := "files:\n"
	for i := range MaxFileSettings + 1 {
		many += "  f" + strconv.Itoa(i) + ": {mode: \"0640\"}\n"
	}
	if _, err := FromFiles(map[string]string{"nas/app/_rosdock.yml": many}); err == nil {
		t.Error("more files than a stack may have were read")
	}
}

// queue.max_parallel (D-175): how many deploys run at once, 4 without the key.
func TestQueueMaxParallel(t *testing.T) {
	c, err := FromFiles(map[string]string{"_rosdock.yml": "queue:\n  max_parallel: 2\n"})
	if err != nil {
		t.Fatal(err)
	}
	if c.MaxParallel() != 2 {
		t.Errorf("max_parallel: %d", c.MaxParallel())
	}
	for _, src := range []string{"queue: {}\n", "# nothing\n"} {
		c, err := FromFiles(map[string]string{"_rosdock.yml": src})
		if err != nil {
			t.Fatal(err)
		}
		if c.MaxParallel() != DefaultMaxParallel {
			t.Errorf("%q: %d", src, c.MaxParallel())
		}
	}
	if Empty().MaxParallel() != DefaultMaxParallel {
		t.Error("without a file")
	}
	for _, bad := range []string{"queue:\n  max_parallel: 0\n", "queue:\n  max_parallel: 65\n", "queue:\n  max_parallel: two\n", "queue:\n  policy: x\n"} {
		if _, err := FromFiles(map[string]string{"_rosdock.yml": bad}); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
}
