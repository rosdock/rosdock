package hostrun

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/rosdock/rosdock/internal/compose"
	"github.com/rosdock/rosdock/internal/dockerapi"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/safefs"
)

// TestDeployRealDocker deploys a small stack with the real Compose CLI and Docker: the steps
// and their arguments as Compose takes them, a service someone stopped (D-179) and a restart
// for a changed file (D-178). It runs only with ROSDOCK_TEST_DOCKER_CLI, the Docker CLI with
// the Compose plugin of the image, and a Docker socket; it starts containers. With a Docker
// host in a VM, ROSDOCK_TEST_STACKS_DIR names a folder mounted at the same path on both sides.
func TestDeployRealDocker(t *testing.T) {
	cli := os.Getenv("ROSDOCK_TEST_DOCKER_CLI")
	if cli == "" {
		t.Skip("ROSDOCK_TEST_DOCKER_CLI is not set")
	}
	docker, err := dockerapi.New("unix:///var/run/docker.sock")
	if err != nil {
		t.Fatal(err)
	}
	defer docker.Close()
	// Compose resolves bind mounts on the client side: the stacks directory must have the same
	// path here and on the Docker host, as at the agent (architecture 6.6).
	stacks, dataDir := os.Getenv("ROSDOCK_TEST_STACKS_DIR"), t.TempDir()
	if stacks == "" {
		stacks = t.TempDir()
	}
	_ = os.Chmod(dataDir, 0o700)
	dd, err := safefs.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer dd.Close()
	link := &fakeLink{}
	h := Host{Docker: docker, StacksDir: stacks, Log: slog.New(slog.DiscardHandler), Link: link, Data: dd, DataPath: dataDir,
		DockerHost: "unix:///var/run/docker.sock", ComposeCLI: cli, Busy: &Busy{}}
	const stack = "rosdock-b2-test"
	down := func() {
		cmd := exec.Command(cli, "compose", "--project-directory", filepath.Join(stacks, stack), "--project-name", stack, // #nosec G204 -- test
			"down", "--timeout", "1")
		cmd.Dir = stacks
		_ = cmd.Run()
		_ = os.RemoveAll(filepath.Join(stacks, stack)) // a shared folder keeps the files of an earlier run
	}
	down()
	t.Cleanup(down)
	compose := "services:\n  a:\n    image: alpine:3.25\n    command: [sleep, \"3600\"]\n    init: true\n  b:\n    image: alpine:3.25\n    command: [sleep, \"3600\"]\n    init: true\n    configs: [c]\nconfigs:\n  c:\n    file: ./c.conf\n"
	deploy := func(params protocol.DeployParams, files ...protocol.PayloadFile) (protocol.JobResult, protocol.DeployData) {
		t.Helper()
		params.Commit = commit
		link.payload = protocol.Payload{Commit: commit, Files: files}
		j := job(t, protocol.ClassQueued, protocol.KindStackDeploy, params, time.Now().Add(time.Hour))
		j.Stack = stack
		res := Run(context.Background(), h, j)
		return res, data(t, res)
	}
	state := func() map[string]container.ContainerState {
		list, err := docker.Containers(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]container.ContainerState{}
		for _, c := range list {
			if c.Labels[labelProject] == stack {
				out[c.Labels[labelService]] = c.State
			}
		}
		return out
	}
	res, d := deploy(protocol.DeployParams{}, file("compose.yaml", compose), file("c.conf", "one\n"))
	if res.Status != protocol.JobSucceeded {
		t.Fatalf("%+v\n%s", res, link.text())
	}
	if s := state(); s["a"] != container.StateRunning || s["b"] != container.StateRunning {
		t.Fatalf("after the first deploy: %v", s)
	}
	_ = d
	stop := exec.Command(cli, "stop", "--timeout", "1", stack+"-b-1") // #nosec G204 -- test
	if out, err := stop.CombinedOutput(); err != nil {
		t.Fatalf("stop: %v %s", err, out)
	}
	res, d = deploy(protocol.DeployParams{}, file("compose.yaml", compose), file("c.conf", "two\n"))
	if res.Status != protocol.JobSucceeded || !slices.Equal(d.Stopped, []string{"b"}) {
		t.Fatalf("%+v %+v\n%s", res, d, link.text())
	}
	if s := state(); s["a"] != container.StateRunning || s["b"] == container.StateRunning {
		t.Errorf("a stopped service was started: %v", s)
	}
	res, d = deploy(protocol.DeployParams{StartStopped: true}, file("compose.yaml", compose), file("c.conf", "three\n"))
	if res.Status != protocol.JobSucceeded || state()["b"] != container.StateRunning {
		t.Fatalf("start stopped: %+v %+v\n%s", res, d, link.text())
	}
	// b mounts c.conf as a config: changed, so it is restarted unless Compose made it new.
	t.Logf("restarted %v; log:\n%s", d.Restarted, link.text())
	if strings.Contains(link.text(), "unknown flag") {
		t.Error("Compose did not know a flag")
	}
}

// TestParseRealCompose runs `config --no-env-resolution` of the real Compose CLI and reads it as
// a deploy does: env and label files as Compose resolves them, read_only, volumes and the
// project env file given by --env-file. It needs ROSDOCK_TEST_DOCKER_CLI, no daemon.
func TestParseRealCompose(t *testing.T) {
	cli := os.Getenv("ROSDOCK_TEST_DOCKER_CLI")
	if cli == "" {
		t.Skip("ROSDOCK_TEST_DOCKER_CLI is not set")
	}
	dir := filepath.Join(t.TempDir(), "shop")
	files := map[string]string{
		"compose.yaml": "x-env: &env\n  env_file: [./conf/app.env]\nservices:\n  web:\n    image: alpine\n    <<: *env\n" +
			"    label_file: ./labels\n    volumes: [\"./data:/data\", \"./conf:/conf:ro\", \"disk:/disk\"]\n    security_opt: [\"label=type:spc_t\"]\n" +
			"    environment: {X: \"${FROM_ENV:-none}\"}\nvolumes:\n  disk:\n    driver_opts: {type: ext4, device: /dev/sda1}\n",
		"conf/app.env": "A=1\n",
		"labels":       "a=b\n",
		".env":         "FROM_ENV=from-the-host-only\n",
	}
	for p, c := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, p), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r := compose.Runner{CLI: cli, Config: t.TempDir()}
	res, err := r.Run(context.Background(), compose.Call{Dir: dir, Files: []string{"compose.yaml"}, // no EnvFile: /dev/null
		Args: []string{"config", "--no-env-resolution", "--format", "json"}, Timeout: time.Minute})
	if err != nil {
		t.Fatalf("%v: %s", err, res.Stderr)
	}
	if strings.Contains(string(res.Stdout), "from-the-host-only") || strings.Contains(string(res.Stdout), "A=1") {
		t.Errorf("Compose read the .env of the host or resolved the env file:\n%s", res.Stdout)
	}
	m, access, err := compose.Parse(res.Stdout, dir, dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(m.EnvFiles, []string{"conf/app.env", "labels"}) || !slices.Equal(m.Writable, []string{filepath.Join(dir, "data")}) {
		t.Errorf("env files %v, writable %v", m.EnvFiles, m.Writable)
	}
	want := []protocol.Access{{Service: "web", Kind: protocol.AccessSecurity, Detail: "label=type:spc_t"},
		{Service: "web", Kind: protocol.AccessVolume, Detail: "shop_disk (type ext4, device /dev/sda1)"}}
	if !slices.Equal(access, want) {
		t.Errorf("access %v", access)
	}
}
