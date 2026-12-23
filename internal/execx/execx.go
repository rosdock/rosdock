// Package execx runs external programs (git, sops, docker compose) the only way rosdock
// does it (prompt 5.5, architecture 8.1, threat model M-DOCKER-04):
//   - never through a shell: an absolute program path and single arguments,
//   - with an explicit environment; nothing is inherited, and no ROSDOCK_* variable is
//     ever passed on,
//   - with a timeout, with limited output and, where asked for, limited memory.
//
// Callers put "--" before names and paths where the program supports it.
package execx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// DefaultMaxOutput limits stdout and stderr, each, if Cmd.MaxOutput is 0.
const DefaultMaxOutput = 1 << 20

// waitDelay is how long Run waits for the output pipes after the process was killed.
const waitDelay = 5 * time.Second

// Cmd describes one call.
type Cmd struct {
	Path      string        // absolute path of the program
	Args      []string      // arguments, without the program name
	Env       []string      // the complete environment, KEY=value
	Dir       string        // working directory; "" is not allowed
	Timeout   time.Duration // required
	MaxOutput int           // bytes kept of stdout and of stderr; 0 means DefaultMaxOutput
	MaxMemory uint64        // bytes of memory the program may take for itself; 0 means no limit
	Stdin     io.Reader
	// Live, if set, gets the output as it comes, stdout and stderr apart, beyond MaxOutput too;
	// a deploy shows it in its log (prompt 6.9). It is called from the goroutines that copy the
	// output, one for stdout and one for stderr, so it can be called from both at once; it must
	// not block for long, and p is only valid during the call.
	Live func(stderr bool, p []byte)
}

// Result is what a call produced.
type Result struct {
	Stdout, Stderr []byte
	Truncated      bool // some output was dropped because of MaxOutput
	// ExitCode is -1 if the program did not start or was ended by a signal, for example
	// after Timeout; the error of Run tells the cases apart.
	ExitCode int
	Duration time.Duration
}

// ErrRefused is wrapped by errors for calls that Run does not start.
var ErrRefused = errors.New("call refused")

// Run starts the program and waits for it. A non-zero exit code is an error of type
// *exec.ExitError; the result is returned in every case.
func Run(ctx context.Context, log *slog.Logger, c Cmd) (Result, error) {
	if err := c.check(); err != nil {
		return Result{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()

	maxOut := c.MaxOutput
	if maxOut == 0 {
		maxOut = DefaultMaxOutput
	}
	stdout := &limitedBuffer{max: maxOut}
	stderr := &limitedBuffer{max: maxOut}

	cmd := exec.CommandContext(ctx, c.Path, c.Args...) // #nosec G204 -- no shell; path and arguments are checked by the caller and passed as single arguments
	cmd.Env = append([]string{}, c.Env...)             // never nil: nil would inherit rosdock's environment
	cmd.Dir = c.Dir
	cmd.Stdin = c.Stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if c.Live != nil {
		cmd.Stdout = io.MultiWriter(stdout, liveWriter{live: c.Live})
		cmd.Stderr = io.MultiWriter(stderr, liveWriter{live: c.Live, stderr: true})
	}
	cmd.WaitDelay = waitDelay

	start := time.Now()
	err := cmd.Start()
	if err == nil {
		if c.MaxMemory > 0 {
			// The limit counts what the program and its children may write to (RLIMIT_DATA); what a
			// Go program only reserves is far more and costs nothing.
			lim := unix.Rlimit{Cur: c.MaxMemory, Max: c.MaxMemory}
			if lerr := unix.Prlimit(cmd.Process.Pid, unix.RLIMIT_DATA, &lim, nil); lerr != nil && !errors.Is(lerr, unix.ESRCH) {
				log.Warn("the memory of a program could not be limited", "program", c.Path, "err", lerr)
			}
		}
		err = cmd.Wait()
	}
	res := Result{
		Stdout:    stdout.buf.Bytes(),
		Stderr:    stderr.buf.Bytes(),
		Truncated: stdout.truncated || stderr.truncated,
		ExitCode:  -1, // the program did not start
		Duration:  time.Since(start),
	}
	if cmd.ProcessState != nil {
		res.ExitCode = cmd.ProcessState.ExitCode()
	}
	if ctx.Err() == context.DeadlineExceeded {
		err = fmt.Errorf("%s: timed out after %v: %w", filepath.Base(c.Path), c.Timeout, ctx.Err())
	}
	// Command and duration at debug, never the values of the environment (6.16).
	log.Debug("program called",
		"program", c.Path,
		"args", c.Args,
		"env_names", envNames(c.Env),
		"dir", c.Dir,
		"exit_code", res.ExitCode,
		"duration", res.Duration,
		"truncated", res.Truncated,
	)
	return res, err
}

func (c Cmd) check() error {
	switch {
	case !filepath.IsAbs(c.Path) || filepath.Clean(c.Path) != c.Path:
		return fmt.Errorf("%w: program path must be absolute and clean", ErrRefused)
	case c.Timeout <= 0:
		return fmt.Errorf("%w: no timeout", ErrRefused)
	case c.Dir == "" || !filepath.IsAbs(c.Dir):
		return fmt.Errorf("%w: working directory must be absolute", ErrRefused)
	case c.MaxOutput < 0:
		return fmt.Errorf("%w: negative output limit", ErrRefused)
	}
	for _, a := range c.Args {
		if strings.IndexByte(a, 0) >= 0 {
			return fmt.Errorf("%w: argument contains a NUL byte", ErrRefused)
		}
	}
	for _, kv := range c.Env {
		k, _, ok := strings.Cut(kv, "=")
		switch {
		case !ok || k == "" || strings.IndexByte(kv, 0) >= 0:
			return fmt.Errorf("%w: invalid environment entry", ErrRefused)
		case strings.HasPrefix(k, "ROSDOCK_"):
			return fmt.Errorf("%w: rosdock's own variable %s must not be passed on", ErrRefused, k)
		}
	}
	return nil
}

func envNames(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		out = append(out, k)
	}
	return out
}

// limitedBuffer keeps the first max bytes and drops the rest, so that a program cannot
// fill rosdock's memory.
type limitedBuffer struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); room > 0 {
		if len(p) > room {
			b.buf.Write(p[:room])
			b.truncated = true
		} else {
			b.buf.Write(p)
		}
	} else if len(p) > 0 {
		b.truncated = true
	}
	return len(p), nil // keep the program running; it must not block on a full pipe
}

// liveWriter hands output to Cmd.Live.
type liveWriter struct {
	live   func(stderr bool, p []byte)
	stderr bool
}

func (w liveWriter) Write(p []byte) (int, error) {
	w.live(w.stderr, p)
	return len(p), nil
}
