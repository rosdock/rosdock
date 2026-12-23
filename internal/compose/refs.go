// Package compose runs the Compose CLI for deploying (prompt 6.9) and reads what it says
// about a project: the services, their mounts and the access to the host they get
// (architecture D-176, D-183). The CLI has full access to the Docker socket (architecture
// 8.4), so everything it is given is checked first.
package compose

import (
	"errors"
	"fmt"
	"path"
	"slices"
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
	Why  string // why it is refused, if not because it lies outside
}

func (e *RefError) Error() string {
	if e.Why != "" {
		return fmt.Sprintf("%s: %q %s", e.File, e.Ref, e.Why)
	}
	return fmt.Sprintf("%s: %q lies outside the folder of the stack or is an address", e.File, e.Ref)
}

func (e *RefError) Unwrap() error { return ErrRefused }

// maxIncludes bounds the Compose files that CheckRefs follows.
const maxIncludes = 64

// CheckRefs checks the Compose files of a stack before Compose sees them (D-183): include and
// extends must name files of the stack, never an address that Compose would fetch, and
// env_file and label_file must lie inside the folder of the stack. files are the files of the
// stack by their paths; list is the list of D-182, or nil for Compose's own names. A reference
// that holds a variable or the home folder is refused, because it could lead anywhere, as is
// one to a file the repository does not hold: Compose would read what lies on the host. It
// fails closed: a Compose file that rosdock cannot read as one YAML document is refused, as is
// project_directory of an include, which moves the base of the paths. Merge keys (<<) are
// followed. A tag other than the plain ones of YAML and Compose's !reset and !override is
// refused: !!binary would hide a key from this check that Compose decodes. It returns what
// Compose reads.
func CheckRefs(files map[string][]byte, list []string) (Refs, error) {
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
		queue = append(queue, ref{f, "."}) // with --project-directory, paths of these are taken from the stack
	}
	seen, envs, absent := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for len(queue) > 0 {
		r := queue[0]
		queue = queue[1:]
		if seen[r.file] {
			continue
		}
		if seen[r.file] = true; len(seen) > maxIncludes {
			return Refs{}, &RefError{File: r.file, Ref: r.file, Why: "is one more than the 64 Compose files rosdock follows"}
		}
		b, ok := files[r.file]
		if !ok {
			return Refs{}, &RefError{File: r.file, Ref: r.file, Why: "is not a file of the repository"}
		}
		doc, err := yamlx.Parse(b, yamlx.Default)
		if err != nil {
			return Refs{}, &RefError{File: r.file, Ref: r.file, Why: "cannot be read as one YAML document: " + err.Error()}
		}
		if err := checkTags(doc, r.file); err != nil {
			return Refs{}, err
		}
		if len(doc.Content) == 0 {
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
		// file checks that p names a file of the repository inside the stack.
		file := func(p, base string) (string, error) {
			q, ok := inside(p, base)
			if !ok {
				return "", &RefError{File: r.file, Ref: p}
			}
			if _, ok := files[q]; !ok {
				return "", &RefError{File: r.file, Ref: p, Why: "is not a file of the repository; Compose would read the one on the host"}
			}
			return q, nil
		}
		follow := func(p, base string) error {
			q, err := file(p, base)
			if err != nil {
				return err
			}
			queue = append(queue, ref{q, path.Dir(q)})
			return nil
		}
		plain := func(p, base string) error {
			_, err := file(p, base)
			return err
		}
		// An include without env_file reads the .env beside the included file.
		implicit := func(p string) {
			if q, ok := inside(p, r.base); ok {
				env := path.Join(path.Dir(q), ".env")
				if _, ok := files[env]; ok {
					envs[env] = true
				} else {
					absent[env] = true
				}
			}
		}
		for _, n := range items(value(top, "include")) {
			if n.Kind == yaml.ScalarNode {
				if err := follow(n.Value, r.base); err != nil {
					return Refs{}, err
				}
				implicit(n.Value)
				continue
			}
			if value(n, "project_directory") != nil {
				return Refs{}, &RefError{File: r.file, Ref: "project_directory", Why: "moves the folder the paths are taken from; rosdock does not take it"}
			}
			paths, envFiles := scalars(value(n, "path")), scalars(value(n, "env_file"))
			for _, p := range paths {
				if err := follow(p, r.base); err != nil {
					return Refs{}, err
				}
			}
			for _, p := range envFiles {
				if err := plain(p, r.base); err != nil {
					return Refs{}, err
				}
				q, _ := inside(p, r.base)
				envs[q] = true
			}
			if len(envFiles) == 0 && len(paths) > 0 {
				implicit(paths[0]) // the folder of the first file is the project folder of the include
			}
		}
		for _, kv := range pairs(value(top, "services"), 0) {
			sv := kv[1]
			if ext := value(sv, "extends"); ext != nil && ext.Kind == yaml.MappingNode {
				if f := scalar(ext, "file"); f != "" {
					if err := follow(f, r.base); err != nil {
						return Refs{}, err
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
						return Refs{}, err
					}
				}
			}
		}
	}
	keys := func(m map[string]bool) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		slices.Sort(out)
		return out
	}
	for k := range envs {
		seen[k] = true
	}
	return Refs{Read: keys(seen), Absent: keys(absent)}, nil
}

