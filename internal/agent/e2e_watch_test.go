package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/agents"
)

// D-187: after up the agent watches the services it started, and the server sees the job as
// watching; an agent that stops while it watches still sends the result, which is a success
// with what watching saw, marked incomplete.
func TestDeployWatchResultOnStop(t *testing.T) {
	s, data := deployServer(t)
	const host = "nas.example.org"
	commit := s.commitFiles(t, map[string]string{"_rosdock.yml": "watch:\n  seconds: 600\n", host + "/shop/compose.yaml": "services:\n  app:\n    image: nginx\n"})
	if err := os.WriteFile(filepath.Join(data, "compose.json"), []byte(`{"name":"shop","services":{"app":{"image":"nginx"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a := startAgent(t, s, s.invite(t, host), data)
	app := appContainer("fast")
	app.Config.Labels["com.docker.compose.service"] = "app"
	app.Config.Labels["com.docker.compose.project.working_dir"] = filepath.Join(s.stacksDir, "shop")
	a.docker.setContainer(app)

	id := s.deployWhenReady(t, agents.DeployRequest{Host: host, Stack: "shop", Commit: commit, Actor: "rosdock-user"})
	eventually(t, "the deploy watches", func() bool {
		v, err := s.reg.Job(context.Background(), id)
		return err == nil && v.Watching
	})
	a.stop()
	if status, code := s.jobEnd(t, id); status != protocol.JobSucceeded {
		t.Fatalf("deploy that watched when the agent stopped: %s %s\n%s", status, code, a.log.String())
	}
	v, err := s.reg.Job(context.Background(), id)
	if err != nil || v.Watching || v.Data == nil || v.Data.Watch == nil {
		t.Fatalf("job: %+v %v", v, err)
	}
	if w := v.Data.Watch; !w.Incomplete || w.Result == protocol.WatchClean || len(w.Services) != 1 || w.Services[0].Service != "app" {
		t.Errorf("watch: %+v", w)
	}
	if last, _, err := s.reg.LastDeploy(context.Background(), host, "shop"); err != nil || last != commit {
		t.Errorf("last deploy: %q %v", last, err)
	}
}
