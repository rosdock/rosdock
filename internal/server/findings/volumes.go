package findings

import (
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// Hints that stood on the pages of a host beside the findings (D-159): volumes without a name
// or without a container, the stacks folder that is not mounted, and labels of Sablier and
// dnsweaver that do nothing.

// anonymousVolume is the name Docker gives a volume made without one: 64 hexadecimal digits.
var anonymousVolume = regexp.MustCompile(`^[0-9a-f]{64}$`)

// volumeRules: a container that uses a volume without a name gets it back empty after
// docker compose down; a volume without a container is left over, and one of a Compose
// project with no container left is most likely the volume of a project that was renamed.
func (r *run) volumeRules() {
	used := map[string]bool{}
	projects := map[string]bool{}
	for i := range r.objs.Containers {
		c := &r.objs.Containers[i]
		if p := c.Labels[labelProject]; p != "" {
			projects[p] = true
		}
		var dest []string
		seen := map[string]bool{}
		for _, m := range c.Mounts {
			if m.Type != "volume" || m.Name == "" {
				continue
			}
			used[m.Name] = true
			if anonymousVolume.MatchString(m.Name) && !seen[m.Destination] {
				seen[m.Destination] = true
				dest = append(dest, m.Destination)
			}
		}
		if len(dest) > 0 {
			sort.Strings(dest)
			r.add(Info, CodeVolumeUnnamed, KindContainer, c.Name, "count", itoa(len(dest)), "destinations", joinMax(dest, maxListed))
		}
	}
	for _, v := range r.objs.Volumes {
		if used[v.Name] {
			continue
		}
		if p := v.Labels[labelProject]; p != "" && !projects[p] {
			r.add(Info, CodeVolumeProjectGone, KindVolume, v.Name, "project", p)
			continue
		}
		r.add(Info, CodeVolumeOrphaned, KindVolume, v.Name)
	}
}

// stackRules: rosdock cannot read the files of the stacks, because the folder is not mounted;
// compose_files of a stack (D-169) names a file the host does not have, or the stack runs with
// other Compose files than it names.
func (r *run) stackRules() {
	s := r.in.Stacks
	if s != nil && s.Problem == protocol.ScanNoDir {
		r.add(Info, CodeStacksNoDir, KindHost, r.in.Agent, "dir", s.Dir)
	}
	r.fileSettingRules()
	if s == nil || s.Problem != "" || r.cfg == nil {
		return
	}
	for _, f := range s.Stacks {
		listed := r.cfg.ComposeFiles(r.in.Agent, f.Name)
		if listed == nil {
			continue
		}
		object := f.Name + "/" + rosdockyml.FileName
		if !f.Truncated {
			var missing []string
			for _, p := range listed {
				if !slices.ContainsFunc(f.Files, func(x protocol.StackFile) bool { return x.Path == p }) && !inDataDir(p, f.Data) {
					missing = append(missing, p)
				}
			}
			if len(missing) > 0 {
				r.add(Warning, CodeStackComposeMissing, KindFile, object, "stack", f.Name, "files", joinMax(missing, maxListed))
			}
		}
		if started := r.startedWith(path.Join(s.Dir, f.Name)); len(started) > 0 && !slices.Equal(started, listed) {
			r.add(Info, CodeStackComposeDiffers, KindFile, object, "stack", f.Name, "files", joinMax(started, maxListed), "listed", joinMax(listed, maxListed))
		}
	}
}

// fileSettingRules finds entries of files (D-177) that name no file the repository holds for
// the stack: a deploy passes them over.
func (r *run) fileSettingRules() {
	if r.cfg == nil || r.in.RepoFiles == nil {
		return
	}
	for _, stack := range r.cfg.FileSettingStacks(r.in.Agent) {
		var missing []string
		for p := range r.cfg.FileSettings(r.in.Agent, stack) {
			if _, ok := r.in.RepoFiles[stack][p]; !ok {
				missing = append(missing, p)
			}
		}
		if len(missing) > 0 {
			slices.Sort(missing)
			r.add(Warning, CodeStackFilesMissing, KindFile, stack+"/"+rosdockyml.FileName, "stack", stack, "files", joinMax(missing, maxListed))
		}
	}
}

// startedWith returns the Compose files that the labels of the containers in the folder dir of a
// stack name, relative to it and in their order; nil if none of them runs from there.
func (r *run) startedWith(dir string) []string {
	if r.objs == nil {
		return nil
	}
	var out []string
	for i := range r.objs.Containers {
		c := &r.objs.Containers[i]
		if path.Clean(c.Labels[labelWorkingDir]) != dir || c.Labels[labelConfigFiles] == "" {
			continue
		}
		var files []string
		for _, f := range strings.Split(c.Labels[labelConfigFiles], ",") {
			if f = strings.TrimSpace(f); f == "" {
				continue
			}
			if !path.IsAbs(f) {
				f = path.Join(dir, f)
			}
			rel, ok := strings.CutPrefix(path.Clean(f), dir+"/")
			if !ok {
				rel = f // outside the folder: it differs from every list
			}
			files = append(files, rel)
		}
		if out == nil || len(files) > len(out) {
			out = files
		}
	}
	return out
}

// inDataDir reports whether p lies in a folder that containers mount, which the host does not
// search.
func inDataDir(p string, data []string) bool {
	for d := path.Dir(p); ; d = path.Dir(d) {
		if slices.Contains(data, d) {
			return true
		}
		if d == "." || d == "/" {
			return false
		}
	}
}

// integrationRules: labels of Sablier it cannot read, and labels of dnsweaver on a host where no
// dnsweaver runs. Both only where the integration is on (D-147, D-158): the routes have no
// Sablier and no DNS otherwise.
func (r *run) integrationRules() {
	for _, s := range r.rh.Sleepers {
		if len(s.Invalid) > 0 {
			r.add(Warning, CodeSablierLabelInvalid, KindContainer, s.Container, "labels", joinMax(s.Invalid, maxListed))
		}
	}
	if d := r.rh.DNS; d != nil && d.Container == "" {
		names := map[string][]string{}
		seen := map[[2]string]bool{}
		var order []string
		for _, rec := range d.Records {
			if _, ok := names[rec.Container]; !ok {
				order = append(order, rec.Container)
			}
			if k := [2]string{rec.Container, rec.Name}; !seen[k] {
				seen[k] = true
				names[rec.Container] = append(names[rec.Container], rec.Name)
			}
		}
		for _, c := range order {
			r.add(Info, CodeDNSWeaverNoReader, KindContainer, c, "names", joinMax(names[c], maxListed))
		}
	}
}
