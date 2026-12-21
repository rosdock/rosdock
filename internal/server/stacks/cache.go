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
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/secretmove"
	"github.com/rosdock/rosdock/internal/stackfiles"
)

// Reader reads the regular files of a commit whose path match accepts, like
// repo.Snapshot.ReadFiles.
type Reader func(ctx context.Context, commit string, match func(path string) bool) (map[string][]byte, error)

// Files of rosdock itself in the folder of a stack: they never go to the host.
var ownFiles = map[string]bool{"_rosdock.yml": true, IgnoreFile: true}

// IgnoreFile lists the files of a stack that do not belong into the repository (prompt 6.4).
const IgnoreFile = ".rosdockignore"

// Reserved reports whether the file p of a stack has a meaning of its own in the repository,
// for rosdock, sops or Git: it never comes from a host (D-161). A .sops.yaml would replace the
// keys that sops encrypts for, a .gitattributes change how Git treats the files next to it.
// Windows drops dots and spaces at the end of a name, and folders count as well.
func Reserved(p string) bool {
	for el := range strings.SplitSeq(strings.ToLower(p), "/") {
		el = strings.TrimRight(el, ". ")
		switch el {
		case ".sops.yaml", ".sops.yml", ".gitattributes", ".gitmodules":
			return true
		}
		if ownFiles[el] {
			return true
		}
	}
	return false
}

const readTimeout = 10 * time.Second

// EnvValues decrypts a .env of the repository and returns its values by name, like
// secrets.Service.EnvValues.
type EnvValues func(ctx context.Context, b []byte) (map[string]string, error)

// Cache keeps the checksums of the stack files of one commit by host.
type Cache struct {
	read Reader
	// Env decrypts the .env of a stack for the files that rosdock moved values out of (D-163);
	// nil: such a file differs from the host.
	Env EnvValues

	mu     sync.Mutex
	commit string
	hosts  map[string]Repo
}

// Repo is what the repository holds of the stacks of one host.
type Repo struct {
	// Files: stack → path → SHA-256, "" for a file that a host never lists (binary, too large).
	Files map[string]map[string]string
	// Ignore: stack → its .rosdockignore, for stacks that have one.
	Ignore map[string]Ignore
	// Filled: stack → path → SHA-256 of a file with the values filled in that rosdock moved into
	// the .env of the stack (D-163). The host still has them in the file.
	Filled map[string]map[string]string
}

// NewCache returns an empty cache.
func NewCache(read Reader) *Cache { return &Cache{read: read} }

// Get returns the files of the stacks of a host at a commit. The result is shared: callers
// must not change it.
func (c *Cache) Get(ctx context.Context, commit, host string) (Repo, error) {
	if commit == "" {
		return Repo{}, nil
	}
	c.mu.Lock()
	if c.commit != commit {
		c.commit, c.hosts = commit, map[string]Repo{}
	}
	got, ok := c.hosts[host]
	c.mu.Unlock()
	if ok {
		return got, nil
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	own := rosdockyml.AgentPath(host)
	files, err := c.read(ctx, commit, func(p string) bool {
		_, _, ok := split(host, p)
		_, ignore := ignoreOf(host, p)
		return ok || ignore || p == own
	})
	if err != nil {
		return Repo{}, err
	}
	out := Repo{Files: map[string]map[string]string{}, Ignore: map[string]Ignore{}, Filled: map[string]map[string]string{}}
	c.fill(ctx, host, files, out.Filled)
	delete(files, own)
	for p, b := range files {
		if stack, ok := ignoreOf(host, p); ok {
			out.Ignore[stack] = ParseIgnore(b)
			continue
		}
		stack, rel, _ := split(host, p)
		if out.Files[stack] == nil {
			out.Files[stack] = map[string]string{}
		}
		out.Files[stack][rel] = ""
		if len(b) <= protocol.MaxStackFile && stackfiles.IsText(b) {
			sum := sha256.Sum256(b)
			out.Files[stack][rel] = hex.EncodeToString(sum[:])
		}
	}
	c.mu.Lock()
	if c.commit == commit {
		c.hosts[host] = out
	}
	c.mu.Unlock()
	return out, nil
}

// ignoreOf reports whether p is the .rosdockignore of a stack of the host.
func ignoreOf(host, p string) (stack string, ok bool) {
	rest, ok := strings.CutPrefix(p, host+"/")
	if !ok {
		return "", false
	}
	stack, ok = strings.CutSuffix(rest, "/"+IgnoreFile)
	return stack, ok && names.Stack(stack) == nil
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

// fill computes the checksums of the files that rosdock moved values out of, with the values
// filled in again. What cannot be read or decrypted stays out: the file then differs.
func (c *Cache) fill(ctx context.Context, host string, files map[string][]byte, out map[string]map[string]string) {
	own := rosdockyml.AgentPath(host)
	if c.Env == nil || files[own] == nil {
		return
	}
	cfg, err := rosdockyml.FromFiles(map[string]string{own: string(files[own])})
	if err != nil {
		return
	}
	stacks := map[string]bool{}
	for p := range files {
		if stack, _, ok := split(host, p); ok {
			stacks[stack] = true
		}
	}
	for stack := range stacks {
		moved := cfg.MovedOfStack(host, stack)
		env := files[host+"/"+stack+"/.env"]
		if len(moved) == 0 || env == nil {
			continue
		}
		values, err := c.Env(ctx, env)
		if err != nil {
			continue
		}
		for rel, list := range moved {
			b, ok := files[host+"/"+stack+"/"+rel]
			if !ok {
				continue
			}
			mine := map[string]string{}
			for _, n := range list {
				if v, ok := values[n]; ok {
					mine[n] = v
				}
			}
			if len(mine) != len(list) {
				continue // a name is missing in the .env: the file would not run as it is
			}
			if out[stack] == nil {
				out[stack] = map[string]string{}
			}
			sum := sha256.Sum256(secretmove.Insert(b, mine))
			out[stack][rel] = hex.EncodeToString(sum[:])
		}
	}
}
