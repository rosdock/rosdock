// Package keys keeps the server's seed, from which its signing and encryption keys are
// derived (architecture 5.2, 6.5). Until stage B3 the file in the data directory is the only
// copy (prompt 11): mode 0600, and the start aborts if group or others have any access
// (threat model M-SEC-06).
package keys

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/safefs"
)

// File is the seed file, relative to the data directory.
const File = "keys/server.key"

// prefix marks the format of the file.
const prefix = "rosdock-seed1:"

// Load returns the server's key from dataDir, and whether the file was created just now.
func Load(dataDir string) (*protocol.PrivateKey, bool, error) {
	dir, err := safefs.PrivateDir(filepath.Join(dataDir, "keys"))
	if err != nil {
		return nil, false, fmt.Errorf("keys: %w", err)
	}
	_ = dir.Close()
	path := filepath.Join(dataDir, filepath.FromSlash(File))
	created := false
	f, err := os.OpenFile(path, os.O_RDONLY|syscallNoFollow, 0) // #nosec G304 -- fixed name in the data directory
	if errors.Is(err, fs.ErrNotExist) {
		if err := create(path); err != nil {
			return nil, false, err
		}
		created = true
		f, err = os.OpenFile(path, os.O_RDONLY|syscallNoFollow, 0) // #nosec G304 -- fixed name in the data directory
	}
	if err != nil {
		return nil, false, fmt.Errorf("keys: open %s: %w", File, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	if !st.Mode().IsRegular() {
		return nil, false, fmt.Errorf("keys: %s is not a regular file", File)
	}
	if st.Mode().Perm()&0o077 != 0 {
		return nil, false, fmt.Errorf("keys: %s may be read by others (mode %04o); allow only its owner (chmod 600)", File, st.Mode().Perm())
	}
	b, err := io.ReadAll(io.LimitReader(f, 256))
	if err != nil {
		return nil, false, err
	}
	seed, err := parse(string(b))
	if err != nil {
		return nil, false, err
	}
	k, err := protocol.NewPrivateKey(seed)
	return k, created, err
}

func parse(s string) ([]byte, error) {
	enc, ok := strings.CutPrefix(strings.TrimSuffix(s, "\n"), prefix)
	if !ok {
		return nil, fmt.Errorf("keys: %s is not a rosdock key file", File)
	}
	seed, err := base64.RawURLEncoding.Strict().DecodeString(enc)
	if err != nil || len(seed) != protocol.SeedSize {
		return nil, fmt.Errorf("keys: %s is damaged", File)
	}
	return seed, nil
}

// create writes a new seed with mode 0600; it never replaces an existing file.
func create(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscallNoFollow, 0o600) // #nosec G304 -- fixed name in the data directory
	if err != nil {
		return fmt.Errorf("keys: create %s: %w", File, err)
	}
	// The umask must not change the mode.
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.WriteString(prefix + base64.RawURLEncoding.EncodeToString(protocol.NewSeed()) + "\n"); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
