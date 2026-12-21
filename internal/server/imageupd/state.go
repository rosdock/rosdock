package imageupd

import (
	"slices"
	"strings"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/buildbase"
)

// Labels on containers (prompt 2.1: the meaning of the old version).
const (
	LabelMode = "rosdock.update"      // "off" or "digest"
	LabelTags = "rosdock.update.tags" // pattern for the tags of an upgrade
	LabelBase = "rosdock.update.base" // base of a self-built image, "image:tag" or "image:tag@sha256:…"
	// LabelOCIBase is the standard label for the image a build started from. rosdock takes it
	// for an image built on the host when no other source names its base.
	LabelOCIBase = "org.opencontainers.image.base.name"
	labelProject = "com.docker.compose.project"
)

// Index is the image list of a host, for looking up the image of a container.
type Index struct {
	byID   map[string]protocol.Image
	byTag  map[string]string   // full reference with tag -> image ID
	byRepo map[string][]string // registry/repo -> full references with tag
}

// NewIndex indexes the images of a host. nil images (none delivered) give a nil index.
func NewIndex(images []protocol.Image) *Index {
	if images == nil {
		return nil
	}
	x := &Index{byID: map[string]protocol.Image{}, byTag: map[string]string{}, byRepo: map[string][]string{}}
	for _, im := range images {
		x.byID[im.ID] = im
		for _, t := range im.Tags {
			if r, ok := ParseRef(t); ok && r.Tag != "" && r.Digest == "" {
				x.byTag[r.String()] = im.ID
				x.byRepo[r.Name()] = append(x.byRepo[r.Name()], r.String())
			}
		}
	}
	return x
}

// Labels returns the labels of an image of the host, nil if unknown.
func (x *Index) Labels(id string) map[string]string {
	if x == nil {
		return nil
	}
	return x.byID[id].Labels
}

// Info is what the check needs to know about the image of one container.
type Info struct {
	Ref     Ref       // the reference the container was created from; Ref.Registry == "" if unknown
	ImageID string    // the image the container runs
	Digests []string  // registry digests of that image for the repository of Ref
	TagID   string    // the image that carries the tag of Ref on the host now
	Pinned  bool      // the reference names a digest
	Moved   bool      // Docker shows the image ID: the tag already points to another image
	Known   bool      // the image list of the host is known
	Created time.Time // build date of the running image, zero if unknown
	Mode    string    // label rosdock.update: "", "off", "digest"
	Pattern string    // label rosdock.update.tags
	Base    Ref       // label rosdock.update.base; Base.Registry == "" if none or invalid
	BadBase bool      // the label is set but not a reference with a tag
	// Where Base comes from: BaseFrom is FromLabel or FromDockerfile, BaseFile the Dockerfile in
	// the repository. Without a base BaseWhy says why the Dockerfile names none (D-130).
	BaseFrom, BaseFile, BaseWhy string
	oci                         Ref // label org.opencontainers.image.base.name with a tag
}

// Values of Info.BaseFrom next to FromLabel: the Dockerfile in the repository, the label
// org.opencontainers.image.base.name.
const (
	FromDockerfile = "dockerfile"
	FromOCILabel   = "oci"
)

// UseDockerfile takes the base that the Dockerfile of the stack in the repository names
// (D-130). The label goes before it. An image that the host may have pulled, as its service
// names one and it has a digest of a registry, is checked like any other.
func (i Info) UseDockerfile(b buildbase.Base) Info {
	if i.Base.Registry != "" || i.BadBase || len(i.Digests) > 0 && !b.Always {
		return i
	}
	if b.Reason == "" {
		r, ok := ParseRef(b.Image)
		switch {
		case !ok:
			b.Reason = buildbase.ReasonImage
		case r.Tag == "":
			b.Reason = buildbase.ReasonFixed
		default:
			i.Base, i.BaseFrom = r, FromDockerfile
		}
	}
	i.BaseFile, i.BaseWhy = b.File, b.Reason
	return i
}

// UseOCILabel takes the base that the label org.opencontainers.image.base.name names, for an
// image built on the host of which neither rosdock.update.base nor a Dockerfile in the
// repository says one. An image with a digest of a registry is checked there: it may carry the
// label of the image it was built from.
func (i Info) UseOCILabel() Info {
	if i.oci.Registry == "" || i.Base.Registry != "" || i.BadBase || len(i.Digests) > 0 ||
		i.BaseWhy != "" && i.BaseWhy != buildbase.ReasonNoCompose {
		return i
	}
	i.Base, i.BaseFrom, i.BaseWhy = i.oci, FromOCILabel, ""
	return i
}

// HasRef reports whether the reference is known.
func (i Info) HasRef() bool { return i.Ref.Registry != "" }

