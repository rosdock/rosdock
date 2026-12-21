// Package buildbase finds the base image of the images that hosts build themselves, from the
// Compose files and Dockerfiles of their stacks in the repository (architecture D-130), so that
// the update check can watch it without a label. It only reads text: nothing is built, and no
// path leads out of the folder of the stack.
//
// Where something stays open, such as a variable that only the host knows, the answer is the
// reason and never a guess.
package buildbase

import (
	"context"
	"log/slog"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
)

// Reasons why a base is not known. The UI has a text for each.
const (
	ReasonVariable   = "variable"   // a variable or an argument that only the host knows
	ReasonOutside    = "outside"    // the context is an address or lies outside the stack
	ReasonMissing    = "missing"    // a Compose file or the Dockerfile is not in the repository
	ReasonDockerfile = "dockerfile" // the Dockerfile cannot be read
	ReasonCompose    = "compose"    // the Compose file cannot be read, or uses extends or additional_contexts
	ReasonScratch    = "scratch"    // FROM scratch: there is no base
	ReasonFixed      = "fixed"      // only a digest without a tag: nothing newer to look for
	ReasonImage      = "image"      // what FROM names is no image reference
	// ReasonNoCompose: the container was not started with Compose, so no Dockerfile in the
	// repository belongs to it (package imageupd sets it).
	ReasonNoCompose = "nocompose"
)

// Base is the answer for a container that a Compose file in the repository builds.
type Base struct {
	Image  string // as the Dockerfile names it, "" with a Reason
	File   string // path of the Dockerfile in the repository, or of the Compose file with the text
	Reason string
	// Always: the service has no image: of its own, so its image is built here in any case.
	Always bool
	// Label: the Dockerfile sets LABEL rosdock.update.base in the stage it builds, so the image
	// carries that label as its own, not inherited (D-164).
	Label bool
}

// Labels of Compose.
const (
	labelDir     = "com.docker.compose.project.working_dir"
	labelFiles   = "com.docker.compose.project.config_files"
	labelService = "com.docker.compose.service"
)

// Options are what a Watch needs.
type Options struct {
	// Read returns the files of a commit that match accepts, without those above max bytes.
	Read func(ctx context.Context, commit string, match func(path string) bool, max int64) (map[string][]byte, error)
	// OnChange is called when the files of a newer commit are read.
	OnChange func()
	Log      *slog.Logger
}

// Watch keeps what the repository says about builds at the commit of the settings in effect.
type Watch struct {
	o    Options
	wake chan struct{}

	mu   sync.Mutex
	want string
	have string
	repo *repoFiles
}

// repoFiles are the parsed files of a commit, by their path in the repository. A value is nil
// for a file that cannot be read.
type repoFiles struct {
	compose map[string]map[string]service
	docker  map[string]*Dockerfile
}

const (
	// retry is how long a failed read waits.
	retry = time.Minute
	// maxComposeFiles bounds the Compose files of one stack that are put together.
	maxComposeFiles = 20
)

// NewWatch returns a Watch that knows nothing yet.
func NewWatch(o Options) *Watch {
	return &Watch{o: o, wake: make(chan struct{}, 1), repo: &repoFiles{}}
}

// Update asks for the files of commit. It never blocks.
func (w *Watch) Update(commit string) {
	w.mu.Lock()
	changed := commit != w.want
	w.want = commit
	w.mu.Unlock()
	if changed {
		select {
		case w.wake <- struct{}{}:
		default:
		}
	}
}

// Run reads the commits asked for until ctx ends.
func (w *Watch) Run(ctx context.Context) {
	t := time.NewTimer(retry)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
		case <-t.C:
		}
		w.mu.Lock()
		want, done := w.want, w.want == w.have
		w.mu.Unlock()
		if want == "" || done {
			continue
		}
		if err := w.load(ctx, want); err != nil && ctx.Err() == nil {
			w.o.Log.Warn("cannot read the Dockerfiles of the repository; trying again later", logx.KeyArea, "update", "err", err)
			t.Reset(retry)
		}
	}
}

// load reads the files of a commit: first the Compose files, then the Dockerfiles they name.
func (w *Watch) load(ctx context.Context, commit string) error {
	files, err := w.o.Read(ctx, commit, isCompose, protocol.MaxStackFile)
	if err != nil {
		return err
	}
	r := &repoFiles{compose: map[string]map[string]service{}, docker: map[string]*Dockerfile{}}
	byStack, seen := map[string][]map[string]service{}, inlines{}
	for _, p := range slices.Sorted(maps.Keys(files)) {
		stack := path.Dir(p)
		if len(byStack[stack]) >= maxComposeFiles {
			r.compose[p] = nil // more than a stack needs: not read, like a broken one
			continue
		}
		r.compose[p] = parseCompose(files[p], seen)
		byStack[stack] = append(byStack[stack], r.compose[p])
	}
	// The context and the name of the Dockerfile of a service may come from two Compose files of
	// a stack, so each context counts with each name that the stack writes for that service.
	named := map[string]bool{}
	for stack, list := range byStack {
		contexts, dockerfiles := map[string]map[string]bool{}, map[string]map[string]bool{}
		for _, services := range list {
			for name, s := range services {
				if s.build == nil {
					continue
				}
				if contexts[name] == nil {
					contexts[name], dockerfiles[name] = map[string]bool{"": true}, map[string]bool{"": true}
				}
				contexts[name][s.build.context], dockerfiles[name][s.build.dockerfile] = true, true
			}
		}
		for name, cs := range contexts {
			for c := range cs {
				for d := range dockerfiles[name] {
					if f, reason := (&build{context: c, dockerfile: d}).file(); reason == "" {
						named[stack+"/"+f] = true
					}
				}
			}
		}
	}
	if len(named) > 0 {
		if files, err = w.o.Read(ctx, commit, func(p string) bool { return named[p] }, protocol.MaxStackFile); err != nil {
			return err
		}
		for p, b := range files {
			r.docker[p], _ = ParseDockerfile(string(b))
		}
	}
	w.mu.Lock()
	w.have, w.repo = commit, r
	w.mu.Unlock()
	if w.o.OnChange != nil {
		w.o.OnChange()
	}
	return nil
}

