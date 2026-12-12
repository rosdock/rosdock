package health

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/safefs"
)

func dir(t *testing.T) (*safefs.Dir, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "state")
	d, err := safefs.PrivateDir(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d, p
}

func TestCheck(t *testing.T) {
	d, p := dir(t)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	if err := Check(d, now); err == nil || !strings.Contains(err.Error(), "not run yet") {
		t.Errorf("no heartbeat: %v", err)
	}
	if err := Write(d, Heartbeat{Time: now.Add(-30 * time.Second), DockerOK: true}); err != nil {
		t.Fatal(err)
	}
	if err := Check(d, now); err != nil {
		t.Errorf("fresh heartbeat: %v", err)
	}
	if err := Check(d, now.Add(MaxAge)); err == nil {
		t.Error("old heartbeat accepted")
	}
	if err := Check(d, now.Add(-2*time.Minute)); err == nil {
		t.Error("heartbeat from the future accepted")
	}
	if err := Write(d, Heartbeat{Time: now, DockerOK: false}); err != nil {
		t.Fatal(err)
	}
	if err := Check(d, now); err == nil || !strings.Contains(err.Error(), "Docker") {
		t.Errorf("Docker down: %v", err)
	}
	st, err := os.Stat(filepath.Join(p, File))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("mode: %v %v", st, err)
	}
}

func TestCheckRefusesBadFiles(t *testing.T) {
	d, p := dir(t)
	now := time.Now()
	for _, content := range []string{"", "{", `{"time":"2026-12-11T12:00:00Z","docker_ok":true,"x":1}`, `{"docker_ok":true}`, strings.Repeat(" ", maxBytes+1)} {
		if err := os.WriteFile(filepath.Join(p, File), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Check(d, now); err == nil {
			t.Errorf("%q accepted", content)
		}
	}
	// A symlink in place of the heartbeat is refused.
	_ = os.Remove(filepath.Join(p, File))
	target := filepath.Join(t.TempDir(), "fake")
	_ = os.WriteFile(target, []byte(`{"time":"`+now.UTC().Format(time.RFC3339)+`","docker_ok":true}`), 0o600)
	if err := os.Symlink(target, filepath.Join(p, File)); err != nil {
		t.Fatal(err)
	}
	if err := Check(d, now); err == nil {
		t.Error("symlinked heartbeat accepted")
	}
}
