// Package hostrun is what rosdock does on one Docker host (architecture 3, 4): the
// collector, which reads the state from Docker and delivers it, and the jobs that run
// there. The agent delivers over its connection to the server; the server uses the same
// code for its own host (ROSDOCK_CORE_HOST_NAME), in-process and without network.
package hostrun

import (
	"context"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/events"

	"github.com/rosdock/rosdock/internal/collect"
	"github.com/rosdock/rosdock/internal/dockerapi"
)

// Docker is the part of the Docker client a host needs: read calls only (prompt 6.18).
type Docker interface {
	collect.Docker
	DiskUsage(ctx context.Context) (dockerapi.DiskUsage, error)
	Events(ctx context.Context) (<-chan events.Message, <-chan error)
	Stats(ctx context.Context, id string) (container.StatsResponse, error)
}

// Platform is the platform of this build, as in linux/arm/v7 (prompt 4.1).
func Platform() string {
	p := runtime.GOOS + "/" + runtime.GOARCH
	if runtime.GOARCH != "arm" {
		return p
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "GOARM" && s.Value != "" {
				return p + "/v" + strings.SplitN(s.Value, ",", 2)[0]
			}
		}
	}
	return p + "/v7"
}
