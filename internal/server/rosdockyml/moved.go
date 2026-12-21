package rosdockyml

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/secretmove"
)

// MaxMovedPerFile is the most names one file of a stack can have moved into the .env (D-163).
const MaxMovedPerFile = 100

// movedKey is the key of a file in moved_secrets: the stack and the path in it.
func movedKey(stack, file string) string { return stack + "/" + file }

// checkMoved checks moved_secrets of an agent's file: "stack/path" → names that rosdock moved
// from that file into the encrypted .env of the stack (D-163). It holds names only, never values.
func checkMoved(m map[string][]string) error {
	for k, list := range m {
		stack, file, ok := strings.Cut(k, "/")
		if !ok || names.Stack(stack) != nil || !validMovedPath(file) {
			return fmt.Errorf("moved_secrets: %q is no file of a stack", clip(k))
		}
		if len(list) == 0 || len(list) > MaxMovedPerFile {
			return fmt.Errorf("moved_secrets.%s: 1 to %d names", clip(k), MaxMovedPerFile)
		}
		seen := map[string]bool{}
		for _, n := range list {
			if !secretmove.ValidName(n) || seen[n] {
				return fmt.Errorf("moved_secrets.%s: %q is no name or comes twice", clip(k), clip(n))
			}
			seen[n] = true
		}
	}
	return nil
}

// validMovedPath reports whether p is a clean path inside a stack.
func validMovedPath(p string) bool {
	return protocol.ValidStackPath(p) && !strings.Contains(p, "\\")
}

func clip(s string) string {
	if len(s) > 80 {
		return s[:80] + "…"
	}
	return s
}

// Moved returns the names that rosdock moved from file of stack into the stack's .env, as
// written in the agent's file (D-163). Nil if none.
func (c *Config) Moved(agent, stack, file string) []string {
	a, _ := c.files[AgentPath(agent)].(*agentFile)
	if a == nil {
		return nil
	}
	return slices.Clone(a.MovedSecrets[movedKey(stack, file)])
}

// MovedOfStack returns every file of stack with the names moved from it: path → names.
func (c *Config) MovedOfStack(agent, stack string) map[string][]string {
	a, _ := c.files[AgentPath(agent)].(*agentFile)
	if a == nil {
		return nil
	}
	var out map[string][]string
	for k, list := range a.MovedSecrets {
		if file, ok := strings.CutPrefix(k, stack+"/"); ok {
			if out == nil {
				out = map[string][]string{}
			}
			out[file] = slices.Clone(list)
		}
	}
	return out
}

// SetMoved returns the agent's file with the names moved from file of stack set to list, sorted.
// An empty list removes the file, and moved_secrets goes when nothing is left in it.
func SetMoved(data []byte, stack, file string, list []string) ([]byte, error) {
	if _, err := parseAgent(data); err != nil {
		return nil, err
	}
	list = slices.Compact(slices.Sorted(slices.Values(list)))
	key := movedKey(stack, file)
	if len(list) > 0 {
		if err := checkMoved(map[string][]string{key: list}); err != nil {
			return nil, err
		}
	} else if names.Stack(stack) != nil || !validMovedPath(file) {
		return nil, errors.New("moved_secrets: no file of a stack")
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		m := lookup(root, "moved_secrets")
		if m == nil || m.Kind != yaml.MappingNode || lookup(m, key) == nil {
			return data, nil
		}
		remove(m, key)
		if len(m.Content) == 0 {
			remove(root, "moved_secrets")
		}
		return checkedAgent(finish(data, doc, root))
	}
	m := child(root, "moved_secrets", yaml.MappingNode)
	if err := putKey(m, key, list, false); err != nil {
		return nil, err
	}
	return checkedAgent(dump(doc))
}

// AddMoved returns the agent's file with name added to the names moved from file of stack.
func AddMoved(data []byte, stack, file, name string) ([]byte, error) {
	a, err := parseAgent(data)
	if err != nil {
		return nil, err
	}
	list := a.MovedSecrets[movedKey(stack, file)]
	if slices.Contains(list, name) {
		return data, nil
	}
	return SetMoved(data, stack, file, append(slices.Clone(list), name))
}
