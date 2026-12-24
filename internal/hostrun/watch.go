package hostrun

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/rosdock/rosdock/internal/dockerapi"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/redact"
)

// Watching after `up -d` (D-102, D-187): the host looks at the containers of the services the
// deploy started, every watchEvery, until the time of the payload is over or a new deploy of
// the stack ends it. At the end it reads their logs since the start of `up` and sorts out the
// lines that look like a warning or an error. It only reports; nothing is undone.

// watchEvery is how often watching looks at the containers; a test makes it shorter.
var watchEvery = 5 * time.Second

// watchEndWait bounds how long a new deploy waits for the watching it ends.
const watchEndWait = 30 * time.Second

// watchLogsTimeout bounds the reading of the logs at the end, for all containers together.
const watchLogsTimeout = 30 * time.Second

// The usual patterns of D-102: the words in capitals as most programs write them, Go's panic,
// Python's traceback, and the levels of logfmt and JSON logs.
var (
	usualErrors = []*regexp.Regexp{
		regexp.MustCompile(`\b(ERROR|FATAL|CRITICAL)\b`),
		regexp.MustCompile(`\bpanic:`),
		regexp.MustCompile(`^Traceback \(most recent call last\)`),
		regexp.MustCompile(`(?i)\blevel=(error|fatal|panic|crit|critical)\b`),
		regexp.MustCompile(`(?i)"level"\s*:\s*"(error|fatal|panic|crit|critical)"`),
	}
	usualWarnings = []*regexp.Regexp{
		regexp.MustCompile(`\bWARN(ING)?\b`),
		regexp.MustCompile(`(?i)\blevel=warn(ing)?\b`),
		regexp.MustCompile(`(?i)"level"\s*:\s*"warn(ing)?"`),
	}
)

// logReader reads the log of a container: the Docker of a host has it (dockerapi.Client).
type logReader interface {
	Logs(ctx context.Context, id string, since time.Time, tty bool) ([]dockerapi.LogLine, bool, error)
}

// watched is a container seen while watching.
type watched struct {
	service   string
	restarts0 int // its restart count when it was first seen
	tty       bool
}

// watcher holds what watching found so far.
type watcher struct {
	d        *deployer
	start    []string
	seen     map[string]*watched // by container ID
	services map[string]*protocol.WatchService
	present  map[string]bool // services with a container at the last look
	failed   bool            // a look at Docker failed; said once in the log
}

