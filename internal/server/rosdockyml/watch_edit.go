package rosdockyml

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/rosdock/rosdock/internal/protocol"
	"go.yaml.in/yaml/v4"
)

// The form of watching (B2.2, D-187) writes the key watch of the global file anew; comments and
// the order of the other keys stay (D-48). Settings with nothing in them lose the key.

// WatchSettings are the key watch as the form shows and writes it.
type WatchSettings struct {
	// Seconds is nil where the file does not set it: then the host watches
	// protocol.DefaultWatchSeconds. 0 turns watching off.
	Seconds *int `json:"seconds"`
	// Warn and Error are patterns of their own (RE2), besides the usual ones of the host.
	Warn  []string `json:"warn"`
	Error []string `json:"error"`
}

// GlobalWatch returns the key watch of the global file.
func (c *Config) GlobalWatch() WatchSettings {
	out := WatchSettings{Warn: []string{}, Error: []string{}}
	if g, _ := c.files[GlobalPath].(*global); g != nil && g.Watch != nil {
		if g.Watch.Seconds != nil {
			s := *g.Watch.Seconds
			out.Seconds = &s
		}
		out.Warn = append(out.Warn, g.Watch.Warn...)
		out.Error = append(out.Error, g.Watch.Error...)
	}
	return out
}

// rawWatchPatterns is the most entries a list may have before it is cleaned.
const rawWatchPatterns = 4 * protocol.MaxWatchPatterns

// clean returns the settings as they will be read back: patterns without spaces around them,
// empty ones and repeats left out, the lists never nil.
func (w WatchSettings) clean() WatchSettings {
	list := func(in []string) []string {
		out, seen := []string{}, map[string]bool{}
		for _, p := range in {
			if p = strings.TrimSpace(p); p != "" && !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
		return out
	}
	return WatchSettings{Seconds: w.Seconds, Warn: list(w.Warn), Error: list(w.Error)}
}

// Check checks the settings like a file and returns them as they will be read back.
func (w WatchSettings) Check() (WatchSettings, error) {
	// A list far past the limit is refused before it is cleaned: empty entries and repeats may
	// come from the form, thousands of them only cost work.
	for _, l := range []struct {
		key  string
		list []string
	}{{"watch.warn", w.Warn}, {"watch.error", w.Error}} {
		if len(l.list) > rawWatchPatterns {
			return w, fmt.Errorf("%s: at most %d patterns", l.key, protocol.MaxWatchPatterns)
		}
	}
	w = w.clean()
	y := &watchYAML{Seconds: w.Seconds, Warn: w.Warn, Error: w.Error}
	return w, y.check()
}

// empty says whether the settings set nothing, so the key goes.
func (w WatchSettings) empty() bool {
	return w.Seconds == nil && len(w.Warn) == 0 && len(w.Error) == 0
}

// node is the key as written: seconds first, then the patterns, each a quoted string, as a
// pattern is full of characters YAML would read otherwise.
func (w WatchSettings) node() *yaml.Node {
	out := &yaml.Node{Kind: yaml.MappingNode}
	if w.Seconds != nil {
		out.Content = append(out.Content, scalar("seconds"), &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(*w.Seconds)})
	}
	for _, l := range []struct {
		key  string
		list []string
	}{{"warn", w.Warn}, {"error", w.Error}} {
		if len(l.list) == 0 {
			continue
		}
		seq := &yaml.Node{Kind: yaml.SequenceNode}
		for _, p := range l.list {
			seq.Content = append(seq.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: p, Style: yaml.SingleQuotedStyle})
		}
		out.Content = append(out.Content, scalar(l.key), seq)
	}
	return out
}

// SetGlobalWatch returns the global file with the key watch of w.
func SetGlobalWatch(data []byte, w WatchSettings) ([]byte, error) {
	w, err := w.Check()
	if err != nil {
		return nil, err
	}
	if _, err := parseGlobal(data); err != nil {
		return nil, err
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	if w.empty() {
		remove(root, "watch")
	} else if old := lookup(root, "watch"); old != nil {
		*old = *w.node()
	} else {
		root.Content = append(root.Content, scalar("watch"), w.node())
	}
	return checkedGlobal(finish(data, doc, root))
}
