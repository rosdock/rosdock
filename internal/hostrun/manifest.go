package hostrun

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/safefs"
)

// ManifestDir is the folder of the manifests in the data directory of a host (architecture
// 6.6): one file per stack with the files rosdock deployed, so that it deletes only what it
// wrote itself and only while that is unchanged (prompt 5.6).
const ManifestDir = "manifests"

// maxManifest bounds a manifest file.
const maxManifest = 1 << 20

// Manifest is what rosdock deployed of one stack.
type Manifest struct {
	Commit string                  `json:"commit"`
	Files  map[string]ManifestFile `json:"files"`
	// Project is the name of the Compose project of the last deploy (D-189); "" in a manifest
	// written before B2.4.
	Project string `json:"project,omitempty"`
}

// ManifestFile is one file rosdock wrote.
type ManifestFile struct {
	SHA256 string `json:"sha256"`
	Mode   uint32 `json:"mode"`
	UID    int    `json:"uid"`
	GID    int    `json:"gid"`
}

// manifestName is the file of the manifest of stack.
func manifestName(stack string) string { return ManifestDir + "/" + stack + ".json" }

// loadManifest reads the manifest of stack; one that does not exist is empty.
func loadManifest(data *safefs.Dir, stack string) (Manifest, error) {
	m := Manifest{Files: map[string]ManifestFile{}}
	if err := names.Stack(stack); err != nil {
		return m, err
	}
	b, err := data.ReadFile(manifestName(stack), maxManifest)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("the manifest of %s is damaged: %w", stack, err)
	}
	if m.Files == nil {
		m.Files = map[string]ManifestFile{}
	}
	return m, nil
}

// saveManifest writes the manifest of stack, mode 0600.
func saveManifest(data *safefs.Dir, stack string, m Manifest) error {
	if err := names.Stack(stack); err != nil {
		return err
	}
	if err := data.Mkdir(ManifestDir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(m, json.Deterministic(true))
	if err != nil {
		return err
	}
	return data.WriteFile(manifestName(stack), append(b, '\n'), 0o600)
}

// Busy keeps one job per stack at a time on a host (architecture 5.8): the server checks it,
// and the host does as well.
type Busy struct {
	mu     sync.Mutex
	stacks map[string]bool
	// watch ends the watching of a stack whose deploy is in that phase (D-187); free is closed
	// when the job of the stack ends.
	watch map[string]func()
	free  map[string]chan struct{}
}

// take marks stack as busy; it reports false if it is already.
func (b *Busy) take(stack string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stacks == nil {
		b.stacks = map[string]bool{}
		b.watch = map[string]func(){}
		b.free = map[string]chan struct{}{}
	}
	if b.stacks[stack] {
		return false
	}
	b.stacks[stack] = true
	b.free[stack] = make(chan struct{})
	return true
}

func (b *Busy) release(stack string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.stacks, stack)
	delete(b.watch, stack)
	if c, ok := b.free[stack]; ok {
		close(c)
		delete(b.free, stack)
	}
}

// watching says that the job of stack only watches now: end ends it early.
func (b *Busy) watching(stack string, end func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stacks[stack] {
		b.watch[stack] = end
	}
}

// endWatch takes the stack for a new job: if its job only watches, the watching ends and
// endWatch waits until that job is done, at most wait. It reports false if the stack stays
// busy: its job does more than watch, or did not end in time.
func (b *Busy) endWatch(ctx context.Context, stack string, wait time.Duration) bool {
	if b.take(stack) {
		return true
	}
	b.mu.Lock()
	end, free := b.watch[stack], b.free[stack]
	b.mu.Unlock()
	if end == nil || free == nil {
		return b.take(stack) // the job may have ended just now
	}
	end()
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-free:
	case <-t.C:
		return b.take(stack) // free and the timer may be due at once
	case <-ctx.Done():
		return false
	}
	return b.take(stack)
}

// sortedKeys returns the keys of m in order.
func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}
