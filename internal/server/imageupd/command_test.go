package imageupd

import (
	"strings"
	"testing"
)

// D-141: a command of one's own is one line, never with a part the agent hid.
func TestValidCommand(t *testing.T) {
	for _, ok := range []string{"ssh admin@10.0.0.5 'cd /srv/ansible && ansible-playbook -i inventory.ini site.yml'", "docker compose up -d", strings.Repeat("a", MaxCommandLen)} {
		if !ValidCommand(ok) {
			t.Errorf("ValidCommand(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "  ", "a\nb", "a\rb", "a\x1b[2Jb", "curl https://***@example.org/", strings.Repeat("a", MaxCommandLen+1)} {
		if ValidCommand(bad) {
			t.Errorf("ValidCommand(%q) = true", bad)
		}
	}
}

func TestCheckCommandRules(t *testing.T) {
	good := []CommandRule{
		{Stack: "immich", Command: "ansible-playbook immich.yml"},
		{Host: "henry.example.org", Stack: "immich", Command: "ssh henry ./update-immich"},
		{Container: "gitea-runner", Command: "docker pull gitea/runner"},
		{Image: "ghcr.io/home-assistant/*", Command: "ha core update"},
	}
	if err := CheckCommandRules(good); err != nil {
		t.Fatalf("valid rules refused: %v", err)
	}
	for name, bad := range map[string][]CommandRule{
		"no target":      {{Command: "x"}},
		"two targets":    {{Stack: "a", Image: "nginx", Command: "x"}},
		"bad host":       {{Host: "Henry!", Stack: "a", Command: "x"}},
		"bad stack":      {{Stack: "My Stack", Command: "x"}},
		"bad container":  {{Container: "-x", Command: "x"}},
		"bad image":      {{Image: "Nginx", Command: "x"}},
		"no command":     {{Stack: "a"}},
		"two lines":      {{Stack: "a", Command: "x\ny"}},
		"twice":          {{Stack: "a", Command: "x"}, {Stack: "a", Command: "y"}},
		"image twice":    {{Image: "nginx", Command: "x"}, {Image: "docker.io/library/nginx", Command: "y"}},
		"too many rules": make([]CommandRule, MaxCommandRules+1),
	} {
		if CheckCommandRules(bad) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// The same target on another host is no duplicate.
	if err := CheckCommandRules([]CommandRule{{Stack: "a", Command: "x"}, {Host: "h1", Stack: "a", Command: "y"}}); err != nil {
		t.Errorf("same stack on a host refused: %v", err)
	}
}

// A rule for the host comes before one for every host; a rule for the container before
// one for its image.
func TestCommandRules(t *testing.T) {
	rules := []CommandRule{
		{Stack: "immich", Command: "all-immich"},
		{Host: "h1", Stack: "immich", Command: "h1-immich"},
		{Image: "nginx", Command: "all-nginx"},
		{Host: "h1", Image: "ghcr.io/immich-app/*", Command: "h1-immich-image"},
		{Container: "web", Command: "all-web"},
	}
	for _, c := range []struct{ host, stack, want string }{
		{"h1", "immich", "h1-immich"},
		{"h2", "immich", "all-immich"},
		{"h1", "other", ""},
		{"h1", "", ""},
	} {
		if got, _ := StackRule(rules, c.host, c.stack); got != c.want {
			t.Errorf("StackRule(%s, %s) = %q, want %q", c.host, c.stack, got, c.want)
		}
	}
	for _, c := range []struct{ host, name, image, want string }{
		{"h1", "web", "nginx:1.27", "all-web"},
		{"h1", "proxy", "nginx:1.27", "all-nginx"},
		{"h1", "proxy", "docker.io/library/nginx@sha256:" + strings.Repeat("a", 64), "all-nginx"},
		{"h1", "server", "ghcr.io/immich-app/immich-server:v2", "h1-immich-image"},
		{"h2", "server", "ghcr.io/immich-app/immich-server:v2", ""},
		{"h1", "db", "postgres:17", ""},
		{"h1", "db", "sha256:" + strings.Repeat("b", 64), ""},
	} {
		if got, _ := ContainerRule(rules, c.host, c.name, c.image); got != c.want {
			t.Errorf("ContainerRule(%s, %s, %s) = %q, want %q", c.host, c.name, c.image, got, c.want)
		}
	}
}

func TestLabelCommandOf(t *testing.T) {
	if got := LabelCommandOf(map[string]string{LabelCommand: "  ./update.sh  "}); got != "./update.sh" {
		t.Errorf("label = %q", got)
	}
	for _, bad := range []string{"", "a\nb", "ssh ***@host"} {
		if got := LabelCommandOf(map[string]string{LabelCommand: bad}); got != "" {
			t.Errorf("LabelCommandOf(%q) = %q", bad, got)
		}
	}
}
