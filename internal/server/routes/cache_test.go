package routes

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// fakeReader is a repository in memory that records what match accepted.
type fakeReader struct {
	files  map[string]string
	calls  int
	asked  []string
	commit string
	err    error
}

func (f *fakeReader) read(_ context.Context, commit string, match func(string) bool) (map[string][]byte, error) {
	f.calls++
	f.commit = commit
	if f.err != nil {
		return nil, f.err
	}
	names := make([]string, 0, len(f.files))
	for k := range f.files {
		names = append(names, k)
	}
	sort.Strings(names)
	out := map[string][]byte{}
	for _, k := range names {
		if match(k) {
			f.asked = append(f.asked, k)
			out[k] = []byte(f.files[k])
		}
	}
	return out, nil
}

func fileProxy() protocol.Container {
	p := traefikProxy("--providers.file.directory=/etc/traefik/dynamic")
	p.Labels["com.docker.compose.project.working_dir"] = "/opt/docker/traefik"
	p.Mounts = []protocol.Mount{bind("/opt/docker/traefik/dynamic", "/etc/traefik/dynamic")}
	return p
}

const fileRouter = "http:\n  routers:\n    f:\n      rule: Host(`f.x`)\n      service: s\n  services:\n    s:\n      loadBalancer:\n        servers: [{url: 'http://whoami:80'}]\n"

// D-116, 6.8: the cache builds again only for a new state or new settings, reads the files
// of a commit once, and never accepts environment files or folders that start with "_".
func TestCache(t *testing.T) {
	r := &fakeReader{files: map[string]string{
		"nas/traefik/dynamic/routes.yml":     fileRouter,
		"nas/traefik/dynamic/.env":           "canary",
		"nas/traefik/dynamic/prod.env":       "canary",
		"nas/traefik/dynamic/_old/x.yml":     "canary",
		"nas/traefik/dynamic/_x.yml":         "canary",
		"nas/traefik/dynamic.yml":            "canary", // a sibling, not below
		"nas/traefik/.env":                   "canary",
		"other/traefik/dynamic/routes.yml":   "canary",
		"nas/traefik/dynamic/sub/routes.yml": strings.ReplaceAll(fileRouter, "    f:", "    g:"),
	}}
	c := NewCache(r.read, slog.New(slog.DiscardHandler))
	cfg := rosdockyml.Empty()
	cfg.Commit = strings.Repeat("a", 40)
	cs := []protocol.Container{fileProxy(), ctr("whoami", "traefik/whoami")}
	objs := &protocol.StateObjects{Containers: cs}

	h1 := c.Get("nas", objs, cfg)
	if rt := route(t, h1, "f"); rt.Source != SourceFile || rt.Target.Container != "whoami" {
		t.Fatalf("route from the file: %+v", rt)
	}
	route(t, h1, "g")
	if want := []string{"nas/traefik/dynamic/routes.yml", "nas/traefik/dynamic/sub/routes.yml"}; !slices.Equal(r.asked, want) || r.commit != cfg.Commit {
		t.Fatalf("read %v at %s", r.asked, r.commit)
	}
	if h2 := c.Get("nas", objs, cfg); h2 != h1 || r.calls != 1 {
		t.Fatalf("same state and settings built again (%d reads)", r.calls)
	}
	// A new state builds again, from the files already read.
	h3 := c.Get("nas", &protocol.StateObjects{Containers: cs}, cfg)
	if h3 == h1 || r.calls != 1 {
		t.Fatalf("new state: same result %v, %d reads", h3 == h1, r.calls)
	}
	// New settings from another commit read again.
	cfg2 := rosdockyml.Empty()
	cfg2.Commit = strings.Repeat("b", 40)
	c.Get("nas", objs, cfg2)
	if r.calls != 2 || r.commit != cfg2.Commit {
		t.Fatalf("new commit: %d reads at %s", r.calls, r.commit)
	}
	// Without a commit nothing is read.
	if h := c.Get("nas", objs, rosdockyml.Empty()); r.calls != 2 || h.Proxies[0].Files[0].Note != NoteMissing {
		t.Fatalf("no commit: %d reads, %+v", r.calls, h.Proxies[0].Files)
	}
	// A failed read is not kept: the next build tries again.
	r.err = errors.New("git gone")
	cfg3 := rosdockyml.Empty()
	cfg3.Commit = strings.Repeat("c", 40)
	if h := c.Get("nas", objs, cfg3); h.Proxies[0].Files[0].Note != NoteMissing {
		t.Fatalf("failed read: %+v", h.Proxies[0].Files)
	}
	r.err = nil
	if h := c.Get("nas", &protocol.StateObjects{Containers: cs}, cfg3); r.calls != 4 || !h.Proxies[0].Files[0].Read {
		t.Fatalf("after a failed read: %d reads, %+v", r.calls, h.Proxies[0].Files)
	}
}

// A folder with too many files is not read beyond the limit.
func TestCacheTooMany(t *testing.T) {
	r := &fakeReader{files: map[string]string{}}
	for i := range 200 {
		r.files[fmt.Sprintf("nas/traefik/dynamic/r%03d.yml", i)] = fileRouter
	}
	c := NewCache(r.read, slog.New(slog.DiscardHandler))
	cfg := rosdockyml.Empty()
	cfg.Commit = strings.Repeat("a", 40)
	h := c.Get("nas", &protocol.StateObjects{Containers: []protocol.Container{fileProxy()}}, cfg)
	if len(r.asked) != MaxProxyFiles+1 || h.Proxies[0].Files[0].Note != NoteTooMany {
		t.Fatalf("%d accepted, %+v", len(r.asked), h.Proxies[0].Files)
	}
}

func TestReadable(t *testing.T) {
	for name, want := range map[string]bool{
		"nas/traefik/dynamic":                 true, // the path itself, a file
		"nas/traefik/dynamic/a.yml":           true,
		"nas/traefik/dynamic/.env":            false,
		"nas/traefik/dynamic/x.env":           false,
		"nas/traefik/dynamic/.env.local":      false, // environment files with a suffix hold secrets too
		"nas/traefik/dynamic/.env.production": false,
		"nas/traefik/dynamic/_s/a.yml":        false,
		"nas/traefik/dynamicx/a.yml":          false,
		"nas/traefik/dynamic//a.yml":          false,
		"other/traefik/dynamic/a.yml":         false,
		"nas/traefik/dynamic/.envrc":          false,
		"nas/traefik/dynamic/a/b/c.yaml":      true,
	} {
		if got := Readable("nas", "nas/traefik/dynamic", name); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
	if Readable("nas", "nas/_rosdock", "nas/_rosdock/x") {
		t.Error("a folder of rosdock")
	}
}

// ForContainer keeps the routes to and through a container and counts them again.
func TestForContainer(t *testing.T) {
	h := build(t, nil, traefikProxy(),
		ctr("app", "x", "traefik.enable=true", "traefik.http.routers.app.rule=Host(`a.x`)", "sablier.enable=true"),
		ctr("db", "postgres"))
	if f := h.ForContainer("app"); len(f.Routes) != 1 || len(f.Proxies) != 0 || f.Counts.Open != 1 || !slices.Equal(f.Sablier, []string{"app"}) {
		t.Fatalf("app: %+v", f)
	}
	if f := h.ForContainer("traefik"); len(f.Routes) != 1 || len(f.Proxies) != 1 {
		t.Fatalf("traefik: %+v", f)
	}
	if f := h.ForContainer("db"); len(f.Routes) != 0 || f.Routes == nil || f.Sablier != nil {
		t.Fatalf("db: %+v", f)
	}
}
