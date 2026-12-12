package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/config"
)

// serverEnv returns a valid server environment with a password file, plus extra.
func serverEnv(t *testing.T, extra ...string) []string {
	t.Helper()
	pw := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(pw, []byte("correct horse battery staple\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return append([]string{"ROSDOCK_CORE_HOST_NAME=rosdock.example.org", "ROSDOCK_HTTP_UI_URL=https://rosdock.example.com", "ROSDOCK_AUTH_PASSWORD_FILE=" + pw}, extra...)
}

func TestSetupReportsEveryProblem(t *testing.T) {
	var stderr bytes.Buffer
	_, _, _, err := Setup(config.Server, serverEnv(t, "ROSDOCK_HTTP_PROT=1", "ROSDOCK_LOG_LEVEL=loud"), &stderr)
	if err == nil {
		t.Fatal("no error")
	}
	lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %q", lines)
	}
	for _, l := range lines {
		if !strings.Contains(l, "level=error") || !strings.Contains(l, "area=config") {
			t.Errorf("line = %q", l)
		}
	}
	if !strings.Contains(stderr.String(), "did you mean ROSDOCK_HTTP_PORT?") {
		t.Errorf("no suggestion: %s", stderr.String())
	}
}

func TestSetupJSONErrors(t *testing.T) {
	var stderr bytes.Buffer
	_, _, _, err := Setup(config.Agent, []string{"ROSDOCK_AGENT_SERVER_URLS=https://r.example.com", "ROSDOCK_LOG_FORMAT=json", "ROSDOCK_HTTP_PORT=1"}, &stderr)
	if err == nil {
		t.Fatal("no error")
	}
	if !json.Valid(bytes.TrimSpace(stderr.Bytes())) {
		t.Errorf("not JSON: %s", stderr.String())
	}
}

func TestSetupOK(t *testing.T) {
	var stderr bytes.Buffer
	cfg, l, h, err := Setup(config.Server, serverEnv(t, "ROSDOCK_LOG_LEVEL=info"), &stderr)
	if err != nil || cfg == nil || l == nil || h == nil {
		t.Fatalf("setup: %v", err)
	}
	if stderr.Len() != 0 {
		t.Errorf("unexpected output: %s", stderr.String())
	}
	l.Info("hello")
	if !strings.Contains(stderr.String(), "level=info") {
		t.Errorf("level not applied: %s", stderr.String())
	}
}

func TestPrintConfig(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := PrintConfig(config.Agent, []string{"ROSDOCK_AGENT_SERVER_URLS=https://r.example.com"}, &stdout, &stderr); code != ExitOK {
		t.Fatalf("code %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "ROSDOCK_DOCKER_HOST_URL=unix:///var/run/docker.sock\t(default)") {
		t.Errorf("output = %s", stdout.String())
	}
	stdout.Reset()
	if code := PrintConfig(config.Agent, []string{"ROSDOCK_NOPE=1"}, &stdout, &stderr); code != ExitFailed || stdout.Len() != 0 {
		t.Errorf("invalid configuration: code %d, stdout %q", code, stdout.String())
	}
}
