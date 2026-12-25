package rosdockyml

import (
	"slices"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
)

// watch (D-187): how long the host watches after a deploy and patterns of its own; 120 seconds
// without the key, 0 turns it off. Only in the global file.
func TestWatch(t *testing.T) {
	c, err := FromFiles(map[string]string{"_rosdock.yml": "watch:\n  seconds: 300\n  warn: ['(?i)slow']\n  error: ['OOPS', 'disk full']\n"})
	if err != nil {
		t.Fatal(err)
	}
	w := c.Watch()
	if w == nil || w.Seconds != 300 || !slices.Equal(w.Warn, []string{"(?i)slow"}) || !slices.Equal(w.Error, []string{"OOPS", "disk full"}) {
		t.Errorf("watch: %+v", w)
	}
	if err := w.Check(); err != nil {
		t.Errorf("what the settings give does not pass the check of the host: %v", err)
	}
	w.Error[0] = "changed"
	if c.Watch().Error[0] != "OOPS" {
		t.Error("the settings share their list")
	}
	for _, src := range []string{"# nothing\n", "watch: {}\n", "watch:\n  warn: [x]\n"} {
		c, err := FromFiles(map[string]string{"_rosdock.yml": src})
		if err != nil {
			t.Fatal(err)
		}
		if w := c.Watch(); w == nil || w.Seconds != protocol.DefaultWatchSeconds {
			t.Errorf("%q: %+v", src, w)
		}
	}
	if w := Empty().Watch(); w == nil || w.Seconds != protocol.DefaultWatchSeconds {
		t.Errorf("without a file: %+v", w)
	}
	c, err = FromFiles(map[string]string{"_rosdock.yml": "watch:\n  seconds: 0\n  error: [x]\n"})
	if err != nil || c.Watch() != nil {
		t.Errorf("seconds 0 does not turn watching off: %v", err)
	}
	many := "watch:\n  warn: [" + strings.Repeat("a,", protocol.MaxWatchPatterns) + "a]\n"
	for _, bad := range []string{"watch:\n  seconds: -1\n", "watch:\n  seconds: 1801\n", "watch:\n  seconds: soon\n",
		"watch:\n  error: ['[']\n", "watch:\n  warn: ['']\n", "watch:\n  error: ['" + strings.Repeat("a", 201) + "']\n",
		"watch:\n  error: ['[\\pL\\pN]{1000}x']\n", many, "watch:\n  lines: 5\n"} {
		if _, err := FromFiles(map[string]string{"_rosdock.yml": bad}); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
	if _, err := FromFiles(map[string]string{"nas/_rosdock.yml": "watch:\n  seconds: 10\n"}); err == nil {
		t.Error("watch was read in the file of a host")
	}
}
