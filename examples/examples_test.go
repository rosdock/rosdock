// Package examples checks the Compose examples in this directory, the template of the Ansible
// playbook and the Compose file of the invite's copy block (threat model M-SUP-01): every
// rosdock service is hardened as in architecture 9, has its health check, sets only variables
// that its program accepts, keeps its data in ./data and sits in a network of its own (D-91).
package examples

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/version"
	"github.com/rosdock/rosdock/internal/yamlx"
)

type service struct {
	Image       string            `yaml:"image"`
	ReadOnly    bool              `yaml:"read_only"`
	CapDrop     []string          `yaml:"cap_drop"`
	CapAdd      []string          `yaml:"cap_add"`
	SecurityOpt []string          `yaml:"security_opt"`
	Tmpfs       []string          `yaml:"tmpfs"`
	Privileged  bool              `yaml:"privileged"`
	User        string            `yaml:"user"`
	Environment map[string]string `yaml:"environment"`
	Healthcheck struct {
		Test []string `yaml:"test"`
	} `yaml:"healthcheck"`
	Ports    []string `yaml:"ports"`
	Volumes  []string `yaml:"volumes"`
	Networks []string `yaml:"networks"`
}

type network struct {
	Name     string `yaml:"name"`
	External bool   `yaml:"external"`
	Ipam     struct {
		Config []struct {
			Subnet string `yaml:"subnet"`
		} `yaml:"config"`
	} `yaml:"ipam"`
}

type composeFile struct {
	Name     string             `yaml:"name"`
	Services map[string]service `yaml:"services"`
	Networks map[string]network `yaml:"networks"`
	Volumes  map[string]any     `yaml:"volumes"`
}

// templateValues fills in the Jinja expressions of the Ansible template (examples/ansible)
// with values as an inventory would give them.
var templateValues = strings.NewReplacer(
	"{{ agent_image }}", version.AgentImage,
	"{{ agent_urls | join(', ') }}", "https://rosdock.example.com",
)

