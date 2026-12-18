package workflows

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

const dir = "../../.github/workflows"

// allowedWrites names the only write rights per workflow file and job; the "permissions" of a whole
// workflow never write, as they would hold for every job. The image workflow runs only on a push to
// main or a tag v*: publish builds, signs and uploads the images, release creates the release of a
// tag. CodeQL writes its results to code scanning. Jobs such as the tests run a lot of code of
// others (modules, packages, build tools) and get no write right.
var allowedWrites = map[string]map[string][]string{
	"images.yml": {
		"publish": {"attestations", "id-token", "packages"},
		"release": {"contents"},
	},
	"codeql.yml": {"analyze": {"security-events"}},
}

// tagOnly names the jobs that may run only for a tag v*, with the condition they must carry: contents
// could also change releases and tags.
var tagOnly = map[string]map[string]string{
	"images.yml": {"release": "startsWith(github.ref, 'refs/tags/v')"},
}

// allowedOnPR names the write rights a job may keep when a pull request starts its workflow. For a
// pull request from a fork GitHub gives the token only read rights anyway.
var allowedOnPR = map[string]map[string][]string{
	"codeql.yml": {"analyze": {"security-events"}},
}

// forbiddenTriggers run with the rights and secrets of the repository on behalf of a fork.
var forbiddenTriggers = []string{"pull_request_target", "workflow_run"}

var (
	pinnedAction = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+@[0-9a-f]{40}$`)
	pinnedImage  = regexp.MustCompile(`^docker://[^@\s]+@sha256:[0-9a-f]{64}$`)
	// A runner that GitHub runs. A runner of our own would run the code of a stranger's pull request
	// on a machine in our network.
	hostedRunner = regexp.MustCompile(`^(ubuntu|windows|macos)-[a-z0-9.-]+$`)
	// Every use of a secret. The workflows need none but the automatic token: the images are signed
	// through OIDC, and the keys of export and import stay on the internal server.
	secretUse = regexp.MustCompile(`\bsecrets\s*(\.\s*[A-Za-z_][A-Za-z0-9_]*|\[[^\]]*\]|:\s*\S+)`)
)

type workflow struct {
	On          yaml.Node      `yaml:"on"`
	Permissions yaml.Node      `yaml:"permissions"`
	Jobs        map[string]job `yaml:"jobs"`
}

type job struct {
	If          string    `yaml:"if"`
	Uses        string    `yaml:"uses"`
	RunsOn      yaml.Node `yaml:"runs-on"`
	Permissions yaml.Node `yaml:"permissions"`
	Steps       []struct {
		Uses string `yaml:"uses"`
	} `yaml:"steps"`
}

// triggers gives the names of the events in "on", which may be a word, a list or a map.
func triggers(n yaml.Node) []string {
	var names []string
	switch n.Kind {
	case yaml.ScalarNode:
		names = append(names, n.Value)
	case yaml.SequenceNode:
		for _, c := range n.Content {
			names = append(names, c.Value)
		}
	case yaml.MappingNode:
		for i := 0; i < len(n.Content); i += 2 {
			names = append(names, n.Content[i].Value)
		}
	}
	return names
}

// writes gives the write rights of a "permissions" block, and whether it is set at all.
func writes(n yaml.Node) (rights []string, set bool, problem string) {
	switch n.Kind {
	case 0:
		return nil, false, ""
	case yaml.ScalarNode:
		switch n.Value {
		case "read-all":
			return nil, true, ""
		case "write-all":
			return nil, true, "write-all"
		}
		return nil, true, "unknown permissions " + n.Value
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			switch v := n.Content[i+1].Value; v {
			case "write":
				rights = append(rights, n.Content[i].Value)
			case "read", "none":
			default:
				return nil, true, fmt.Sprintf("unknown value %q for %s", v, n.Content[i].Value)
			}
		}
		return rights, true, ""
	}
	return nil, true, "permissions is neither a word nor a map"
}

