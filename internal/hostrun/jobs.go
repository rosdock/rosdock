package hostrun

import (
	"context"
	"encoding/json/v2"
	"log/slog"
	"time"

	"github.com/rosdock/rosdock/internal/collect"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/redact"
)

// MaxRunningJobs bounds the jobs that run at once on one host.
const MaxRunningJobs = 4

// revealTimeout bounds the reading of one container for a reveal.
const revealTimeout = 30 * time.Second

// maxRevealData is the largest encoded data of a reveal: job.result with room for the
// envelope.
const maxRevealData = protocol.MaxJobResult - 64<<10

// Check returns the result of a job that must not run: one that expired, or of a kind or
// class this host does not know. ok reports that the job may run.
func Check(j protocol.Job, now time.Time) (res protocol.JobResult, ok bool) {
	res.Job = j.ID
	switch {
	case !now.Before(j.ExpiresAt()):
		res.Status, res.Code = protocol.JobRejected, protocol.ResultExpired
	case j.Kind == protocol.KindReveal && j.Class == protocol.ClassDirect:
		return res, true
	default:
		res.Status, res.Code = protocol.JobRejected, protocol.ResultKindUnknown
	}
	return res, false
}

// Run runs a job that Check let pass. rules are those of the host's settings; nil means
// the built-in ones.
func Run(ctx context.Context, d collect.Docker, rules *redact.Rules, j protocol.Job, log *slog.Logger) protocol.JobResult {
	if j.Kind == protocol.KindReveal {
		return reveal(ctx, d, rules, j, log)
	}
	return protocol.JobResult{Job: j.ID, Status: protocol.JobRejected, Code: protocol.ResultKindUnknown}
}

// reveal reads hidden values of one container again (architecture 5.12). The plaintext
// stays in memory and goes only into the result; it is never logged.
func reveal(ctx context.Context, d collect.Docker, rules *redact.Rules, j protocol.Job, log *slog.Logger) protocol.JobResult {
	res := protocol.JobResult{Job: j.ID}
	var p protocol.RevealParams
	if j.DecodeParams(&p) != nil || p.Check() != nil {
		res.Status, res.Code = protocol.JobRejected, protocol.ResultParamsInvalid
		return res
	}
	if rules == nil {
		rules = redact.Default()
	}
	rctx, cancel := context.WithTimeout(ctx, revealTimeout)
	data, code := collect.Reveal(rctx, d, rules, p)
	cancel()
	if code != "" {
		res.Status, res.Code = protocol.JobFailed, code
		return res
	}
	b, err := json.Marshal(data, json.Deterministic(true))
	if err != nil || len(b) > maxRevealData {
		// Escaping can make the encoded values much larger than their bytes.
		res.Status, res.Code = protocol.JobFailed, protocol.ResultTooLarge
		return res
	}
	res.Status, res.Data = protocol.JobSucceeded, b
	log.Info("values revealed", logx.KeyArea, "jobs", "job", j.ID, "container", p.Container[:12], "count", len(data.Values))
	return res
}
