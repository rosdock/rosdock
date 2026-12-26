package hostrun

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/moby/moby/api/types/container"

	"github.com/rosdock/rosdock/internal/compose"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/safefs"
)

// Codes of a refused stack.remove (D-189).
const (
	// ResultRemoveAmbiguous: containers of more than one project run from the folder of the
	// stack, so that rosdock cannot tell which to take down.
	ResultRemoveAmbiguous = "remove.ambiguous"
	// ResultRemoveSelf: the project holds the container of rosdock itself.
	ResultRemoveSelf = "remove.self"
	// ResultRemoveProjectInvalid: containers in the folder of the stack carry a project name
	// that Compose does not take.
	ResultRemoveProjectInvalid = "remove.project_invalid"
	// ResultRemoveVolumesUnsure: --volumes was asked for, but neither a container in the folder
	// nor a deploy of rosdock ties the project to it: the volumes of that name may be another's.
	ResultRemoveVolumesUnsure = "remove.volumes_unsure"
)

// remove takes a stack down and deletes the files rosdock wrote for it (D-189): `docker
// compose down` for its project, with --volumes only when the job says so, then the files of
// the manifest that are unchanged since, the folders that are empty then, and the manifest.
// Everything else in the folder stays: data folders, files a person put there, changed files.
func remove(ctx context.Context, h Host, j protocol.Job) protocol.JobResult {
	res := protocol.JobResult{Job: j.ID}
	var p protocol.RemoveParams
	if names.Stack(j.Stack) != nil || j.DecodeParams(&p) != nil {
		res.Status, res.Code = protocol.JobRejected, protocol.ResultParamsInvalid
		return res
	}
	// A deploy of the stack that only watches its services ends for this one (D-187).
	if !h.Busy.endWatch(ctx, j.Stack, watchEndWait) {
		return failed(res, ResultStackBusy, nil, nil)
	}
	defer h.Busy.release(j.Stack)
	if st := DeployState(h.StacksDir); st != protocol.DeployReady {
		return failed(res, protocol.ResultStacksDir, map[string]string{"problem": st}, nil)
	}
	root, err := safefs.Open(h.StacksDir)
	if err != nil {
		return failed(res, protocol.ResultStacksDir, map[string]string{"problem": protocol.DeployNoDir}, nil)
	}
	defer root.Close()
	run, done, err := h.runFolder(j)
	if err != nil {
		h.Log.Error("the working folder of a job cannot be created; check the data directory", logx.KeyArea, "jobs", "job", j.ID, "err", err)
		return failed(res, protocol.ResultWriteFailed, map[string]string{"path": RunDir}, nil)
	}
	defer done()
	log := newJobLog(ctx, h.Link, j.ID, h.Log, nil)
	defer log.Close()

	dir := path.Join(h.StacksDir, j.Stack)
	man, err := loadManifest(h.Data, j.Stack)
	if err != nil {
		h.Log.Error("the manifest of a stack cannot be read; check the data directory", logx.KeyArea, "jobs", "stack", j.Stack, "err", err)
		return failed(res, protocol.ResultWriteFailed, map[string]string{"path": manifestName(j.Stack)}, nil)
	}
	all, err := h.Docker.Containers(ctx)
	if err != nil {
		log.Line("Not removed: Docker could not be asked for the containers")
		return failed(res, protocol.ResultStepFailed, map[string]string{"step": protocol.StepDown, "exit_code": "-1"}, nil)
	}
	project, tied, code := removeProject(all, dir, j.Stack, man.Project, ownContainer())
	data := protocol.RemoveData{Project: project}
	switch code {
	case ResultRemoveAmbiguous:
		log.Line("Not removed: containers of more than one Compose project run from the folder %s", dir)
		return failed(res, code, nil, nil)
	case ResultRemoveProjectInvalid:
		log.Line("Not removed: containers in the folder %s carry a project name that Docker Compose does not take", dir)
		return failed(res, code, nil, nil)
	case protocol.ResultProjectForeign:
		log.Line("Not removed: the project name %s belongs to containers of another folder", project)
		return failed(res, code, map[string]string{"name": project}, nil)
	case ResultRemoveSelf:
		log.Line("Not removed: the project %s holds the container of rosdock itself", project)
		return failed(res, code, map[string]string{"name": project}, nil)
	}

	if p.Volumes && !tied {
		log.Line("Not removed: no container of %s runs from its folder, and rosdock did not deploy it there; whose volumes the project name %s has is not sure", j.Stack, project)
		return failed(res, ResultRemoveVolumesUnsure, nil, nil)
	}

	// Take the project down. Compose finds its containers, networks and, with --volumes, its
	// volumes by their labels, without the files: they may be gone or changed on the host. The
	// working folder of the job is empty, so that no Compose file of another place counts.
	args := []string{"down", "--remove-orphans"}
	if p.Volumes {
		args = append(args, "--volumes")
		log.Line("Removing %s: the services, its networks and its volumes (project %s)", j.Stack, project)
	} else {
		log.Line("Removing %s: the services and its networks; the volumes stay (project %s)", j.Stack, project)
	}
	log.Line("Step 1 of 2: docker compose down")
	runner := h.runner(run)
	r, err := runner.Run(ctx, compose.Call{Dir: path.Join(h.DataPath, run), Project: project, Args: args, Timeout: compose.UpTimeout,
		Live: log.Live, MaxOutput: 64 << 10})
	if err != nil {
		log.Line("The step down failed (exit code %d)", r.ExitCode)
		return failed(res, protocol.ResultStepFailed, map[string]string{"step": protocol.StepDown, "exit_code": strconv.Itoa(r.ExitCode)}, nil)
	}

	// Delete what rosdock wrote and nobody changed since, then the folders left empty.
	log.Line("Step 2 of 2: delete the files rosdock wrote")
	sroot, err := root.Sub(j.Stack)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		data.Folder = true
	case err != nil:
		h.Log.Warn("the folder of a stack cannot be opened to delete its files", logx.KeyArea, "jobs", "stack", j.Stack, "err", err)
		data.Kept = sortedKeys(man.Files)
	default:
		data.Removed, data.Kept = deleteWritten(sroot, man)
		if err := sroot.Close(); err != nil {
			h.Log.Warn("the folder of a stack cannot be closed after deleting its files", logx.KeyArea, "jobs", "stack", j.Stack, "err", err)
		}
		if gone, err := root.RemoveEmptyDir(j.Stack); err == nil && gone {
			data.Folder = true
		}
	}
	if err := h.Data.Remove(manifestName(j.Stack)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		h.Log.Error("cannot delete the manifest of a removed stack; check the data directory", logx.KeyArea, "jobs", "stack", j.Stack, "err", err)
	}
	if len(data.Kept) > 0 {
		log.Line("Left on the host, as they changed since rosdock wrote them: %s", strings.Join(data.Kept, ", "))
	}
	if data.Folder {
		log.Line("Removed: %d files, the folder of the stack is gone", data.Removed)
	} else {
		log.Line("Removed: %d files; the folder of the stack stays with what else is in it, such as data", data.Removed)
	}
	h.Log.Info("stack removed", logx.KeyArea, "jobs", "job", j.ID, "stack", j.Stack, "project", project, "volumes", p.Volumes)
	res.Status = protocol.JobSucceeded
	if raw, err := protocol.EncodeParams(data); err == nil {
		res.Data = raw
	}
	return res
}

