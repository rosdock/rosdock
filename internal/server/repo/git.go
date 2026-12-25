package repo

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/rosdock/rosdock/internal/execx"
)

// Timeouts of git calls. Local calls work on a small repository; remote calls may wait for
// a slow Git host.
const (
	localTimeout  = 30 * time.Second
	remoteTimeout = 2 * time.Minute
)

// git runs the git program on the bare repository, always without a shell, with an
// explicit environment and the hardened configuration of architecture 8.2.
type git struct {
	path   string // the git program
	dir    string // the bare repository
	home   string // HOME: an empty, private directory, so that no .netrc or .gitconfig is read
	hooks  string // core.hooksPath: an empty, private directory
	log    *slog.Logger
	remote *Remote
	// extra environment for remote calls: HTTPS_PROXY and NO_PROXY from rosdock's own
	// environment (prompt 4.4, rule 10)
	proxyEnv []string
}

// Remote is the Git remote (prompt 6.1, D-32): only HTTPS, with a token.
type Remote struct {
	URL    string // https://host/path, without user, query or fragment
	User   string // user name of the Basic authentication
	Token  string // the access token; never in arguments, configuration files or logs
	CAFile string // optional: certificates of a private CA, PEM
}

// emptyTree is the ID of the empty tree, which every repository with SHA-1 IDs knows.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// hardening is the configuration of every call (architecture 8.2). It goes through
// GIT_CONFIG_COUNT, which takes precedence over the repository's own configuration file,
// and no file outside rosdock's control is read (GIT_CONFIG_NOSYSTEM, GIT_CONFIG_GLOBAL).
func (g *git) hardening() [][2]string {
	c := [][2]string{
		{"core.hooksPath", g.hooks},
		{"core.fsmonitor", "false"},
		{"core.symlinks", "false"},
		{"core.autocrlf", "false"},
		{"core.quotePath", "false"},
		{"protocol.allow", "never"},
		{"protocol.https.allow", "always"},
		{"submodule.recurse", "false"},
		{"fetch.recurseSubmodules", "false"},
		{"transfer.fsckObjects", "true"},
		{"http.followRedirects", "false"},
		{"http.sslVerify", "true"},
		// A stalled transfer ends after 20 seconds below 1 KB/s.
		{"http.lowSpeedLimit", "1000"},
		{"http.lowSpeedTime", "20"},
		{"credential.helper", ""},
		{"gc.autoDetach", "false"},
		{"commit.gpgSign", "false"},
		{"tag.gpgSign", "false"},
		{"user.useConfigOnly", "true"},
		{"diff.external", ""},
		{"safe.directory", g.dir},
		// Attributes of the content never select a merge, diff or filter driver: git reads
		// them from the empty tree, also where a version of git would read them from a
		// commit of a bare repository (M-REPO-05).
		{"attr.tree", emptyTree},
	}
	if g.remote != nil && g.remote.CAFile != "" {
		c = append(c, [2]string{"http.sslCAInfo", g.remote.CAFile})
	}
	return c
}

func configEnv(entries [][2]string) []string {
	env := []string{fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(entries))}
	for i, e := range entries {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, e[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, e[1]))
	}
	return env
}

// env is the complete environment of a call. Nothing of rosdock's own environment is
// inherited (prompt 5.5).
func (g *git) env(remote bool, extra []string) []string {
	cfg := g.hardening()
	if remote && g.remote != nil {
		// The token reaches git only as a header in the environment of this one call: not
		// in the arguments (visible in the process list), not in a configuration file and
		// not in the URL. Scoped to the remote, and redirects are off, so it never goes to
		// another host (D-46).
		auth := base64.StdEncoding.EncodeToString([]byte(g.remote.User + ":" + g.remote.Token))
		cfg = append(cfg, [2]string{"http." + g.remote.URL + ".extraHeader", "Authorization: Basic " + auth})
	}
	env := []string{
		"HOME=" + g.home,
		"GIT_DIR=" + g.dir,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=",
		"GIT_LITERAL_PATHSPECS=1",
		"GIT_NO_REPLACE_OBJECTS=1",
		"GIT_ATTR_NOSYSTEM=1",
		"LC_ALL=C",
		"TZ=UTC",
	}
	env = append(env, configEnv(cfg)...)
	if remote {
		env = append(env, g.proxyEnv...)
	}
	return append(env, extra...)
}

