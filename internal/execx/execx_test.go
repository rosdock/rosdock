package execx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// The test binary doubles as the called program: with EXECX_HELPER set it reports its
// arguments and environment, or misbehaves on request.
func TestMain(m *testing.M) {
	switch os.Getenv("EXECX_HELPER") {
	case "":
		os.Exit(m.Run())
	case "report":
		_ = json.NewEncoder(os.Stdout).Encode(map[string][]string{"args": os.Args[1:], "env": os.Environ()})
		os.Exit(0)
	case "sleep":
		time.Sleep(time.Minute)
		os.Exit(0)
	case "flood":
		chunk := bytes.Repeat([]byte("x"), 64<<10)
		for range 64 { // 4 MiB
			_, _ = os.Stdout.Write(chunk)
		}
		os.Exit(0)
	case "memory":
		time.Sleep(200 * time.Millisecond) // until the limit is set
		b := make([]byte, 256<<20)
		for i := range b {
			b[i] = 1
		}
		os.Exit(0)
	case "fail":
		_, _ = os.Stderr.WriteString("failed")
		os.Exit(3)
	}
	os.Exit(99)
}

func self(t *testing.T) string {
	t.Helper()
	p, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// TestArgumentsArriveUnchanged: names with shell characters and a leading "-" arrive as
// one argument each; the environment is exactly the given one (M-DOCKER-04).
func TestArgumentsArriveUnchanged(t *testing.T) {
	t.Setenv("ROSDOCK_TEST_INHERITED", "must-not-arrive")
	t.Setenv("SOME_PARENT_VAR", "must-not-arrive")
	args := []string{
		"--", "-rf", "--help", "a b", "x; rm -rf /", "$(id)", "`id`", "a|b", "a&&b", "a>b", "<c",
		"'quoted'", `"double"`, "back\\slash", "new\nline", "*", "~", "", "ünïcödé", "$HOME",
	}
	res, err := Run(context.Background(), quiet(), Cmd{
		Path: self(t), Args: args, Env: []string{"EXECX_HELPER=report", "LANG=C"},
		Dir: t.TempDir(), Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("%v: %s", err, res.Stderr)
	}
	var got map[string][]string
	if err := json.Unmarshal(res.Stdout, &got); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got["args"], args) {
		t.Errorf("args:\n got %q\nwant %q", got["args"], args)
	}
	env := slices.Clone(got["env"])
	slices.Sort(env)
	if !slices.Equal(env, []string{"EXECX_HELPER=report", "LANG=C"}) {
		t.Errorf("env = %q", env)
	}
}

func TestRefused(t *testing.T) {
	ok := Cmd{Path: self(t), Dir: t.TempDir(), Timeout: time.Second}
	cases := map[string]func(c *Cmd){
		"relative path":       func(c *Cmd) { c.Path = "git" },
		"unclean path":        func(c *Cmd) { c.Path = "/usr/bin/../bin/git" },
		"no timeout":          func(c *Cmd) { c.Timeout = 0 },
		"no dir":              func(c *Cmd) { c.Dir = "" },
		"relative dir":        func(c *Cmd) { c.Dir = "repo" },
		"rosdock variable":    func(c *Cmd) { c.Env = []string{"ROSDOCK_AUTH_PASSWORD=x"} },
		"invalid env":         func(c *Cmd) { c.Env = []string{"NOEQUALS"} },
		"empty env name":      func(c *Cmd) { c.Env = []string{"=x"} },
		"NUL in env":          func(c *Cmd) { c.Env = []string{"A=x\x00B=y"} },
		"NUL in argument":     func(c *Cmd) { c.Args = []string{"a\x00b"} },
		"negative max output": func(c *Cmd) { c.MaxOutput = -1 },
	}
	for name, mod := range cases {
		c := ok
		mod(&c)
		if _, err := Run(context.Background(), quiet(), c); !errors.Is(err, ErrRefused) {
			t.Errorf("%s: err = %v, want ErrRefused", name, err)
		}
	}
}

func TestTimeout(t *testing.T) {
	start := time.Now()
	_, err := Run(context.Background(), quiet(), Cmd{
		Path: self(t), Env: []string{"EXECX_HELPER=sleep"}, Dir: t.TempDir(), Timeout: 300 * time.Millisecond,
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("took %v", d)
	}
}

func TestOutputLimit(t *testing.T) {
	res, err := Run(context.Background(), quiet(), Cmd{
		Path: self(t), Env: []string{"EXECX_HELPER=flood"}, Dir: t.TempDir(), Timeout: 10 * time.Second, MaxOutput: 1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Stdout) != 1000 || !res.Truncated {
		t.Errorf("stdout %d bytes, truncated %v", len(res.Stdout), res.Truncated)
	}
}

// A deploy shows the output as it comes, all of it, also past the limit of the result.
func TestLiveOutput(t *testing.T) {
	var mu sync.Mutex
	var out, errOut int
	res, err := Run(context.Background(), quiet(), Cmd{
		Path: self(t), Env: []string{"EXECX_HELPER=flood"}, Dir: t.TempDir(), Timeout: 10 * time.Second, MaxOutput: 1000,
		Live: func(stderr bool, p []byte) {
			mu.Lock()
			defer mu.Unlock()
			if stderr {
				errOut += len(p)
			} else {
				out += len(p)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out != 4<<20 || errOut != 0 || len(res.Stdout) != 1000 {
		t.Errorf("live stdout %d bytes, stderr %d, kept %d", out, errOut, len(res.Stdout))
	}
}

func TestMemoryLimit(t *testing.T) {
	c := Cmd{Path: self(t), Env: []string{"EXECX_HELPER=memory"}, Dir: t.TempDir(), Timeout: 30 * time.Second}
	if _, err := Run(context.Background(), slog.New(slog.DiscardHandler), c); err != nil {
		t.Fatalf("without a limit: %v", err)
	}
	c.MaxMemory = 200 << 20
	var exit *exec.ExitError
	if _, err := Run(context.Background(), slog.New(slog.DiscardHandler), c); !errors.As(err, &exit) {
		t.Fatalf("with a limit: %v", err)
	}
}

func TestExitCode(t *testing.T) {
	res, err := Run(context.Background(), quiet(), Cmd{
		Path: self(t), Env: []string{"EXECX_HELPER=fail"}, Dir: t.TempDir(), Timeout: 10 * time.Second,
	})
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || res.ExitCode != 3 || string(res.Stderr) != "failed" {
		t.Errorf("err %v, code %d, stderr %q", err, res.ExitCode, res.Stderr)
	}
}

// TestProgramDoesNotStart: a missing program is an error with exit code -1, not a panic.
func TestProgramDoesNotStart(t *testing.T) {
	res, err := Run(context.Background(), quiet(), Cmd{
		Path: "/nonexistent/program", Dir: t.TempDir(), Timeout: time.Second,
	})
	if err == nil || res.ExitCode != -1 {
		t.Errorf("err %v, exit code %d", err, res.ExitCode)
	}
}

func TestDebugLogHasNoEnvironmentValues(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	_, err := Run(context.Background(), log, Cmd{
		Path: self(t), Args: []string{"x"}, Env: []string{"EXECX_HELPER=report", "SOPS_AGE_KEY=canary-env-1"},
		Dir: t.TempDir(), Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if strings.Contains(out, "canary-env-1") || !strings.Contains(out, "SOPS_AGE_KEY") || !strings.Contains(out, "duration=") {
		t.Errorf("log = %s", out)
	}
}
