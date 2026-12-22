// Package stacks joins what is known about the stacks of a host (prompt 6.3, architecture
// D-150): the containers from Docker, the files in the stacks directory and the files in the
// repository. Its answer is the state of each stack.
package stacks

import (
	"path"
	"slices"
	"strings"

	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/stackfiles"
)

// States of a stack (prompt 6.3). The ones about deploying come with stage B2.
const (
	NotInRepo     = "not-in-repo"     // only on the host
	InSync        = "in-sync"         // every file in the repository is the same on the host
	ChangedOnHost = "changed-on-host" // a file differs or is missing on the host
	NotDeployed   = "not-deployed"    // only in the repository
	Unknown       = "unknown"         // in the repository, but the files of the host are not known
)

// States of a file.
const (
	FileSame     = "same"
	FileDiffers  = "differs"
	FileMissing  = "missing"   // in the repository, not on the host
	FileOnlyHost = "only-host" // on the host, not in the repository
	FileUnknown  = "unknown"   // in the repository; the host does not tell whether it is the same
	FileIgnored  = "ignored"   // on the host, not in the repository, and .rosdockignore names it
)

// Stack is one stack of a host.
type Stack struct {
	Name  string `json:"name"`
	State string `json:"state"`
	// Dir is its folder on the host, "" if there is none.
	Dir string `json:"dir,omitempty"`
	// Outside: the folder is not in the stacks directory, so its files are out of reach.
	Outside    bool   `json:"outside,omitzero"`
	Project    string `json:"project,omitempty"` // the name Compose uses, if it is another one
	Containers int    `json:"containers"`
	Running    int    `json:"running"`
	Files      []File `json:"files,omitzero"`
	Truncated  bool   `json:"truncated,omitzero"` // there are more files on the host
	// Unclear: the host cannot tell which of its files hold secrets, so it reads only Compose
	// files and Dockerfiles; Cause is the other stack that is the reason, if known.
	Unclear bool   `json:"unclear,omitzero"`
	Cause   string `json:"cause,omitempty"`
	// ComposeFiles is compose_files of its file in the repository (D-169), nil without it.
	ComposeFiles []string `json:"compose_files,omitzero"`
}

// File is one file of a stack.
type File struct {
	Path  string `json:"path"`
	Kind  string `json:"kind,omitempty"` // "" if it is only in the repository
	Size  int64  `json:"size"`
	State string `json:"state"`
	// Readable: rosdock can take it over. A file that may hold secrets or is too large cannot.
	Readable bool `json:"readable,omitzero"`
	// Reserved: its name has a meaning of its own in the repository, so it stays on the host.
	Reserved bool `json:"reserved,omitzero"`
	// Compose: a file of the kind secret that is a Compose file too, because the host says so or
	// compose_files names it (D-169).
	Compose bool `json:"compose,omitzero"`
	// Moved: the same once the values are filled in that rosdock moved into the .env (D-163);
	// on the host they still stand in the file.
	Moved bool `json:"moved,omitzero"`
}

// Input is what Build joins.
type Input struct {
	Objects *protocol.StateObjects
	Scan    *protocol.StackScan // nil: not known yet
	// Repo holds the files of the host's stacks in the repository.
	Repo Repo
	// ComposeFiles gives compose_files of a stack of the host (D-169), nil without it.
	ComposeFiles func(stack string) []string
}

// Host is the result.
type Host struct {
	Stacks []Stack `json:"stacks"`
	// NoCompose are containers that were started without Compose: no stack can hold them.
	NoCompose []string `json:"no_compose,omitzero"`
}

const (
	labelProject = "com.docker.compose.project"
	labelDir     = "com.docker.compose.project.working_dir"
)

