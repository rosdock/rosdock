package auth

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// assertNoCanary searches every file in dir for the canaries, also in hex and base64
// (M-SEC-01).
func assertNoCanary(t *testing.T, dir string, canaries ...string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f) // #nosec G304 -- files of the test's own directory
		if err != nil {
			continue
		}
		for _, c := range canaries {
			for _, form := range []string{c, hex.EncodeToString([]byte(c)), base64.StdEncoding.EncodeToString([]byte(c)),
				base64.RawURLEncoding.EncodeToString([]byte(c))} {
				if len(form) >= 8 && bytes.Contains(b, []byte(form)) {
					t.Errorf("%s contains a secret (%q)", filepath.Base(f), form[:4]+"…")
				}
			}
		}
	}
}
