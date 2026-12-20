package server

import (
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/web"
)

// testAssets are the files of a test server: a small UI, the real translations and git.
func testAssets(t *testing.T) Assets {
	t.Helper()
	g, err := exec.LookPath("git")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("git is required in CI")
		}
		t.Skip("git not found")
	}
	return Assets{UI: testUI, Locales: web.Locales(), GitPath: g, SopsPath: os.Getenv("ROSDOCK_TEST_SOPS"), GitleaksPath: os.Getenv("ROSDOCK_TEST_GITLEAKS")}
}

var testUI = fstest.MapFS{
	"index.html": {Data: []byte(`<!doctype html><html lang="en"><head><meta name="rosdock-languages" content="en,de"></head><body></body></html>`)},
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// testConfig returns a valid server configuration for port, with a replayed Docker as its
// own host.
func testConfig(t *testing.T, port int) (*config.Config, error) {
	t.Helper()
	pw := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(pw, []byte("correct horse battery staple\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := dockertest.Start(t, dockertest.LXCFS)
	return config.Load(config.Server, []string{
		"ROSDOCK_DOCKER_HOST_URL=unix://" + d.Socket,
		"ROSDOCK_HTTP_PORT=" + strconv.Itoa(port),
		"ROSDOCK_CORE_HOST_NAME=rosdock.example.org",
		"ROSDOCK_HTTP_UI_URL=http://localhost:" + strconv.Itoa(port),
		"ROSDOCK_AUTH_PASSWORD_FILE=" + pw,
		// Below t.TempDir, so that rosdock creates it with 0700 also under umask 0.
		"ROSDOCK_CORE_DATA_DIR=" + filepath.Join(t.TempDir(), "data"),
	}, nil)
}

// Prompt 8.1: the server's zone comes from TZ as an IANA name; anything else is UTC.
func TestServerZone(t *testing.T) {
	var out syncBuffer
	log, _, _ := logx.New(logx.Options{Level: "warn", Format: "text", Out: &out})
	for tz, want := range map[string]string{"": "UTC", "Europe/Berlin": "Europe/Berlin", ":Europe/Berlin": "Europe/Berlin",
		"CET-1CEST,M3.5.0,M10.5.0/3": "UTC", "UTC": "UTC"} {
		if got := serverZone(tz, log); got != want {
			t.Errorf("TZ=%q: %q, want %q", tz, got, want)
		}
	}
	if strings.Count(out.String(), "TZ is not an IANA") != 1 {
		t.Errorf("log: %s", out.String())
	}
}

func TestRunAndHealthcheck(t *testing.T) {
	port := freePort(t)
	cfg, err := testConfig(t, port)
	if err != nil {
		t.Fatal(err)
	}
	var out syncBuffer
	log, h, err := logx.New(logx.Options{Level: "warn", Format: "text", Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg, log, h, testAssets(t)) }()

	// The start loads the repository first; a busy CI runner may take seconds for that.
	var hcErr error
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if hcErr = Healthcheck(context.Background(), port); hcErr == nil {
			break
		}
	}
	if hcErr != nil {
		t.Fatalf("healthcheck: %v", hcErr)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run: %v", err)
	}
	// At warn: exactly the start line, nothing per request.
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], `msg="rosdock-server started"`) || !strings.Contains(lines[0], "port="+strconv.Itoa(port)) {
		t.Errorf("log = %q", lines)
	}
	if err := Healthcheck(context.Background(), port); err == nil {
		t.Error("healthcheck succeeded after shutdown")
	}
}

func TestPortInUse(t *testing.T) {
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	cfg, err := testConfig(t, port)
	if err != nil {
		t.Fatal(err)
	}
	var out syncBuffer
	log, h, _ := logx.New(logx.Options{Level: "warn", Format: "text", Out: &out})
	if err := Run(context.Background(), cfg, log, h, testAssets(t)); err == nil {
		t.Fatal("no error")
	}
	if !strings.Contains(out.String(), "level=error") || !strings.Contains(out.String(), "ROSDOCK_HTTP_PORT") {
		t.Errorf("log = %s", out.String())
	}
}

func TestHealthcheckWrongAnswer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 3\r\n\r\nnok"))
			_ = c.Close()
		}
	}()
	if err := Healthcheck(context.Background(), ln.Addr().(*net.TCPAddr).Port); err == nil {
		t.Error("wrong body accepted")
	}
}
