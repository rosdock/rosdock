// Package leaks finds plaintext secrets in files with the program gitleaks (architecture
// D-132, D-161): tokens of known services, private keys, passwords in URLs, and with the rule
// file of rosdock passwords written into Compose files and environment files.
//
// gitleaks never sees git, a network or a shell. Every check gets a private temporary folder
// with the files under their own names, which is deleted afterwards. Its report names rule,
// file and line; the values are redacted by gitleaks and dropped by rosdock all the same.
package leaks

import (
	"context"
	_ "embed"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rosdock/rosdock/internal/execx"
)

// Rules is the rule file of rosdock: the rules of gitleaks and some of its own.
//
//go:embed rules.toml
var Rules []byte

// Bounds of one check.
const (
	MaxFiles  = 5_000
	MaxBytes  = 64 << 20
	timeout   = 2 * time.Minute
	maxOutput = 8 << 20
)

// Errors of a check. Messages of gitleaks may quote a file, so they are never passed on.
var (
	ErrMissing = errors.New("leaks: the gitleaks program is missing")
	ErrFailed  = errors.New("leaks: gitleaks failed")
	ErrTooMany = errors.New("leaks: too many files for one check")
)

// File is a file to check.
type File struct {
	Path string // its path in the repository or in the stack; only its last part reaches gitleaks
	Data []byte
}

// Leak is a plaintext secret: where it is and which rule found it, never the value.
type Leak struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Rule string `json:"rule"`
}

// Scanner calls gitleaks.
type Scanner struct {
	Path string // the program
	Tmp  string // a private directory for the folders of the checks
	Log  *slog.Logger
}

// report is what rosdock reads of a finding of gitleaks.
type report struct {
	RuleID    string
	StartLine int
	File      string
}

// Check returns the leaks in files, sorted by path, line and rule.
func (s *Scanner) Check(ctx context.Context, files []File) ([]Leak, error) {
	if len(files) == 0 {
		return nil, nil
	}
	total := 0
	for _, f := range files {
		total += len(f.Data)
	}
	if len(files) > MaxFiles || total > MaxBytes {
		return nil, ErrTooMany
	}
	dir, err := os.MkdirTemp(s.Tmp, "leaks-") // 0700
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	// home is the working directory: empty, so that no .gitleaks.toml or .gitleaksignore of
	// anybody counts.
	home, src, cfg := filepath.Join(dir, "home"), filepath.Join(dir, "files"), filepath.Join(dir, "rules.toml")
	if err := os.Mkdir(home, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(cfg, Rules, 0o600); err != nil {
		return nil, err
	}
	for i, f := range files {
		d := filepath.Join(src, strconv.Itoa(i))
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(d, baseName(f.Path)), f.Data, 0o600); err != nil {
			return nil, err
		}
	}
	res, err := execx.Run(ctx, s.Log, execx.Cmd{
		Path: s.Path,
		Args: []string{"dir", "--no-banner", "--no-color", "--log-level", "error", "--config", cfg,
			"--gitleaks-ignore-path", home, "--ignore-gitleaks-allow", "--redact=100", "--max-archive-depth", "0",
			"--report-format", "json", "--report-path", "-", "--exit-code", "0", src},
		Env: []string{"HOME=" + home, "TMPDIR=" + home}, Dir: home, Timeout: timeout, MaxOutput: maxOutput,
	})
	var exit *exec.ExitError
	switch {
	case err == nil && res.Truncated:
		return nil, fmt.Errorf("%w: the report is too long", ErrFailed)
	case err == nil:
	case errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission):
		return nil, ErrMissing
	case errors.As(err, &exit):
		return nil, fmt.Errorf("%w: exit code %d", ErrFailed, res.ExitCode)
	default:
		return nil, fmt.Errorf("%w: %w", ErrFailed, err)
	}
	var found []report
	if err := json.Unmarshal(res.Stdout, &found); err != nil {
		return nil, fmt.Errorf("%w: unreadable report", ErrFailed)
	}
	out := make([]Leak, 0, len(found))
	for _, r := range found {
		rel, err := filepath.Rel(src, r.File)
		if err != nil {
			return nil, fmt.Errorf("%w: a file outside the check", ErrFailed)
		}
		first, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		i, err := strconv.Atoi(first)
		if err != nil || i < 0 || i >= len(files) || r.RuleID == "" {
			return nil, fmt.Errorf("%w: a file outside the check", ErrFailed)
		}
		out = append(out, Leak{Path: files[i].Path, Line: max(r.StartLine, 1), Rule: clip(r.RuleID)})
	}
	Sort(out)
	return slices.Compact(out), nil
}

// baseName is the last part of p as a name in the folder of the check: gitleaks decides some
// rules by it, such as for private keys.
func baseName(p string) string {
	b := path.Base(p)
	if b == "." || b == "/" || b == ".." || b == "" {
		return "file"
	}
	return b
}

// clip keeps a rule id short and printable: it comes from a program.
func clip(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if len(s) > 64 {
		s = s[:64]
	}
	return s
}

// Sort sorts leaks by path, line and rule.
func Sort(list []Leak) {
	slices.SortFunc(list, func(a, b Leak) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		return strings.Compare(a.Rule, b.Rule)
	})
}
