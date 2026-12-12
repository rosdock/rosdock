package keys

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func dataDir(t *testing.T) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(d, 0o700); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestCreateAndLoad(t *testing.T) {
	d := dataDir(t)
	k1, created, err := Load(d)
	if err != nil || !created {
		t.Fatalf("%v %v", created, err)
	}
	st, err := os.Stat(filepath.Join(d, File))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", st.Mode(), err)
	}
	if st, _ := os.Stat(filepath.Join(d, "keys")); st.Mode().Perm() != 0o700 {
		t.Fatalf("directory mode %v", st.Mode())
	}
	k2, created, err := Load(d)
	if err != nil || created || !k2.Public().Equal(k1.Public()) {
		t.Fatal("second load gave another key")
	}
}

// M-SEC-06: a key file that others may read stops the start; so do links and damage.
func TestRefused(t *testing.T) {
	d := dataDir(t)
	if _, _, err := Load(d); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(d, File)
	for _, mode := range []os.FileMode{0o640, 0o604, 0o644, 0o660} {
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Load(d); err == nil || !strings.Contains(err.Error(), "chmod 600") {
			t.Errorf("mode %04o accepted: %v", mode, err)
		}
	}
	_ = os.Chmod(p, 0o600)

	other := dataDir(t)
	if _, _, err := Load(other); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(other, File)
	_ = os.Remove(link)
	if err := os.Symlink(p, link); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(other); err == nil {
		t.Fatal("symlink accepted")
	}

	for name, content := range map[string]string{
		"garbage": "hello\n", "short": prefix + "AAAA\n", "padding": prefix + strings.Repeat("A", 43) + "=\n",
	} {
		dd := dataDir(t)
		_ = os.Mkdir(filepath.Join(dd, "keys"), 0o700)
		if err := os.WriteFile(filepath.Join(dd, File), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Load(dd); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// A keys directory that others may enter.
	dd := dataDir(t)
	_ = os.Mkdir(filepath.Join(dd, "keys"), 0o755)
	_ = os.Chmod(filepath.Join(dd, "keys"), 0o755)
	if _, _, err := Load(dd); err == nil {
		t.Fatal("open keys directory accepted")
	}
}