// gitError is the error of a failed call. Its text contains the first line git wrote, which
// names refs, paths or the remote host, never the token: git does not print headers.
type gitError struct {
	args   string
	code   int
	stderr string
	err    error
}

func (e *gitError) Error() string {
	return fmt.Sprintf("git %s: exit %d: %s", e.args, e.code, e.stderr)
}

func (e *gitError) Unwrap() error { return e.err }

// exitCode returns the exit code of a failed call, 0 for no error and -1 if git did not
// run to its end. Some callers expect 1 as an answer (for example "is not an ancestor").
func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ge *gitError
	if errors.As(err, &ge) {
		return ge.code
	}
	return -1
}

type call struct {
	args    []string
	stdin   io.Reader
	env     []string
	remote  bool
	timeout time.Duration
	maxOut  int
}

func (g *git) run(ctx context.Context, c call) ([]byte, error) {
	timeout := c.timeout
	if timeout == 0 {
		timeout = localTimeout
		if c.remote {
			timeout = remoteTimeout
		}
	}
	res, err := execx.Run(ctx, g.log, execx.Cmd{
		Path: g.path, Args: c.args, Env: g.env(c.remote, c.env), Dir: g.home,
		Timeout: timeout, MaxOutput: c.maxOut, Stdin: c.stdin,
	})
	if err != nil {
		var ee *exec.ExitError
		code := -1
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		}
		// Stopped because the context ended (for example when the server shuts down): the
		// error says so, so that callers can tell it from a failure of git. Only when git did
		// not end by itself: an exit code of its own is a failure of git, also when the
		// context ends at the same moment, and stays one in the log.
		if ctxErr := ctx.Err(); ctxErr != nil && code == -1 && !errors.Is(err, ctxErr) {
			err = fmt.Errorf("%w (%w)", err, ctxErr)
		}
		return res.Stdout, &gitError{args: strings.Join(c.args[:min(2, len(c.args))], " "), code: code, stderr: firstLine(res.Stderr), err: err}
	}
	if res.Truncated {
		return nil, fmt.Errorf("git %s: output larger than the limit", c.args[0])
	}
	return res.Stdout, nil
}

