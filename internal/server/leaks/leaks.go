// Package leaks finds plaintext secrets in files with the program gitleaks (architecture
// D-132, D-161): tokens of known services, private keys, passwords in URLs, and with the rule
// file of rosdock passwords written into Compose files and environment files.
//
// gitleaks never sees git, a network or a shell. Every check gets a private temporary folder,
// which is deleted afterwards. Its report names only rule, file and line, through a template of
// rosdock; gitleaks redacts the values all the same.
//
// gitleaks skips files without a word, by their name (bootstrap.js, go.mod, *.svg) and by their
// first bytes (archives, PDF), and leaves out values such as "truelove99" with every rule that
// is used together with its own. So each file lies there twice, under its own name and under a
// neutral one behind harmless first lines, and the rules of rosdock run in a call of their own.
// What gitleaks cannot check is a result too (RuleUnchecked), never silence.
package leaks

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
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

// Rules is the rule file of rosdock, used without the rules of gitleaks.
//
//go:embed rules.toml
var Rules []byte

// reportTemplate is the report: for each leak the copy, the number of its folder, the line and
// the rule, for at most 50 leaks of a file. So no file can fill the report at the cost of the others.
//
//go:embed report.tmpl
var reportTemplate []byte

// defaults is the rule file that takes the rules of gitleaks as they are.
const defaults = "title = \"gitleaks\"\n[extend]\nuseDefault = true\n"

// RuleUnchecked stands in place of a rule for a file that gitleaks could not check.
const RuleUnchecked = "rosdock-unchecked"

// ruleGeneric is the rule of gitleaks for any value that looks random. Where a rule of rosdock
// finds the same line, that one says more.
const ruleGeneric = "generic-api-key"

// Bounds of one call of gitleaks. More files are checked in several calls.
const (
	maxFiles  = 1_000
	maxBytes  = 16 << 20
	timeout   = 2 * time.Minute
	maxOutput = 8 << 20
	maxName   = 100
	// maxSplits bounds how often a call that failed is tried again in halves, to find the
	// files that gitleaks cannot check.
	maxSplits = 100
	// budget bounds the time of one Check; the files that are left then count as not checked.
	// Small files come first, so the few large ones that can be slow never cost the others.
	budget = 10 * time.Minute
	// Files above largeFile are checked with fewer others: gitleaks takes much longer for many
	// leaks in one call.
	largeFile     = 100 << 10
	maxLargeBytes = 4 << 20
	// maxPlaces is the most leaks of one file that a check returns.
	maxPlaces = 20
)

// first are the lines before the content in the neutral copy of a file. gitleaks decides by the
// first bytes whether it skips a file, and reads it in parts of about 100 KB: with 4 KB more,
// the parts of the two copies end at other places, so that no token is cut in both.
const firstLines = 64

var first = bytes.Repeat([]byte(strings.Repeat("rosdock ", 7)+"rosdock\n"), firstLines)

// Errors of a check. Messages of gitleaks may quote a file, so they are never passed on.
var (
	ErrMissing = errors.New("leaks: the gitleaks program is missing")
	ErrFailed  = errors.New("leaks: gitleaks failed")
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

	maxReport int           // maxOutput, smaller in tests
	budget    time.Duration // budget, smaller in tests
}

// Check returns the leaks in files, sorted by path, line and rule, at most maxPlaces of a file.
// A file that gitleaks cannot check has one with RuleUnchecked. An error means that gitleaks
// does not work at all.
func (s *Scanner) Check(ctx context.Context, files []File) ([]Leak, error) {
	var out []Leak
	c := &check{s: s, splits: maxSplits, until: time.Now().Add(cmp.Or(s.budget, budget))}
	files = slices.Clone(files)
	slices.SortStableFunc(files, func(a, b File) int { return len(a.Data) - len(b.Data) })
	for len(files) > 0 {
		n := batch(files)
		found, err := c.files(ctx, files[:n])
		if err != nil {
			return nil, err
		}
		out, files = append(out, found...), files[n:]
	}
	return tidy(out), nil
}

// batch is how many of the files, sorted by size, go into the next call.
func batch(files []File) int {
	n, size, most := 0, 0, maxBytes
	large := len(files[0].Data) > largeFile
	if large {
		most = maxLargeBytes
	}
	for n < len(files) && n < maxFiles && (len(files[n].Data) > largeFile) == large && (n == 0 || size+len(files[n].Data) <= most) {
		size += len(files[n].Data)
		n++
	}
	return n
}

// check is one call of Check.
type check struct {
	s      *Scanner
	works  bool // gitleaks has answered, so a failure is the fault of the files
	splits int
	until  time.Time // the end of the budget
}

// unchecked names files that gitleaks could not check.
func unchecked(files []File) []Leak {
	out := make([]Leak, 0, len(files))
	for _, f := range files {
		out = append(out, Leak{Path: f.Path, Line: 1, Rule: RuleUnchecked})
	}
	return out
}

// files checks files with one call of gitleaks. If it fails, the halves are checked on their
// own, down to the single files that are to blame.
func (c *check) files(ctx context.Context, files []File) ([]Leak, error) {
	if c.works && time.Now().After(c.until) {
		return unchecked(files), nil
	}
	found, err := c.s.scan(ctx, files)
	if err == nil {
		c.works = true
		return found, nil
	}
	if errors.Is(err, ErrMissing) || ctx.Err() != nil {
		return nil, err
	}
	if !c.works {
		if _, perr := c.s.scan(ctx, []File{{Path: "file", Data: []byte("x\n")}}); perr != nil {
			return nil, err
		}
		c.works = true
	}
	if len(files) == 1 || c.splits == 0 {
		return unchecked(files), nil
	}
	c.splits--
	half := len(files) / 2
	a, err := c.files(ctx, files[:half])
	if err != nil {
		return nil, err
	}
	b, err := c.files(ctx, files[half:])
	return append(a, b...), err
}

