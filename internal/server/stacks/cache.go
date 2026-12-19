package stacks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/stackfiles"
)

// Reader reads the regular files of a commit whose path match accepts, like
// repo.Snapshot.ReadFiles.
type Reader func(ctx context.Context, commit string, match func(path string) bool) (map[string][]byte, error)

// Files of rosdock itself in the folder of a stack: they never go to the host.
var ownFiles = map[string]bool{"_rosdock.yml": true, IgnoreFile: true}

// IgnoreFile lists the files of a stack that do not belong into the repository (prompt 6.4).
const IgnoreFile = ".rosdockignore"

const readTimeout = 10 * time.Second

// Cache keeps the checksums of the stack files of one commit by host.
type Cache struct {
	read Reader

	mu     sync.Mutex
	commit string
	hosts  map[string]map[string]map[string]string
}

// NewCache returns an empty cache.
func NewCache(read Reader) *Cache { return &Cache{read: read} }

// Get returns the files of the stacks of a host at a commit: stack → path → SHA-256,
// "" for a file that a host never lists (binary, too large). The result is shared: callers must not change it.
func (c *Cache) Get(ctx context.Context, commit, host string) (map[string]map[string]string, error) {
	if commit == "" {
		return nil, nil
	}
	c.mu.Lock()
	if c.commit != commit {
		c.commit, c.hosts = commit, map[string]map[string]map[string]string{}
	}
	got, ok := c.hosts[host]
	c.mu.Unlock()
	if ok {
		return got, nil
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	files, err := c.read(ctx, commit, func(p string) bool {
		_, _, ok := split(host, p)
		return ok
	})
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]string{}
	for p, b := range files {
		stack, rel, _ := split(host, p)
		if out[stack] == nil {
			out[stack] = map[string]string{}
		}
		out[stack][rel] = ""
		if len(b) <= protocol.MaxStackFile && stackfiles.IsText(b) {
			sum := sha256.Sum256(b)
			out[stack][rel] = hex.EncodeToString(sum[:])
		}
	}
	c.mu.Lock()
	if c.commit == commit {
		c.hosts[host] = out
	}
	c.mu.Unlock()
	return out, nil
}

// split takes a path of the repository apart if it is a file of a stack of the host.
func split(host, p string) (stack, rel string, ok bool) {
	rest, ok := strings.CutPrefix(p, host+"/")
	if !ok {
		return "", "", false
	}
	stack, rel, ok = strings.Cut(rest, "/")
	return stack, rel, ok && rel != "" && names.Stack(stack) == nil && !ownFiles[path.Base(rel)]
}
