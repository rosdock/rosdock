package agents

import (
	"context"
	"slices"
	"strconv"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/stackfiles"
)

// The Compose files of a stack named by hand (D-169): compose_files in
// <host>/<stack>/_rosdock.yml. A file it names counts as a Compose file, also one named like a
// password that only `docker compose -f` uses and that the host therefore cannot tell. The checks
// count the files the host names as well, so that a list never makes them looser.

// suggestCompose is the list that compose_files starts with: the files Compose starts the stack
// with, as the host says; from an older host the first of Compose's own names and overrides.
// Only what compose_files may hold: a file of a label that is not named like YAML, for example,
// stays out, so that the list can always be written.
func suggestCompose(folder protocol.StackFolder) []string {
	list := folder.Compose
	if len(list) == 0 {
		var exist []string
		for _, f := range folder.Files {
			if f.Kind == protocol.FileCompose {
				exist = append(exist, f.Path)
			}
		}
		list = stackfiles.DefaultCompose(exist)
	}
	var out []string
	for _, p := range list {
		if len(out) < rosdockyml.MaxComposeFiles && rosdockyml.CheckComposeFiles([]string{p}) == nil && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// checkComposeAdd checks files that a person names as Compose files: each a file of the scan of
// the kind secret or other, named like YAML, once, and not one the scan already counts as a
// Compose file. A mounted configuration file stays one: as a Compose file it could get ${NAME}.
func checkComposeAdd(add []string, offered map[string]protocol.StackFile) error {
	if len(add) > rosdockyml.MaxComposeFiles {
		return &InvalidError{Msg: "compose_files: at most " + strconv.Itoa(rosdockyml.MaxComposeFiles) + " files"}
	}
	seen := map[string]bool{}
	for _, p := range add {
		f, ok := offered[p]
		switch {
		case !ok, seen[p], !yamlName(p), composeFile(f), f.Kind != protocol.FileSecret && f.Kind != protocol.FileOther:
			return &InvalidError{Msg: "compose_files: " + strconv.Quote(clipPath(p)) + " is no other YAML file of the stack"}
		}
		if err := rosdockyml.CheckComposeFiles([]string{p}); err != nil {
			return invalid(err)
		}
		seen[p] = true
	}
	return nil
}

// withCompose returns the settings file of a stack, cur or a new one, with add at the end of
// compose_files; a file without the list starts it with suggest. It also returns the list.
func withCompose(cur []byte, suggest, add []string) ([]byte, []string, error) {
	if cur == nil {
		cur = rosdockyml.NewStackFile()
	}
	list, err := rosdockyml.ReadComposeFiles(cur)
	if err != nil {
		return nil, nil, invalid(err)
	}
	if list == nil {
		list = suggest
	}
	for _, p := range add {
		if !slices.Contains(list, p) {
			list = append(list, p)
		}
	}
	out, err := rosdockyml.SetComposeFiles(cur, list)
	if err != nil {
		return nil, nil, invalid(err)
	}
	return out, list, nil
}

// listedCompose is compose_files of a stack in the settings in effect.
func (r *Registry) listedCompose(host, stack string) []string {
	if c := r.Config(); c != nil {
		return c.ComposeFiles(host, stack)
	}
	return nil
}

// AddComposeFiles names files of a stack as its Compose files in compose_files (D-169), for a
// stack whose files the host cannot tell, such as one started with docker compose -f that does
// not run. Only files of the last scan, named like YAML, that do not count as Compose files yet.
func (r *Registry) AddComposeFiles(ctx context.Context, host, stack string, add []string, actor string) error {
	r.mu.Lock()
	a := r.host(host)
	var scan *protocol.StackScan
	if a != nil {
		scan = a.stacks.last.Scan
	}
	r.mu.Unlock()
	if a == nil {
		return ErrNotFound
	}
	if scan == nil || scan.Problem != "" {
		return ErrNotScanned
	}
	i := slices.IndexFunc(scan.Stacks, func(f protocol.StackFolder) bool { return f.Name == stack })
	if i < 0 {
		return ErrStackNotFound
	}
	if len(add) == 0 {
		return &InvalidError{Msg: "compose_files: name at least one file"}
	}
	folder := scan.Stacks[i]
	if err := checkComposeAdd(add, offer(folder.Files, scan.ComposeMarks, r.listedCompose(host, stack))); err != nil {
		return err
	}
	var list []string
	p := rosdockyml.StackPath(host, stack)
	err := r.editFiles(ctx, "compose-files", actor, r.o.Msgs.Must("commit.stack.composeFiles", map[string]string{"agent": host, "stack": stack, "files": joinMax(add, 10)}),
		func(_ context.Context, read func(string, []byte) ([]byte, error)) (map[string][]byte, error) {
			cur, err := read(p, nil)
			if err != nil {
				return nil, err
			}
			out, l, err := withCompose(cur, suggestCompose(folder), add)
			if err != nil {
				return nil, err
			}
			list = l
			return map[string][]byte{p: out}, nil
		})
	return r.done(ctx, err, audit.StackComposeFiles, host, actor, map[string]string{"stack": stack, "files": joinMax(list, 10)})
}
