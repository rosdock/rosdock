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
	// Read returns the files of a commit that are checked: every file of the repository
	// except encrypted ones, at most MaxFiles of them.
	Read func(ctx context.Context, commit string) (map[string][]byte, error)
	// OnChange is called when the leaks of a newer commit are known.
	OnChange func()
	Log      *slog.Logger
}

// Watch keeps the leaks of the repository at the commit of the settings in effect (D-161),
// so that a plaintext secret, also one that a commit from the remote brought, stands among the
// findings. A result is kept by the checksum and the name of the file, in memory only: a new
// commit checks only new contents, a new image with a new gitleaks everything.
type Watch struct {
	o    WatchOptions
	wake chan struct{}

	mu     sync.Mutex
	want   string // the commit to check
	commit string // of leaks
	leaks  []Leak
	known  map[key][]Leak // by content and name; Path is empty
	failed bool           // the last check failed, so its commit is tried again later
}

// key identifies a result: some rules of gitleaks look at the name of a file, the others at
// its content.
type key struct {
	sum  [32]byte
	name string
}

func keyOf(p string, data []byte) key { return key{sha256.Sum256(data), baseName(p)} }

// retry is how long a failed check waits.
const retry = 5 * time.Minute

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
		want, done := w.want, w.want == w.commit && !w.failed
		w.mu.Unlock()
		if want == "" || done {
			continue
		}
		err := w.check(ctx, want)
		w.mu.Lock()
		w.failed = err != nil
		w.mu.Unlock()
		if err != nil && ctx.Err() == nil {
			w.o.Log.Warn("cannot check the repository for plaintext secrets; trying again later", logx.KeyArea, "repo", "err", err)
			t.Reset(retry)
		}
	}
}

func (w *Watch) check(ctx context.Context, commit string) error {
	files, err := w.o.Read(ctx, commit)
	if err != nil {
		return err
	}
	if len(files) > MaxFiles {
		return ErrTooMany
	}
	paths := slices.Sorted(maps.Keys(files))
	sums := make(map[string]key, len(files))
	w.mu.Lock()
	known := maps.Clone(w.known)
	w.mu.Unlock()
	var batch []File
	size := 0
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		found, err := w.o.Scanner.Check(ctx, batch)
		if err != nil {
			return err
		}
		for _, f := range batch {
			known[keyOf(f.Path, f.Data)] = nil
		}
		for _, l := range found {
			k := keyOf(l.Path, files[l.Path])
			known[k] = append(known[k], Leak{Line: l.Line, Rule: l.Rule})
		}
		batch, size = nil, 0
		return nil
	}
	queued := map[key]bool{}
	for _, p := range paths {
		sum := keyOf(p, files[p])
		sums[p] = sum
		if _, ok := known[sum]; ok || queued[sum] {
			continue
		}
		if size+len(files[p]) > MaxBytes {
			if err := flush(); err != nil {
				return err
			}
		}
		queued[sum] = true
		batch = append(batch, File{Path: p, Data: files[p]})
		size += len(files[p])
	}
	if err := flush(); err != nil {
		return err
	}
	var out []Leak
	keep := map[key][]Leak{}
	for _, p := range paths {
		found := known[sums[p]]
		keep[sums[p]] = found
		for _, l := range found {
			out = append(out, Leak{Path: p, Line: l.Line, Rule: l.Rule})
		}
	}
	Sort(out)
	w.mu.Lock()
	changed := !slices.Equal(out, w.leaks)
	w.commit, w.leaks, w.known = commit, out, keep // only the contents of this commit
	w.mu.Unlock()
	if changed && w.o.OnChange != nil {
		w.o.OnChange()
	}
	return nil
}