func firstLine(b []byte) string {
	s, _, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

var oidPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

// validOID reports whether s is a full object name of the SHA-1 object format.
func validOID(s string) bool {
	return oidPattern.MatchString(s)
}

func parseOID(out []byte) (string, error) {
	s := strings.TrimSpace(string(out))
	if !validOID(s) {
		return "", fmt.Errorf("git: unexpected object name %q", firstLine([]byte(s)))
	}
	return s, nil
}

// revParse returns the commit a ref points to, or "" if the ref does not exist.
func (g *git) revParse(ctx context.Context, ref string) (string, error) {
	out, err := g.run(ctx, call{args: []string{"rev-parse", "--verify", "--quiet", "--end-of-options", ref + "^{commit}"}})
	if err != nil {
		if exitCode(err) == 1 {
			return "", nil
		}
		return "", err
	}
	return parseOID(out)
}

// isAncestor reports whether a is an ancestor of b (or the same commit).
func (g *git) isAncestor(ctx context.Context, a, b string) (bool, error) {
	_, err := g.run(ctx, call{args: []string{"merge-base", "--is-ancestor", "--end-of-options", a, b}})
	switch exitCode(err) {
	case 0:
		return err == nil, err
	case 1:
		return false, nil
	}
	return false, err
}

// updateRef moves ref from old to new; it fails if ref is not at old any more. old ""
// means: ref must not exist yet. A git that was stopped at its time limit, on a very busy
// host, may have moved the ref already; that counts as done. Otherwise rosdock would go on with
// the old commit in mind, and every later change would fail until a restart.
func (g *git) updateRef(ctx context.Context, ref, newOID, oldOID string) error {
	if oldOID == "" {
		oldOID = strings.Repeat("0", 40)
	}
	_, err := g.run(ctx, call{args: []string{"update-ref", "--no-deref", ref, newOID, oldOID}})
	if err != nil {
		if at, rerr := g.revParse(context.WithoutCancel(ctx), ref); rerr == nil && at == newOID {
			return nil
		}
	}
	return err
}

// Entry is one entry of a tree.
type Entry struct {
	Mode string // 100644, 100755, 040000, 120000 (symlink), 160000 (submodule)
	Type string // blob, tree, commit
	OID  string
	Size int64 // of a blob; -1 otherwise
	Path string
}

// lsTree lists the entries of a tree path at commit (not recursive unless recursive), with
// the size of every blob.
func (g *git) lsTree(ctx context.Context, commit, path string, recursive bool) ([]Entry, error) {
	args := []string{"ls-tree", "-z", "-l", "--full-tree"}
	if recursive {
		args = append(args, "-r")
	}
	// After --end-of-options, ls-tree takes every further argument as a path; a "--" would
	// be the path "--".
	args = append(args, "--end-of-options", commit)
	if path != "" {
		args = append(args, path)
	}
	out, err := g.run(ctx, call{args: args, maxOut: 64 << 20})
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for rec := range bytes.SplitSeq(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		meta, p, ok := bytes.Cut(rec, []byte{'\t'})
		f := strings.Fields(string(meta))
		if !ok || len(f) != 4 || !validOID(f[2]) {
			return nil, errors.New("git ls-tree: unexpected output")
		}
		size := int64(-1)
		if f[3] != "-" {
			if _, err := fmt.Sscanf(f[3], "%d", &size); err != nil || size < 0 {
				return nil, errors.New("git ls-tree: unexpected size")
			}
		}
		entries = append(entries, Entry{Mode: f[0], Type: f[1], OID: f[2], Size: size, Path: string(p)})
	}
	return entries, nil
}

// catBlob reads a blob of at most maxBytes.
func (g *git) catBlob(ctx context.Context, oid string, maxBytes int64) ([]byte, error) {
	out, err := g.run(ctx, call{args: []string{"cat-file", "-s", oid}})
	if err != nil {
		return nil, err
	}
	var size int64
	if _, err := fmt.Sscanf(strings.TrimSpace(string(out)), "%d", &size); err != nil {
		return nil, errors.New("git cat-file: unexpected size")
	}
	if size > maxBytes {
		return nil, ErrTooLarge
	}
	return g.run(ctx, call{args: []string{"cat-file", "blob", oid}, maxOut: int(maxBytes) + 1})
}

// hashObject stores content as a blob and returns its name.
func (g *git) hashObject(ctx context.Context, content []byte) (string, error) {
	out, err := g.run(ctx, call{args: []string{"hash-object", "-w", "--stdin"}, stdin: bytes.NewReader(content)})
	if err != nil {
		return "", err
	}
	return parseOID(out)
}

// Status of a path in a diff.
const (
	Added    = "A"
	Modified = "M"
	Deleted  = "D"
	TypeChg  = "T"
)

// Diff is one changed path between two commits.
type Diff struct {
	Status string `json:"status"`
	Path   string `json:"path"`
}

// diff lists the changed paths between two commits, without renames, text conversion or
// external diff programs (architecture 8.2).
func (g *git) diff(ctx context.Context, from, to string) ([]Diff, error) {
	args := []string{"diff-tree", "-r", "-z", "--no-renames", "--no-textconv", "--no-ext-diff", "--name-status"}
	if from == "" {
		args = append(args, "--root", "--end-of-options", to)
	} else {
		args = append(args, "--end-of-options", from, to)
	}
	out, err := g.run(ctx, call{args: args, maxOut: 16 << 20})
	if err != nil {
		return nil, err
	}
	parts := bytes.Split(bytes.TrimSuffix(out, []byte{0}), []byte{0})
	if from == "" && len(parts) > 0 && validOID(string(parts[0])) {
		parts = parts[1:] // --root prints the commit first
	}
	var diffs []Diff
	for i := 0; i+1 < len(parts); i += 2 {
		st := string(parts[i])
		if len(st) == 0 {
			return nil, errors.New("git diff-tree: unexpected output")
		}
		diffs = append(diffs, Diff{Status: st[:1], Path: string(parts[i+1])})
	}
	return diffs, nil
}