// InfoOf collects the image data of a container from its labels and the image list of
// its host (nil if unknown). now bounds the build date.
func InfoOf(c protocol.Container, idx *Index, now time.Time) Info {
	out := Info{Known: idx != nil, Mode: strings.ToLower(strings.TrimSpace(c.Labels[LabelMode]))}
	if out.Mode != "off" && out.Mode != "digest" {
		out.Mode = ""
	}
	if p := c.Labels[LabelTags]; len(p) <= MaxPatternLen {
		out.Pattern = p
	}
	if b := strings.TrimSpace(c.Labels[LabelBase]); b != "" {
		if r, ok := ParseRef(b); ok && r.Tag != "" {
			out.Base, out.BaseFrom = r, FromLabel
		} else {
			out.BadBase = true
		}
	}
	if c.Labels[labelProject] == "" { // no Dockerfile in the repository can belong to it
		out.BaseWhy = buildbase.ReasonNoCompose
	}
	oci, ok := c.Labels[LabelOCIBase] // Docker copies the labels of the image into the container
	if !ok {
		oci = idx.Labels(c.ImageID)[LabelOCIBase]
	}
	if r, ok := ParseRef(oci); ok && r.Tag != "" {
		out.oci = r
	}
	if ValidDigest(c.ImageID) {
		out.ImageID = c.ImageID
	}
	if idx == nil {
		out.Ref, _ = ParseRef(c.Image)
		out.Pinned = out.Ref.Digest != ""
		return out
	}
	own := idx.byID[c.ImageID]
	if t, err := time.Parse(time.RFC3339Nano, own.Created); err == nil && ValidCreated(t, now) {
		out.Created = t.UTC()
	}
	var ownDigests []Ref
	for _, d := range own.Digests {
		if r, ok := ParseRef(d); ok && r.Digest != "" {
			ownDigests = append(ownDigests, r)
		}
	}
	ref, ok := ParseRef(c.Image)
	if !ok && c.Image != "" {
		// Docker shows the image ID instead of the name once the name points to another
		// image: a newer image was pulled, the container not recreated. The tag is taken
		// when the repository has exactly one on the host.
		out.Moved = true
		repos := map[string]bool{}
		for _, d := range ownDigests {
			repos[d.Name()] = true
		}
		if len(repos) == 1 {
			for name := range repos {
				if cands := idx.byRepo[name]; len(cands) == 1 {
					ref, ok = ParseRef(cands[0])
				}
			}
		}
	}
	if !ok {
		return out
	}
	out.Ref, out.Pinned = ref, ref.Digest != ""
	for _, d := range ownDigests {
		if d.Name() == ref.Name() && !slices.Contains(out.Digests, d.Digest) {
			out.Digests = append(out.Digests, d.Digest)
		}
	}
	slices.Sort(out.Digests)
	if ref.Tag != "" && ref.Digest == "" {
		out.TagID = idx.byTag[ref.String()]
	}
	return out
}

// moved reports whether a newer image (pulled or rebuilt) is on the host while the
// container still runs the old one.
func (i Info) moved() bool {
	return i.Moved || i.TagID != "" && i.ImageID != "" && i.TagID != i.ImageID
}

// Result is the last check of one reference at its registry.
type Result struct {
	Ref          string    `json:"ref"`
	Digest       string    `json:"digest,omitempty"` // what the tag points to; an error keeps the last one
	DigestSince  time.Time `json:"digest_since,omitzero"`
	Newer        string    `json:"newer,omitempty"` // higher tag, "" if none
	NewerSince   time.Time `json:"newer_since,omitzero"`
	Checked      time.Time `json:"checked"`
	Error        string    `json:"error,omitempty"` // code, see Error
	Created      time.Time `json:"created,omitzero"`
	CreatedFor   string    `json:"created_for,omitempty"` // the digest Created belongs to
	CreatedError string    `json:"created_error,omitempty"`
	Seen         []string  `json:"seen,omitempty"` // local digests the check knew
}

// States of an image (Status.State).
const (
	StateUpdate  = "update"  // the tag points to a new image in the registry
	StateNewer   = "newer"   // a higher tag exists (upgrade)
	StateMoved   = "moved"   // pulled or rebuilt, container not recreated
	StateOK      = "ok"      // up to date
	StatePending = "pending" // not checked yet
	StateError   = "error"   // the last check failed
	StateLocal   = "local"   // built on the host, no registry
	StatePinned  = "pinned"  // reference with a digest
	StateOff     = "off"     // label rosdock.update: off
	StateSkip    = "skip"    // registry not allowed
	StateNoCheck = "nocheck" // checks switched off
	StateUnknown = "unknown" // image list of the host unknown
	StateNone    = "none"    // no reference
)

