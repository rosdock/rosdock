// Package keys keeps the server's seed, from which its signing and encryption keys are
// derived (architecture 5.2, 6.5). Until stage B3 the file in the data directory is the only
// copy (prompt 11): mode 0600, and the start aborts if group or others have any access
// (threat model M-SEC-06). Read and Create keep the same rules for the age key.
package keys

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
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
	created := false
	b, err := Read(dataDir, File, 256)
	if errors.Is(err, fs.ErrNotExist) {
		if err := Create(dataDir, File, []byte(prefix+base64.RawURLEncoding.EncodeToString(protocol.NewSeed())+"\n")); err != nil {
			return nil, false, err
		}
		created = true
		b, err = Read(dataDir, File, 256)
	}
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

// Read returns the content of the key file name below dataDir, at most max bytes. It refuses
// a symlink, anything that is no regular file, and a file that group or others may access
// (M-SEC-06). A missing file is fs.ErrNotExist.
func Read(dataDir, name string, max int64) ([]byte, error) {
	path, err := inKeys(dataDir, name)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscallNoFollow, 0) // #nosec G304 -- fixed name in the data directory
	if err != nil {
		return nil, fmt.Errorf("keys: open %s: %w", name, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("keys: %s is not a regular file", name)
	}
	if st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("keys: %s may be read by others (mode %04o); allow only its owner (chmod 600)", name, st.Mode().Perm())
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("keys: %s is too large for a key file", name)
	}
	return b, nil
}

// inKeys checks the private directory of the keys and returns the path of one of them.
func inKeys(dataDir, name string) (string, error) {
	// Only a file directly in keys/: the name is a constant of the caller, and stays one.
	if path.Dir(name) != "keys" || !filepath.IsLocal(filepath.FromSlash(name)) {
		return "", fmt.Errorf("keys: %q is not a file in keys/", name)
	}
	dir, err := safefs.PrivateDir(filepath.Join(dataDir, "keys"))
	if err != nil {
		return "", fmt.Errorf("keys: %w", err)
	}
	_ = dir.Close()
	return filepath.Join(dataDir, filepath.FromSlash(name)), nil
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

// Create writes a new key file with mode 0600; it never replaces an existing one.
func Create(dataDir, name string, data []byte) error {
	path, err := inKeys(dataDir, name)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscallNoFollow, 0o600) // #nosec G304 -- fixed name in the data directory
	if err != nil {
		return fmt.Errorf("keys: create %s: %w", name, err)
	}
	// The umask must not change the mode.
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
