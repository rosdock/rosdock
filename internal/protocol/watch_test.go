package protocol

import (
	"strings"
	"testing"
)

// The settings of watching in a payload and its result in the data of a deploy keep their
// limits (D-187).
func TestWatchChecks(t *testing.T) {
	for _, w := range []Watch{{Seconds: 1}, {Seconds: MaxWatchSeconds, Warn: []string{`(?i)slow`}, Error: []string{`OOPS`}},
		{Seconds: 1, Error: []string{`(?i)(connection refused|timed? ?out|no route to host|database is locked)`, "(?i)" + strings.Repeat("a", MaxWatchPattern-4)}}} {
		if err := w.Check(); err != nil {
			t.Errorf("%+v: %v", w, err)
		}
	}
	many := make([]string, MaxWatchPatterns+1)
	for i := range many {
		many[i] = "x"
	}
	for _, w := range []Watch{{}, {Seconds: MaxWatchSeconds + 1}, {Seconds: 1, Warn: []string{"["}}, {Seconds: 1, Error: []string{""}},
		{Seconds: 1, Warn: []string{strings.Repeat("a", MaxWatchPattern+1)}}, {Seconds: 1, Error: many},
		// Short, but large once compiled: it would take seconds on a long line.
		{Seconds: 1, Error: []string{`[\pL\pN]{1000}x`}}, {Seconds: 1, Warn: []string{`(a|b){150}`}}} {
		if w.Check() == nil {
			t.Errorf("%+v passed", w)
		}
	}
	good := WatchResult{Result: WatchWarnings, Seconds: 120, Warnings: 1,
		Services: []WatchService{{Service: "db", Health: "starting", Problem: WatchStarting}},
		Lines:    []WatchLine{{Service: "web", At: "2026-12-24T10:00:01.000000001Z", Level: LevelWarn, Text: "WARN slow"}}}
	if err := good.Check(); err != nil {
		t.Error(err)
	}
	lines := make([]WatchLine, MaxWatchLines+1)
	for i := range lines {
		lines[i] = WatchLine{Service: "web", Level: LevelError, Text: "x"}
	}
	for _, change := range []func(*WatchResult){
		func(w *WatchResult) { w.Result = "fine" },
		func(w *WatchResult) { w.Seconds = MaxWatchSeconds + 1 },
		func(w *WatchResult) { w.Services[0].Problem = "sad" },
		func(w *WatchResult) { w.Services[0].Health = "ok" },
		func(w *WatchResult) { w.Services[0].Service = "../x" },
		func(w *WatchResult) { w.Lines[0].Level = "info" },
		func(w *WatchResult) { w.Lines[0].Text = "" },
		func(w *WatchResult) { w.Lines[0].Text = strings.Repeat("x", MaxWatchLine+1) },
		func(w *WatchResult) { w.Lines[0].Text = "bell \a" },
		func(w *WatchResult) { w.Lines = lines },
	} {
		w := good
		w.Services = append([]WatchService(nil), good.Services...)
		w.Lines = append([]WatchLine(nil), good.Lines...)
		change(&w)
		if w.Check() == nil {
			t.Errorf("%+v passed", w)
		}
		d := DeployData{Watch: &w}
		if d.Check() == nil {
			t.Errorf("deploy data with %+v passed", w)
		}
	}
}

// Only a message of rosdock starts a phase, and only the phase of watching.
func TestJobLogPhase(t *testing.T) {
	job := "01890000-0000-7000-8000-000000000000"
	if err := (&JobLog{Job: job, Seq: 1, Stream: StreamRosdock, Text: "watch\n", Phase: PhaseWatch}).Check(); err != nil {
		t.Error(err)
	}
	for _, l := range []JobLog{{Job: job, Seq: 1, Stream: StreamStdout, Text: "x\n", Phase: PhaseWatch}, {Job: job, Seq: 1, Stream: StreamRosdock, Text: "x\n", Phase: "sleep"}} {
		if l.Check() == nil {
			t.Errorf("%+v passed", l)
		}
	}
}
