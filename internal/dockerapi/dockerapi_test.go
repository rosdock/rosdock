package dockerapi

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/client"

	"github.com/rosdock/rosdock/internal/netx"
)

// fakeDocker is a Docker daemon on a Unix socket that records every request it receives.
type fakeDocker struct {
	mu   sync.Mutex
	seen []string
}

func (f *fakeDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.seen = append(f.seen, r.Method+" "+r.URL.Path)
	f.mu.Unlock()
	w.Header().Set("Api-Version", "1.51")
	w.Header().Set("Ostype", "linux")
	if strings.HasSuffix(r.URL.Path, "/_ping") {
		_, _ = io.WriteString(w, "OK")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, "{}")
}

func (f *fakeDocker) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.seen...)
}

func startFake(t *testing.T) (*fakeDocker, string) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "docker.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeDocker{}
	srv := &http.Server{Handler: f, ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return f, sock
}

func TestNew(t *testing.T) {
	for _, bad := range []string{"tcp://127.0.0.1:2375", "unix://relative", "http://localhost", "/var/run/docker.sock", "%"} {
		if _, err := New(bad); err == nil {
			t.Errorf("New(%q) accepted", bad)
		}
	}
}

func TestPing(t *testing.T) {
	f, sock := startFake(t)
	c, err := New("unix://" + sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.requests(); len(got) == 0 || got[0] != "HEAD /_ping" {
		t.Errorf("requests = %q", got)
	}
}

func TestPingFails(t *testing.T) {
	c, err := New("unix://" + filepath.Join(t.TempDir(), "missing.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Ping(ctx); err == nil {
		t.Fatal("ping to a missing socket succeeded")
	}
}

// forbiddenCalls are calls outside architecture 8.4. Each one must be refused before it is
// sent (M-DOCKER-01).
var forbiddenCalls = []struct{ method, path string }{
	{"GET", "/containers/abc/archive"},
	{"PUT", "/containers/abc/archive"},
	{"HEAD", "/containers/abc/archive"},
	{"GET", "/containers/abc/export"},
	{"POST", "/commit"},
	{"GET", "/plugins"},
	{"POST", "/plugins/pull"},
	{"POST", "/swarm/init"},
	{"GET", "/swarm"},
	{"GET", "/services"},
	{"GET", "/nodes"},
	{"GET", "/secrets"},
	{"GET", "/configs"},
	{"POST", "/containers/create"},
	{"POST", "/images/create"},
	{"POST", "/build"},
	{"POST", "/containers/abc/update"},
	{"POST", "/auth"},
	{"POST", "/containers/abc/attach"},
	{"GET", "/containers/abc/attach/ws"},
	{"POST", "/containers/abc/kill"},
	{"POST", "/containers/abc/pause"},
	{"POST", "/containers/abc/rename"},
	{"POST", "/containers/abc/wait"},
	{"POST", "/images/abc/push"},
	{"POST", "/images/abc/tag"},
	{"GET", "/images/get"},
	{"POST", "/images/load"},
	{"POST", "/networks/create"},
	{"POST", "/networks/abc/connect"},
	{"POST", "/volumes/create"},
	{"POST", "/session"},
	{"GET", "/distribution/alpine/json"},
	{"GET", "/containers/abc/stats"},                   // stream not switched off
	{"GET", "/containers/abc/stats?stream=1"},          // streaming
	{"GET", "/containers/abc/stats?stream=0&stream=1"}, // ambiguous
	{"POST", "/_ping"},
	{"PUT", "/containers/abc"},
	{"GET", "/containers/../swarm"},
	{"GET", "/containers/abc/../../swarm"},
	{"GET", "/containers//json"},
	{"GET", "/containers/abc/json/"},
	{"GET", "/containers/./json"},
	{"GET", "/containers/%2e%2e/json"},
	{"GET", "/containers/a%2Fb/json"},
	{"GET", "/v1.51/containers/abc/export"},
	{"GET", "/v1.51/v1.51/containers/json"},
	{"GET", "/containers/-abc/json"},
	{"GET", "/images/a//b/json"},
	{"GET", "/images/json/../../plugins"},
	{"DELETE", "/images/"},
	{"GET", "/"},
}

func TestForbiddenCallsNeverSent(t *testing.T) {
	f, sock := startFake(t)
	c, err := New("unix://" + sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	hc, err := clientForTest(sock)
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range forbiddenCalls {
		req, err := http.NewRequest(call.method, "http://"+client.DummyHost+call.path, nil)
		if err != nil {
			t.Fatalf("%s %s: %v", call.method, call.path, err)
		}
		resp, err := hc.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		if !errors.Is(err, ErrNotAllowed) {
			t.Errorf("%s %s: err = %v, want ErrNotAllowed", call.method, call.path, err)
		}
	}
	// The same through the official client's own methods.
	ctx := context.Background()
	calls := map[string]func() error{
		"ContainerCreate": func() error { _, err := c.api.ContainerCreate(ctx, client.ContainerCreateOptions{}); return err },
		"ImagePull":       func() error { _, err := c.api.ImagePull(ctx, "alpine", client.ImagePullOptions{}); return err },
		"ContainerExport": func() error { _, err := c.api.ContainerExport(ctx, "abc", client.ContainerExportOptions{}); return err },
		"ContainerCommit": func() error { _, err := c.api.ContainerCommit(ctx, "abc", client.ContainerCommitOptions{}); return err },
		"ContainerUpdate": func() error { _, err := c.api.ContainerUpdate(ctx, "abc", client.ContainerUpdateOptions{}); return err },
		"PluginList":      func() error { _, err := c.api.PluginList(ctx, client.PluginListOptions{}); return err },
		"SwarmInit":       func() error { _, err := c.api.SwarmInit(ctx, client.SwarmInitOptions{}); return err },
		"RegistryLogin":   func() error { _, err := c.api.RegistryLogin(ctx, client.RegistryLoginOptions{}); return err },
		"ContainerStats": func() error {
			_, err := c.api.ContainerStats(ctx, "abc", client.ContainerStatsOptions{Stream: true})
			return err
		},
	}
	for name, call := range calls {
		if err := call(); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	for _, r := range f.requests() {
		if !strings.HasSuffix(r, "/_ping") {
			t.Errorf("forbidden request reached the daemon: %s", r)
		}
	}
}

func TestAllowedCalls(t *testing.T) {
	allowed := []struct{ method, path string }{
		{"HEAD", "/_ping"},
		{"GET", "/_ping"},
		{"GET", "/v1.51/version"},
		{"GET", "/v1.51/info"},
		{"GET", "/v1.51/system/df"},
		{"GET", "/v1.51/events"},
		{"GET", "/v1.51/containers/json?all=1"},
		{"GET", "/v1.51/containers/web-1/json"},
		{"GET", "/v1.51/containers/abc/stats?stream=0"},
		{"GET", "/v1.51/containers/abc/stats?stream=false"},
		{"GET", "/v1.51/containers/abc/logs?follow=1"},
		{"GET", "/v1.51/networks"},
		{"GET", "/v1.51/networks/my_net"},
		{"GET", "/v1.51/volumes"},
		{"GET", "/v1.51/volumes/data.1"},
		{"GET", "/v1.51/images/json"},
		{"GET", "/v1.51/images/nginx:1.27/json"},
		{"GET", "/v1.51/images/ghcr.io/org/app:latest/json"},
		{"GET", "/v1.51/images/registry:5000/a/b@sha256:abc/json"},
		{"GET", "/v1.51/exec/abc/json"},
		{"POST", "/v1.51/containers/abc/start"},
		{"POST", "/v1.51/containers/abc/stop"},
		{"POST", "/v1.51/containers/abc/restart"},
		{"DELETE", "/v1.51/containers/abc?force=1"},
		{"POST", "/v1.51/containers/abc/exec"},
		{"POST", "/v1.51/exec/abc/start"},
		{"POST", "/v1.51/exec/abc/resize"},
		{"DELETE", "/v1.51/volumes/data"},
		{"DELETE", "/v1.51/images/ghcr.io/org/app:latest"},
		{"DELETE", "/v1.51/networks/abc"},
		{"POST", "/v1.51/containers/prune"},
		{"POST", "/v1.51/images/prune"},
		{"POST", "/v1.51/volumes/prune"},
		{"POST", "/v1.51/networks/prune"},
		{"POST", "/v1.51/build/prune"},
	}
	f, sock := startFake(t)
	hc, err := clientForTest(sock)
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range allowed {
		req, _ := http.NewRequest(call.method, "http://"+client.DummyHost+call.path, nil)
		resp, err := hc.Do(req)
		if err != nil {
			t.Errorf("%s %s: %v", call.method, call.path, err)
			continue
		}
		_ = resp.Body.Close()
	}
	if got := len(f.requests()); got != len(allowed) {
		t.Errorf("daemon received %d requests, want %d", got, len(allowed))
	}
}

func FuzzAllow(f *testing.F) {
	for _, c := range forbiddenCalls {
		f.Add(c.method, c.path)
	}
	f.Add("GET", "/v1.51/images/a/b/c/json")
	topLevel := map[string]bool{"_ping": true, "version": true, "info": true, "system": true, "events": true,
		"containers": true, "networks": true, "volumes": true, "images": true, "exec": true, "build": true}
	f.Fuzz(func(t *testing.T, method, p string) {
		req, err := http.NewRequest(method, "http://"+client.DummyHost+p, nil)
		if err != nil || allow(req) != nil {
			return
		}
		// Whatever is allowed: a known method, a clean path, a known top-level resource.
		switch req.Method {
		case "GET", "HEAD", "POST", "DELETE":
		default:
			t.Fatalf("method %q allowed", req.Method)
		}
		path := versionPart.ReplaceAllString(req.URL.Path, "/")
		segs := strings.Split(strings.TrimPrefix(path, "/"), "/")
		for _, s := range segs {
			if s == "" || s == "." || s == ".." {
				t.Fatalf("%s %s allowed with an unclean path", req.Method, req.URL.Path)
			}
		}
		if !topLevel[segs[0]] {
			t.Fatalf("%s %s allowed", req.Method, req.URL.Path)
		}
	})
}

func clientForTest(sock string) (*http.Client, error) {
	return netx.NewUnixClient(sock, allow)
}