// isCompose reports whether p is a Compose file in the folder of a stack: <host>/<stack>/<file>.
func isCompose(p string) bool {
	el := strings.Split(p, "/")
	return len(el) == 3 && names.Stack(el[1]) == nil && composeName(el[2])
}

func composeName(n string) bool {
	return (strings.HasPrefix(n, "compose") || strings.HasPrefix(n, "docker-compose")) && (strings.HasSuffix(n, ".yaml") || strings.HasSuffix(n, ".yml"))
}

// Of returns the base of the image of a container of host. stacksDir is the folder of the
// stacks on that host, "" if it is not known. ok is false when the repository says nothing
// about a build of it.
func (w *Watch) Of(host, stacksDir string, c protocol.Container) (Base, bool) {
	dir, name := c.Labels[labelDir], c.Labels[labelService]
	if name == "" || !path.IsAbs(dir) {
		return Base{}, false
	}
	dir = path.Clean(dir)
	// Without the folder of the stacks a folder of the same name elsewhere could pass for one.
	if stack := path.Base(dir); names.Stack(stack) != nil || stacksDir == "" || path.Dir(dir) != path.Clean(stacksDir) {
		return Base{}, false
	}
	w.mu.Lock()
	r := w.repo
	w.mu.Unlock()
	return r.of(host+"/"+path.Base(dir), name, composeFiles(dir, c.Labels[labelFiles]))
}

// composeFiles returns the Compose files that started a container, relative to the folder of
// the stack; "" stands for one elsewhere.
func composeFiles(dir, label string) []string {
	var out []string
	for f := range strings.SplitSeq(label, ",") {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		if !path.IsAbs(f) {
			f = path.Join(dir, f)
		}
		if f = path.Clean(f); path.Dir(f) != dir {
			out = append(out, "")
			continue
		}
		out = append(out, path.Base(f))
	}
	return out
}

func (r *repoFiles) of(stack, name string, files []string) (Base, bool) {
	var b *build
	var image, extends, missing, broken, known, found bool
	var last string // the Compose file that names the build last
	// The same file twice changes nothing; the label comes from the host and may name many.
	seen := map[string]bool{}
	files = slices.DeleteFunc(slices.Clone(files), func(f string) bool { dup := seen[f]; seen[f] = true; return dup })
	if len(files) > maxComposeFiles {
		return Base{Reason: ReasonCompose}, true
	}
	for _, f := range files {
		services, ok := r.compose[stack+"/"+f]
		switch {
		case !ok:
			missing = true
			continue
		case services == nil:
			broken = true
			continue
		}
		found = true
		s, ok := services[name]
		known = known || ok
		image, extends = image || s.image, extends || s.extends
		if s.build != nil {
			b, last = b.merge(s.build), stack+"/"+f
		}
	}
	switch {
	case broken:
		return Base{Reason: ReasonCompose}, true
	case b == nil && extends:
		return Base{Reason: ReasonCompose}, true
	case b == nil && missing && found: // the missing file may build it, as one made on the host
		return Base{Reason: ReasonMissing}, true
	case b == nil:
		return Base{}, false // not built, or not in the repository
	case missing: // another file may change the build
		return Base{Reason: ReasonMissing}, true
	}
	out := Base{File: last, Always: !image && !extends && known}
	if extends {
		out.Reason = ReasonCompose
		return out, true
	}
	var d *Dockerfile
	if b.inline != "" {
		if !b.inlineOK {
			out.Reason = ReasonVariable
			return out, true
		}
		d = b.inlineDoc
	} else {
		f, reason := b.file()
		if reason != "" {
			out.Reason = reason
			return out, true
		}
		out.File = stack + "/" + f
		var ok bool
		if d, ok = r.docker[out.File]; !ok {
			out.Reason = ReasonMissing
			return out, true
		}
	}
	if d == nil {
		out.Reason = ReasonDockerfile
		return out, true
	}
	target, ok := literal(b.target)
	if !ok {
		out.Reason = ReasonVariable
		return out, true
	}
	out.Image, out.Reason, out.Label = d.base(b.args, target)
	if slices.Contains(b.contexts, out.Image) {
		out.Image, out.Reason = "", ReasonCompose
	}
	return out, true
}
