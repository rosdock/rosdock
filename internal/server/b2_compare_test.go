package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/textdiff"
)

// O-17, B2.1c: a file changed on the host is compared with what a deploy would write over it.
// The host reads it like for a takeover; a line in which gitleaks finds a password is left out,
// on either side; a file whose name looks like a password, one the deploy does not write and one
// the host does not have show nothing.
func TestCompareAPI(t *testing.T) {
	needPrograms(t, "ROSDOCK_TEST_GITLEAKS")
	const canary = "canary-pw-7d2f9b41c0"
	// Findings over two lines, which gitleaks names by the line where they start.
	// A last line without a line break, and a value of the .env where gitleaks finds nothing.
	secrets := []string{canary, "Xq7vLm2pTr9z", "Sommer2024abc", "Wq9vPz3kLm", "Lz8mQw3vRt5y", "q8Zr2mVxLwNe", "Ab3x9"}
	dir := t.TempDir()
	onHost := "services:\n  app:\n    image: nginx:1.27\n    environment:\n      POSTGRES_PASSWORD: " + canary + "\n"
	for name, content := range map[string]string{
		"app/compose.yaml": onHost,
		"app/notes.txt":    "same\n",
		"app/config.yaml":  "db:\n  password:\n    Xq7vLm2pTr9z\n  host: db\n",
		"app/flags.yaml":   "args:\n  - --requirepass\n  - Sommer2024abc\n",
		"app/netrc.txt":    "machine example.org\nlogin admin\npassword Wq9vPz3kLm\n",
		"app/last.yaml":    "db:\n  password:\n    Lz8mQw3vRt5y",
		"app/value.txt":    "first\nset q8Zr2mVxLwNe\n",
		"app/short.txt":    "pin Ab3x9\n",
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p, _ := ownHostServer(t, dockertest.LXCFS, "ROSDOCK_DOCKER_STACKS_DIR="+dir)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.agents.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	inRepo := "services:\n  app:\n    image: nginx\n    environment:\n      POSTGRES_PASSWORD: ${DB_PASSWORD}\n"
	commitFiles(t, p, map[string]string{
		ownHost + "/app/compose.yaml": inRepo,
		ownHost + "/app/notes.txt":    "same\n",
		ownHost + "/app/gone.txt":     "only in the repository\n",
		ownHost + "/app/config.yaml":  "db:\n  host: db\n",
		ownHost + "/app/flags.yaml":   "args: []\n",
		ownHost + "/app/netrc.txt":    "machine example.org\n",
		ownHost + "/app/last.yaml":    "db:\n",
		ownHost + "/app/value.txt":    "first\nset none\n",
		ownHost + "/app/.env":         "API_TOKEN=\"q8Zr2mVxLwNe\" # the token\nDB_PASSWORD=Ab3x9\n",
		ownHost + "/app/short.txt":    "pin none\n",
		// A value rosdock moved out of the Compose file: hidden however short.
		ownHost + "/_rosdock.yml": "moved_secrets:\n  app/compose.yaml: [DB_PASSWORD]\n",
	})
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	compare := func(host, path string, want int, code string) []byte {
		t.Helper()
		b, _ := json.Marshal(api.CompareInput{Path: path})
		w := call(p.handler, http.MethodPost, "/api/stacks/"+host+"/app/compare", string(b),
			"Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json")
		if w.Code != want || code != "" && errCode(w) != code {
			t.Fatalf("compare %s: %d %s, want %d %s", path, w.Code, w.Body, want, code)
		}
		if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("compare %s: Cache-Control %q", path, cc)
		}
		for _, s := range secrets {
			if strings.Contains(w.Body.String(), s) {
				t.Fatalf("the password %s of the host is in the answer: %s", s, w.Body)
			}
		}
		return w.Body.Bytes()
	}

	var c agents.Comparison
	if err := json.Unmarshal(compare(ownHost, "compose.yaml", http.StatusOK, ""), &c); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(onHost))
	if c.Path != "compose.yaml" || c.Commit != p.agents.Config().Commit || c.SHA256 != hex.EncodeToString(sum[:]) || c.Diff.Replaced {
		t.Fatalf("comparison: %+v", c)
	}
	var del, add, hidden []textdiff.Line
	for _, h := range c.Diff.Hunks {
		for _, l := range h.Lines {
			switch {
			case l.Hidden:
				hidden = append(hidden, l)
			case l.Op == textdiff.Del:
				del = append(del, l)
			case l.Op == textdiff.Add:
				add = append(add, l)
			}
		}
	}
	if len(del) != 1 || del[0].Text != "    image: nginx:1.27" || del[0].Old != 3 ||
		len(add) != 2 || add[0].Text != "    image: nginx" || add[1].Text != "      POSTGRES_PASSWORD: ${DB_PASSWORD}" {
		t.Fatalf("deleted %+v, added %+v", del, add)
	}
	if len(hidden) != 1 || hidden[0].Op != textdiff.Del || hidden[0].Old != 5 || hidden[0].Text != "" {
		t.Fatalf("hidden: %+v", hidden)
	}
	if err := json.Unmarshal(compare(ownHost, "notes.txt", http.StatusOK, ""), &c); err != nil || !c.Diff.Equal() || c.Diff.Hunks == nil {
		t.Fatalf("the same file: %+v %v", c, err)
	}

	for path, want := range map[string][]int{"config.yaml": {2, 3}, "flags.yaml": {2, 3}, "netrc.txt": {2, 3}, "last.yaml": {2, 3}, "value.txt": {2}, "short.txt": {1}} {
		var c agents.Comparison
		if err := json.Unmarshal(compare(ownHost, path, http.StatusOK, ""), &c); err != nil {
			t.Fatal(err)
		}
		var got []int
		for _, h := range c.Diff.Hunks {
			for _, l := range h.Lines {
				if l.Hidden {
					got = append(got, l.Old)
				}
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: hidden lines %v, want %v", path, got, want)
		}
	}

	compare(ownHost, ".env", http.StatusConflict, agents.CodeCompareSecret)
	compare(ownHost, "other.txt", http.StatusConflict, agents.CodeCompareNotInRepo)
	compare(ownHost, "gone.txt", http.StatusConflict, agents.CodeCompareUnreadable)
	compare(ownHost, "../x", http.StatusBadRequest, api.CodeStacksInvalid)
	compare("missing.example.org", "compose.yaml", http.StatusNotFound, "")
	w := call(p.handler, http.MethodPost, "/api/stacks/"+ownHost+"/app/compare", `{"path":"compose.yaml"}`,
		"Cookie", cookie, "Origin", testUIURL, "Content-Type", "application/json")
	if w.Code == http.StatusOK {
		t.Fatal("compared without the CSRF token")
	}
}
