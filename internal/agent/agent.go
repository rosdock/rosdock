// Package agent runs rosdock-agent. In stage A1 its main loop checks that Docker answers
// and writes the heartbeat for the container health check (architecture D-33).
package agent

import (
	"context"
	"log/slog"
	"time"

	"github.com/rosdock/rosdock/internal/agent/health"
	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/dockerapi"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/safefs"
	"github.com/rosdock/rosdock/internal/version"
)

// Timing of the main loop.
const (
	Interval    = 30 * time.Second
	PingTimeout = 10 * time.Second
)

// Pinger is the part of the Docker client the loop needs.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Run runs the agent until ctx ends. Errors are logged here; the caller only exits.
func Run(ctx context.Context, cfg *config.Config, log *slog.Logger) error {
	dir, err := safefs.PrivateDir(health.Dir())
	if err != nil {
		log.Error("cannot create the state directory; mount a writable tmpfs at /tmp", logx.KeyArea, "core", "err", err)
		return err
	}
	defer dir.Close()
	socket := cfg.String(config.DockerHostURL)
	docker, err := dockerapi.New(socket)
	if err != nil {
		log.Error("cannot set up the Docker client; check ROSDOCK_DOCKER_HOST_URL", logx.KeyArea, "docker", "err", err)
		return err
	}
	defer docker.Close()
	logx.Start(log, "rosdock-agent started",
		logx.KeyArea, "core",
		"version", version.Version,
		"commit", version.Commit,
		"docker", socket,
		"log_level", cfg.String(config.LogLevel),
	)
	Loop(ctx, log, docker, dir, time.Now, Interval)
	log.Info("rosdock-agent stopping", logx.KeyArea, "core")
	return nil
}

// Loop pings Docker every interval and writes the heartbeat, until ctx ends.
func Loop(ctx context.Context, log *slog.Logger, docker Pinger, dir *safefs.Dir, now func() time.Time, interval time.Duration) {
	dlog := log.With(logx.KeyArea, "docker")
	hlog := log.With(logx.KeyArea, "health")
	t := time.NewTicker(interval)
	defer t.Stop()
	dockerOK := true // the first failure is an error, the first success says nothing
	for {
		start := now()
		pctx, cancel := context.WithTimeout(ctx, PingTimeout)
		err := docker.Ping(pctx)
		cancel()
		if ctx.Err() != nil {
			return
		}
		switch {
		case err != nil:
			dlog.Error("Docker does not answer; check that the Docker socket is mounted and the daemon runs", "err", err)
		case !dockerOK:
			dlog.Info("Docker answers again")
		default:
			dlog.Debug("Docker answers", "duration", now().Sub(start))
		}
		dockerOK = err == nil
		if err := health.Write(dir, health.Heartbeat{Time: now(), DockerOK: dockerOK}); err != nil {
			hlog.Error("cannot write the heartbeat; check that /tmp is a writable tmpfs", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Healthcheck reports whether the agent in this container is healthy.
func Healthcheck(now time.Time) error {
	dir, err := safefs.PrivateDir(health.Dir())
	if err != nil {
		return err
	}
	defer dir.Close()
	return health.Check(dir, now)
}
