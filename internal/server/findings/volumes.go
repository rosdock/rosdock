package findings

import (
	"regexp"
	"sort"

	"github.com/rosdock/rosdock/internal/protocol"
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

// stackRules: rosdock cannot read the files of the stacks, because the folder is not mounted.
func (r *run) stackRules() {
	if s := r.in.Stacks; s != nil && s.Problem == protocol.ScanNoDir {
		r.add(Info, CodeStacksNoDir, KindHost, r.in.Agent, "dir", s.Dir)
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
