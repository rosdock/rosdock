package server

import (
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/metricsdb"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// D-174: only a host the server is in contact with and whose state it has has a count; the
// time of the others stays a gap.
func TestCountStates(t *testing.T) {
	objs := &protocol.StateObjects{Containers: []protocol.Container{{Name: "web", State: "running"}, {Name: "job", State: "exited", ExitCode: 1}}}
	host := func(name string, reach agents.Reach, o *protocol.StateObjects) agents.HostState {
		return agents.HostState{Info: agents.HostInfo{Name: name, Reach: reach}, Objects: o}
	}
	got := countStates([]agents.HostState{
		host("nas", agents.Connected, objs), host("pi", agents.Delayed, objs), host("old", agents.Unreachable, objs),
		host("nodocker", agents.DockerMissing, objs), host("new", agents.Connected, nil),
	}, nil, rosdockyml.Empty())
	want := metricsdb.States{Running: 1, Failed: 1}
	if len(got) != 2 || got["nas"] != want || got["pi"] != want {
		t.Fatalf("%+v", got)
	}
}
