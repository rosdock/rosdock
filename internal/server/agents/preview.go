package agents

import (
	"context"
	"path"
	"slices"

	"github.com/rosdock/rosdock/internal/protocol"
)

// Preview is what the dialog Deploy shows before a person decides (D-176, D-179): what Compose
// says of the files at the commit, the access the services would get on the host and what of
// it is new over the last deploy, and the services someone stopped.
type Preview struct {
	Commit string `json:"commit"`
	// LastCommit is the commit last deployed on the host, "" if rosdock never deployed it there:
	// then every access counts as new.
	LastCommit string `json:"last_commit,omitempty"`
	// Error is what Compose said of the files, blacked out; the deploy would fail with it.
	Error  string            `json:"error,omitempty"`
	Access []protocol.Access `json:"access"`
	// Gained is the part of Access that is new: with it, the deploy needs a reconfirmation.
	Gained []protocol.Access `json:"gained"`
	// Stopped are services whose containers someone stopped (D-179): they stay stopped unless
	// the person asks to start them too. Running are those with a running container. Both
	// come from the last state of the host; the host decides again right before up.
	Stopped []string `json:"stopped"`
	Running []string `json:"running"`
	// Orphans are services with a container of the project of the stack on the host that the
	// Compose files at the commit no longer have (D-189): `up --remove-orphans` would remove
	// them. Containers of `compose run` are not among them. Empty when the agent does not name
	// the services of the files (from before it). Stopped and Running then name only services
	// the files have.
	Orphans []string `json:"orphans"`
}

// DeployPreview checks the stack at commit on its host (stack.check, D-183) and compares the
// access with the last deploy there. An empty commit means the commit rosdock took over last.
// code names why there is no answer, as with CheckStack.
func (r *Registry) DeployPreview(ctx context.Context, host, stack, commit, actor string) (*Preview, string, error) {
	if commit == "" {
		if r.canDeploy() {
			commit = r.Config().Commit
		}
		if commit == "" {
			return nil, CodeDeployNoRepository, ErrNoRepository // no repository, or nothing taken over yet
		}
	}
	d, code, err := r.CheckStack(ctx, host, stack, commit, actor)
	if err != nil {
		return nil, code, err
	}
	last, _, err := r.LastDeploy(ctx, host, stack)
	if err != nil {
		return nil, "", err
	}
	access, err := r.accessBase(ctx, host, stack)
	if err != nil {
		return nil, "", err
	}
	p := &Preview{Commit: commit, LastCommit: last, Error: d.Error, Access: d.Access, Gained: protocol.GainedAccess(access, d.Access)}
	if p.Access == nil {
		p.Access = []protocol.Access{}
	}
	if p.Gained == nil {
		p.Gained = []protocol.Access{}
	}
	var seen []string
	p.Stopped, p.Running, seen = r.stoppedServices(host, stack, d.Project)
	p.Orphans = []string{}
	if len(d.Services) > 0 {
		known := func(s string) bool { return slices.Contains(d.Services, s) }
		for _, s := range seen {
			if !known(s) {
				p.Orphans = append(p.Orphans, s)
			}
		}
		// A service the files no longer have is neither started nor kept stopped.
		p.Stopped = slices.DeleteFunc(p.Stopped, func(s string) bool { return !known(s) })
		p.Running = slices.DeleteFunc(p.Running, func(s string) bool { return !known(s) })
	}
	return p, "", nil
}

// Labels Compose gives its containers.
const (
	labelComposeDir     = "com.docker.compose.project.working_dir"
	labelComposeService = "com.docker.compose.service"
	labelComposeProject = "com.docker.compose.project"
	labelComposeOneOff  = "com.docker.compose.oneoff"
)

// stoppedServices returns the services of stack on host, from its last state, whose containers
// all exited as a stop ends them (0, 143, 137; D-179), those with a running container, and all
// services with a container of project that `compose run` did not make (all projects for ""),
// sorted: those `up --remove-orphans` looks at (D-189).
func (r *Registry) stoppedServices(host, stack, project string) (stopped, running, seen []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	stopped, running = []string{}, []string{}
	a := r.host(host)
	if a == nil || a.objects == nil {
		return stopped, running, nil
	}
	dir := ""
	if s := a.stacks.last.Scan; s != nil && s.Dir != "" {
		dir = s.Dir
	} else if a == r.local {
		dir = r.o.StacksDir
	}
	if dir == "" {
		return stopped, running, nil
	}
	dir = path.Join(path.Clean(dir), stack)
	all := map[string]bool{} // service → all its containers stopped
	for i := range a.objects.Containers {
		c := &a.objects.Containers[i]
		svc := c.Labels[labelComposeService]
		if wd := c.Labels[labelComposeDir]; svc == "" || !path.IsAbs(wd) || path.Clean(wd) != dir {
			continue
		}
		byStop := c.State == "exited" && (c.ExitCode == 0 || c.ExitCode == 137 || c.ExitCode == 143)
		if c.State == "running" && !slices.Contains(running, svc) {
			running = append(running, svc)
		}
		if prev, ok := all[svc]; !ok || prev {
			all[svc] = byStop
		}
		if (project == "" || c.Labels[labelComposeProject] == project) && c.Labels[labelComposeOneOff] != "True" && !slices.Contains(seen, svc) {
			seen = append(seen, svc)
		}
	}
	for svc, s := range all {
		if s {
			stopped = append(stopped, svc)
		}
	}
	slices.Sort(stopped)
	slices.Sort(running)
	slices.Sort(seen)
	return stopped, running, seen
}
