package leaks

import (
	"context"
	"crypto/sha256"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
)

// WatchOptions are what a Watch needs.
type WatchOptions struct {
	Scanner *Scanner
	// Read returns the files of a commit that are checked, every file of the repository except
	// encrypted ones, and the paths of those that cannot be read, such as too large ones.
	Read func(ctx context.Context, commit string) (files map[string][]byte, unread []string, err error)
	// OnChange is called when the leaks of a newer commit are known.
	OnChange func()
	Log      *slog.Logger
}

// Watch keeps the leaks of the repository at the commit of the settings in effect (D-161),
// so that a plaintext secret, also one that a commit from the remote brought, stands among the
// findings. A result is kept by the checksum and the name of the file, in memory only: a new
// commit checks only new contents, a new image with a new gitleaks everything. A file that
// could not be checked is tried once more after a while, as the machine may have been busy.
type Watch struct {
	o    WatchOptions
	wake chan struct{}

	mu     sync.Mutex
	want   string // the commit to check
	commit string // of leaks
	leaks  []Leak
	known  map[key][]Leak // by content and name; Path is empty
	tries  map[key]int    // how often a content was tried that could not be checked
	again  bool           // the last check failed or left files out, so its commit is tried again later
}

// key identifies a result: some rules of gitleaks look at the name of a file, the others at
// its content.
type key struct {
	sum  [32]byte
	name string
}

func keyOf(p string, data []byte) key { return key{sha256.Sum256(data), baseName(p)} }

// retry is how long a failed check waits, and maxTries how often a file is tried.
const (
	retry    = 5 * time.Minute
	maxTries = 2
)

// NewWatch returns a Watch that knows no leaks yet.
func NewWatch(o WatchOptions) *Watch {
	return &Watch{o: o, wake: make(chan struct{}, 1), known: map[key][]Leak{}}
}

// Update asks for the leaks of commit. It never blocks.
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

// Leaks returns the leaks of the last commit checked, sorted. The list is shared: callers must
// not change it.
func (w *Watch) Leaks() []Leak {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.leaks
}

// Of returns the leaks in files below the folder dir, with paths relative to it.
func Of(list []Leak, dir string) []Leak {
	var out []Leak
	for _, l := range list {
		if rel, ok := strings.CutPrefix(l.Path, dir+"/"); ok {
			l.Path = rel
			out = append(out, l)
		}
	}
	return out
}

// Run checks the commits asked for until ctx ends.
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
		want, done := w.want, w.want == w.commit && !w.again
		w.mu.Unlock()
		if want == "" || done {
			continue
		}
		again, err := w.check(ctx, want)
		w.mu.Lock()
		w.again = again || err != nil
		w.mu.Unlock()
		if err != nil && ctx.Err() == nil {
			w.o.Log.Warn("cannot check the repository for plaintext secrets; trying again later", logx.KeyArea, "repo", "err", err)
		}
		if again || err != nil {
			t.Reset(retry)
		}
	}
}

// check checks the files of commit. again says that some could not be checked and are worth
// another try.
func (w *Watch) check(ctx context.Context, commit string) (again bool, err error) {
	files, unread, err := w.o.Read(ctx, commit)
	if err != nil {
		return false, err
	}
	paths := slices.Sorted(maps.Keys(files))
	sums := make(map[string]key, len(files))
	w.mu.Lock()
	known, tries := maps.Clone(w.known), w.tries
	w.mu.Unlock()
	var fresh []File
	asked := map[key]bool{}
	for _, p := range paths {
		k := keyOf(p, files[p])
		sums[p] = k
		if _, ok := known[k]; !asked[k] && (!ok || tries[k] > 0 && tries[k] < maxTries) {
			known[k], asked[k] = nil, true
			fresh = append(fresh, File{Path: p, Data: files[p]})
		}
	}
	found, err := w.o.Scanner.Check(ctx, fresh)
	if err != nil {
		return false, err
	}
	for _, l := range found {
		k := sums[l.Path]
		known[k] = append(known[k], Leak{Line: l.Line, Rule: l.Rule})
	}
	var out []Leak
	keep, tried := map[key][]Leak{}, map[key]int{}
	for _, p := range paths {
		k := sums[p]
		keep[k] = known[k]
		if slices.ContainsFunc(known[k], func(l Leak) bool { return l.Rule == RuleUnchecked }) {
			tried[k] = tries[k]
			if asked[k] {
				tried[k]++
			}
			again = again || tried[k] < maxTries
		}
		for _, l := range known[k] {
			out = append(out, Leak{Path: p, Line: l.Line, Rule: l.Rule})
		}
	}
	for _, p := range unread {
		out = append(out, Leak{Path: p, Line: 1, Rule: RuleUnchecked})
	}
	Sort(out)
	w.mu.Lock()
	changed := !slices.Equal(out, w.leaks)
	w.commit, w.leaks, w.known, w.tries = commit, out, keep, tried // only the contents of this commit
	w.mu.Unlock()
	if changed && w.o.OnChange != nil {
		w.o.OnChange()
	}
	return again, nil
}
