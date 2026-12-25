package rosdockyml

import (
	"reflect"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
)

// B2.2, D-187: the form writes the key watch of the global file; the file reads back what was
// written, the host gets it, and settings with nothing in them lose the key.
func TestEditWatch(t *testing.T) {
	src := []byte("# Settings\ninternet:\n  inbound: none\nwatch:\n  seconds: 30 # short\n")
	seconds := 300
	w := WatchSettings{Seconds: &seconds, Warn: []string{" slow query ", "", "slow query"}, Error: []string{`level=error'd`, `"status":\s*5\d\d`}}
	out, err := SetGlobalWatch(src, w)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# Settings", "inbound: none", "seconds: 300", "- 'slow query'", `- 'level=error''d'`} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("no %q in\n%s", want, out)
		}
	}
	c := configOf(t, map[string]string{GlobalPath: string(out)})
	want := WatchSettings{Seconds: &seconds, Warn: []string{"slow query"}, Error: []string{`level=error'd`, `"status":\s*5\d\d`}}
	if got := c.GlobalWatch(); !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v\n%s", got, out)
	}
	if got, err := w.Check(); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("check: %+v %v", got, err)
	}
	if got := c.Watch(); got == nil || got.Seconds != 300 || !reflect.DeepEqual(got.Error, want.Error) {
		t.Errorf("for the host: %+v", got)
	}

	// Off: 0 seconds stays in the file, and the host gets nothing.
	zero := 0
	out, err = SetGlobalWatch(out, WatchSettings{Seconds: &zero})
	if err != nil {
		t.Fatal(err)
	}
	c = configOf(t, map[string]string{GlobalPath: string(out)})
	if got := c.GlobalWatch(); got.Seconds == nil || *got.Seconds != 0 || len(got.Warn) != 0 || c.Watch() != nil {
		t.Errorf("off: %+v\n%s", got, out)
	}

	// Nothing set: the key goes, and the host watches as long as usual.
	out, err = SetGlobalWatch(out, WatchSettings{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "watch") || !strings.Contains(string(out), "inbound: none") {
		t.Fatalf("not removed\n%s", out)
	}
	c = configOf(t, map[string]string{GlobalPath: string(out)})
	if got := c.GlobalWatch(); got.Seconds != nil || got.Warn == nil || got.Error == nil {
		t.Errorf("empty: %+v", got)
	}
	if got := c.Watch(); got == nil || got.Seconds != protocol.DefaultWatchSeconds {
		t.Errorf("usual: %+v", got)
	}

	// A file with nothing else gets the key, and loses it again.
	out, err = SetGlobalWatch(nil, WatchSettings{Warn: []string{"deprecated"}})
	if err != nil || !strings.Contains(string(out), "- 'deprecated'") {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err = SetGlobalWatch(out, WatchSettings{}); err != nil || strings.TrimSpace(string(out)) != "" {
		t.Fatalf("%v\n%q", err, out)
	}
}

func TestEditWatchRefused(t *testing.T) {
	big, neg := protocol.MaxWatchSeconds+1, -1
	many := make([]string, protocol.MaxWatchPatterns+1)
	for i := range many {
		many[i] = "p" + strings.Repeat("x", i)
	}
	for name, w := range map[string]WatchSettings{
		"too long":       {Seconds: &big},
		"below zero":     {Seconds: &neg},
		"no pattern":     {Warn: []string{"(unclosed"}},
		"too many":       {Error: many},
		"pattern length": {Warn: []string{strings.Repeat("a", protocol.MaxWatchPattern+1)}},
		"too large":      {Error: []string{"(abcdefgh){100}"}},
		"raw list":       {Warn: make([]string, rawWatchPatterns+1)},
	} {
		if _, err := w.Check(); err == nil {
			t.Errorf("%s: checked", name)
		}
		if _, err := SetGlobalWatch([]byte("internet:\n  inbound: none\n"), w); err == nil {
			t.Errorf("%s: written", name)
		}
	}
	// A file that cannot be read is not written.
	if _, err := SetGlobalWatch([]byte("watch: [1\n"), WatchSettings{}); err == nil {
		t.Error("unreadable file written")
	}
}
