package protocol

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"time"
)

// Keys of the objects: containers, networks and images by ID, volumes by name.
func containerKey(c *Container) string { return c.ID }
func networkKey(n *Network) string     { return n.ID }
func volumeKey(v *Volume) string       { return v.Name }
func imageKey(m *Image) string         { return m.ID }

func byContainer(a, b Container) int {
	return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
}
func byNetwork(a, b Network) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID)) }
func byVolume(a, b Volume) int   { return cmp.Compare(a.Name, b.Name) }
func byImage(a, b Image) int     { return cmp.Compare(a.ID, b.ID) }

// SortObjects puts the lists into their fixed order: containers and networks by name, then
// ID; volumes by name; images by ID.
func SortObjects(o *StateObjects) {
	slices.SortFunc(o.Containers, byContainer)
	slices.SortFunc(o.Networks, byNetwork)
	slices.SortFunc(o.Volumes, byVolume)
	slices.SortFunc(o.Images, byImage)
}

// SameHost compares host data without the clock: of SystemTime only the UTC offset counts.
func SameHost(a, b *Host) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, y := *a, *b
	x.SystemTime, y.SystemTime = offset(x.SystemTime), offset(y.SystemTime)
	return x == y
}

func offset(t string) string {
	p, err := time.Parse(time.RFC3339Nano, t)
	if err != nil {
		return t
	}
	return p.Format("-07:00")
}

// Diff returns what changed from prev to next: new and changed objects in upsert, removed
// ones in del; nil for nothing. prev nil means nothing was sent yet: everything is new.
func Diff(prev, next *StateObjects) (upsert *StateObjects, del *StateDelete) {
	if prev == nil {
		prev = &StateObjects{}
	}
	up, d := &StateObjects{}, &StateDelete{}
	if next.Host != nil && !SameHost(prev.Host, next.Host) {
		up.Host = next.Host
	}
	if next.DiskUsage != nil && !reflect.DeepEqual(prev.DiskUsage, next.DiskUsage) {
		up.DiskUsage = next.DiskUsage
	}
	up.Containers, d.Containers = diffList(prev.Containers, next.Containers, containerKey)
	up.Networks, d.Networks = diffList(prev.Networks, next.Networks, networkKey)
	up.Volumes, d.Volumes = diffList(prev.Volumes, next.Volumes, volumeKey)
	up.Images, d.Images = diffList(prev.Images, next.Images, imageKey)
	if reflect.DeepEqual(*up, StateObjects{}) {
		up = nil
	}
	if reflect.DeepEqual(*d, StateDelete{}) {
		d = nil
	}
	return up, d
}

func diffList[T any](prev, next []T, key func(*T) string) (up []T, del []string) {
	old := make(map[string]*T, len(prev))
	for i := range prev {
		old[key(&prev[i])] = &prev[i]
	}
	for i := range next {
		k := key(&next[i])
		if o, ok := old[k]; !ok || !reflect.DeepEqual(*o, next[i]) {
			up = append(up, next[i])
		}
		delete(old, k)
	}
	for k := range old {
		del = append(del, k)
	}
	slices.Sort(del)
	return up, del
}

// Apply returns base with a delta applied; base stays unchanged. It refuses a result beyond
// the limits of this package.
func Apply(base, upsert *StateObjects, del *StateDelete) (*StateObjects, error) {
	if base == nil {
		base = &StateObjects{}
	}
	if upsert == nil {
		upsert = &StateObjects{}
	}
	if del == nil {
		del = &StateDelete{}
	}
	out := &StateObjects{Host: base.Host, DiskUsage: base.DiskUsage}
	if upsert.Host != nil {
		out.Host = upsert.Host
	}
	if upsert.DiskUsage != nil {
		out.DiskUsage = upsert.DiskUsage
	}
	out.Containers = applyList(base.Containers, upsert.Containers, del.Containers, containerKey, byContainer)
	out.Networks = applyList(base.Networks, upsert.Networks, del.Networks, networkKey, byNetwork)
	out.Volumes = applyList(base.Volumes, upsert.Volumes, del.Volumes, volumeKey, byVolume)
	out.Images = applyList(base.Images, upsert.Images, del.Images, imageKey, byImage)
	if len(out.Containers) > MaxContainers || len(out.Networks) > MaxNetworks || len(out.Volumes) > MaxVolumes ||
		len(out.Images) > MaxImages {
		return nil, fmt.Errorf("%w: too many objects", ErrPayload)
	}
	return out, nil
}

func applyList[T any](base, up []T, del []string, key func(*T) string, order func(a, b T) int) []T {
	if len(up) == 0 && len(del) == 0 {
		return base
	}
	gone := make(map[string]bool, len(up)+len(del))
	for _, k := range del {
		gone[k] = true
	}
	for i := range up {
		gone[key(&up[i])] = true
	}
	out := make([]T, 0, len(base)+len(up))
	for i := range base {
		if !gone[key(&base[i])] {
			out = append(out, base[i])
		}
	}
	out = append(out, up...)
	slices.SortFunc(out, order)
	return out
}
