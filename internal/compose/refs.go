// Package compose runs the Compose CLI for deploying (prompt 6.9) and reads what it says
// about a project: the services, their mounts and the access to the host they get
// (architecture D-176, D-183). The CLI has full access to the Docker socket (architecture
// 8.4), so everything it is given is checked first.
package compose

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/rosdock/rosdock/internal/stackfiles"
	"github.com/rosdock/rosdock/internal/yamlx"
)

// ErrRefused is wrapped by the error of CheckRefs.
var ErrRefused = errors.New("compose: a file names something outside the stack")

// RefError names the file and the reference that CheckRefs refused.
type RefError struct {
	File string // the Compose file, relative to the stack
	Ref  string // what it names
}

func (e *RefError) Error() string {
	return fmt.Sprintf("%s: %q lies outside the folder of the stack or is an address", e.File, e.Ref)
}

func (e *RefError) Unwrap() error { return ErrRefused }

// maxIncludes bounds the Compose files that CheckRefs follows.
const maxIncludes = 64

// CheckRefs checks the Compose files of a stack before Compose sees them (D-183): include and
// extends must name files of the stack, never an address that Compose would fetch, and
// env_file and label_file must lie inside the folder of the stack. files are the files of the
// stack by their paths; list is the list of D-182, or nil for Compose's own names. A reference
// that holds a variable or the home folder is refused, because it could lead anywhere. A
// Compose file that is not valid YAML is left to Compose, which says what is wrong with it.
func CheckRefs(files map[string][]byte, list []string) error {
	if len(list) == 0 {
		names := make([]string, 0, len(files))
		for p := range files {
			names = append(names, p)
		}
		list = stackfiles.DefaultCompose(names)
	}
	type ref struct{ file, base string }
	queue := make([]ref, 0, len(list))
	for _, f := range list {
		queue = append(queue, ref{f, "."})
	}
	seen := map[string]bool{}
	for len(queue) > 0 {
		r := queue[0]
		queue = queue[1:]
		if seen[r.file] {
			continue
		}
		if seen[r.file] = true; len(seen) > maxIncludes {
			return &RefError{File: r.file, Ref: "more than 64 included files"}
		}
		b, ok := files[r.file]
		if !ok {
			continue // Compose says that the file is missing
		}
		doc, err := yamlx.Parse(b, yamlx.Default)
		if err != nil || len(doc.Content) == 0 {
			continue
		}
		top := deref(doc.Content[0])
		// inside resolves p against base and reports whether it stays in the stack.
		inside := func(p, base string) (string, bool) {
			if p == "" || strings.ContainsAny(p, "$~") || strings.Contains(p, "://") || strings.HasPrefix(p, "git@") ||
				strings.HasPrefix(p, "oci:") || path.IsAbs(p) || strings.Contains(p, "\\") {
				return "", false
			}
			q := path.Join(base, p)
			return q, q != ".." && !strings.HasPrefix(q, "../")
		}
		follow := func(p, base string) error {
			q, ok := inside(p, base)
			if !ok {
				return &RefError{File: r.file, Ref: p}
			}
			queue = append(queue, ref{q, path.Dir(q)})
			return nil
		}
		plain := func(p, base string) error {
			if _, ok := inside(p, base); !ok {
				return &RefError{File: r.file, Ref: p}
			}
			return nil
		}
		for _, n := range items(value(top, "include")) {
			if n.Kind == yaml.ScalarNode {
				if err := follow(n.Value, r.base); err != nil {
					return err
				}
				continue
			}
			base := r.base
			if pd := scalar(n, "project_directory"); pd != "" {
				q, ok := inside(pd, r.base)
				if !ok {
					return &RefError{File: r.file, Ref: pd}
				}
				base = q
			}
			for _, p := range scalars(value(n, "path")) {
				if err := follow(p, r.base); err != nil {
					return err
				}
			}
			for _, p := range scalars(value(n, "env_file")) {
				if err := plain(p, base); err != nil {
					return err
				}
			}
		}
		services := value(top, "services")
		if services == nil || services.Kind != yaml.MappingNode {
			continue
		}
		for i := 1; i < len(services.Content); i += 2 {
			sv := deref(services.Content[i])
			if ext := value(sv, "extends"); ext != nil && ext.Kind == yaml.MappingNode {
				if f := scalar(ext, "file"); f != "" {
					if err := follow(f, r.base); err != nil {
						return err
					}
				}
			}
			for _, key := range []string{"env_file", "label_file"} {
				for _, n := range items(value(sv, key)) {
					p := n.Value
					if n.Kind == yaml.MappingNode {
						p = scalar(n, "path")
					}
					if err := plain(p, r.base); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// deref follows an alias.
func deref(n *yaml.Node) *yaml.Node {
	for n != nil && (n.Kind == yaml.DocumentNode || n.Kind == yaml.AliasNode) {
		if n.Kind == yaml.AliasNode {
			n = n.Alias
		} else if len(n.Content) > 0 {
			n = n.Content[0]
		} else {
			return nil
		}
	}
	return n
}

// value returns the value of key in the mapping n, or nil.
func value(n *yaml.Node, key string) *yaml.Node {
	n = deref(n)
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if k := deref(n.Content[i]); k != nil && k.Kind == yaml.ScalarNode && k.Value == key {
			return deref(n.Content[i+1])
		}
	}
	return nil
}

// scalar returns the scalar value of key in n, or "".
func scalar(n *yaml.Node, key string) string {
	if v := value(n, key); v != nil && v.Kind == yaml.ScalarNode {
		return v.Value
	}
	return ""
}

// items returns the elements of a sequence, or n itself if it is a single value.
func items(n *yaml.Node) []*yaml.Node {
	n = deref(n)
	switch {
	case n == nil:
		return nil
	case n.Kind == yaml.SequenceNode:
		out := make([]*yaml.Node, 0, len(n.Content))
		for _, c := range n.Content {
			if c = deref(c); c != nil {
				out = append(out, c)
			}
		}
		return out
	}
	return []*yaml.Node{n}
}

// scalars returns the scalar elements of n.
func scalars(n *yaml.Node) []string {
	var out []string
	for _, c := range items(n) {
		if c.Kind == yaml.ScalarNode {
			out = append(out, c.Value)
		}
	}
	return out
}
