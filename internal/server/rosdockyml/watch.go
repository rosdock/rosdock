package rosdockyml

import (
	"fmt"
	"slices"

	"github.com/rosdock/rosdock/internal/protocol"
)

// Watching after a deploy (D-102, D-187): how long the host watches the services it started, and
// patterns of its own for lines that are a warning or an error. Only in the global _rosdock.yml.

type watchYAML struct {
	Seconds *int     `yaml:"seconds"`
	Warn    []string `yaml:"warn"`
	Error   []string `yaml:"error"`
}

func (w *watchYAML) check() error {
	if w == nil {
		return nil
	}
	if w.Seconds != nil && (*w.Seconds < 0 || *w.Seconds > protocol.MaxWatchSeconds) {
		return fmt.Errorf("watch.seconds: 0 to %d", protocol.MaxWatchSeconds)
	}
	for _, l := range []struct {
		key  string
		list []string
	}{{"watch.warn", w.Warn}, {"watch.error", w.Error}} {
		if len(l.list) > protocol.MaxWatchPatterns {
			return fmt.Errorf("%s: at most %d patterns", l.key, protocol.MaxWatchPatterns)
		}
		for i, p := range l.list {
			if err := protocol.CheckWatchPattern(p); err != nil {
				return fmt.Errorf("%s[%d]: %v", l.key, i, err)
			}
		}
	}
	return nil
}

// Watch returns what a deploy sends the host for watching, nil when watching is off
// (watch.seconds: 0). Without the key the host watches protocol.DefaultWatchSeconds.
func (c *Config) Watch() *protocol.Watch {
	w := &protocol.Watch{Seconds: protocol.DefaultWatchSeconds}
	if g, _ := c.files[GlobalPath].(*global); g != nil && g.Watch != nil {
		if g.Watch.Seconds != nil {
			w.Seconds = *g.Watch.Seconds
		}
		w.Warn, w.Error = slices.Clone(g.Watch.Warn), slices.Clone(g.Watch.Error)
	}
	if w.Seconds == 0 {
		return nil
	}
	return w
}
