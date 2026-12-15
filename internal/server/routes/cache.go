package routes

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// Reader reads the regular files of a commit whose path match accepts, like
// repo.Snapshot.ReadFiles.
type Reader func(ctx context.Context, commit string, match func(path string) bool) (map[string][]byte, error)

// Limits of the cache.
const (
	readTimeout    = 10 * time.Second
	maxCachedBytes = 16 << 20 // proxy files of one commit kept in memory
)

// Cache keeps the routes of each host until its state or the settings change; a new state
// of an agent and a reload of the settings both bring new pointers. It also keeps the proxy
// files of the commit the settings came from, which never change.
type Cache struct {
	read Reader
	log  *slog.Logger

	mu     sync.Mutex
	hosts  map[string]cached
	commit string
	files  map[string]map[string][]byte
	bytes  int
}

type cached struct {
	objects *protocol.StateObjects
	cfg     *rosdockyml.Config
	host    *Host
}

// NewCache returns an empty cache; read may be nil, then no proxy file is read.
func NewCache(read Reader, log *slog.Logger) *Cache {
	return &Cache{read: read, log: log, hosts: map[string]cached{}, files: map[string]map[string][]byte{}}
}

// Get returns the routes of the host agent with the state objects under the settings cfg.
// The result is shared: callers must not change it.
func (c *Cache) Get(agent string, objects *protocol.StateObjects, cfg *rosdockyml.Config) *Host {
	c.mu.Lock()
	e, ok := c.hosts[agent]
	c.mu.Unlock()
	if ok && e.objects == objects && e.cfg == cfg {
		return e.host
	}
	in := Input{Agent: agent, Objects: objects, Config: cfg}
	if cfg != nil && cfg.Commit != "" && c.read != nil {
		in.Files = commitFiles{c: c, agent: agent, commit: cfg.Commit}
	}
	h := Build(in)
	c.mu.Lock()
	c.hosts[agent] = cached{objects: objects, cfg: cfg, host: h}
	c.mu.Unlock()
	return h
}

// commitFiles are the files of one commit, read through the cache.
type commitFiles struct {
	c      *Cache
	agent  string
	commit string
}

// Below implements Files. Paths come from repoPath and lie in the folder of the agent; the
// files below them skip folders and files that start with "_" and environment files, which
// hold secrets (architecture 6.1, prompt 6.8), so their content is never read.
func (f commitFiles) Below(p string) map[string][]byte {
	c := f.c
	c.mu.Lock()
	if c.commit != f.commit {
		c.commit, c.files, c.bytes = f.commit, map[string]map[string][]byte{}, 0
	}
	got, ok := c.files[p]
	c.mu.Unlock()
	if ok {
		return got
	}
	n := 0
	match := func(name string) bool {
		if n > MaxProxyFiles || !Readable(f.agent, p, name) {
			return false
		}
		n++
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	got, err := c.read(ctx, f.commit, match)
	if err != nil {
		c.log.Warn("cannot read the files of a reverse proxy from the repository; its routes from files are missing until the next change",
			logx.KeyArea, "routes", "path", p, "commit", f.commit, "err", err)
		return nil
	}
	size := 0
	for _, b := range got {
		size += len(b)
	}
	c.mu.Lock()
	// Two calls for the same path may read at the same time; the second keeps the first one's
	// files, so their bytes count once.
	if _, have := c.files[p]; !have && c.commit == f.commit && c.bytes+size <= maxCachedBytes {
		c.files[p] = got
		c.bytes += size
	}
	c.mu.Unlock()
	return got
}

// Readable reports whether the file name of the repository belongs to the files at or below
// the path p of the agent's folder: not in or below a folder or file that starts with "_",
// and no environment file: a name that starts or ends with ".env" (they may hold secrets, 6.8).
func Readable(agent, p, name string) bool {
	if name != p && !strings.HasPrefix(name, p+"/") {
		return false
	}
	rest, ok := strings.CutPrefix(name, agent+"/")
	if !ok {
		return false
	}
	for _, el := range strings.Split(rest, "/") {
		if el == "" || strings.HasPrefix(el, "_") || strings.HasPrefix(el, ".env") || strings.HasSuffix(el, ".env") {
			return false
		}
	}
	return true
}
