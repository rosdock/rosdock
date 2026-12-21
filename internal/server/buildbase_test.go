package server

import (
	"context"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/updates"
)

// D-130: the server reads the base of a self-built image from the commit of the settings in
// effect, and a new commit counts as soon as it is read.
func TestBaseFromRepository(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.bases.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	commit := func(dockerfile string) {
		t.Helper()
		if _, err := p.repo.Commit(ctx, repo.Change{Action: "test", Author: "a", Trigger: "a",
			Build: func(context.Context, *repo.Snapshot) (repo.Edit, error) {
				return repo.Edit{Subject: "test", Write: map[string]repo.File{
					ownHost + "/shop/compose.yaml": {Data: []byte("services: {web: {build: .}}\n")},
					ownHost + "/shop/Dockerfile":   {Data: []byte(dockerfile)},
				}}, nil
			}}); err != nil {
			t.Fatal(err)
		}
		p.agents.ReloadConfig(ctx)
	}
	h := updates.HostImages{Name: ownHost, StacksDir: "/opt/docker", Images: []protocol.Image{},
		Containers: []protocol.Container{{ID: "1", Name: "shop-web-1", Image: "shop-web", Labels: map[string]string{
			"com.docker.compose.service": "web", "com.docker.compose.project.working_dir": "/opt/docker/shop",
			"com.docker.compose.project.config_files": "/opt/docker/shop/compose.yaml"}}}}
	for _, base := range []string{"python:3.13", "alpine:3.22"} {
		commit("FROM " + base + "\n")
		waitFor(t, "the base "+base, func() bool {
			st := p.updates.Statuses(h, p.agents.Config())["1"]
			return st.Base == "docker.io/library/"+base && st.BaseFile == ownHost+"/shop/Dockerfile"
		})
	}
}