func TestExamples(t *testing.T) {
	files, err := filepath.Glob("*/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	templates, err := filepath.Glob("*/compose.yaml.j2")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, templates...)
	if len(files) < 3 {
		t.Fatalf("found only %v", files)
	}
	seen := map[string]bool{}
	// The copy block of an invite writes this file on a new host (D-51).
	files = append(files, "copy block")
	for _, f := range files {
		var b []byte
		if f == "copy block" {
			b = []byte(agents.ComposeFile([]string{"https://rosdock.example.com"}))
		} else if b, err = os.ReadFile(f); err != nil { // #nosec G304 -- files of this directory
			t.Fatal(err)
		}
		if strings.HasSuffix(f, ".j2") {
			b = []byte(templateValues.Replace(string(b)))
			if strings.Contains(string(b), "{{") || strings.Contains(string(b), "{%") {
				t.Fatalf("%s: a template expression the test does not know; add it to templateValues", f)
			}
		}
		doc, err := yamlx.Parse(b, yamlx.Default)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		var c composeFile
		if err := doc.Decode(&c); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		for name, s := range c.Services {
			var program string
			var prog config.Program
			image, _, _ := strings.Cut(path.Base(s.Image), ":")
			switch image {
			case "rosdock-server":
				program, prog = "rosdock-server", config.Server
			case "rosdock-agent":
				program, prog = "rosdock-agent", config.Agent
			default:
				continue
			}
			seen[program] = true
			checkService(t, f+": "+name, program, prog, s)
			checkPlace(t, f+": "+name, c, s)
		}
	}
	if !seen["rosdock-server"] || !seen["rosdock-agent"] {
		t.Errorf("examples for both programs expected, found %v", seen)
	}
}

func checkService(t *testing.T, where, program string, prog config.Program, s service) {
	t.Helper()
	if !s.ReadOnly {
		t.Errorf("%s: read_only: true missing", where)
	}
	if !slices.Equal(s.CapDrop, []string{"ALL"}) {
		t.Errorf("%s: cap_drop must be [ALL], is %v", where, s.CapDrop)
	}
	for _, c := range s.CapAdd {
		if !slices.Contains([]string{"CHOWN", "DAC_OVERRIDE", "FOWNER"}, c) {
			t.Errorf("%s: capability %s beyond CHOWN, DAC_OVERRIDE, FOWNER (D-3)", where, c)
		}
	}
	if !slices.Contains(s.SecurityOpt, "no-new-privileges:true") {
		t.Errorf("%s: security_opt no-new-privileges:true missing", where)
	}
	if !slices.Contains(s.Tmpfs, "/tmp") {
		t.Errorf("%s: tmpfs /tmp missing", where)
	}
	if s.Privileged || s.User != "" {
		t.Errorf("%s: privileged or user set", where)
	}
	want := []string{"CMD", "/usr/local/bin/" + program, "healthcheck"}
	if !slices.Equal(s.Healthcheck.Test, want) {
		t.Errorf("%s: healthcheck test must be %v, is %v", where, want, s.Healthcheck.Test)
	}
	if prog == config.Agent && len(s.Ports) > 0 {
		t.Errorf("%s: the agent opens no port", where)
	}
	for _, p := range s.Ports {
		host := ""
		if i := strings.LastIndex(p, ":"); i > 0 {
			if j := strings.LastIndex(p[:i], ":"); j > 0 {
				host = strings.Trim(p[:j], "[]")
			}
		}
		if host == "" || host == "0.0.0.0" || host == "::" {
			t.Errorf("%s: port %q is published on every address; bind it to one", where, p)
		}
	}
	// The variables must be valid for the program, and secrets must come as _FILE.
	var env []string
	for k, v := range s.Environment {
		env = append(env, k+"="+v)
	}
	cfg, err := config.Load(prog, env, placeholderFile)
	if err != nil {
		t.Errorf("%s: %v", where, err)
		return
	}
	if w := cfg.Warnings(); len(w) > 0 {
		t.Errorf("%s: %v", where, w)
	}
}

// checkPlace checks D-91: the project is named rosdock, the data folder is ./data next to the
// Compose file in /opt/rosdock (never a named volume, never in the stacks directory, D-19), and
// the service is only in networks of its own with a fixed range.
func checkPlace(t *testing.T, where string, c composeFile, s service) {
	t.Helper()
	if c.Name != "rosdock" {
		t.Errorf("%s: the project must be named rosdock (name: rosdock), is %q", where, c.Name)
	}
	if len(c.Volumes) > 0 {
		t.Errorf("%s: named volumes %v; rosdock keeps its data in ./data", where, c.Volumes)
	}
	if !slices.Contains(s.Volumes, "./data:/data") {
		t.Errorf("%s: ./data:/data missing", where)
	}
	if len(s.Networks) == 0 {
		t.Errorf("%s: no network of its own", where)
	}
	for _, n := range s.Networks {
		nw, ok := c.Networks[n]
		switch {
		case !ok || nw.External:
			t.Errorf("%s: network %s must be defined in this file", where, n)
		case nw.Name != n || !strings.HasPrefix(n, "rosdock"):
			t.Errorf("%s: network %s needs the fixed name %s, starting with rosdock (6.19)", where, n, n)
		case len(nw.Ipam.Config) != 1 || nw.Ipam.Config[0].Subnet == "":
			t.Errorf("%s: network %s needs a fixed range (ipam, 6.19)", where, n)
		}
	}
}

// placeholderFile stands in for the secret files of the examples. Their names say what they
// hold, and each placeholder is valid for that kind of secret.
func placeholderFile(name string) ([]byte, error) {
	switch {
	case strings.Contains(name, "totp"):
		return []byte("JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"), nil
	case strings.Contains(name, "hash"):
		return []byte("$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"), nil
	case strings.Contains(name, "invite"):
		return []byte("rdi1." + strings.Repeat("A", 22) + "." + strings.Repeat("A", 43) + "." + strings.Repeat("A", 64)), nil
	}
	return []byte("placeholder-for-a-secret-file"), nil
}
