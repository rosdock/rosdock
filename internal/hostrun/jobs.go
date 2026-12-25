package hostrun

import (
	"context"
	"encoding/json/v2"
	"log/slog"
	"time"

	"github.com/rosdock/rosdock/internal/collect"
	"github.com/rosdock/rosdock/internal/dnsq"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/redact"
	"github.com/rosdock/rosdock/internal/safefs"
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
	case j.Class == protocol.ClassDirect && (j.Kind == protocol.KindReveal || j.Kind == protocol.KindAdoptScan || j.Kind == protocol.KindAdoptRead ||
		j.Kind == protocol.KindDNSLookup || j.Kind == protocol.KindStackCheck),
		j.Class == protocol.ClassQueued && (j.Kind == protocol.KindStackDeploy || j.Kind == protocol.KindStackRemove):
		return res, true
	default:
		res.Status, res.Code = protocol.JobRejected, protocol.ResultKindUnknown
	}
	return res, false
}

// Host is what the jobs of a host work with.
type Host struct {
	Docker    collect.Docker
	Rules     *redact.Rules // those of the host's settings; nil means the built-in ones
	StacksDir string        // ROSDOCK_DOCKER_STACKS_DIR
	Log       *slog.Logger
	// Resolv names the DNS server of the system for dns.lookup; /etc/resolv.conf if "".
	Resolv string
	// Query asks a DNS server for dns.lookup; dnsq.Query if nil.
	Query dnsq.QueryFunc
	// Deploying and checking (B2): the link to the server, the data directory (open and its
	// path, for the manifests and the checks), the address of Docker for Compose and the stacks
	// with a job running. Without them a host takes no stack.deploy or stack.check.
	Link       Link
	Data       *safefs.Dir
	DataPath   string
	DockerHost string
	ComposeCLI string // compose.DockerCLI if ""
	Busy       *Busy
	// Idle, if set, is called once when a deploy only watches its services (D-187): the agent
	// frees the place of the job for others then.
	Idle func()
}

// Run runs a job that Check let pass.
func Run(ctx context.Context, h Host, j protocol.Job) protocol.JobResult {
	switch j.Kind {
	case protocol.KindReveal:
		return reveal(ctx, h.Docker, h.Rules, j, h.Log)
	case protocol.KindAdoptScan:
		return adoptScan(ctx, h, j)
	case protocol.KindAdoptRead:
		return adoptRead(ctx, h, j)
	case protocol.KindDNSLookup:
		return dnsLookup(ctx, h, j)
	case protocol.KindStackDeploy, protocol.KindStackCheck, protocol.KindStackRemove:
		if !h.canDeploy() {
			break
		}
		switch j.Kind {
		case protocol.KindStackCheck:
			return check(ctx, h, j)
		case protocol.KindStackRemove:
			return remove(ctx, h, j)
		}
		return deploy(ctx, h, j)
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