// Status is the update state of the image of one container, for the UI.
type Status struct {
	State       string    `json:"state"`
	Ref         string    `json:"ref,omitempty"`
	Newer       string    `json:"newer,omitempty"`
	Since       time.Time `json:"since,omitzero"` // when the update or the higher tag appeared
	Checked     time.Time `json:"checked,omitzero"`
	Error       string    `json:"error,omitempty"`
	Base        string    `json:"base,omitempty"`            // base of a self-built image
	BaseFrom    string    `json:"base_from,omitempty"`       // label or dockerfile
	BaseFile    string    `json:"base_file,omitempty"`       // the Dockerfile in the repository
	BaseWhy     string    `json:"base_why,omitempty"`        // why the Dockerfile names no base (package buildbase)
	BaseCreated time.Time `json:"base_created,omitzero"`     // build date of the base in the registry
	Created     time.Time `json:"created,omitzero"`          // build date of the running image
	Moved       bool      `json:"moved,omitzero"`            // also shown with a base
	Mode        string    `json:"mode,omitempty"`            // label rosdock.update
	Pattern     string    `json:"pattern,omitempty"`         // label rosdock.update.tags
	BadBase     bool      `json:"bad_base,omitzero"`         // label rosdock.update.base invalid
	Registry    string    `json:"registry,omitempty"`        // for skip: the registry that is not allowed
	Local       bool      `json:"local_build,omitzero"`      // built on the host
	Digests     []string  `json:"digests,omitzero"`          // registry digests of the running image
	ImageID     string    `json:"image_id,omitempty"`        // running image
	RegistryDig string    `json:"registry_digest,omitempty"` // what the tag points to in the registry
	Changelog   string    `json:"changelog,omitempty"`       // link to the changelog (D-77, D-139)
}

// Rules are what the state depends on besides the image: whether checks are on and which
// registries are allowed.
type Rules struct {
	Enabled bool
	Allowed func(registry string) bool
}

// checkable returns the reference to check for a container, if its registry may be asked.
func (i Info) checkable(r Rules) (Ref, bool) {
	if i.Mode == "off" || i.Pinned || !i.Known || !i.HasRef() || i.Ref.Tag == "" || !r.Allowed(i.Ref.Registry) {
		return Ref{}, false
	}
	if len(i.Digests) == 0 && !i.moved() {
		return Ref{}, false
	}
	return i.Ref, true
}

// baseTarget returns the reference of the base to check, and its fixed digest if the label
// names one.
func (i Info) baseTarget(r Rules) (Ref, string, bool) {
	if i.Mode == "off" || i.Base.Registry == "" || !r.Allowed(i.Base.Registry) {
		return Ref{}, "", false
	}
	return i.Base.WithTag(i.Base.Tag), i.Base.Digest, true
}

// StatusOf is the state of the image of one container, from what the host reports and the
// results of the checks (result returns the last check of a reference, if any).
func StatusOf(i Info, r Rules, result func(ref string) (Result, bool)) Status {
	out := Status{Mode: i.Mode, Pattern: i.Pattern, BadBase: i.BadBase, Created: i.Created, Digests: i.Digests, ImageID: i.ImageID, Moved: i.moved()}
	if i.HasRef() {
		out.Ref = i.Ref.String()
	}
	switch {
	case i.Mode == "off":
		out.State = StateOff
		return out
	case i.Pinned:
		out.State = StatePinned
		return out
	case !i.Known:
		out.State = StateUnknown
		return out
	}
	// A base marks a self-built image: the base counts, even when the containerd store gives the
	// local build a registry digest.
	if (i.Base.Registry != "" || i.BadBase) && !out.Moved {
		return baseStatus(i, r, result, out)
	}
	if len(i.Digests) == 0 && !out.Moved {
		out.State, out.Local, out.BaseFile, out.BaseWhy = StateLocal, true, i.BaseFile, i.BaseWhy
		return out
	}
	if out.Moved {
		out.State = StateMoved
	} else {
		out.State = StatePending
	}
	ref, ok := i.checkable(r)
	if !ok {
		if !out.Moved {
			out.State = StateNone
			if i.HasRef() {
				out.State, out.Registry = StateSkip, i.Ref.Registry
			}
		}
		return out
	}
	if !r.Enabled {
		if !out.Moved {
			out.State = StateNoCheck
		}
		return out
	}
	res, ok := result(ref.String())
	if !ok {
		return out
	}
	res = i.own(res)
	out.Checked, out.Error, out.Newer, out.RegistryDig = res.Checked, res.Error, res.Newer, res.Digest
	if out.Moved {
		return out
	}
	switch {
	case res.Digest == "":
		out.State = StateError
	case !slices.Contains(i.Digests, res.Digest):
		out.State, out.Since = StateUpdate, res.DigestSince
	case res.Newer != "":
		out.State, out.Since = StateNewer, res.NewerSince
	default:
		out.State = StateOK
	}
	return out
}