// check gives every problem of one workflow file.
func check(name string, data []byte) []string {
	var w workflow
	if err := yaml.Unmarshal(data, &w); err != nil {
		return []string{"cannot read: " + err.Error()}
	}
	var problems []string
	add := func(format string, a ...any) { problems = append(problems, fmt.Sprintf(format, a...)) }

	on := triggers(w.On)
	if len(on) == 0 {
		add("no trigger in on")
	}
	for _, t := range on {
		if slices.Contains(forbiddenTriggers, t) {
			add("trigger %s", t)
		}
	}
	fromPR := slices.Contains(on, "pull_request")

	// jobID "" stands for the permissions of the whole workflow, which may not write.
	checkRights := func(where, jobID string, n yaml.Node) {
		rights, _, problem := writes(n)
		if problem != "" {
			add("%s: %s", where, problem)
		}
		for _, r := range rights {
			if jobID == "" || !slices.Contains(allowedWrites[name][jobID], r) {
				add("%s: write right %s", where, r)
			} else if fromPR && !slices.Contains(allowedOnPR[name][jobID], r) {
				add("%s: write right %s in a workflow that a pull request starts", where, r)
			}
		}
	}
	if _, set, _ := writes(w.Permissions); !set {
		add("no permissions of its own")
	}
	checkRights("permissions", "", w.Permissions)
	for id, cond := range tagOnly[name] {
		if j, ok := w.Jobs[id]; ok && strings.TrimSpace(j.If) != cond {
			add("job %s: runs only with if: %s", id, cond)
		}
	}
	if name == "images.yml" && !slices.Equal(on, []string{"push"}) {
		add("the image workflow must run only on push, not on %v", on)
	}

	pinned := func(where, uses string) {
		switch {
		case uses == "", strings.HasPrefix(uses, "./"):
		case strings.HasPrefix(uses, "docker://"):
			if !pinnedImage.MatchString(uses) {
				add("%s: image without a digest: %s", where, uses)
			}
		case !pinnedAction.MatchString(uses):
			add("%s: action not pinned to a commit: %s", where, uses)
		}
	}
	for _, m := range secretUse.FindAllString(string(data), -1) {
		if m != "secrets.GITHUB_TOKEN" {
			add("secret used: %s", m)
		}
	}
	for id, j := range w.Jobs {
		checkRights("job "+id, id, j.Permissions)
		switch {
		case j.Uses != "" && j.RunsOn.Kind == 0:
			// A called workflow: its own jobs are checked in its own file.
		case j.RunsOn.Kind != yaml.ScalarNode || !hostedRunner.MatchString(j.RunsOn.Value):
			add("job %s: not a runner hosted by GitHub: %q", id, j.RunsOn.Value)
		}
		pinned("job "+id, j.Uses)
		for i, s := range j.Steps {
			pinned(fmt.Sprintf("job %s step %d", id, i+1), s.Uses)
		}
	}
	slices.Sort(problems)
	return problems
}

