package workflows

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

// The tests of the repository call real programs. A test that needs one fails in CI when its
// variable is missing, and the end-to-end tests run the server, which calls the programs at the
// fixed places of its image. The workflow of the tests must provide them all, or it stays red on
// every push.
var (
	requiredInCI = regexp.MustCompile(`"(ROSDOCK_TEST_[A-Z0-9_]+) is required in CI"`)
	imageProgram = regexp.MustCompile(`(?m)^const \w+Path = "/usr/local/bin/([a-z0-9-]+)"`)
)

type toolsWorkflow struct {
	Jobs map[string]struct {
		Env   map[string]string `yaml:"env"`
		Steps []struct {
			Env map[string]string `yaml:"env"`
			Run string            `yaml:"run"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

// testVariables gives every ROSDOCK_TEST_ variable that a test of the repository requires in CI.
func testVariables(t *testing.T, root string) []string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || d.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path) // #nosec G122 -- a file of the repository, found by the walk
		if err != nil {
			return err
		}
		for _, m := range requiredInCI.FindAllSubmatch(data, -1) {
			if name := string(m[1]); !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(names)
	return names
}

// checkTools gives the problems of a test workflow: a variable of vars that the job goJob never
// sets, and a program of programs that the job webJob never installs to /usr/local/bin.
func checkTools(data []byte, goJob, webJob string, vars, programs []string) []string {
	var w toolsWorkflow
	if err := yaml.Unmarshal(data, &w); err != nil {
		return []string{"cannot read: " + err.Error()}
	}
	var problems []string
	goj, ok := w.Jobs[goJob]
	if !ok {
		problems = append(problems, "job "+goJob+" is missing")
	}
	for _, v := range vars {
		_, set := goj.Env[v]
		for _, s := range goj.Steps {
			_, inEnv := s.Env[v]
			set = set || inEnv || strings.Contains(s.Run, v+"=")
		}
		if !set {
			problems = append(problems, "job "+goJob+" does not set "+v+", which a test requires in CI")
		}
	}
	webj, ok := w.Jobs[webJob]
	if !ok {
		problems = append(problems, "job "+webJob+" is missing")
	}
	for _, p := range programs {
		installed := false
		for _, s := range webj.Steps {
			if strings.Contains(s.Run, "GOBIN=/usr/local/bin") && regexp.MustCompile(`go install \S*\b`+regexp.QuoteMeta(p)+`\b`).MatchString(s.Run) {
				installed = true
			}
		}
		if !installed {
			problems = append(problems, "job "+webJob+" does not install "+p+" to /usr/local/bin, where the server of the end-to-end tests calls it")
		}
	}
	return problems
}

func TestTools(t *testing.T) {
	vars := testVariables(t, "../..")
	for _, want := range []string{"ROSDOCK_TEST_GITLEAKS", "ROSDOCK_TEST_SOPS"} {
		if !slices.Contains(vars, want) {
			t.Errorf("no test requires %s in CI any more: found %v", want, vars)
		}
	}
	src, err := os.ReadFile("../../internal/server/server.go")
	if err != nil {
		t.Fatal(err)
	}
	var programs []string
	for _, m := range imageProgram.FindAllSubmatch(src, -1) {
		programs = append(programs, string(m[1]))
	}
	if !slices.Contains(programs, "gitleaks") || !slices.Contains(programs, "sops") {
		t.Errorf("the programs of the server image are not found in internal/server/server.go: %v", programs)
	}
	data, err := os.ReadFile(filepath.Join(dir, "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range checkTools(data, "go", "web", vars, programs) {
		t.Errorf("ci.yml: %s", p)
	}
}

// TestToolsFinds proves that the check fails on a workflow without the programs.
func TestToolsFinds(t *testing.T) {
	const yml = `jobs:
  go:
    steps:
      - run: echo "ROSDOCK_TEST_SOPS=$RUNNER_TEMP/bin/sops" >> "$GITHUB_ENV"
  web:
    steps:
      - run: GOBIN=/usr/local/bin go install "github.com/getsops/sops/v3/cmd/sops@v3"
      - run: go install github.com/zricethezav/gitleaks/v8
`
	got := checkTools([]byte(yml), "go", "web", []string{"ROSDOCK_TEST_GITLEAKS", "ROSDOCK_TEST_SOPS"}, []string{"gitleaks", "sops"})
	want := []string{
		"job go does not set ROSDOCK_TEST_GITLEAKS, which a test requires in CI",
		"job web does not install gitleaks to /usr/local/bin, where the server of the end-to-end tests calls it",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := checkTools([]byte("jobs: {}\n"), "go", "web", nil, nil); len(got) != 2 {
		t.Errorf("missing jobs: got %q", got)
	}
}