// own is the result of a reference as one container sees it. The result is shared by every
// container that uses the reference; a higher tag that another container asked for does not
// count for one with rosdock.update: digest, which watches only its tag.
func (i Info) own(res Result) Result {
	if i.Mode == "digest" {
		res.Newer, res.NewerSince = "", time.Time{}
	}
	return res
}

// baseStatus is the state of a self-built image by its base. With a fixed digest in the
// label: the digest of the tag in the registry differs -> update. Without: the base in the
// registry is younger than the own image -> update (rebuild). A higher tag of the base ->
// newer.
func baseStatus(i Info, r Rules, result func(string) (Result, bool), out Status) Status {
	out.Local = true
	if i.BadBase {
		out.State, out.Error = StateError, ErrUnknownLabel
		return out
	}
	out.Base, out.BaseFrom, out.BaseFile = i.Base.String(), i.BaseFrom, i.BaseFile
	ref, pin, ok := i.baseTarget(r)
	if !ok {
		out.State, out.Registry = StateSkip, i.Base.Registry
		return out
	}
	if !r.Enabled {
		out.State = StateNoCheck
		return out
	}
	out.State = StatePending
	res, ok := result(ref.String())
	if !ok {
		return out
	}
	res = i.own(res)
	out.Checked, out.Error, out.Newer, out.RegistryDig = res.Checked, res.Error, res.Newer, res.Digest
	if res.Digest == "" {
		out.State = StateError
		return out
	}
	if pin != "" {
		if pin != res.Digest {
			out.State, out.Since = StateUpdate, res.DigestSince
			return out
		}
	} else {
		var bc time.Time
		if res.CreatedFor == res.Digest {
			bc = res.Created
		}
		switch {
		case i.Created.IsZero():
			out.State, out.Error = StateError, ErrNoCreated
			return out
		case bc.IsZero():
			out.State, out.Error = StateError, res.CreatedError
			if out.Error == "" {
				out.Error = ErrNoCreated
			}
			return out
		}
		out.BaseCreated = bc
		if bc.After(i.Created) {
			out.State, out.Since = StateUpdate, bc
			return out
		}
	}
	if res.Newer != "" {
		out.State, out.Since = StateNewer, res.NewerSince
	} else {
		out.State = StateOK
	}
	return out
}

// Want is what to check for one reference, collected over all containers that use it.
type Want struct {
	TagSearch bool                // look for a higher tag
	Pattern   string              // the first pattern of rosdock.update.tags among them
	Digests   map[string]bool     // local digests of the images
	Created   bool                // the build date is needed (base without a fixed digest)
	Platforms map[string]Platform // platforms of the hosts that build on the base
}

// AddWanted adds what one container needs checked to wanted (reference -> Want).
func AddWanted(wanted map[string]*Want, i Info, r Rules, host Platform) {
	var ref Ref
	if i.Base.Registry != "" && !i.moved() {
		b, pin, ok := i.baseTarget(r)
		if !ok {
			return
		}
		ref = b
		w := want(wanted, ref)
		if pin != "" {
			w.Digests[pin] = true
		} else {
			w.Created = true
			w.Platforms[host.String()] = host
		}
	} else {
		c, ok := i.checkable(r)
		if !ok {
			return
		}
		ref = c
		w := want(wanted, ref)
		for _, d := range i.Digests {
			w.Digests[d] = true
		}
	}
	// With rosdock.update: digest only the tag itself is watched, no higher tags.
	if i.Mode == "digest" {
		return
	}
	if w := wanted[ref.String()]; i.Pattern != "" || hasVersion(ref.Tag) {
		w.TagSearch = true
		if w.Pattern == "" {
			w.Pattern = i.Pattern
		}
	}
}

func hasVersion(tag string) bool {
	_, ok := parseVersion(tag)
	return ok
}

func want(wanted map[string]*Want, ref Ref) *Want {
	k := ref.String()
	if w, ok := wanted[k]; ok {
		return w
	}
	w := &Want{Digests: map[string]bool{}, Platforms: map[string]Platform{}}
	wanted[k] = w
	return w
}

// NeedsRecheck reports whether a host runs an image of ref that the last check did not know
// and that is not what the registry had then (for example the check ran just before an
// update): such a reference is checked again at once.
func NeedsRecheck(res Result, w *Want) bool {
	if res.Digest == "" {
		return false
	}
	for d := range w.Digests {
		// A digest the registry had is no reason; another one the check did not know is.
		if d != res.Digest && !slices.Contains(res.Seen, d) {
			return true
		}
	}
	return false
}
