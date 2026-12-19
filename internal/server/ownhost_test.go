package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/redact"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

const ownHost = "rosdock.example.org"

// ownHostParts builds the server on dataDir with the replayed Docker of d as its own host.
func ownHostParts(t *testing.T, dataDir string, d *dockertest.Daemon, env ...string) *parts {
	t.Helper()
	cfg, err := config.Load(config.Server, append([]string{
		"ROSDOCK_CORE_HOST_NAME=" + ownHost,
		"ROSDOCK_HTTP_UI_URL=" + testUIURL,
		"ROSDOCK_AUTH_PASSWORD=" + testPassword,
		"ROSDOCK_CORE_DATA_DIR=" + dataDir,
		"ROSDOCK_DOCKER_HOST_URL=unix://" + d.Socket,
		// The recordings are from 2026-12-12; their starts and stops stay in the window.
		"ROSDOCK_CORE_METRICS_RETENTION_DAYS=3650",
	}, env...), nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := setup(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), testAssets(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	return p
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for range 500 {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out: %s", what)
}

// Architecture 3, prompt 6.18: the server collects its own host in-process with the code
// of the agent. The real answers of Docker in an LXC reach its state, hidden as on an
// agent; a reveal runs in-process, is recorded as a job and audited without the value;
// the state is stored and there again after a restart. The host is no agent: it has no
// key, no invite, and the agent list does not show it.
func TestOwnHost(t *testing.T) {
	for _, rec := range dockertest.Recordings {
		t.Run(string(rec), func(t *testing.T) {
			d := dockertest.Start(t, rec)
			dataDir := filepath.Join(t.TempDir(), "data")
			p := ownHostParts(t, dataDir, d)
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { p.agents.RunLocal(ctx); close(done) }()
			defer func() { cancel(); <-done }()

			var objs *protocol.StateObjects
			waitFor(t, "state of the own host", func() bool {
				objs, _, _ = p.agents.State(ownHost)
				return objs != nil && len(objs.Containers) == 3
			})
			b, _ := json.Marshal(objs)
			if bytes.Contains(b, []byte(dockertest.Canary)) {
				t.Fatal("the canary is in the state of the own host")
			}
			if objs.Host == nil || objs.Host.CPUs != 1 {
				t.Fatalf("host %+v", objs.Host)
			}

			web := d.ID("rosdock-sample-web-1")
			data, err := p.agents.Reveal(ctx, ownHost, protocol.RevealParams{Container: web,
				Value: &protocol.ValueRef{Kind: protocol.ValueEnv, Name: "DB_PASSWORD"}}, "rosdock-user")
			if err != nil || len(data.Values) != 1 || data.Values[0].Value != dockertest.Canary {
				t.Fatalf("reveal: %+v %v", data, err)
			}
			var je *agents.JobError
			_, err = p.agents.Reveal(ctx, ownHost, protocol.RevealParams{Container: strings.Repeat("0", 64), All: true}, "rosdock-user")
			if !errors.As(err, &je) || je.Code != protocol.ResultNoContainer {
				t.Fatalf("unknown container: %v", err)
			}
			var status, agent string
			if err := p.db.Read().QueryRowContext(ctx, `SELECT status, agent FROM jobs ORDER BY id LIMIT 1`).Scan(&status, &agent); err != nil ||
				status != protocol.JobSucceeded || agent != ownHost {
				t.Fatalf("job: %s %s %v", status, agent, err)
			}
			entries, _, err := p.audit.Query(ctx, audit.Filter{Code: audit.ContainerRevealed})
			if err != nil || len(entries) != 2 {
				t.Fatalf("audit: %d entries, %v", len(entries), err)
			}
			last := entries[1] // newest first
			if last.Agent != ownHost || last.Container != "rosdock-sample-web-1" || last.Result != audit.OK || last.Params["value"] != "env:DB_PASSWORD" {
				t.Fatalf("audit entry %+v", last)
			}
			if e, _ := json.Marshal(entries); bytes.Contains(e, []byte(dockertest.Canary)) {
				t.Fatal("the canary is in the audit log")
			}

			// No agent: not listed, no details, no invite for the name.
			list, err := p.agents.List(ctx)
			if err != nil || len(list) != 0 {
				t.Fatalf("agents: %+v %v", list, err)
			}
			if _, err := p.agents.Get(ctx, ownHost); !errors.Is(err, agents.ErrNotFound) {
				t.Fatalf("Get: %v", err)
			}

			// Close writes the state; a restart has it before the first collection.
			p.agents.Close()
			var blob []byte
			if err := p.db.Read().QueryRowContext(ctx, `SELECT snapshot FROM host_snapshots WHERE agent = ?`, ownHost).Scan(&blob); err != nil {
				t.Fatal(err)
			}
			zr, err := gzip.NewReader(bytes.NewReader(blob))
			if err != nil {
				t.Fatal(err)
			}
			stored, _ := io.ReadAll(zr)
			if !bytes.Contains(stored, []byte("rosdock-sample-web-1")) || bytes.Contains(stored, []byte(dockertest.Canary)) {
				t.Fatal("stored state")
			}
			if _, err := p.agents.Reveal(ctx, ownHost, protocol.RevealParams{Container: web, All: true}, "rosdock-user"); !errors.Is(err, agents.ErrUnreachable) {
				t.Fatalf("reveal after Close: %v", err)
			}
			cancel()
			<-done
			p.close()
			p2 := ownHostParts(t, dataDir, d)
			again, _, err := p2.agents.State(ownHost)
			if err != nil || again == nil || len(again.Containers) != 3 {
				t.Fatalf("after the restart: %v", err)
			}
		})
	}
}

// D-80, D-87: the redact_patterns of <host>/_rosdock.yml hide values of the own host, from
// the first state on when they are there before the start, and at once when they change.
func TestOwnHostRedactPatterns(t *testing.T) {
	d := dockertest.Start(t, dockertest.LXCFS)
	dataDir := filepath.Join(t.TempDir(), "data")
	p := ownHostParts(t, dataDir, d)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	repoDone := make(chan struct{})
	go func() { p.repo.Run(ctx); close(repoDone) }()
	defer func() { cancel(); <-repoDone }()
	commit := func(data string) {
		t.Helper()
		if _, err := p.repo.Commit(ctx, repo.Change{Action: "test", Author: "rosdock-user", Trigger: "rosdock-user",
			Build: func(context.Context, *repo.Snapshot) (repo.Edit, error) {
				return repo.Edit{Write: map[string]repo.File{rosdockyml.AgentPath(ownHost): {Data: []byte(data)}}, Subject: "test"}, nil
			}}); err != nil {
			t.Fatal(err)
		}
	}
	label := func() string {
		objs, _, _ := p.agents.State(ownHost)
		if objs == nil {
			return ""
		}
		for _, c := range objs.Containers {
			if c.Name == "rosdock-sample-web-1" {
				return c.Labels["com.docker.compose.service"]
			}
		}
		return ""
	}
	commit("redact_patterns: ['com.docker.compose.service']\n")
	// As Run does: the settings first, then the collector.
	p.agents.ReloadConfig(ctx)
	localDone := make(chan struct{})
	go func() { p.agents.RunLocal(ctx); close(localDone) }()
	defer func() { cancel(); <-localDone }()
	waitFor(t, "first state", func() bool { return label() != "" })
	if got := label(); got != redact.Mask {
		t.Fatalf("first state: label %q", got)
	}
	commit("redact_patterns: []\n")
	p.agents.ReloadConfig(ctx)
	waitFor(t, "state without the pattern", func() bool { return label() == "web" })
}

// Without the Docker socket the server starts and serves; its own host has no state yet.
func TestOwnHostWithoutDocker(t *testing.T) {
	p := testPartsWith(t, io.Discard, "ROSDOCK_DOCKER_HOST_URL=unix://"+filepath.Join(t.TempDir(), "missing.sock"))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.agents.RunLocal(ctx); close(done) }()
	time.Sleep(100 * time.Millisecond)
	cancel()
	<-done
	objs, _, err := p.agents.State(ownHost)
	if err != nil || objs != nil {
		t.Fatalf("state without Docker: %v %v", objs, err)
	}
	if _, err := p.agents.Reveal(context.Background(), ownHost, protocol.RevealParams{Container: strings.Repeat("a", 64), All: true}, "rosdock-user"); err == nil {
		t.Fatal("reveal without Docker")
	}
}
