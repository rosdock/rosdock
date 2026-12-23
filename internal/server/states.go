package server

import (
	"context"
	"log/slog"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/metricsdb"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/routes"
)

// The states of the containers over time (D-174): every minute the server counts from the
// state it has how many containers of each host are in the seven states. The server counts,
// not the agent, because only it knows "sleeping", from the routes (D-114, D-123). A host
// that cannot be reached, or whose Docker does not answer, has no count: its time stays a
// gap.

// countStates counts the states of the containers of every host the server is in contact with.
func countStates(hosts []agents.HostState, rc *routes.Cache, cfg *rosdockyml.Config) map[string]metricsdb.States {
	out := map[string]metricsdb.States{}
	for _, hs := range hosts {
		if hs.Objects == nil || (hs.Info.Reach != agents.Connected && hs.Info.Reach != agents.Delayed) {
			continue
		}
		var sleeping func(string) bool
		if rc != nil {
			// A set: a host can have 10,000 containers, and as many of them behind Sablier.
			sablier := map[string]bool{}
			for _, name := range rc.Get(hs.Info.Name, hs.Objects, cfg).Sablier {
				sablier[name] = true
			}
			sleeping = func(name string) bool { return sablier[name] }
		}
		out[hs.Info.Name] = metricsdb.CountStates(hs.Objects, sleeping)
	}
	return out
}

// runStates counts and stores the states at the start of every minute until ctx ends.
func runStates(ctx context.Context, reg *agents.Registry, rc *routes.Cache, store *metricsdb.Store, log *slog.Logger) {
	log = log.With(logx.KeyArea, "metrics")
	failing := false
	for {
		now := time.Now()
		t := time.NewTimer(now.Truncate(time.Minute).Add(time.Minute).Sub(now))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case at := <-t.C:
			err := store.AddStates(ctx, at, countStates(reg.Hosts(), rc, reg.Config()))
			switch {
			case err != nil && ctx.Err() == nil && !failing:
				log.Error("cannot store the states of the containers; check the data directory", "err", err)
				failing = true
			case err == nil && failing:
				log.Info("the states of the containers are stored again")
				failing = false
			}
		}
	}
}