// scan writes files into a private folder and calls gitleaks, once with its own rules and once
// with those of rosdock.
func (s *Scanner) scan(ctx context.Context, files []File) ([]Leak, error) {
	dir, err := os.MkdirTemp(s.Tmp, "leaks-") // 0700
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	// home is the working directory: empty, so that no .gitleaks.toml or .gitleaksignore of
	// anybody counts.
	home, src := filepath.Join(dir, "home"), filepath.Join(dir, "files")
	if err := os.Mkdir(home, 0o700); err != nil {
		return nil, err
	}
	for i, f := range files {
		// Without the NUL bytes of UTF-16 the rules read its text like any other.
		data := bytes.ReplaceAll(f.Data, []byte{0}, nil)
		for p, b := range map[string][]byte{
			filepath.Join(src, named, strconv.Itoa(i), baseName(f.Path)): data,
			filepath.Join(src, plain, strconv.Itoa(i), "file.txt"):       neutral(data),
		} {
			if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
				return nil, err
			}
			if err := os.WriteFile(p, b, 0o600); err != nil {
				return nil, err
			}
		}
	}
	tmpl := filepath.Join(dir, "report.tmpl")
	if err := os.WriteFile(tmpl, reportTemplate, 0o600); err != nil {
		return nil, err
	}
	var out []Leak
	for _, c := range []struct {
		name, src string
		rules     []byte
	}{{"defaults.toml", src, []byte(defaults)}, {"rosdock.toml", filepath.Join(src, plain), Rules}} {
		cfg := filepath.Join(dir, c.name)
		if err := os.WriteFile(cfg, c.rules, 0o600); err != nil {
			return nil, err
		}
		report, err := s.call(ctx, home, cfg, tmpl, c.src)
		if err != nil {
			return nil, err
		}
		found, err := parse(report, files)
		if err != nil {
			return nil, err
		}
		out = append(out, found...)
	}
	return out, nil
}

// The two copies of a file: under its own name and under a neutral one.
const (
	named = "named"
	plain = "plain"
)

// call runs gitleaks with the rule file cfg and the report tmpl over the folder src.
func (s *Scanner) call(ctx context.Context, home, cfg, tmpl, src string) ([]byte, error) {
	res, err := execx.Run(ctx, s.Log, execx.Cmd{
		Path: s.Path,
		Args: []string{"dir", "--no-banner", "--no-color", "--log-level", "error", "--config", cfg,
			"--gitleaks-ignore-path", home, "--ignore-gitleaks-allow", "--redact=100", "--max-archive-depth", "0",
			"--report-format", "template", "--report-template", tmpl, "--report-path", "-", "--exit-code", "0", src},
		Env: []string{"HOME=" + home, "TMPDIR=" + home}, Dir: home, Timeout: timeout, MaxOutput: cmp.Or(s.maxReport, maxOutput),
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
	return res.Stdout, nil
}

// parse reads the lines of the report: the copy, the number of its folder, the line and the rule.
func parse(out []byte, files []File) ([]Leak, error) {
	var list []Leak
	for line := range strings.Lines(string(out)) {
		f := strings.SplitN(strings.TrimSpace(line), " ", 4)
		if len(f) != 4 || f[0] != named && f[0] != plain || f[3] == "" {
			return nil, fmt.Errorf("%w: unreadable report", ErrFailed)
		}
		i, err := strconv.Atoi(f[1])
		at, aerr := strconv.Atoi(f[2])
		if err != nil || aerr != nil || i < 0 || i >= len(files) {
			return nil, fmt.Errorf("%w: unreadable report", ErrFailed)
		}
		if f[0] == plain {
			at -= firstLines
		}
		list = append(list, Leak{Path: files[i].Path, Line: max(at, 1), Rule: clip(f[3])})
	}
	return list, nil
}

// neutral is the copy of a file that gitleaks skips in no case.
func neutral(data []byte) []byte {
	b := slices.Concat(first, data)
	// The only signature that gitleaks looks for further behind than first reaches: of an ISO image.
	const iso = 32_769
	if len(b) > iso && bytes.HasPrefix(b[iso:], []byte("CD001")) {
		copy(b[iso:], "cd")
	}
	return b
}

// tidy sorts leaks and leaves each out that is there twice, also a generic one where a rule of
// rosdock found the same line. A file keeps its first maxPlaces.
func tidy(list []Leak) []Leak {
	type place struct {
		path string
		line int
	}
	own := map[place]bool{}
	for _, l := range list {
		if strings.HasPrefix(l.Rule, "rosdock-") {
			own[place{l.Path, l.Line}] = true
		}
	}
	list = slices.DeleteFunc(list, func(l Leak) bool { return l.Rule == ruleGeneric && own[place{l.Path, l.Line}] })
	Sort(list)
	list = slices.Compact(list)
	at, n := "", 0
	return slices.DeleteFunc(list, func(l Leak) bool {
		if l.Path != at {
			at, n = l.Path, 0
		}
		n++
		return n > maxPlaces
	})
}

// baseName is the last part of p as a name in the folder of the check: gitleaks decides some
// rules by it, such as for private keys.
func baseName(p string) string {
	b := path.Base(p)
	if b == "." || b == "/" || b == ".." || b == "" {
		return "file"
	}
	// git allows longer names than a file system; the end of a name says what the file is.
	if len(b) > maxName {
		return b[len(b)-maxName:]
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