// watch watches the services in start after `up`, which began at since. It returns nil when
// the payload asks for no watching or nothing was started.
func (d *deployer) watch(ctx context.Context, start []string, since time.Time) *protocol.WatchResult {
	w := d.pl.Watch
	if w == nil || len(start) == 0 {
		return nil
	}
	wctx, end := context.WithCancel(ctx)
	defer end()
	var cut atomic.Bool
	d.h.Busy.watching(d.stack, func() { cut.Store(true); end() })
	if d.h.Idle != nil {
		d.h.Idle() // watching is light: the place of the job is free for others
	}
	d.log.PhaseLine(protocol.PhaseWatch, "Watch the services for %d seconds: restarts, exit codes, healthchecks and warnings or errors in their logs", w.Seconds)

	x := &watcher{d: d, start: start, seen: map[string]*watched{}, services: map[string]*protocol.WatchService{}}
	for _, s := range start {
		x.services[s] = &protocol.WatchService{Service: s}
	}
	began := time.Now()
	deadline := time.NewTimer(time.Duration(w.Seconds) * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(watchEvery)
	defer tick.Stop()
	x.look(wctx)
loop:
	for {
		select {
		case <-tick.C:
			x.look(wctx)
		case <-deadline.C:
			break loop
		case <-wctx.Done():
			break loop
		}
	}
	if ctx.Err() == nil {
		x.look(ctx) // what the services are at the end
	}
	res := &protocol.WatchResult{Seconds: min(int(time.Since(began)/time.Second), w.Seconds), Cut: cut.Load()}
	if res.Cut {
		d.log.Line("The watching ended after %d seconds: a new deploy of the stack starts", res.Seconds)
	}
	x.finish(res)
	if ctx.Err() == nil {
		lctx, cancel := context.WithTimeout(ctx, watchLogsTimeout)
		x.readLogs(lctx, since, res, compiled(w.Warn), compiled(w.Error))
		cancel()
	}
	res.Result = verdict(res)
	d.log.Line("Watched: %s", watchSummary(res))
	return res
}

// look reads the containers of the started services and notes restarts, exit codes and
// healthchecks.
func (x *watcher) look(ctx context.Context) {
	all, err := x.d.h.Docker.Containers(ctx)
	if err != nil {
		x.fail(ctx, err)
		return
	}
	by := byService(all, x.d.project)
	x.present = map[string]bool{}
	for _, s := range x.start {
		for _, c := range by[s] {
			x.present[s] = true
			in, err := x.d.h.Docker.Container(ctx, c.ID)
			if err != nil {
				x.fail(ctx, err)
				continue
			}
			x.note(s, c.ID, in)
		}
	}
}

func (x *watcher) fail(ctx context.Context, err error) {
	if ctx.Err() != nil || x.failed {
		return
	}
	x.failed = true
	x.d.log.Line("Docker did not answer while watching: %s", redact.Cut(err.Error(), 200))
	x.d.h.Log.Warn("cannot read the containers while watching a deploy", logx.KeyArea, "jobs", "job", x.d.job.ID, "err", err)
}

// note records one look at a container of service.
func (x *watcher) note(service, id string, in container.InspectResponse) {
	w, ok := x.seen[id]
	if !ok {
		w = &watched{service: service, restarts0: in.RestartCount, tty: in.Config != nil && in.Config.Tty}
		x.seen[id] = w
	}
	s := x.services[service]
	s.Restarts = max(s.Restarts, in.RestartCount-w.restarts0)
	st := in.State
	if st == nil {
		return
	}
	if (st.Status == container.StateExited || st.Status == container.StateDead) && st.ExitCode != 0 {
		s.ExitCode = st.ExitCode
		raise(s, protocol.WatchExited)
	}
	if st.Health != nil {
		s.Health = string(st.Health.Status)
		if st.Health.Status == container.Unhealthy {
			raise(s, protocol.WatchUnhealthy)
		}
	}
}

// problemRank orders the problems of a service: the worst one stays.
var problemRank = map[string]int{"": 0, protocol.WatchStarting: 1, protocol.WatchGone: 2, protocol.WatchUnhealthy: 3, protocol.WatchExited: 4, protocol.WatchRestarted: 5}

func raise(s *protocol.WatchService, p string) {
	if problemRank[p] > problemRank[s.Problem] {
		s.Problem = p
	}
}

// finish turns the looks into the services of the result.
func (x *watcher) finish(res *protocol.WatchResult) {
	for _, name := range x.start {
		s := x.services[name]
		if s.Restarts > 0 {
			raise(s, protocol.WatchRestarted)
		}
		if x.present != nil && !x.present[name] {
			raise(s, protocol.WatchGone)
		}
		if s.Health == string(container.Starting) {
			raise(s, protocol.WatchStarting)
		}
		res.Services = append(res.Services, *s)
	}
}

// readLogs reads the logs of every container seen since since and keeps the lines that look
// like an error or a warning: counted all, at most MaxWatchLines kept, errors first, each
// redacted like the log of the job.
func (x *watcher) readLogs(ctx context.Context, since time.Time, res *protocol.WatchResult, warn, errs []*regexp.Regexp) {
	lr, ok := x.d.h.Docker.(logReader)
	if !ok {
		return
	}
	var errLines, warnLines []protocol.WatchLine
	cutAny := false
	for _, id := range sortedKeys(x.seen) {
		w := x.seen[id]
		lines, cut, err := lr.Logs(ctx, id, since, w.tty)
		if err != nil {
			x.fail(ctx, err)
			continue
		}
		cutAny = cutAny || cut
		for _, l := range lines {
			level := classify(l.Text, warn, errs)
			if level == "" {
				continue
			}
			line := protocol.WatchLine{Service: w.service, At: redact.Cut(l.At, 64), Level: level, Text: x.hide(l.Text)}
			if line.Text == "" {
				continue
			}
			if level == protocol.LevelError {
				res.Errors++
				if len(errLines) < protocol.MaxWatchLines {
					errLines = append(errLines, line)
				}
			} else {
				res.Warnings++
				if len(warnLines) < protocol.MaxWatchLines {
					warnLines = append(warnLines, line)
				}
			}
		}
	}
	res.Lines = append(errLines, warnLines...)
	if len(res.Lines) > protocol.MaxWatchLines {
		res.Lines = res.Lines[:protocol.MaxWatchLines]
	}
	if cutAny {
		x.d.log.Line("A log was longer than rosdock reads while watching; only its end was looked at")
	}
}

// hide blacks out a line of a log: the secrets of the payload, then values that look like
// secrets (A4.1); at most MaxWatchLine bytes.
func (x *watcher) hide(text string) string {
	text = strings.TrimSpace(protocol.CleanLog([]byte(x.d.log.mask.Replace(text))))
	text = strings.ReplaceAll(text, "\n", " ")
	hidden, _ := x.d.rules().Text(text)
	return redact.Cut(hidden, protocol.MaxWatchLine)
}

// classify returns the level of a line: an error pattern before a warning one; "" for neither.
func classify(text string, warn, errs []*regexp.Regexp) string {
	match := func(list []*regexp.Regexp) bool {
		return slices.ContainsFunc(list, func(r *regexp.Regexp) bool { return r.MatchString(text) })
	}
	switch {
	case match(usualErrors) || match(errs):
		return protocol.LevelError
	case match(usualWarnings) || match(warn):
		return protocol.LevelWarn
	}
	return ""
}

// compiled compiles patterns the payload check let pass; one that does not compile is left out.
func compiled(patterns []string) []*regexp.Regexp {
	out := make([]*regexp.Regexp, 0, len(patterns))
	for _, p := range patterns {
		if r, err := regexp.Compile(p); err == nil {
			out = append(out, r)
		}
	}
	return out
}

// verdict is the worst of what was seen: a service that restarted, exited with an error, is
// unhealthy or gone, or an error line, makes errors; a healthcheck still starting or a warning
// line, warnings.
func verdict(res *protocol.WatchResult) string {
	result := protocol.WatchClean
	for _, s := range res.Services {
		switch s.Problem {
		case protocol.WatchRestarted, protocol.WatchExited, protocol.WatchUnhealthy, protocol.WatchGone:
			return protocol.WatchErrors
		case protocol.WatchStarting:
			result = protocol.WatchWarnings
		}
	}
	switch {
	case res.Errors > 0:
		return protocol.WatchErrors
	case res.Warnings > 0:
		return protocol.WatchWarnings
	}
	return result
}

// watchSummary is the last line of the log of a watched deploy.
func watchSummary(res *protocol.WatchResult) string {
	var parts []string
	for _, s := range res.Services {
		if s.Problem != "" {
			parts = append(parts, fmt.Sprintf("%s %s", s.Service, s.Problem))
		}
	}
	if res.Errors > 0 {
		parts = append(parts, fmt.Sprintf("%d error lines", res.Errors))
	}
	if res.Warnings > 0 {
		parts = append(parts, fmt.Sprintf("%d warning lines", res.Warnings))
	}
	if len(parts) == 0 {
		return res.Result
	}
	return res.Result + " (" + strings.Join(parts, ", ") + ")"
}
