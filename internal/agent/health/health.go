// Package health holds the agent's heartbeat: the main loop writes it after every round,
// and "rosdock-agent healthcheck" reads it (architecture D-33). The agent is healthy while
// its loop runs and Docker answers; the connection to the server does not count.
package health

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/rosdock/rosdock/internal/safefs"
)

// File is the name of the heartbeat in the state directory.
const File = "heartbeat.json"

// MaxAge is how old the heartbeat may be. The loop writes it every 30 seconds.
const MaxAge = 90 * time.Second

// maxBytes bounds the heartbeat file.
const maxBytes = 4096

// Heartbeat is the state of the last round of the main loop.
type Heartbeat struct {
	Time     time.Time `json:"time"`
	DockerOK bool      `json:"docker_ok"`
}

// Dir is the private state directory of the agent process. It lies in the temporary
// directory, a tmpfs in the container, so it is gone after a restart.
func Dir() string {
	return filepath.Join(os.TempDir(), "rosdock-agent")
}

// Write stores the heartbeat in d.
func Write(d *safefs.Dir, hb Heartbeat) error {
	b, err := json.Marshal(Heartbeat{Time: hb.Time.UTC(), DockerOK: hb.DockerOK})
	if err != nil {
		return err
	}
	return d.WriteFile(File, b, 0o600)
}

// Check reads the heartbeat from d and returns why the agent is not healthy, or nil.
func Check(d *safefs.Dir, now time.Time) error {
	b, err := d.ReadFile(File, maxBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return errors.New("the main loop has not run yet")
	}
	if err != nil {
		return fmt.Errorf("cannot read the heartbeat: %w", err)
	}
	var hb Heartbeat
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&hb); err != nil || hb.Time.IsZero() {
		return errors.New("the heartbeat is unreadable")
	}
	age := now.Sub(hb.Time)
	switch {
	case age > MaxAge:
		return fmt.Errorf("the main loop has not run for %s", age.Round(time.Second))
	case age < -time.Minute:
		return errors.New("the heartbeat lies in the future; check the clock")
	case !hb.DockerOK:
		return errors.New("the Docker daemon does not answer")
	}
	return nil
}
