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

// Time limits of watching. A new deploy that ends the watching waits watchEndWait for it:
// longer than all that follows a cut (the last look, the logs, the rest of the log of the job).
const (
	watchEndWait      = 2 * time.Minute
	watchLookTimeout  = 10 * time.Second // one look at all containers
	watchLogsAfterCut = 5 * time.Second  // reading the logs when a new deploy waits
	watchClassify     = 8 << 10          // bytes of a line the patterns look at
)

// watchLogsTimeout bounds reading and sorting the logs at the end, all containers together;
// a test makes it shorter.
var watchLogsTimeout = 30 * time.Second

// labelOneOff marks a container of `docker compose run`: it is not a service that runs.
const labelOneOff = "com.docker.compose.oneoff"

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
	restarts0 int // its restart count before watching
	tty       bool
	left      bool // stopped already before up: left from earlier, not looked at
}

// watcher holds what watching found so far.
type watcher struct {
	d        *deployer
	start    []string
	seen     map[string]*watched // by container ID
	services map[string]*protocol.WatchService
	present  map[string]bool // services with a container at the last look
	since    time.Time       // the start of up
	failed   bool            // a look at Docker failed; said once in the log
	logFail  bool            // a log could not be read; said once in the log
	partial  bool            // something could not be seen: the result is incomplete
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

	x := &watcher{d: d, start: start, since: since, seen: map[string]*watched{}, services: map[string]*protocol.WatchService{}}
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
		limit := watchLogsTimeout
		if res.Cut {
			limit = watchLogsAfterCut
		}
		lctx, cancel := context.WithTimeout(ctx, limit)
		x.readLogs(lctx, since, res, compiled(w.Warn), compiled(w.Error))
		cancel()
	} else {
		x.partial = true // the agent stops
	}
	res.Incomplete = x.partial
	res.Result = verdict(res)
	if err := res.Check(); err != nil {
		// Never a failed deploy for what only reports: keep what is sure to pass.
		d.h.Log.Warn("the result of watching is out of bounds; only its summary is sent", logx.KeyArea, "jobs", "job", d.job.ID, "err", err)
		res.Services, res.Lines, res.Incomplete = nil, nil, true
		res.Result = verdict(res)
	}
	d.log.Line("Watched: %s", watchSummary(res))
	return res
}

// look reads the containers of the started services and notes restarts, exit codes and
// healthchecks.
func (x *watcher) look(outer context.Context) {
	ctx, cancel := context.WithTimeout(outer, watchLookTimeout)
	defer cancel()
	all, err := x.d.h.Docker.Containers(ctx)
	if err != nil {
		x.fail(outer, err)
		return
	}
	by := byService(all, x.d.project)
	x.present = map[string]bool{}
	for _, s := range x.start {
		for _, c := range by[s] {
			if c.Labels[labelOneOff] == "True" {
				continue
			}
			if w := x.seen[c.ID]; w != nil && w.left {
				continue
			}
			in, err := x.d.h.Docker.Container(ctx, c.ID)
			if dockerapi.IsNotFound(err) {
				continue // removed since the list: gone, unless another container is there
			}
			if err != nil {
				x.fail(outer, err)
				x.present[s] = true // not known to be gone
				continue
			}
			if x.note(s, c.ID, in) {
				x.present[s] = true
			}
		}
	}
}

// fail notes that a look at Docker failed; not when outer ended it (a cut or a stop), since
// then Docker did answer, or the stop is noted elsewhere.
func (x *watcher) fail(outer context.Context, err error) {
	if outer.Err() != nil {
		return
	}
	x.partial = true
	if x.failed {
		return
	}
	x.failed = true
	x.d.log.Line("Docker did not answer while watching: %s", redact.Cut(err.Error(), 200))
	x.d.h.Log.Warn("cannot read the containers while watching a deploy", logx.KeyArea, "jobs", "job", x.d.job.ID, "err", err)
}

