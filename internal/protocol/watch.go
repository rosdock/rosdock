package protocol

import (
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"
	"slices"
	"unicode/utf8"
)

// Watching after `up -d` (architecture D-102, D-187): for a while after a deploy the host
// looks at the containers of the services it started, at their restarts, exit codes and
// healthchecks, and at the lines of their logs since the start that look like a warning or an
// error. It only reports: nothing is undone.

// Limits of watching.
const (
	DefaultWatchSeconds = 120  // D-102
	MaxWatchSeconds     = 1800 // half an hour; a deploy stays open that long
	MaxWatchPatterns    = 20   // patterns of their own, for warnings and for errors each
	MaxWatchPattern     = 200  // bytes of one pattern
	MaxWatchProgram     = 300  // instructions of one compiled pattern: RE2 takes time by them and the text
	MaxWatchLines       = 20   // lines in a result (D-102)
	MaxWatchLine        = 512  // bytes of one line in a result, cut at a character
)

// PhaseWatch marks the log message with which a deploy starts watching: the services are up,
// what follows only reports on them. The server lets a new deploy of the stack end it.
const PhaseWatch = "watch"

// Watch is what a server that knows watching sends in the payload of a deploy, only to an
// agent that says it watches (Poll.Watch). Seconds is never 0 there: without watching the
// server sends no Watch. Warn and Error are patterns of their own (RE2) besides the usual ones.
type Watch struct {
	Seconds int      `json:"seconds"`
	Warn    []string `json:"warn,omitzero"`
	Error   []string `json:"error,omitzero"`
}

// Check checks the limits and that every pattern compiles.
func (w *Watch) Check() error {
	if w.Seconds < 1 || w.Seconds > MaxWatchSeconds || len(w.Warn) > MaxWatchPatterns || len(w.Error) > MaxWatchPatterns {
		return fmt.Errorf("%w: payload.watch", ErrPayload)
	}
	for _, p := range slices.Concat(w.Warn, w.Error) {
		if err := CheckWatchPattern(p); err != nil {
			return fmt.Errorf("%w: payload.watch: %v", ErrPayload, err)
		}
	}
	return nil
}

// CheckWatchPattern checks one pattern of its own: not empty, not too long, valid RE2, and
// small once compiled. RE2 takes time in the length of the text times the size of the
// program, and a short pattern such as `\pL{1000}` makes a large one.
func CheckWatchPattern(p string) error {
	if p == "" || len(p) > MaxWatchPattern || !utf8.ValidString(p) {
		return fmt.Errorf("a pattern has 1 to %d bytes", MaxWatchPattern)
	}
	// The size first: the parser bounds repetitions, and only a small program is compiled.
	re, err := syntax.Parse(p, syntax.Perl)
	if err != nil {
		return err
	}
	prog, err := syntax.Compile(re.Simplify())
	if err != nil {
		return err
	}
	if len(prog.Inst) > MaxWatchProgram {
		return errors.New("a pattern is too large: fewer repetitions or alternatives")
	}
	_, err = regexp.Compile(p)
	return err
}

// Results of watching, the worst that was seen.
const (
	WatchClean    = "clean"
	WatchWarnings = "warnings"
	WatchErrors   = "errors"
)

// Problems of a service while it was watched.
const (
	WatchRestarted = "restarted" // a container of it restarted
	WatchExited    = "exited"    // a container of it stopped with an exit code other than 0
	WatchUnhealthy = "unhealthy" // its healthcheck failed
	WatchStarting  = "starting"  // its healthcheck had not passed yet at the end: a warning
	WatchGone      = "gone"      // it had no container any more
)

// Levels of a line.
const (
	LevelWarn  = "warn"
	LevelError = "error"
)

// WatchResult is what the host saw while it watched, in the data of a succeeded deploy.
type WatchResult struct {
	Result string `json:"result"`
	// Seconds is how long the host watched; less than asked when Cut.
	Seconds int `json:"seconds"`
	// Cut: a new deploy of the stack ended the watching early.
	Cut bool `json:"cut,omitzero"`
	// Incomplete: the host could not see everything: Docker did not answer, a log could not be
	// read or took too long, or the agent stopped. Never clean then.
	Incomplete bool `json:"incomplete,omitzero"`
	// Warnings and Errors count the lines of each level; Lines holds at most MaxWatchLines of
	// them, errors first, redacted like the log of the job.
	Warnings int            `json:"warnings,omitzero"`
	Errors   int            `json:"errors,omitzero"`
	Services []WatchService `json:"services,omitzero"`
	Lines    []WatchLine    `json:"lines,omitzero"`
}

// WatchService is one service started by the deploy and what happened to it.
type WatchService struct {
	Service  string `json:"service"`
	Restarts int    `json:"restarts,omitzero"`
	ExitCode int    `json:"exit_code,omitzero"` // with WatchExited
	Health   string `json:"health,omitempty"`   // healthy, unhealthy or starting; "" without a healthcheck
	Problem  string `json:"problem,omitempty"`  // one of Watch*; "" when nothing was wrong
}

// WatchLine is a line of the log of a service that looked like a warning or an error.
type WatchLine struct {
	Service string `json:"service"`
	At      string `json:"at,omitempty"` // when the container wrote it, as Docker gives it
	Level   string `json:"level"`
	Text    string `json:"text"`
}

var watchHealth = map[string]bool{"": true, "healthy": true, "unhealthy": true, "starting": true}

var watchProblems = map[string]bool{"": true, WatchRestarted: true, WatchExited: true, WatchUnhealthy: true, WatchStarting: true, WatchGone: true}

// Check checks the form and the limits of a result.
func (w *WatchResult) Check() error {
	if (w.Result != WatchClean && w.Result != WatchWarnings && w.Result != WatchErrors) || w.Seconds < 0 || w.Seconds > MaxWatchSeconds ||
		w.Warnings < 0 || w.Errors < 0 || len(w.Services) > MaxStackFiles || len(w.Lines) > MaxWatchLines {
		return fmt.Errorf("%w: deploy.watch", ErrPayload)
	}
	for _, s := range w.Services {
		if !ValidService(s.Service) || s.Restarts < 0 || !watchHealth[s.Health] || !watchProblems[s.Problem] {
			return fmt.Errorf("%w: deploy.watch.services", ErrPayload)
		}
	}
	for _, l := range w.Lines {
		if !ValidService(l.Service) || (l.Level != LevelWarn && l.Level != LevelError) || l.Text == "" || len(l.Text) > MaxWatchLine ||
			!LogText(l.Text) || len(l.At) > 64 || !LogText(l.At) {
			return fmt.Errorf("%w: deploy.watch.lines", ErrPayload)
		}
	}
	return nil
}
