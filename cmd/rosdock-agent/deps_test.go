package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const module = "github.com/rosdock/rosdock"

// forbiddenInAgent are packages the agent program must never contain (prompt 3, threat
// model M-SUP-04): the server side with UI, database, git and sops wrappers, and SQLite.
var forbiddenInAgent = []string{
	module + "/internal/server",
	module + "/web",
	"database/sql",
	"modernc.org/sqlite",
	"github.com/mattn/go-sqlite3",
	"filippo.io/age",
	"github.com/getsops/sops",
	"github.com/go-git/go-git",
}

// TestAgentDependencies lists every package linked into rosdock-agent for Linux.
func TestAgentDependencies(t *testing.T) {
	gobin := filepath.Join(runtime.GOROOT(), "bin", "go")
	cmd := exec.Command(gobin, "list", "-deps", "-f", "{{.ImportPath}}", ".") // #nosec G204 -- fixed arguments
	cmd.Env = append(os.Environ(), "GOOS=linux", "CGO_ENABLED=0")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	deps := strings.Fields(string(out))
	if len(deps) < 50 {
		t.Fatalf("only %d packages listed", len(deps))
	}
	for _, d := range deps {
		for _, f := range forbiddenInAgent {
			if d == f || strings.HasPrefix(d, f+"/") {
				t.Errorf("rosdock-agent contains %s", d)
			}
		}
	}
}
