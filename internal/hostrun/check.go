package hostrun

import (
	"context"
	"encoding/json/v2"
	"path"
	"slices"
	"strings"

	"github.com/rosdock/rosdock/internal/compose"
	"github.com/rosdock/rosdock/internal/execx"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/redact"
	"github.com/rosdock/rosdock/internal/safefs"
)

// check runs stack.check (D-183): `compose config` on the files of a state that is not saved
// yet, in a folder of the host's own below its data directory, so that the variables resolve
// as at a real deploy. It answers with the error, if any, and the access to the host the
// services would get, never with the resolved file, which holds the values.
func check(ctx context.Context, h Host, j protocol.Job) protocol.JobResult {
	res := protocol.JobResult{Job: j.ID}
	var p protocol.CheckParams
	if names.Stack(j.Stack) != nil || j.DecodeParams(&p) != nil {
		res.Status, res.Code = protocol.JobRejected, protocol.ResultParamsInvalid
		return res
	}
	pl, ok := fetchPayload(ctx, h, j, "")
	if !ok {
		return failed(res, protocol.ResultPayload, nil, nil)
	}
	values := secretValues(secretsOf(pl))
	mask := maskOf(values)
	rules := h.Rules
	if rules == nil {
		rules = redact.Default()
	}
	answer := func(data protocol.CheckData) protocol.JobResult {
		res.Status = protocol.JobSucceeded
		res.Data, _ = json.Marshal(data, json.Deterministic(true))
		return res
	}
	refused := func(err error) protocol.JobResult {
		return answer(protocol.CheckData{Error: configError(execx.Result{}, err, mask, rules)})
	}
	refs, err := compose.CheckRefs(filesOf(pl), pl.ComposeFiles)
	if err == nil {
		if env, ok := filesOf(pl)[".env"]; ok {
			err = compose.CheckEnv(env)
		}
	}
	if err != nil {
		return refused(err)
	}
	run, done, err := h.runFolder(j)
	if err != nil {
		h.Log.Error("the working folder of a job cannot be created; check the data directory", logx.KeyArea, "jobs", "job", j.ID, "err", err)
		return failed(res, protocol.ResultCheckFailed, nil, nil)
	}
	defer done()
	folder := run + "/" + checkStackDir
	if err := writeCheck(h.Data, folder, pl); err != nil {
		h.Log.Warn("the files of a check could not be written; check the data directory", logx.KeyArea, "jobs", "job", j.ID, "err", err)
		return failed(res, protocol.ResultCheckFailed, nil, nil)
	}
	abs, dir := path.Join(h.DataPath, folder), path.Join(h.StacksDir, j.Stack)
	cr, err := h.runner(run).Run(ctx, compose.Call{Dir: abs, Files: composeList(pl), EnvFile: envFileOf(pl, abs),
		Args: []string{"config", "--no-env-resolution", "--format", "json"}, Timeout: compose.CheckTimeout, MaxOutput: 8 << 20})
	if err != nil {
		if cr.ExitCode < 0 {
			h.Log.Warn("Compose could not run for a check", logx.KeyArea, "jobs", "job", j.ID, "err", err)
			return failed(res, protocol.ResultCheckFailed, nil, nil)
		}
		return answer(protocol.CheckData{Error: strings.ReplaceAll(configError(cr, err, mask, rules), abs, dir)})
	}
	_, writable, err := hostState(ctx, h)
	if err != nil {
		return failed(res, protocol.ResultDocker, nil, nil)
	}
	var root *safefs.Dir
	if r, err := safefs.Open(h.StacksDir); err == nil {
		root = r
		defer r.Close()
	}
	model, access, err := compose.Parse(cr.Stdout, abs, dir, linkCheck(root, j.Stack), writable)
	if err != nil {
		return answer(protocol.CheckData{Error: strings.ReplaceAll(configError(execx.Result{}, err, mask, rules), abs, dir)})
	}
	if holdsSecret(values, access, slices.Concat([]string{model.Name}, model.ExternalNetworks, model.ExternalVolumes, model.EnvFiles, model.Writable)...) {
		return answer(protocol.CheckData{Error: valueInPaths})
	}
	if f, why := readChecks(pl, model, refs, dir, existsIn(root, j.Stack)); f != "" {
		return answer(protocol.CheckData{Error: redact.Cut(mask.Replace(f+" "+why), protocol.MaxCheckError)})
	}
	data := protocol.CheckData{Access: access, Project: model.Name}
	// The services tell the server which containers are left over (D-189); more than a check
	// may name, and the server offers nothing to remove, as for an agent from before it.
	if len(model.Services) <= protocol.MaxStackFiles {
		data.Services = sortedKeys(model.Services)
	}
	return answer(data)
}

// writeCheck writes the files of a payload into folder of the data directory: folders 0700,
// files 0600, as some of them are secrets.
func writeCheck(data *safefs.Dir, folder string, pl protocol.Payload) error {
	if err := data.Mkdir(folder, 0o700); err != nil {
		return err
	}
	for _, f := range pl.Files {
		if dir := path.Dir(f.Path); dir != "." {
			parts := strings.Split(dir, "/")
			for i := range parts {
				if err := data.Mkdir(folder+"/"+strings.Join(parts[:i+1], "/"), 0o700); err != nil {
					return err
				}
			}
		}
		if err := data.WriteFile(folder+"/"+f.Path, f.Content, 0o600); err != nil {
			return err
		}
	}
	return nil
}
