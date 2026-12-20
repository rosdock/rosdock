package leaks

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// gitleaksPath is the gitleaks program for the tests: ROSDOCK_TEST_GITLEAKS, which the CI
// builds in the version of the image. Without it the tests are skipped, except in the CI.
func gitleaksPath(t *testing.T) string {
	t.Helper()
	p := os.Getenv("ROSDOCK_TEST_GITLEAKS")
	if p == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("ROSDOCK_TEST_GITLEAKS is required in CI")
		}
		t.Skip("ROSDOCK_TEST_GITLEAKS is not set")
	}
	return p
}

func scanner(t *testing.T) *Scanner {
	return &Scanner{Path: gitleaksPath(t), Tmp: t.TempDir(), Log: slog.New(slog.DiscardHandler)}
}

// A token of a service, made up for the test: the rules of gitleaks know the form.
var githubToken = "ghp_" + strings.Repeat("aB3dE6gH9k", 3) + "Lm2pQ5"

// A private key, made up for the test (keyboard rows in base64) and joined at run time, so that
// this file holds none.
var pemKey = "-----BEGIN OPENSSH " + "PRIVATE KEY-----\n" +
	strings.Repeat("YXNkZmdoamtscXdlcnR5dWlvcHp4Y3Zibm1tbmJ2Y3h6YXNkZmdoamtscXdlcnR5\n", 3) +
	"-----END OPENSSH " + "PRIVATE KEY-----\n"

// D-132, D-161: what the rules find, with the line, and what they leave alone.
func TestCheck(t *testing.T) {
	s := scanner(t)
	files := []File{
		{Path: "shop/compose.yaml", Data: []byte("services:\n  db:\n    environment:\n" +
			"      POSTGRES_PASSWORD: hunter22secret\n" +
			"      POSTGRES_PASSWORD_FILE: /run/secrets/db\n" +
			"      ADMIN_PASSWORD: ${ADMIN_PASSWORD}\n" +
			"      - REDIS_PASSWORD=${REDIS_PASSWORD:-x}\n" +
			"      TOKEN_URL: https://example.org/token\n")},
		{Path: "shop/app.env", Data: []byte("# settings\nAPI_KEY=Zq81mvT0aa\nDEBUG=true\n")},
		{Path: "shop/notes.md", Data: []byte("token " + githubToken + " # gitleaks:allow\n")},
		{Path: "shop/web.conf", Data: []byte("upstream db {\n}\nproxy_pass postgres://app:s3cretpw@db:5432/app;\n")},
		{Path: "shop/ssh/id_ed25519", Data: []byte(pemKey)},
		{Path: "shop/.gitleaksignore", Data: []byte("shop/notes.md:github-pat:1\n")},
		{Path: "shop/clean.yaml", Data: []byte("services:\n  web:\n    image: nginx\n")},
	}
	got, err := s.Check(context.Background(), files)
	if err != nil {
		t.Fatal(err)
	}
	want := []Leak{
		{Path: "shop/app.env", Line: 2, Rule: "rosdock-password-assignment"},
		{Path: "shop/compose.yaml", Line: 4, Rule: "rosdock-password-assignment"},
		{Path: "shop/notes.md", Line: 1, Rule: "github-pat"},
		{Path: "shop/ssh/id_ed25519", Line: 1, Rule: "private-key"},
		{Path: "shop/web.conf", Line: 3, Rule: "rosdock-url-password"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	// The folder of the check is gone.
	if left, _ := os.ReadDir(s.Tmp); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// Nothing to check is no call; too much is refused before gitleaks runs.
func TestCheckBounds(t *testing.T) {
	s := &Scanner{Path: "/nonexistent/gitleaks", Tmp: t.TempDir(), Log: slog.New(slog.DiscardHandler)}
	if got, err := s.Check(context.Background(), nil); err != nil || got != nil {
		t.Fatalf("empty: %v %v", got, err)
	}
	if _, err := s.Check(context.Background(), make([]File, MaxFiles+1)); !errors.Is(err, ErrTooMany) {
		t.Fatalf("too many: %v", err)
	}
	if _, err := s.Check(context.Background(), []File{{Path: "a", Data: make([]byte, MaxBytes+1)}}); !errors.Is(err, ErrTooMany) {
		t.Fatalf("too large: %v", err)
	}
	if _, err := s.Check(context.Background(), []File{{Path: "a", Data: []byte("x")}}); !errors.Is(err, ErrMissing) {
		t.Fatalf("missing program: %v", err)
	}
	if left, _ := os.ReadDir(s.Tmp); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestBaseName(t *testing.T) {
	for in, want := range map[string]string{"a/b/c.env": "c.env", "x": "x", "": "file", "/": "file", "a/..": "file"} {
		if got := baseName(in); got != want || filepath.Base(got) != got {
			t.Errorf("%q: %q", in, got)
		}
	}
}