func TestWorkflows(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(dir, "*.y*ml"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range files {
		names = append(names, filepath.Base(f))
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range check(filepath.Base(f), data) {
			t.Errorf("%s: %s", filepath.Base(f), p)
		}
	}
	for _, want := range []string{"ci.yml", "codeql.yml", "images.yml", "issue.yml"} {
		if !slices.Contains(names, want) {
			t.Errorf("%s is missing in %s", want, dir)
		}
	}
}

// TestCheckFinds proves that each rule fails on a workflow that breaks it.
func TestCheckFinds(t *testing.T) {
	const pin = "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1"
	cases := []struct {
		name, file, yml, want string
	}{
		{"pull_request_target", "ci.yml", "on: pull_request_target\npermissions: {}\n", "trigger pull_request_target"},
		{"workflow_run in a map", "ci.yml", "on:\n  workflow_run:\n    workflows: [CI]\npermissions: {}\n", "trigger workflow_run"},
		{"no permissions", "ci.yml", "on: push\n", "no permissions of its own"},
		{"write-all", "ci.yml", "on: push\npermissions: write-all\n", "permissions: write-all"},
		{"write outside the image workflow", "ci.yml", "on: push\npermissions:\n  contents: write\n", "permissions: write right contents"},
		{"write in a job", "ci.yml", "on: push\npermissions: {}\njobs:\n  a:\n    permissions:\n      packages: write\n", "job a: write right packages"},
		{"CodeQL with another right for a pull request", "codeql.yml", "on: [push, pull_request]\npermissions: {}\njobs:\n  a:\n    permissions:\n      security-events: write\n      contents: write\n", "job a: write right contents"},
		{"image workflow for a pull request", "images.yml", "on: [push, pull_request]\npermissions: {}\njobs:\n  publish:\n    permissions:\n      packages: write\n", "job publish: write right packages in a workflow that a pull request starts"},
		{"write for the whole image workflow", "images.yml", "on: push\npermissions:\n  packages: write\n", "permissions: write right packages"},
		{"contents in the image job", "images.yml", "on: push\npermissions: {}\njobs:\n  publish:\n    permissions:\n      contents: write\n", "job publish: write right contents"},
		{"packages in the release job", "images.yml", "on: push\npermissions: {}\njobs:\n  release:\n    if: startsWith(github.ref, 'refs/tags/v')\n    permissions:\n      packages: write\n", "job release: write right packages"},
		{"write in the tests of the image workflow", "images.yml", "on: push\npermissions: {}\njobs:\n  ci:\n    uses: ./.github/workflows/ci.yml\n    permissions:\n      packages: write\n", "job ci: write right packages"},
		{"release without the tag condition", "images.yml", "on: push\npermissions: {}\njobs:\n  release:\n    permissions:\n      contents: write\n", "job release: runs only with if: startsWith(github.ref, 'refs/tags/v')"},
		{"CodeQL right in another job", "codeql.yml", "on: push\npermissions: {}\njobs:\n  other:\n    permissions:\n      security-events: write\n", "job other: write right security-events"},
		{"action by tag", "ci.yml", "on: push\npermissions: {}\njobs:\n  a:\n    steps:\n      - uses: actions/checkout@v7\n", "job a step 1: action not pinned to a commit: actions/checkout@v7"},
		{"image without digest", "ci.yml", "on: push\npermissions: {}\njobs:\n  a:\n    steps:\n      - uses: docker://alpine:3\n", "job a step 1: image without a digest: docker://alpine:3"},
		{"own runner", "ci.yml", "on: push\npermissions: {}\njobs:\n  a:\n    runs-on: self-hosted\n", `job a: not a runner hosted by GitHub: "self-hosted"`},
		{"runner by label list", "ci.yml", "on: push\npermissions: {}\njobs:\n  a:\n    runs-on: [self-hosted, linux]\n", `job a: not a runner hosted by GitHub: ""`},
		{"runner from an expression", "ci.yml", "on: push\npermissions: {}\njobs:\n  a:\n    runs-on: ${{ inputs.runner }}\n", `job a: not a runner hosted by GitHub: "${{ inputs.runner }}"`},
		{"secret", "ci.yml", "on: push\npermissions: {}\njobs:\n  a:\n    runs-on: ubuntu-latest\n    env:\n      KEY: ${{ secrets.DEPLOY_KEY }}\n", "secret used: secrets.DEPLOY_KEY"},
		{"secret by index", "ci.yml", "on: push\npermissions: {}\njobs:\n  a:\n    runs-on: ubuntu-latest\n    env:\n      KEY: ${{ secrets['DEPLOY_KEY'] }}\n", "secret used: secrets['DEPLOY_KEY']"},
		{"secrets passed on", "images.yml", "on: push\npermissions: {}\njobs:\n  a:\n    uses: ./.github/workflows/ci.yml\n    secrets: inherit\n", "secret used: secrets: inherit"},
		{"reusable workflow by branch", "ci.yml", "on: push\npermissions: {}\njobs:\n  a:\n    uses: someone/repo/.github/workflows/x.yml@main\n", "job a: action not pinned to a commit: someone/repo/.github/workflows/x.yml@main"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := check(c.file, []byte(c.yml)); !slices.Contains(got, c.want) {
				t.Errorf("want %q, got %q", c.want, got)
			}
		})
	}
	ok := "on: push\npermissions:\n  contents: read\njobs:\n  a:\n    uses: ./.github/workflows/ci.yml\n  b:\n    runs-on: ubuntu-latest\n    env:\n      GH_TOKEN: ${{ secrets.GITHUB_TOKEN }}\n    steps:\n      - uses: " + pin + "\n"
	if got := check("ci.yml", []byte(ok)); len(got) > 0 {
		t.Errorf("a good workflow: %q", got)
	}
}
