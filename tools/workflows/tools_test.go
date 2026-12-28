package workflows

import (
	"bytes"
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
// every push. A test file that may fail with "… is required in CI" requires every ROSDOCK_TEST_
// variable it names, whether the text names it or a helper such as needPrograms gets it.
var (
	requiredInCI = []byte("is required in CI")
	testVariable = regexp.MustCompile(`"(ROSDOCK_TEST_[A-Z0-9_]+)"`)
	// A constant alone or in a block, typed or not.
	imageProgram = regexp.MustCompile(`(?m)^\s*(?:const\s+)?\w+Path(?:\s+string)?\s*=\s*"/usr/local/bin/([a-z0-9-]+)"`)
	// A variable for the later steps of a job: NAME=… written to $GITHUB_ENV on one line.
	githubEnv = regexp.MustCompile(`(?m)^.*\b([A-Z][A-Z0-9_]*)=.*>>\s*"?\$GITHUB_ENV"?\s*$`)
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

// testVariables gives every ROSDOCK_TEST_ variable that a test of the repository requires in CI;
// the tests of this package, whose examples name such variables, do not count.
func testVariables(t *testing.T, root string) []string {
	t.Helper()
	here, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			abs, err := filepath.Abs(path)
			if err != nil {
				return err
			}
			if path != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || d.Name() == "testdata" || abs == here) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path) // #nosec G122 G304 -- a file of the repository, found by the walk
		if err != nil {
			return err
		}
		if !bytes.Contains(data, requiredInCI) {
			return nil
		}
		for _, m := range testVariable.FindAllSubmatch(data, -1) {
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

// checkTools gives the problems of a test workflow: a variable of vars that the step of the job
// goJob running "go test" does not get, and a program of programs that the job webJob does not
// install to /usr/local/bin before the step running "playwright test". A variable counts in the
// env of the job or of that step, or written to $GITHUB_ENV by a step before it; a program counts
// on a line with both GOBIN=/usr/local/bin and its go install.
func checkTools(data []byte, goJob, webJob string, vars, programs []string) []string {
	var w toolsWorkflow
	if err := yaml.Unmarshal(data, &w); err != nil {
		return []string{"cannot read: " + err.Error()}
	}
	var problems []string
	// before gives the steps of a job before the first that runs run, and that step; ok is false
	// without the job or the step.
	type step = struct {
		Env map[string]string `yaml:"env"`
		Run string            `yaml:"run"`
	}
	before := func(job, run string) (earlier []step, at step, ok bool) {
		j, found := w.Jobs[job]
		if !found {
			problems = append(problems, "job "+job+" is missing")
			return nil, step{}, false
		}
		for i, s := range j.Steps {
			if strings.Contains(s.Run, run) {
				return j.Steps[:i], s, true
			}
		}
		problems = append(problems, "job "+job+" has no step that runs "+run)
		return nil, step{}, false
	}
	if earlier, test, ok := before(goJob, "go test"); ok {
		for _, v := range vars {
			_, set := w.Jobs[goJob].Env[v]
			if _, inEnv := test.Env[v]; inEnv {
				set = true
			}
			for _, s := range earlier {
				for _, m := range githubEnv.FindAllStringSubmatch(s.Run, -1) {
					set = set || m[1] == v
				}
			}
			if !set {
				problems = append(problems, "job "+goJob+" does not give "+v+", which a test requires in CI, to the step of the tests")
			}
		}
	}
	if earlier, _, ok := before(webJob, "playwright test"); ok {
		for _, p := range programs {
			install := regexp.MustCompile(`\bgo install \S*\b` + regexp.QuoteMeta(p) + `\b`)
			installed := false
			for _, s := range earlier {
				for _, line := range strings.Split(s.Run, "\n") {
					installed = installed || strings.Contains(line, "GOBIN=/usr/local/bin ") && install.MatchString(line)
				}
			}
			if !installed {
				problems = append(problems, "job "+webJob+" does not install "+p+" to /usr/local/bin before the end-to-end tests, where their server calls it")
			}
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

// TestToolsFinds proves that the check fails on a workflow without the programs, or with them in
// the wrong place.
func TestToolsFinds(t *testing.T) {
	const yml = `jobs:
  go:
    steps:
      - run: echo "ROSDOCK_TEST_SOPS=$RUNNER_TEMP/bin/sops" >> "$GITHUB_ENV"
      - env:
          ROSDOCK_TEST_GITLEAKS: /tmp/gitleaks
        run: echo only this step
      - run: go test ./...
      - run: echo "ROSDOCK_TEST_LATE=x" >> "$GITHUB_ENV"
  web:
    steps:
      - run: GOBIN=/usr/local/bin go install "github.com/getsops/sops/v3/cmd/sops@v3"
      - run: |
          GOBIN=/usr/local/bin echo ready
          go install github.com/zricethezav/gitleaks/v8
      - run: npx playwright test
      - run: GOBIN=/usr/local/bin go install example.org/late
`
	vars := []string{"ROSDOCK_TEST_GITLEAKS", "ROSDOCK_TEST_SOPS", "ROSDOCK_TEST_LATE"}
	got := checkTools([]byte(yml), "go", "web", vars, []string{"gitleaks", "sops", "late"})
	want := []string{
		"job go does not give ROSDOCK_TEST_GITLEAKS, which a test requires in CI, to the step of the tests",
		"job go does not give ROSDOCK_TEST_LATE, which a test requires in CI, to the step of the tests",
		"job web does not install gitleaks to /usr/local/bin before the end-to-end tests, where their server calls it",
		"job web does not install late to /usr/local/bin before the end-to-end tests, where their server calls it",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q,\nwant %q", got, want)
	}
	// In the env of the job or of the step of the tests, a variable counts.
	const env = `jobs:
  go:
    env: {ROSDOCK_TEST_A: a}
    steps:
      - env: {ROSDOCK_TEST_B: b}
        run: go test ./...
  web:
    steps:
      - run: npx playwright test
`
	if got := checkTools([]byte(env), "go", "web", []string{"ROSDOCK_TEST_A", "ROSDOCK_TEST_B"}, nil); len(got) != 0 {
		t.Errorf("env: %q", got)
	}
	if got := checkTools([]byte("jobs: {go: {steps: []}}\n"), "go", "web", nil, nil); !slices.Equal(got,
		[]string{"job go has no step that runs go test", "job web is missing"}) {
		t.Errorf("missing jobs: %q", got)
	}
}

// The variables of a helper such as needPrograms count, and a program in a block of constants.
func TestToolsSources(t *testing.T) {
	root := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a/helper_test.go", "func need(t *testing.T, v ...string) { t.Fatalf(\"%s is required in CI\", v) }\nfunc TestA(t *testing.T) { need(t, \"ROSDOCK_TEST_FOO\") }\n")
	write("b/skip_test.go", "func TestB(t *testing.T) { if os.Getenv(\"ROSDOCK_TEST_SKIPPED\") == \"\" { t.Skip() } }\n")
	write("c/testdata/x_test.go", "// \"ROSDOCK_TEST_DATA\" is required in CI\n")
	if got := testVariables(t, root); !slices.Equal(got, []string{"ROSDOCK_TEST_FOO"}) {
		t.Errorf("variables %v", got)
	}
	src := "const OnePath = \"/usr/local/bin/one\"\n\nconst (\n\tTwoPath = \"/usr/local/bin/two\"\n\tThreePath string = \"/usr/local/bin/three\"\n\tOther = \"/usr/bin/git\"\n)\n"
	var got []string
	for _, m := range imageProgram.FindAllStringSubmatch(src, -1) {
		got = append(got, m[1])
	}
	if !slices.Equal(got, []string{"one", "two", "three"}) {
		t.Errorf("programs %v", got)
	}
}