// Refs is what CheckRefs found that Compose reads.
type Refs struct {
	// Read are the Compose files and the env files of includes, relative to the stack, sorted.
	Read []string
	// Absent are env files that Compose reads if they exist, the .env beside an included file
	// without env_file, and that the repository does not hold: they must not exist on the host.
	Absent []string
}

// plainTags are the tags CheckRefs takes: those YAML gives plain values, and Compose's own.
var plainTags = map[string]bool{"!!str": true, "!!int": true, "!!bool": true, "!!null": true, "!!float": true,
	"!!map": true, "!!seq": true, "!!merge": true, "!!timestamp": true, "!reset": true, "!override": true}

// checkTags refuses a node with a tag that is not plain, anywhere in n. Aliases are not
// followed: their targets are in the tree.
func checkTags(n *yaml.Node, file string) error {
	if n == nil || n.Kind == yaml.AliasNode {
		return nil
	}
	if n.Kind != yaml.DocumentNode && !plainTags[n.ShortTag()] {
		return &RefError{File: file, Ref: n.ShortTag(), Why: "is a YAML tag that rosdock does not take"}
	}
	for _, c := range n.Content {
		if err := checkTags(c, file); err != nil {
			return err
		}
	}
	return nil
}

// maxMerge bounds how deep CheckRefs follows merge keys.
const maxMerge = 16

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

// value returns the value of key in the mapping n, or nil; a key of the mapping itself comes
// before one merged in with <<, as in YAML.
func value(n *yaml.Node, key string) *yaml.Node {
	for _, kv := range pairs(n, 0) {
		if kv[0].Value == key {
			return kv[1]
		}
	}
	return nil
}

// pairs returns the keys and values of the mapping n, with those merged in by << after its
// own, each key once.
func pairs(n *yaml.Node, depth int) [][2]*yaml.Node {
	n = deref(n)
	if n == nil || n.Kind != yaml.MappingNode || depth > maxMerge {
		return nil
	}
	var own, merged [][2]*yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := deref(n.Content[i]), deref(n.Content[i+1])
		if k == nil || k.Kind != yaml.ScalarNode || v == nil {
			continue
		}
		if k.Value == "<<" {
			for _, m := range items(v) {
				merged = append(merged, pairs(m, depth+1)...)
			}
			continue
		}
		own = append(own, [2]*yaml.Node{k, v})
	}
	out := make([][2]*yaml.Node, 0, len(own)+len(merged))
	seen := map[string]bool{}
	for _, kv := range slices.Concat(own, merged) {
		if !seen[kv[0].Value] {
			seen[kv[0].Value] = true
			out = append(out, kv)
		}
	}
	return out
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
