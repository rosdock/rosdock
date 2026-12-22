package agent

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/safefs"
)

// Files in the agent's data directory (architecture 6.6).
const (
	KeyFile   = "agent.key"
	StateFile = "agent.json"
)

const seedPrefix = "rosdock-seed1:"

// State is what the agent keeps about itself: its name from the invite and the pinned key
// of the server. The pinned key changes only through a rotation job signed with the old
// key (B7); no variable and no file in the repository can change it (M-PROTO-02).
type State struct {
	Name               string    `json:"name,omitempty"` // empty until enrolled
	ServerKey          string    `json:"server_key"`
	Enrolled           time.Time `json:"enrolled,omitzero"`
	PollTimeoutSeconds int       `json:"poll_timeout_seconds,omitempty"`
	// The last metrics settings of the server, so that the agent measures with them after a
	// restart while the server cannot be reached (D-126 (3)).
	MetricsIntervalSeconds int `json:"metrics_interval_seconds,omitempty"`
	MetricsBufferHours     int `json:"metrics_buffer_hours,omitempty"`
}

// dataDir is the agent's data directory.
type dataDir struct {
	d *safefs.Dir
}

// openDataDir creates the directory with mode 0700 or checks it: a real directory that only
// its owner may write. A fresh named volume has mode 0755; it is narrowed to 0700.
func openDataDir(path string) (*dataDir, error) {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return nil, fmt.Errorf("cannot create the data directory: %w", err)
	}
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, errors.New("the data directory is not a directory")
	}
	// Another user who owns the directory could place a key of their own (threat model A11).
	if sys, ok := st.Sys().(*syscall.Stat_t); ok && int(sys.Uid) != os.Getuid() {
		return nil, fmt.Errorf("the data directory belongs to uid %d, not to the agent (uid %d); use a volume of the agent's own", sys.Uid, os.Getuid())
	}
	if st.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("the data directory may be written by others (mode %04o); allow only its owner", st.Mode().Perm())
	}
	if st.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(path, 0o700); err != nil { // #nosec G302 -- a directory: its owner needs x
			return nil, err
		}
	}
	d, err := safefs.Open(path)
	if err != nil {
		return nil, err
	}
	return &dataDir{d: d}, nil
}

func (dd *dataDir) Close() error {
	return dd.d.Close()
}

// key returns the agent's key, creating its seed at the first start. The seed never leaves
// the host (prompt 5.3, M-PROTO-01).
func (dd *dataDir) key() (*protocol.PrivateKey, bool, error) {
	b, err := dd.d.ReadFile(KeyFile, 256)
	created := false
	if errors.Is(err, fs.ErrNotExist) {
		b = []byte(seedPrefix + base64.RawURLEncoding.EncodeToString(protocol.NewSeed()) + "\n")
		if err := dd.d.WriteFile(KeyFile, b, 0o600); err != nil {
			return nil, false, fmt.Errorf("cannot write %s: %w", KeyFile, err)
		}
		created = true
	} else if err != nil {
		return nil, false, fmt.Errorf("cannot read %s: %w", KeyFile, err)
	}
	if err := dd.private(KeyFile); err != nil {
		return nil, false, err
	}
	enc, ok := strings.CutPrefix(strings.TrimSuffix(string(b), "\n"), seedPrefix)
	seed, err := base64.RawURLEncoding.Strict().DecodeString(enc)
	if !ok || err != nil || len(seed) != protocol.SeedSize {
		return nil, false, fmt.Errorf("%s is damaged; with a new data volume the agent needs a new invite (replace)", KeyFile)
	}
	k, err := protocol.NewPrivateKey(seed)
	return k, created, err
}

// private refuses a file that group or others may read.
func (dd *dataDir) private(name string) error {
	st, err := dd.d.Stat(name)
	if err != nil {
		return err
	}
	if st.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s may be read by others (mode %04o); allow only its owner", name, st.Mode().Perm())
	}
	return nil
}

// state reads agent.json; a missing file is an empty state.
func (dd *dataDir) state() (State, error) {
	var s State
	b, err := dd.d.ReadFile(StateFile, 64<<10)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := dd.private(StateFile); err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("%s is damaged: %w", StateFile, err)
	}
	if s.ServerKey != "" {
		if _, err := protocol.ParsePublicKey(s.ServerKey); err != nil {
			return s, fmt.Errorf("%s holds an invalid server key", StateFile)
		}
	}
	return s, nil
}

func (dd *dataDir) saveState(s State) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return dd.d.WriteFile(StateFile, append(b, '\n'), 0o600)
}
