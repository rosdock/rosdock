// Package dockertest replays recorded answers of a real Docker daemon on a Unix socket, for
// tests of the real client and of what rosdock makes of the answers (prompt 6.18, 6.22,
// 6.24). Only tests import it.
//
// The recordings come from Docker 29.10.2 (API 1.57) in two Proxmox LXCs with cgroup v2,
// one with lxcfs (lxc/) and one without (lxc-nolxcfs/), both running the stack of
// lxc/compose.yaml, and from the first LXC again with a Traefik in front of the stack
// (lxc-proxy/); the README.md of each tells how it was made and what was changed.
package dockertest

import (
	"bytes"
	"embed"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// Canary is the made-up secret of the recorded stack. The files hold a placeholder instead,
// so that secret scanners do not flag them; it is put in when they are served.
const Canary = "c4n4ry-s3cr3t-9f1e"

const placeholder = "@CANARY@"

//go:embed lxc/*.json lxc/*.jsonl lxc-nolxcfs/*.json lxc-nolxcfs/*.jsonl lxc-proxy/*.json lxc-proxy/*.jsonl
var recorded embed.FS

// A Recording names one of the recorded daemons.
type Recording string

const (
	// LXCFS is Docker in an LXC with lxcfs (1 CPU, 1 GiB): /info tells the LXC's limits.
	LXCFS Recording = "lxc"
	// NoLXCFS is Docker in an LXC without lxcfs (1 CPU, on a machine with 4 CPUs and
	// 30.75 GiB): /info tells the machine's memory, but the LXC's CPUs.
	NoLXCFS Recording = "lxc-nolxcfs"
	// Proxy is the LXC of LXCFS three days later, with a Traefik in front of the stack and
	// three routes from labels (6.15).
	Proxy Recording = "lxc-proxy"
)

// Recordings are the recordings of the stack in lxc/compose.yaml, for tests that run on
// each; Proxy has another stack.
var Recordings = []Recording{LXCFS, NoLXCFS}

// Daemon is a replaying Docker daemon. It answers GET requests for the recorded objects,
// by ID or name for containers, and 404 for everything else.
type Daemon struct {
	Socket string // the path of its Unix socket

	routes map[string][]byte // path, with ?one-shot for one-shot stats → body
	ids    map[string]string // container name → ID
	api    string

	mu   sync.Mutex
	seen []string
}

var versioned = regexp.MustCompile(`^/v[0-9]+\.[0-9]+(/.*)$`)

// fixed are the files that answer one path each.
var fixed = map[string]string{
	"version.json": "/version", "info.json": "/info", "containers.json": "/containers/json",
	"networks.json": "/networks", "volumes.json": "/volumes", "images.json": "/images/json",
	"system-df.json": "/system/df", "events.jsonl": "/events",
}

// Start starts a daemon that answers like the recording rec. It stops with the test.
func Start(t testing.TB, rec Recording) *Daemon {
	t.Helper()
	d := &Daemon{routes: map[string][]byte{}, ids: map[string]string{}}
	dir := string(rec)
	entries, err := fs.ReadDir(recorded, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := fs.ReadFile(recorded, dir+"/"+e.Name())
		if err != nil {
			t.Fatal(err)
		}
		b = bytes.ReplaceAll(b, []byte(placeholder), []byte(Canary))
		name := e.Name()
		if p, ok := fixed[name]; ok {
			d.routes[p] = b
			continue
		}
		var obj struct {
			ID string `json:"id"` // "Id" in inspect, "id" in stats
		}
		if err := json.Unmarshal(b, &obj); err != nil || obj.ID == "" {
			t.Fatalf("%s: no ID", name)
		}
		switch {
		case strings.HasPrefix(name, "inspect-"):
			cname := strings.TrimSuffix(strings.TrimPrefix(name, "inspect-"), ".json")
			d.ids[cname] = obj.ID
			d.routes["/containers/"+obj.ID+"/json"] = b
			d.routes["/containers/"+cname+"/json"] = b
		case strings.HasPrefix(name, "stats-oneshot-"):
			d.routes["/containers/"+obj.ID+"/stats?one-shot"] = b
		case strings.HasPrefix(name, "stats-"):
			d.routes["/containers/"+obj.ID+"/stats"] = b
		default:
			t.Fatalf("%s: unknown recording", name)
		}
	}
	var v struct {
		APIVersion string `json:"ApiVersion"`
	}
	_ = json.Unmarshal(d.routes["/version"], &v)
	d.api = v.APIVersion

	d.Socket = filepath.Join(t.TempDir(), "docker.sock")
	l, err := net.Listen("unix", d.Socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: d, ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return d
}

// ID returns the ID of a recorded container by its name.
func (d *Daemon) ID(name string) string {
	return d.ids[name]
}

// Requests returns the requests received so far, as "METHOD /path".
func (d *Daemon) Requests() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.seen...)
}

func (d *Daemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	d.seen = append(d.seen, r.Method+" "+r.URL.Path)
	d.mu.Unlock()
	w.Header().Set("Api-Version", d.api)
	w.Header().Set("Ostype", "linux")
	p := r.URL.Path
	if m := versioned.FindStringSubmatch(p); m != nil {
		p = m[1]
	}
	if p == "/_ping" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		_, _ = w.Write([]byte("OK"))
		return
	}
	if q := r.URL.Query().Get("one-shot"); strings.HasSuffix(p, "/stats") && (q == "1" || q == "true") {
		p += "?one-shot"
	}
	w.Header().Set("Content-Type", "application/json")
	b, ok := d.routes[p]
	if !ok || r.Method != http.MethodGet {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"no such object in the recording"}`))
		return
	}
	_, _ = w.Write(b)
	if p == "/events" {
		// A stream: the recorded events, then nothing until the client goes.
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	}
}