// removeProject returns the Compose project of the stack in dir: that of the containers that
// run from dir, else the one the manifest names, else the name of the stack. tied reports
// whether a container or a deploy of rosdock ties the project to dir. code is set when the
// stack must not be taken down: containers of two projects run from dir, theirs is no valid
// name, the project has containers of another folder, or it holds self, the container of
// rosdock itself.
func removeProject(all []container.Summary, dir, stack, noted, self string) (project string, tied bool, code string) {
	var seen []string
	for _, c := range all {
		if wd := c.Labels[labelWorkingDir]; wd != "" && path.Clean(wd) == dir {
			if p := c.Labels[labelProject]; p != "" && !slices.Contains(seen, p) {
				seen = append(seen, p)
			}
		}
	}
	switch {
	case len(seen) > 1:
		return "", false, ResultRemoveAmbiguous
	case len(seen) == 1:
		project, tied = seen[0], true
	case noted != "":
		project, tied = noted, true
	default:
		project = stack
	}
	if !protocol.ValidProject(project) {
		return "", false, ResultRemoveProjectInvalid
	}
	for _, c := range all {
		if c.Labels[labelProject] != project {
			continue
		}
		if wd := c.Labels[labelWorkingDir]; wd == "" || path.Clean(wd) != dir {
			return project, false, protocol.ResultProjectForeign
		}
		if self != "" && strings.HasPrefix(c.ID, self) {
			return project, false, ResultRemoveSelf
		}
	}
	return project, tied, ""
}

// ownContainer returns the ID, or its start, of the container rosdock runs in: Docker mounts
// the files hostname, hosts and resolv.conf of the container from its folder, named by the
// ID. Without them it is the host name, which Docker sets to the short ID unless the Compose
// file gives another one; outside a container it is the name of the machine, which no
// container ID starts with.
func ownContainer() string {
	if b, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
		if id := containerOfMounts(string(b)); id != "" {
			return id
		}
	}
	h, err := os.Hostname()
	if err != nil || len(h) != 12 || strings.Trim(h, "0123456789abcdef") != "" {
		return ""
	}
	return h
}

// deleteWritten deletes the files of the manifest that are unchanged since rosdock wrote them,
// then the folders they were in, from the deepest, as far as they are empty.
func deleteWritten(sroot *safefs.Dir, man Manifest) (removed int, kept []string) {
	dirs := map[string]bool{}
	for _, p := range sortedKeys(man.Files) {
		sum, _, err := sroot.Sum(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil || sum != man.Files[p].SHA256:
			kept = append(kept, p)
			continue
		default:
			if err := sroot.Remove(p); err != nil {
				kept = append(kept, p)
				continue
			}
			removed++
		}
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	order := sortedKeys(dirs)
	slices.SortFunc(order, func(a, b string) int { return strings.Count(b, "/") - strings.Count(a, "/") })
	for _, d := range order {
		_, _ = sroot.RemoveEmptyDir(d)
	}
	return removed, kept
}

// containerOfMounts returns the container ID in the mounts of /proc/self/mountinfo: the folder
// containers/<ID>/ of Docker, from which it mounts hostname, hosts and resolv.conf.
func containerOfMounts(mountinfo string) string {
	for line := range strings.Lines(mountinfo) {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		parts := strings.Split(f[3], "/")
		for i := 0; i+2 < len(parts); i++ {
			switch parts[i+2] {
			case "hostname", "hosts", "resolv.conf":
			default:
				continue
			}
			if id := parts[i+1]; parts[i] == "containers" && len(id) == 64 && strings.Trim(id, "0123456789abcdef") == "" {
				return id
			}
		}
	}
	return ""
}
