// Package yamlx parses YAML from outside with limits (prompt 5.6, threat model M-FS-06):
// size, nesting depth and the number of nodes after expanding aliases, so that a small
// file cannot blow up into a huge structure ("billion laughs"). Exactly one document,
// no duplicate keys, and unknown fields are an error when decoding into a struct.
package yamlx

import (
	"errors"
	"fmt"

	"go.yaml.in/yaml/v4"
	"go.yaml.in/yaml/v4/plugin/loaderlimits"
)

// Limits bound what a document may contain.
type Limits struct {
	MaxBytes int // size of the input
	MaxDepth int // nesting of sequences and mappings, aliases expanded
	MaxNodes int // nodes after expanding every alias
}

// Default limits fit Compose files and _rosdock.yml with plenty of room.
var Default = Limits{MaxBytes: 1 << 20, MaxDepth: 64, MaxNodes: 100_000}

// ErrLimit is wrapped by every error for a document that exceeds a limit.
var ErrLimit = errors.New("YAML limit exceeded")

// Parse checks data against the limits and returns its document node.
func Parse(data []byte, l Limits) (*yaml.Node, error) {
	if len(data) > l.MaxBytes {
		return nil, fmt.Errorf("%w: %d bytes, limit %d", ErrLimit, len(data), l.MaxBytes)
	}
	var doc yaml.Node
	if err := yaml.Load(data, &doc, options(l, false)...); err != nil {
		return nil, err
	}
	w := walker{limits: l, size: map[*yaml.Node]int{}, depth: map[*yaml.Node]int{}, active: map[*yaml.Node]bool{}}
	nodes, depth, err := w.measure(&doc)
	if err != nil {
		return nil, err
	}
	if nodes > l.MaxNodes {
		return nil, fmt.Errorf("%w: %d nodes after expanding aliases, limit %d", ErrLimit, nodes, l.MaxNodes)
	}
	if depth > l.MaxDepth {
		return nil, fmt.Errorf("%w: nesting depth %d, limit %d", ErrLimit, depth, l.MaxDepth)
	}
	return &doc, nil
}

// Decode checks data like Parse and decodes it into out. Decoding into a struct refuses
// fields the struct does not have.
func Decode(data []byte, out any, l Limits) error {
	if _, err := Parse(data, l); err != nil {
		return err
	}
	return yaml.Load(data, out, options(l, true)...)
}

func options(l Limits, known bool) []yaml.Option {
	opts := []yaml.Option{
		yaml.WithV4Defaults(),
		yaml.WithUniqueKeys(true),
		yaml.WithPlugin(loaderlimits.New(loaderlimits.DepthValue(l.MaxDepth))),
	}
	if known {
		opts = append(opts, yaml.WithKnownFields())
	}
	return opts
}

// walker counts nodes and depth with every alias expanded, without expanding anything:
// the size of an anchored node is computed once and reused.
type walker struct {
	limits Limits
	size   map[*yaml.Node]int
	depth  map[*yaml.Node]int
	active map[*yaml.Node]bool // on the current path, to catch alias cycles
}

func (w *walker) measure(n *yaml.Node) (nodes, depth int, err error) {
	if n == nil {
		return 0, 0, nil
	}
	if s, ok := w.size[n]; ok {
		return s, w.depth[n], nil
	}
	if w.active[n] {
		return 0, 0, fmt.Errorf("%w: alias refers to itself", ErrLimit)
	}
	w.active[n] = true
	defer delete(w.active, n)

	if n.Kind == yaml.MappingNode {
		if err := uniqueKeys(n); err != nil {
			return 0, 0, err
		}
	}
	nodes, depth = 1, 0
	children := n.Content
	if n.Kind == yaml.AliasNode {
		children = []*yaml.Node{n.Alias}
	}
	for _, c := range children {
		cn, cd, err := w.measure(c)
		if err != nil {
			return 0, 0, err
		}
		nodes += cn
		if nodes > w.limits.MaxNodes || nodes < 0 {
			return 0, 0, fmt.Errorf("%w: more than %d nodes after expanding aliases", ErrLimit, w.limits.MaxNodes)
		}
		depth = max(depth, cd)
	}
	if n.Kind == yaml.SequenceNode || n.Kind == yaml.MappingNode {
		depth++
	}
	if depth > w.limits.MaxDepth {
		return 0, 0, fmt.Errorf("%w: nesting depth above %d", ErrLimit, w.limits.MaxDepth)
	}
	w.size[n], w.depth[n] = nodes, depth
	return nodes, depth, nil
}

// uniqueKeys refuses a mapping with the same scalar key twice. Loading into a node does not
// check this, and a duplicate key would hide one of two values from a reviewer.
func uniqueKeys(m *yaml.Node) error {
	seen := make(map[string]bool, len(m.Content)/2)
	for i := 0; i+1 < len(m.Content); i += 2 {
		k := m.Content[i]
		if k.Kind != yaml.ScalarNode {
			continue
		}
		id := k.ShortTag() + "\x00" + k.Value
		if seen[id] {
			return fmt.Errorf("line %d: key %q appears twice", k.Line, k.Value)
		}
		seen[id] = true
	}
	return nil
}
