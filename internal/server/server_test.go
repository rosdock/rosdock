package server

import (
	"bytes"
	"context"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/logx"
)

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

func TestRunAndHealthcheck(t *testing.T) {
	port := freePort(t)
	cfg, err := config.Load(config.Server, []string{"ROSDOCK_HTTP_PORT=" + strconv.Itoa(port)}, nil)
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
	go func() { done <- Run(ctx, cfg, log, h) }()

	var hcErr error
	for range 50 {
		if hcErr = Healthcheck(context.Background(), port); hcErr == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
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
	cfg, _ := config.Load(config.Server, []string{"ROSDOCK_HTTP_PORT=" + strconv.Itoa(port)}, nil)
	var out syncBuffer
	log, h, _ := logx.New(logx.Options{Level: "warn", Format: "text", Out: &out})
	if err := Run(context.Background(), cfg, log, h); err == nil {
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
