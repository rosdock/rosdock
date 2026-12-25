package agents

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/hostrun"
	"github.com/rosdock/rosdock/internal/protocol"
)

// The server's own host (architecture 3, ROSDOCK_CORE_HOST_NAME): the server collects it
// and runs its jobs in-process, with the code of the agent (package hostrun) and without
// network. What it collects is kept like the state of an agent, in memory and in
// host_snapshots; its jobs are recorded in the jobs table like those of agents.

// newLocal sets up the own host. Called by New.
func (r *Registry) newLocal() {
	r.local = &agent{name: r.o.HostName, version: r.o.Version, platform: hostrun.Platform()}
	r.collector = hostrun.NewCollector(hostrun.Options{
		Docker: r.o.Docker, Log: r.localLog(), Deliver: r.deliverLocal, DockerStatus: r.localDocker, Now: r.o.Now,
		Unchanged: r.unchangedLocal,
	})
	r.localSlots = make(chan struct{}, hostrun.MaxRunningJobs)
	if r.o.Metrics != nil {
		// Measured with the code of the agent, and stored at once: the server needs no buffer.
		r.metrics = hostrun.NewMetrics(hostrun.MetricsOptions{
			Docker: r.o.Docker, Log: r.localLog(), Now: r.o.Now, Disk: r.collector.DockerDisk,
			Keep: func(rec protocol.MetricsRecord) (bool, error) {
				_, err := r.o.Metrics.Add(r.stopCtx, r.o.HostName, []protocol.MetricsRecord{rec})
				return false, err
			},
		})
	}
}

func (r *Registry) localLog() *slog.Logger {
	return r.o.Log.With("agent", r.o.HostName)
}

// RunLocal collects the server's own host until ctx ends. Without Options.Docker it
// returns at once. The settings are those of the repository at the start; the caller
// loads them first (ReloadConfig), so that the first state is hidden by its patterns.
func (r *Registry) RunLocal(ctx context.Context) {
	if r.collector == nil {
		return
	}
	r.collector.SetSettings(r.Settings(r.local.name))
	if r.metrics == nil {
		r.collector.Run(ctx)
		return
	}
	r.metrics.SetInterval(r.o.MetricsInterval)
	var wg sync.WaitGroup
	wg.Go(func() { r.metrics.Run(ctx) })
	r.collector.Run(ctx)
	wg.Wait()
}

// deliverLocal takes a state of the own host, as ServeState takes one of an agent.
func (r *Registry) deliverLocal(ctx context.Context, s protocol.State) (bool, error) {
	if err := s.Check(); err != nil {
		return false, err
	}
	collected, _ := protocol.ParseTime(s.Collected)
	r.mu.Lock()
	applied, resync, changes := r.applyState(r.local, s, collected)
	r.mu.Unlock()
	if applied {
		r.recordHistory(ctx, r.local.name, changes)
		r.changed(r.local.name)
	}
	return resync, nil
}

// unchangedLocal takes a read of the own host that found nothing changed, as ServePoll takes
// the time of such a read from an agent.
func (r *Registry) unchangedLocal(epoch string, seq uint64, at time.Time) {
	r.mu.Lock()
	fresh := r.stillTrue(r.local, epoch, seq, at)
	name := r.local.name
	r.mu.Unlock()
	if fresh {
		r.freshened(name)
	}
}

// localDocker records whether the Docker of the own host can be read.
func (r *Registry) localDocker(ok bool) {
	r.mu.Lock()
	a := r.local
	changed := !a.dockerKnown || a.dockerOK != ok
	a.dockerOK, a.dockerKnown = ok, true
	r.mu.Unlock()
	if changed {
		r.changed(a.name)
	}
}

// host returns the agent or the own host of that name; nil if there is none. Callers hold
// r.mu.
func (r *Registry) host(name string) *agent {
	if r.local != nil && name == r.local.name {
		return r.local
	}
	return r.byName[name]
}

// startLocal runs a job of the own host in-process. Callers hold r.mu; it reports false
// once the registry is closed.
func (r *Registry) startLocal(j *job) bool {
	if r.closed {
		return false
	}
	r.jobs[j.desc.ID] = j
	r.localJobs.Go(func() { r.runLocal(j) })
	return true
}

// runLocal runs j with the code of the agent. A job that is still running when the server
// stops stays open in the database; the next start ends it with server.restarted.
func (r *Registry) runLocal(j *job) {
	ctx, cancel := context.WithDeadline(r.stopCtx, j.desc.ExpiresAt())
	defer cancel()
	select {
	case r.localSlots <- struct{}{}:
	case <-ctx.Done():
		return // expired (expireJobs and wait end it) or stopped (the next start ends it)
	}
	// A deploy that only watches gives its place back early (D-187), once.
	free := sync.OnceFunc(func() { <-r.localSlots })
	defer free()
	res, ok := hostrun.Check(j.desc, r.o.Now())
	if ok {
		_, rules := r.collector.Current()
		h := hostrun.Host{Docker: r.o.Docker, Rules: rules, StacksDir: r.o.StacksDir, Log: r.localLog()}
		if r.o.Data != nil && r.o.DataPath != "" {
			h.Link, h.Data, h.DataPath, h.DockerHost, h.Busy, h.Idle = localLink{r}, r.o.Data, r.o.DataPath, r.o.DockerHost, &r.localBusy, free
		}
		res = hostrun.Run(ctx, h, j.desc)
	}
	if r.stopCtx.Err() != nil {
		return
	}
	r.finish(context.Background(), j, res)
}

// localLink hands the jobs of the own host their files and takes their log, in-process, as
// the endpoints do for an agent (architecture 5.9, 5.12).
type localLink struct{ r *Registry }

func (l localLink) Payload(ctx context.Context, id string) (protocol.Payload, error) {
	j, code := l.r.openJobFor(l.r.o.HostName, id)
	if code != "" {
		return protocol.Payload{}, errors.New("agents: " + code)
	}
	return l.r.payloadFor(ctx, j)
}

func (l localLink) Log(_ context.Context, m protocol.JobLog) error {
	if err := m.Check(); err != nil {
		return err
	}
	j, code := l.r.openJobFor(l.r.o.HostName, m.Job)
	if code != "" {
		return errors.New("agents: " + code)
	}
	return l.r.appendLog(j, m)
}
