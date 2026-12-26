package rosdockyml

import (
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

// What the file of an agent holds for the files of one stack (D-189): the names moved from them
// into the .env (moved_secrets, D-163) and the findings hidden in them (ignore.files, D-118),
// both keyed by stack/path. Removing a stack leaves them, so that restoring it from the archive
// can take them along; a new stack of the same name must not inherit them.

// StackLeft is what the file of an agent holds for the files of a stack, by the path in the
// stack.
type StackLeft struct {
	Moved  map[string][]string
	Hidden map[string]IgnoreEntry
}

// Blank reports whether a settings file holds nothing but comments.
func Blank(data []byte) bool { return blank(data) }

// Empty reports whether nothing is left.
func (l StackLeft) Empty() bool { return len(l.Moved) == 0 && len(l.Hidden) == 0 }

// LeftOf returns what the agent's file holds for the files of stack.
func LeftOf(data []byte, stack string) (StackLeft, error) {
	a, err := parseAgent(data)
	if err != nil {
		return StackLeft{}, err
	}
	var out StackLeft
	for k, list := range a.MovedSecrets {
		if file, ok := strings.CutPrefix(k, stack+"/"); ok {
			if out.Moved == nil {
				out.Moved = map[string][]string{}
			}
			out.Moved[file] = slices.Clone(list)
		}
	}
	if a.Ignore != nil {
		for k, e := range a.Ignore.Files {
			if file, ok := strings.CutPrefix(k, stack+"/"); ok {
				if out.Hidden == nil {
					out.Hidden = map[string]IgnoreEntry{}
				}
				out.Hidden[file] = IgnoreEntry{Codes: slices.Clone(e.Codes), Reason: e.Reason}
			}
		}
	}
	return out, nil
}

// DropStack returns the agent's file without what it holds for the files of stack; data as it
// is when it holds nothing.
func DropStack(data []byte, stack string) ([]byte, error) {
	left, err := LeftOf(data, stack)
	if err != nil || left.Empty() {
		return data, err
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	dropPrefix(root, stack+"/", true)
	return checkedAgent(finish(data, doc, root))
}

// DropGlobalFiles returns the global file without the findings it hides in the files of stack
// of agent, which it names by their whole path; data as it is when it hides none.
func DropGlobalFiles(data []byte, agent, stack string) ([]byte, error) {
	g, err := parseGlobal(data)
	if err != nil {
		return data, err
	}
	prefix := agent + "/" + stack + "/"
	found := false
	if g.Ignore != nil {
		for k := range g.Ignore.Files {
			found = found || strings.HasPrefix(k, prefix)
		}
	}
	if !found {
		return data, nil
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	dropPrefix(root, prefix, false)
	return checkedGlobal(finish(data, doc, root))
}

// dropPrefix removes the keys that start with prefix from ignore.files and, with moved, from
// moved_secrets, and the sections left empty.
func dropPrefix(root *yaml.Node, prefix string, moved bool) {
	drop := func(m *yaml.Node) {
		if m == nil || m.Kind != yaml.MappingNode {
			return
		}
		for i := 0; i+1 < len(m.Content); {
			if strings.HasPrefix(m.Content[i].Value, prefix) {
				remove(m, m.Content[i].Value)
				continue
			}
			i += 2
		}
	}
	if m := lookup(root, "moved_secrets"); moved && m != nil {
		drop(m)
		if len(m.Content) == 0 {
			remove(root, "moved_secrets")
		}
	}
	if ign := lookup(root, "ignore"); ign != nil && ign.Kind == yaml.MappingNode {
		if m := lookup(ign, "files"); m != nil {
			drop(m)
			if len(m.Content) == 0 {
				remove(ign, "files")
			}
		}
		if len(ign.Content) == 0 {
			remove(root, "ignore")
		}
	}
}

// PutStack returns the file, in the form of the file of an agent, with left set for the files
// of stack: the names moved from each and the findings hidden in each, replacing what it held for
// the same paths. The archive keeps what a stack left this way under the name of its entry
// (D-189).
func PutStack(data []byte, stack string, left StackLeft) ([]byte, error) {
	if _, err := parseAgent(data); err != nil {
		return nil, err
	}
	if left.Empty() {
		return data, nil
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	if len(left.Moved) > 0 {
		m := child(root, "moved_secrets", yaml.MappingNode)
		for _, file := range slices.Sorted(maps.Keys(left.Moved)) {
			if err := putKey(m, movedKey(stack, file), slices.Sorted(slices.Values(left.Moved[file])), false); err != nil {
				return nil, err
			}
		}
	}
	if len(left.Hidden) > 0 {
		m := child(child(root, "ignore", yaml.MappingNode), "files", yaml.MappingNode)
		for _, file := range slices.Sorted(maps.Keys(left.Hidden)) {
			if err := putKey(m, stack+"/"+file, left.Hidden[file], false); err != nil {
				return nil, err
			}
		}
	}
	return checkedAgent(dump(doc))
}
