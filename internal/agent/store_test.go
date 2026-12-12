package agent

import (
	"os"
	"path/filepath"
	"testing"
)

// M-SEC-06, threat model A11: the agent's seed is created with 0600 in a directory only its
// owner may enter; a directory others may write, and a key or state file others may read,
// stop the agent.
func TestDataDirPrivate(t *testing.T) {
	base := t.TempDir()
	if err := os.Chmod(base, 0o700); err != nil { // t.TempDir may follow a umask of 0000
		t.Fatal(err)
	}

	// A fresh named volume has 0755: narrowed to 0700; the new seed gets 0600.
	path := filepath.Join(base, "data")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	dd, err := openDataDir(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, created, err := dd.key(); err != nil || !created {
		t.Fatalf("key: created %v, %v", created, err)
	}
	_ = dd.Close()
	for name, want := range map[string]os.FileMode{path: 0o700, filepath.Join(path, KeyFile): 0o600} {
		st, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != want {
			t.Errorf("%s: mode %04o, want %04o", name, st.Mode().Perm(), want)
		}
	}

	// A seed that others may read is refused, and so is a state file.
	for _, file := range []string{KeyFile, StateFile} {
		p := filepath.Join(path, file)
		if file == StateFile {
			if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chmod(p, 0o644); err != nil {
			t.Fatal(err)
		}
		dd, err := openDataDir(path)
		if err != nil {
			t.Fatal(err)
		}
		if file == KeyFile {
			_, _, err = dd.key()
		} else {
			_, err = dd.state()
		}
		_ = dd.Close()
		if err == nil {
			t.Errorf("%s with mode 0644 accepted", file)
		}
		if err := os.Chmod(p, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// A directory of another user stops the start (it could hold a key of theirs).
	if os.Getuid() == 0 {
		other := filepath.Join(base, "other")
		if err := os.Mkdir(other, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(other, 1000, 1000); err != nil {
			t.Fatal(err)
		}
		if _, err := openDataDir(other); err == nil {
			t.Error("data directory of another user accepted")
		}
	}

	// A directory others may write stops the start; so does a file in its place.
	if err := os.Chmod(path, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := openDataDir(path); err == nil {
		t.Error("data directory with mode 0777 accepted")
	}
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openDataDir(file); err == nil {
		t.Error("a file as data directory accepted")
	}
}