// note records one look at a container of service. It reports false for a container left
// from before, such as an old one-off of another kind: it had stopped before up began.
func (x *watcher) note(service, id string, in container.InspectResponse) bool {
	st := in.State
	w, ok := x.seen[id]
	if !ok {
		w = &watched{service: service, restarts0: in.RestartCount, tty: in.Config != nil && in.Config.Tty}
		if after(in.Created, x.since) {
			w.restarts0 = 0 // made by up: every restart counts, also one before the first look
		} else if st != nil && (st.Status == container.StateExited || st.Status == container.StateDead) && !after(st.FinishedAt, x.since) {
			w.left = true
		}
		x.seen[id] = w
	}
	if w.left {
		return false
	}
	s := x.services[service]
	s.Restarts = max(s.Restarts, in.RestartCount-w.restarts0)
	if st == nil {
		return true
	}
	if (st.Status == container.StateExited || st.Status == container.StateDead) && st.ExitCode != 0 {
		s.ExitCode = st.ExitCode
		raise(s, protocol.WatchExited)
	}
	// Docker marks a container that ended unhealthy, also one that ended with 0; its exit
	// code says what went wrong.
	if st.Health != nil && st.Status == container.StateRunning {
		s.Health = string(st.Health.Status)
		if st.Health.Status == container.Unhealthy {
			raise(s, protocol.WatchUnhealthy)
		}
	}
	return true
}

// after reports whether the time Docker gives (RFC 3339) lies after t; false when it does not
// parse or is the zero time Docker gives for never.
func after(ts string, t time.Time) bool {
	at, err := time.Parse(time.RFC3339Nano, ts)
	return err == nil && at.After(t)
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
// redacted like the log of the job. The patterns look at the first watchClassify bytes of a
// line, cleaned of terminal sequences; ctx bounds the time, and what is left when it ends is
// not looked at.
func (x *watcher) readLogs(ctx context.Context, since time.Time, res *protocol.WatchResult, warn, errs []*regexp.Regexp) {
	lr, ok := x.d.h.Docker.(logReader)
	if !ok {
		x.partial = true // no logs could be seen
		return
	}
	var errLines, warnLines []protocol.WatchLine
	cutAny := false
	keep := func(list *[]protocol.WatchLine, service string, l dockerapi.LogLine, level string) {
		if len(*list) >= protocol.MaxWatchLines {
			return
		}
		if text := x.hide(l.Text); text != "" {
			*list = append(*list, protocol.WatchLine{Service: service, At: redact.Cut(protocol.CleanLog([]byte(l.At)), 64), Level: level, Text: text})
		}
	}
read:
	for _, id := range sortedKeys(x.seen) {
		w := x.seen[id]
		if w.left {
			continue
		}
		lines, cut, err := lr.Logs(ctx, id, since, w.tty)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			x.partial = true
			if !x.logFail {
				x.logFail = true
				x.d.log.Line("The log of a container could not be read while watching: %s", redact.Cut(err.Error(), 200))
			}
			continue
		}
		cutAny = cutAny || cut
		for _, l := range lines {
			if ctx.Err() != nil {
				break read
			}
			// Cleaned as for the log of the job: a word in colour is still the word.
			switch classify(protocol.CleanLog([]byte(redact.Cut(l.Text, watchClassify))), warn, errs) {
			case protocol.LevelError:
				res.Errors++
				keep(&errLines, w.service, l, protocol.LevelError)
			case protocol.LevelWarn:
				res.Warnings++
				keep(&warnLines, w.service, l, protocol.LevelWarn)
			}
		}
	}
	if ctx.Err() != nil {
		x.partial = true
		x.d.log.Line("Reading the logs took too long while watching; the rest was not looked at")
	}
	res.Lines = append(errLines, warnLines...)
	if len(res.Lines) > protocol.MaxWatchLines {
		res.Lines = res.Lines[:protocol.MaxWatchLines]
	}
	if cutAny {
		x.partial = true // the start of that log since up was not seen
		x.d.log.Line("A log was longer than rosdock reads while watching; only its end was looked at")
	}
}

// hide blacks out a line of a log as the log of the job does, cleaned of terminal sequences
// and control characters first, then the secrets of the payload; then values that look like
// secrets (A4.1); at most MaxWatchLine bytes.
func (x *watcher) hide(text string) string {
	text = x.d.log.mask.Replace(protocol.CleanLog([]byte(text)))
	text = strings.TrimSpace(strings.ReplaceAll(text, "\n", " "))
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
// unhealthy or gone, or an error line, makes errors; a healthcheck still starting, a warning
// line or what could not be seen, warnings.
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
	case res.Warnings > 0, res.Incomplete:
		return protocol.WatchWarnings // what could not be seen is never clean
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
	if res.Incomplete {
		parts = append(parts, "not everything could be seen")
	}
	if len(parts) == 0 {
		return res.Result
	}
	return res.Result + " (" + strings.Join(parts, ", ") + ")"
}