// Build returns the stacks of a host, sorted by name.
func Build(in Input) Host {
	byKey := map[string]*Stack{}
	stack := func(key, name string) *Stack {
		s := byKey[key]
		if s == nil {
			s = &Stack{Name: name}
			byKey[key] = s
		}
		return s
	}
	out := Host{Stacks: []Stack{}}
	scanned := in.Scan != nil && in.Scan.Problem == ""
	if scanned {
		for _, f := range in.Scan.Stacks {
			s := stack("dir:"+f.Name, f.Name)
			s.Dir, s.Truncated = path.Join(in.Scan.Dir, f.Name), f.Truncated
			s.Unclear, s.Cause = f.Unclear, f.Cause
			listed := in.composeFiles(f.Name)
			for _, x := range f.Files {
				own := Reserved(x.Path)
				kind, compose := x.Kind, x.Kind == protocol.FileSecret && x.Compose
				if slices.Contains(listed, x.Path) {
					switch kind {
					case protocol.FileSecret:
						compose = true
					case protocol.FileOther:
						kind = protocol.FileCompose
					}
				}
				s.Files = append(s.Files, File{Path: x.Path, Kind: kind, Size: x.Size, State: FileOnlyHost, Readable: x.Readable() && !own, Reserved: own, Compose: compose})
			}
		}
	}
	// Without the files of the host nobody knows its stacks directory: a stack of the repository
	// and the first one of the same folder name on the host are then taken for the same.
	claimed := map[string]string{}
	claim := func(dir string) bool {
		name := path.Base(dir)
		if scanned || len(in.Repo.Files[name]) == 0 {
			return false
		}
		if claimed[name] == "" {
			claimed[name] = dir
		}
		return claimed[name] == dir
	}
	inStacksDir := func(dir string) bool {
		return in.Scan != nil && path.Dir(dir) == path.Clean(in.Scan.Dir) && names.Stack(path.Base(dir)) == nil
	}
	if in.Objects != nil {
		// A folder in the stacks directory goes before one of the same name elsewhere.
		for i := range in.Objects.Containers {
			if wd := in.Objects.Containers[i].Labels[labelDir]; path.IsAbs(wd) && inStacksDir(path.Clean(wd)) {
				claimed[path.Base(path.Clean(wd))] = path.Clean(wd)
			}
		}
	}
	if in.Objects != nil {
		for i := range in.Objects.Containers {
			c := &in.Objects.Containers[i]
			project, wd := c.Labels[labelProject], c.Labels[labelDir]
			if project == "" {
				out.NoCompose = append(out.NoCompose, c.Name)
				continue
			}
			name, dir, key := project, "", "project:"+project
			if path.IsAbs(wd) {
				dir = path.Clean(wd)
				key = "path:" + dir
				if inStacksDir(dir) || claim(dir) {
					name, key = path.Base(dir), "dir:"+path.Base(dir)
				}
			}
			s := stack(key, name)
			if s.Dir == "" {
				s.Dir = dir
			}
			s.Outside = !strings.HasPrefix(key, "dir:") && in.Scan != nil
			if project != s.Name {
				s.Project = project
			}
			s.Containers++
			if c.State == "running" {
				s.Running++
			}
		}
	}
	for name := range in.Repo.Files {
		if len(in.Repo.Files[name]) > 0 {
			stack("dir:"+name, name)
		}
	}
	for key, s := range byKey {
		var repo, filled map[string]string
		var ignore Ignore
		if strings.HasPrefix(key, "dir:") {
			repo, ignore, filled = in.Repo.Files[s.Name], in.Repo.Ignore[s.Name], in.Repo.Filled[s.Name]
			s.ComposeFiles = in.composeFiles(s.Name)
		}
		s.ignore(repo, ignore)
		s.compare(repo, filled, in.Scan, scanned)
		out.Stacks = append(out.Stacks, *s)
	}
	slices.SortFunc(out.Stacks, func(a, b Stack) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.Dir, b.Dir)
	})
	slices.Sort(out.NoCompose)
	return out
}

func (in Input) composeFiles(stack string) []string {
	if in.ComposeFiles == nil {
		return nil
	}
	return in.ComposeFiles(stack)
}

// ignore marks the files of the host that .rosdockignore names and the repository does not
// hold: they are neither offered nor compared. A file in the repository is compared all the
// same.
func (s *Stack) ignore(repo map[string]string, ignore Ignore) {
	if ignore.Empty() {
		return
	}
	for i := range s.Files {
		if _, ok := repo[s.Files[i].Path]; !ok && ignore.Match(s.Files[i].Path) {
			s.Files[i].State, s.Files[i].Readable = FileIgnored, false
		}
	}
}

// compare sets the states of the stack and its files. filled holds the checksums of files with
// the moved values filled in.
func (s *Stack) compare(repo, filled map[string]string, scan *protocol.StackScan, scanned bool) {
	if len(repo) == 0 {
		s.State = NotInRepo
		return
	}
	sums := map[string]string{}
	onHost, data := false, []string(nil)
	if scanned {
		for _, f := range scan.Stacks {
			if f.Name != s.Name {
				continue
			}
			onHost, data = true, f.Data
			for _, x := range f.Files {
				sums[x.Path] = x.SHA256
			}
		}
	}
	switch {
	case !scanned, !onHost && scan.Truncated: // perhaps not reached
		s.State = Unknown
	case !onHost && s.Containers == 0:
		s.State = NotDeployed
	default:
		s.State = InSync
	}
	for i := range s.Files {
		f := &s.Files[i]
		want, ok := repo[f.Path]
		switch {
		case !ok:
			continue
		case sums[f.Path] == "":
			f.State = FileUnknown
		case sums[f.Path] == want:
			f.State = FileSame
		case filled[f.Path] != "" && sums[f.Path] == filled[f.Path]:
			f.State, f.Moved = FileSame, true
		default:
			f.State = FileDiffers
			s.State = ChangedOnHost
		}
	}
	paths := make([]string, 0, len(repo))
	for p := range repo {
		if _, ok := sums[p]; !ok {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	for _, p := range paths {
		// Missing only if the host would have told about it: not a file in a folder that a
		// container mounts, nor one whose content or size a scan leaves out.
		state := FileUnknown
		if s.State != Unknown && (!onHost || !s.Truncated && repo[p] != "" && stackfiles.Offered(p, data)) {
			state = FileMissing
		}
		s.Files = append(s.Files, File{Path: p, State: state})
		if s.State == InSync && state == FileMissing {
			s.State = ChangedOnHost
		}
	}
}
