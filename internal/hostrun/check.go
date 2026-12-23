package hostrun

import (
	"context"
	"encoding/json/v2"
	"errors"
	"path"
	"strings"

	"github.com/rosdock/rosdock/internal/compose"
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
	mask := secretMask(secretsOf(pl))
	if err := compose.CheckRefs(filesOf(pl), pl.ComposeFiles); err != nil {
		var re *compose.RefError
		msg := err.Error()
		if errors.As(err, &re) {
			msg = re.Error()
		}
		res.Status = protocol.JobSucceeded
		res.Data, _ = json.Marshal(protocol.CheckData{Error: redact.Cut(protocol.CleanLog([]byte(msg)), protocol.MaxCheckError)}, json.Deterministic(true))
		return res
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
	abs := path.Join(h.DataPath, folder)
	cr, err := h.runner(run).Run(ctx, compose.Call{Dir: abs, Files: composeList(pl), Args: []string{"config", "--format", "json"},
		Timeout: compose.CheckTimeout, MaxOutput: 8 << 20})
	var data protocol.CheckData
	if err != nil {
		if cr.ExitCode < 0 {
			h.Log.Warn("Compose could not run for a check", logx.KeyArea, "jobs", "job", j.ID, "err", err)
			return failed(res, protocol.ResultCheckFailed, nil, nil)
		}
		rules := h.Rules
		if rules == nil {
			rules = redact.Default()
		}
		data.Error = strings.ReplaceAll(configError(cr, err, mask, rules), abs, path.Join(h.StacksDir, j.Stack))
	} else {
		var root *safefs.Dir
		if r, err := safefs.Open(h.StacksDir); err == nil {
			root = r
			defer r.Close()
		}
		_, access, err := compose.Parse(cr.Stdout, abs, path.Join(h.StacksDir, j.Stack), linkCheck(root, j.Stack))
		if err != nil {
			data.Error = redact.Cut(protocol.CleanLog([]byte(err.Error())), protocol.MaxCheckError)
		} else {
			data.Access = access
		}
	}
	res.Status = protocol.JobSucceeded
	res.Data, _ = json.Marshal(data, json.Deterministic(true))
	return res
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
