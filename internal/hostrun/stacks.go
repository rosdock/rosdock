package hostrun

import (
	"context"
	"encoding/json/v2"
	"strings"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/stackfiles"
)

// containersOf lists what Docker tells about the containers of the stacks. Without Docker nobody
// knows which directories hold data, so the jobs then read nothing and fail.
func containersOf(ctx context.Context, h Host) ([]stackfiles.Container, error) {
	dctx, cancel := context.WithTimeout(ctx, revealTimeout)
	defer cancel()
	list, err := h.Docker.Containers(dctx)
	if err != nil {
		return nil, err
	}
	out := make([]stackfiles.Container, 0, len(list))
	for _, c := range list {
		x := stackfiles.Container{Labels: c.Labels}
		for _, m := range c.Mounts {
			if m.Type == "bind" {
				x.Binds = append(x.Binds, m.Source)
				// Where Compose mounts the files under secrets.
				if strings.HasPrefix(m.Destination+"/", "/run/secrets/") {
					x.Secrets = append(x.Secrets, m.Source)
				}
			}
		}
		out = append(out, x)
	}
	return out, nil
}

// adoptScan lists the files of the stacks of this host (architecture D-150).
func adoptScan(ctx context.Context, h Host, j protocol.Job) protocol.JobResult {
	var p protocol.AdoptScanParams
	if j.DecodeParams(&p) != nil {
		return protocol.JobResult{Job: j.ID, Status: protocol.JobRejected, Code: protocol.ResultParamsInvalid}
	}
	containers, err := containersOf(ctx, h)
	if err != nil {
		return protocol.JobResult{Job: j.ID, Status: protocol.JobFailed, Code: protocol.ResultDocker}
	}
	// An answer after the job expired helps nobody; a cut one before does.
	sctx, cancel := context.WithTimeout(ctx, protocol.DirectJobExpiry/2)
	defer cancel()
	scan := stackfiles.Scan(sctx, h.StacksDir, containers)
	for {
		b, err := json.Marshal(scan, json.Deterministic(true))
		if err == nil && len(b) <= maxRevealData {
			h.Log.Debug("stacks scanned", logx.KeyArea, "jobs", "job", j.ID, "count", len(scan.Stacks), "problem", scan.Problem)
			return protocol.JobResult{Job: j.ID, Status: protocol.JobSucceeded, Data: b}
		}
		if err != nil || len(scan.Stacks) == 0 {
			return protocol.JobResult{Job: j.ID, Status: protocol.JobFailed, Code: protocol.ResultReadLimit}
		}
		scan.Stacks, scan.Truncated = scan.Stacks[:len(scan.Stacks)*3/4], true
	}
}

// adoptRead returns the contents of files of one stack. They stay in memory and are never
// logged, as they may hold secrets that their owner did not move out.
func adoptRead(ctx context.Context, h Host, j protocol.Job) protocol.JobResult {
	var p protocol.AdoptReadParams
	if j.DecodeParams(&p) != nil || p.Check() != nil {
		return protocol.JobResult{Job: j.ID, Status: protocol.JobRejected, Code: protocol.ResultParamsInvalid}
	}
	containers, err := containersOf(ctx, h)
	if err != nil {
		return protocol.JobResult{Job: j.ID, Status: protocol.JobFailed, Code: protocol.ResultDocker}
	}
	data, code := stackfiles.Read(ctx, h.StacksDir, p, containers)
	if code != "" {
		return protocol.JobResult{Job: j.ID, Status: protocol.JobFailed, Code: code}
	}
	b, err := json.Marshal(data, json.Deterministic(true))
	if err != nil || len(b) > maxRevealData {
		return protocol.JobResult{Job: j.ID, Status: protocol.JobFailed, Code: protocol.ResultReadLimit}
	}
	h.Log.Info("files of a stack read for the takeover or a comparison", logx.KeyArea, "jobs", "job", j.ID, "stack", p.Stack, "count", len(data.Files))
	return protocol.JobResult{Job: j.ID, Status: protocol.JobSucceeded, Data: b}
}
