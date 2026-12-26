// Package repo is the server's Git repository (prompt 6.1, 5.7, architecture 6.1, 8.2):
// a bare repository in the data directory, the only place where rosdock writes Git. One
// worker goroutine does every write: one commit per action, built from Git objects without
// a working tree, after fetching and rebasing onto the remote. Changes from the remote are
// fetched every ROSDOCK_REPO_POLL_INTERVAL_MINUTES (D-45) and handed to the caller before
// they are adopted, so that trust changes can wait for a person (architecture 6.3).
//
// There is no working tree: content from the repository is only ever read from Git objects
// of a fixed commit (threat model M-FS-03), so a hostile repository cannot place symlinks,
// hooks or attributes where a checkout would follow them.
package repo

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/safefs"
)

// Limits of repository content (architecture 5.16).
const (
	MaxFileBytes = 1 << 20
)

// commitSyncTimeout bounds the fetch before a commit, so that an action never waits long for
// an unreachable remote.
const commitSyncTimeout = 30 * time.Second

// Errors of reading and writing.
var (
	ErrNotFound   = errors.New("not in the repository")
	ErrNotRegular = errors.New("not a regular file") // symlink, submodule or directory
	ErrTooLarge   = errors.New("file too large")
	ErrPath       = errors.New("path not allowed")
	ErrClosed     = errors.New("repo: stopped")
)

// Status codes of the remote, translated by the UI.
const (
	StateOK          = ""
	StateNoRemote    = "repo.remote.none"
	StateUnreachable = "repo.remote.unreachable"
	StateAuth        = "repo.remote.auth"
	StateTLS         = "repo.remote.tls"
	StateFailed      = "repo.remote.failed"
	StateForcePushed = "repo.remote.force_pushed" // the remote dropped commits rosdock knew
	StateUnrelated   = "repo.remote.unrelated"    // the remote has a history of its own
	StateConflict    = "repo.remote.conflict"     // local commits do not apply on top of the remote
	StateRejected    = "repo.push.rejected"
)

// Options for Open.
type Options struct {
	GitPath      string // absolute path of git
	DataDir      string // the server's data directory; the repository is DataDir/repo
	Branch       string
	Remote       *Remote // nil: no remote
	PollInterval time.Duration
	ProxyEnv     []string // HTTPS_PROXY and NO_PROXY for remote calls
	Log          *slog.Logger
	Now          func() time.Time
	// OnRemote is called with every change from the remote before it is adopted. If it
	// fails, nothing is adopted and the next fetch tries again.
	OnRemote func(ctx context.Context, u Update) error
	// OnStatus is called after every change of Status.
	OnStatus func(Status)
}

// Update is a change from the remote.
type Update struct {
	From    string // the commit the changes apply to; "" for the first content
	To      *Snapshot
	Changes []Diff
}

// Status is what the UI shows about the repository (architecture 7.2, /api/repo/status).
type Status struct {
	Head        string    `json:"head"`
	Branch      string    `json:"branch"`
	Remote      bool      `json:"remote"`
	RemoteHost  string    `json:"remote_host,omitempty"`
	RemoteHead  string    `json:"remote_head,omitempty"`
	LastFetch   time.Time `json:"last_fetch,omitzero"`
	LastChange  time.Time `json:"last_change,omitzero"` // last adoption of remote changes
	State       string    `json:"state"`
	PushPending bool      `json:"push_pending"`
	Unpushed    int       `json:"unpushed"`
	PollMinutes int       `json:"poll_minutes"`
}

// Repo is the open repository.
type Repo struct {
	g        *git
	branch   string
	tmp      string
	poll     time.Duration
	now      func() time.Time
	onRemote func(context.Context, Update) error
	onStatus func(Status)
	log      *slog.Logger

	ops  chan op
	done chan struct{}

	mu     sync.Mutex
	status Status
}

type op struct {
	ctx    context.Context
	change *Change // nil: fetch only
	res    chan opResult
}

type opResult struct {
	commit string
	err    error
}

// Ref names.
func (r *Repo) localRef() string   { return "refs/heads/" + r.branch }
func (r *Repo) trackRef() string   { return "refs/remotes/origin/" + r.branch }
func (r *Repo) fetchedRef() string { return "refs/rosdock/fetched" }

// Open creates the bare repository if it does not exist yet and checks the existing one.
// The worker starts with Run.
func Open(ctx context.Context, o Options) (*Repo, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if err := checkBranch(o.Branch); err != nil {
		return nil, err
	}
	dirs := map[string]string{}
	for _, d := range []string{"repo", "home", "home/hooks", "tmp"} {
		p := filepath.Join(o.DataDir, filepath.FromSlash(d))
		dir, err := safefs.PrivateDir(p)
		if err != nil {
			return nil, fmt.Errorf("repo: %s: %w", d, err)
		}
		_ = dir.Close()
		dirs[d] = p
	}
	// home and the hooks directory must stay empty: no .netrc, no hook.
	for _, d := range []string{"home/hooks", "tmp"} {
		if err := emptyDir(dirs[d]); err != nil {
			return nil, err
		}
	}
	if err := checkOnly(dirs["home"], "hooks"); err != nil {
		return nil, err
	}
	r := &Repo{
		g: &git{path: o.GitPath, dir: dirs["repo"], home: dirs["home"], hooks: dirs["home/hooks"],
			log: o.Log.With(logx.KeyArea, "repo"), remote: o.Remote, proxyEnv: o.ProxyEnv},
		branch: o.Branch, tmp: dirs["tmp"], poll: o.PollInterval, now: o.Now,
		onRemote: o.OnRemote, onStatus: o.OnStatus, log: o.Log.With(logx.KeyArea, "repo"),
		ops: make(chan op), done: make(chan struct{}),
	}
	if _, err := os.Stat(filepath.Join(r.g.dir, "HEAD")); errors.Is(err, os.ErrNotExist) {
		// GIT_DIR names the repository; --template= copies no hooks or other files into it.
		if _, err := r.g.run(ctx, call{args: []string{"init", "--bare", "--quiet", "--template=", "--initial-branch=" + o.Branch}}); err != nil {
			return nil, fmt.Errorf("repo: create the repository: %w", err)
		}
		r.log.Info("repository created", "branch", o.Branch)
	}
	if out, err := r.g.run(ctx, call{args: []string{"rev-parse", "--is-bare-repository"}}); err != nil || strings.TrimSpace(string(out)) != "true" {
		return nil, fmt.Errorf("repo: %s is not a bare repository: %v", r.g.dir, err)
	}
	// A fetched ref left over from a stop in the middle of a fetch is dropped.
	_, _ = r.g.run(ctx, call{args: []string{"update-ref", "--no-deref", "-d", r.fetchedRef()}})
	head, err := r.g.revParse(ctx, r.localRef())
	if err != nil {
		return nil, err
	}
	r.status = Status{Head: head, Branch: o.Branch, Remote: o.Remote != nil, State: StateNoRemote, PollMinutes: int(o.PollInterval / time.Minute)}
	if o.Remote != nil {
		r.status.RemoteHost = remoteHost(o.Remote.URL)
		r.status.State = StateOK
		track, err := r.g.revParse(ctx, r.trackRef())
		if err != nil {
			return nil, err
		}
		r.status.RemoteHead = track
		if err := r.countUnpushed(ctx); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func checkBranch(b string) error {
	if b == "" || len(b) > 100 || strings.HasPrefix(b, "-") || strings.HasPrefix(b, "/") || strings.HasSuffix(b, "/") ||
		strings.HasSuffix(b, ".lock") || strings.Contains(b, "..") || strings.Contains(b, "//") || strings.Contains(b, "@{") {
		return fmt.Errorf("repo: invalid branch name")
	}
	for _, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '/') {
			return fmt.Errorf("repo: invalid branch name")
		}
	}
	return nil
}

// remoteHost returns scheme and host of a remote URL, for the UI; never the path's secrets
// (the URL holds none: user and password are refused).
func remoteHost(u string) string {
	rest, ok := strings.CutPrefix(u, "https://")
	if !ok {
		return ""
	}
	h, _, _ := strings.Cut(rest, "/")
	return h
}

func emptyDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// checkOnly refuses a directory that contains anything but the names given.
func checkOnly(dir string, names ...string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !contains(names, e.Name()) {
			return fmt.Errorf("repo: %s contains %s, which rosdock did not put there; remove it", dir, e.Name())
		}
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Status returns the current status.
func (r *Repo) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}

func (r *Repo) setStatus(fn func(*Status)) {
	r.mu.Lock()
	before := r.status
	fn(&r.status)
	after := r.status
	r.mu.Unlock()
	if before != after && r.onStatus != nil {
		r.onStatus(after)
	}
}

// Run is the worker: it does every write and fetch, and fetches every poll interval, until
// ctx ends. The first fetch happens at once.
func (r *Repo) Run(ctx context.Context) {
	defer close(r.done)
	var tick <-chan time.Time
	if r.g.remote != nil && r.poll > 0 {
		t := time.NewTicker(r.poll)
		defer t.Stop()
		tick = t.C
	}
	if r.g.remote != nil {
		r.syncAndPush(ctx)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
			r.syncAndPush(ctx)
		case o := <-r.ops:
			if o.change == nil {
				r.syncAndPush(o.ctx)
				o.res <- opResult{}
				continue
			}
			c, err := r.commit(o.ctx, o.change)
			o.res <- opResult{commit: c, err: err}
			// The caller has its answer; the push may wait for a slow remote (D-47).
			if err == nil && r.g.remote != nil {
				r.push(ctx)
			}
		}
	}
}

func (r *Repo) submit(ctx context.Context, c *Change) (string, error) {
	o := op{ctx: ctx, change: c, res: make(chan opResult, 1)}
	select {
	case r.ops <- o:
	case <-r.done:
		return "", ErrClosed
	case <-ctx.Done():
		return "", ctx.Err()
	}
	res := <-o.res
	return res.commit, res.err
}

// FetchNow fetches from the remote at once, instead of waiting for the next poll (D-45),
// and returns the status afterwards.
func (r *Repo) FetchNow(ctx context.Context) (Status, error) {
	if r.g.remote == nil {
		return r.Status(), nil
	}
	_, err := r.submit(ctx, nil)
	return r.Status(), err
}

// Head returns a snapshot of the current local head, for reading. It is nil while the
// repository has no commit.
func (r *Repo) Head() *Snapshot {
	h := r.Status().Head
	if h == "" {
		return nil
	}
	return &Snapshot{g: r.g, Commit: h}
}

// Adopted reports whether commit is the head of the branch or one of its ancestors: content
// rosdock took over, not a head it fetched from the remote and did not take (6.3).
func (r *Repo) Adopted(ctx context.Context, commit string) (bool, error) {
	h := r.Status().Head
	if h == "" || !validOID(commit) {
		return false, nil
	}
	if h == commit {
		return true, nil
	}
	return r.g.isAncestor(ctx, commit, h)
}

// At returns a snapshot of the commit, for reading files of the commit the settings were
// loaded from (rosdockyml.Config.Commit). It is nil for a name that is no full commit id.
func (r *Repo) At(commit string) *Snapshot {
	if !validOID(commit) {
		return nil
	}
	return &Snapshot{g: r.g, Commit: commit}
}

// Snapshot is the content of one commit, read from Git objects (M-FS-03).
type Snapshot struct {
	g      *git
	Commit string
}

// ReadFile returns the content of the regular file at p. Symlinks, submodules and
// directories are refused; so are files above MaxFileBytes.
func (s *Snapshot) ReadFile(ctx context.Context, p string) ([]byte, error) {
	if s == nil {
		return nil, ErrNotFound
	}
	if err := checkPath(p); err != nil {
		return nil, err
	}
	entries, err := s.g.lsTree(ctx, s.Commit, p, false)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Path != p {
			continue
		}
		if e.Type != "blob" || (e.Mode != "100644" && e.Mode != "100755") {
			return nil, fmt.Errorf("%s: %w", p, ErrNotRegular)
		}
		return s.g.catBlob(ctx, e.OID, MaxFileBytes)
	}
	return nil, fmt.Errorf("%s: %w", p, ErrNotFound)
}

// ReadFiles reads every file of the commit whose path match accepts, with two calls of git
// for any number of files. Files that are not regular or too large are listed in problems.
func (s *Snapshot) ReadFiles(ctx context.Context, match func(path string) bool) (files map[string][]byte, problems map[string]error, err error) {
	return s.ReadFilesUpTo(ctx, match, MaxFileBytes)
}

// ReadFilesUpTo is ReadFiles with a lower limit for each file: a file above maxBytes is
// listed in problems as too large and not read.
func (s *Snapshot) ReadFilesUpTo(ctx context.Context, match func(path string) bool, maxBytes int64) (files map[string][]byte, problems map[string]error, err error) {
	files, _, problems, err = s.readFiles(ctx, match, Limits{File: maxBytes})
	return files, problems, err
}

// Limits bounds what ReadExecutable reads, checked on the sizes Git names before any file is
// read: File for one file, Files for their number, Total for all together. Zero: no bound but
// MaxFileBytes for one file.
type Limits struct {
	File         int64
	Files, Total int
}

// ReadExecutable is ReadFilesUpTo that also names the files with the executable bit
// (mode 100755 in Git), such as a script a stack mounts. Past Files or Total it reads nothing
// and returns ErrTooLarge.
func (s *Snapshot) ReadExecutable(ctx context.Context, match func(path string) bool, lim Limits) (files map[string][]byte, exec map[string]bool, problems map[string]error, err error) {
	if lim.File <= 0 {
		lim.File = MaxFileBytes
	}
	return s.readFiles(ctx, match, lim)
}

func (s *Snapshot) readFiles(ctx context.Context, match func(path string) bool, lim Limits) (files map[string][]byte, exec map[string]bool, problems map[string]error, err error) {
	maxBytes := lim.File
	maxBytes = min(maxBytes, MaxFileBytes)
	files, exec, problems = map[string][]byte{}, map[string]bool{}, map[string]error{}
	if s == nil {
		return files, exec, problems, nil
	}
	entries, err := s.g.lsTree(ctx, s.Commit, "", true)
	if err != nil {
		return nil, nil, nil, err
	}
	var want []Entry
	for _, e := range entries {
		if !match(e.Path) {
			continue
		}
		if e.Type != "blob" || (e.Mode != "100644" && e.Mode != "100755") {
			problems[e.Path] = fmt.Errorf("%s: %w", e.Path, ErrNotRegular)
			continue
		}
		if err := checkPath(e.Path); err != nil { // a regular file with a name rosdock does not take
			problems[e.Path] = fmt.Errorf("%w: %w", ErrNotRegular, err)
			continue
		}
		if e.Size > maxBytes {
			problems[e.Path] = fmt.Errorf("%s: %w", e.Path, ErrTooLarge)
			continue
		}
		want = append(want, e)
		exec[e.Path] = e.Mode == "100755"
	}
	if len(want) == 0 {
		return files, exec, problems, nil
	}
	if lim.Files > 0 && len(want) > lim.Files {
		return nil, nil, nil, fmt.Errorf("%d files: %w", len(want), ErrTooLarge)
	}
	if lim.Total > 0 {
		sum := int64(0)
		for _, e := range want {
			sum += e.Size
		}
		if sum > int64(lim.Total) {
			return nil, nil, nil, fmt.Errorf("%d bytes: %w", sum, ErrTooLarge)
		}
	}
	var in bytes.Buffer
	total := 0
	for _, e := range want {
		in.WriteString(e.OID + "\n")
		total += int(e.Size) + 128 // the blob and its header line
	}
	out, err := s.g.run(ctx, call{args: []string{"cat-file", "--batch"}, stdin: &in, maxOut: total})
	if err != nil {
		return nil, nil, nil, err
	}
	for _, e := range want {
		header, rest, ok := bytes.Cut(out, []byte{'\n'})
		f := strings.Fields(string(header))
		var size int
		if !ok || len(f) != 3 || f[0] != e.OID || f[1] != "blob" {
			return nil, nil, nil, errors.New("git cat-file --batch: unexpected output")
		}
		if _, err := fmt.Sscanf(f[2], "%d", &size); err != nil || size < 0 || size+1 > len(rest) {
			return nil, nil, nil, errors.New("git cat-file --batch: unexpected size")
		}
		files[e.Path] = bytes.Clone(rest[:size])
		out = rest[size+1:]
	}
	return files, exec, problems, nil
}

// Added returns, for each file below dir that the commit holds, the latest commit up to it that
// added the file (git log --diff-filter=A): where a file that rosdock never deployed came from,
// such as the takeover of a stack (O-17). One call of git for the whole folder.
func (s *Snapshot) Added(ctx context.Context, dir string) (map[string]string, error) {
	out := map[string]string{}
	if s == nil {
		return out, nil
	}
	if err := checkPath(dir); err != nil {
		return nil, err
	}
	raw, err := s.g.run(ctx, call{args: []string{"log", "-z", "--format=%x01%H", "--diff-filter=A", "--name-only", "--no-renames", "--no-merges",
		s.Commit, "--", dir + "/"}, maxOut: maxAddedOutput})
	if err != nil {
		return nil, err
	}
	for rec := range bytes.SplitSeq(raw, []byte{1}) {
		if len(rec) == 0 {
			continue
		}
		oid, names, ok := bytes.Cut(rec, []byte{0})
		if !ok || !validOID(string(oid)) {
			return nil, errors.New("git log: unexpected output")
		}
		for name := range bytes.SplitSeq(bytes.TrimPrefix(names, []byte{'\n'}), []byte{0}) {
			if p := string(name); p != "" && out[p] == "" { // newest first: the latest addition wins
				out[p] = string(oid)
			}
		}
	}
	return out, nil
}

// maxAddedOutput bounds the output of Added: the names of the files of a stack over its
// history.
const maxAddedOutput = 16 << 20

// List returns the entries directly in the directory dir ("" for the top).
func (s *Snapshot) List(ctx context.Context, dir string) ([]Entry, error) {
	if s == nil {
		return nil, nil
	}
	arg := ""
	if dir != "" {
		if err := checkPath(dir); err != nil {
			return nil, err
		}
		arg = dir + "/"
	}
	return s.g.lsTree(ctx, s.Commit, arg, false)
}

// checkPath allows clean relative paths without any element that git or a host treats
// specially.
func checkPath(p string) error {
	if err := safefs.CheckName(p); err != nil {
		return fmt.Errorf("%w: %v", ErrPath, err)
	}
	for _, el := range strings.Split(p, "/") {
		if strings.EqualFold(el, ".git") || strings.HasPrefix(strings.ToLower(el), ".git ") {
			return fmt.Errorf("%w: .git", ErrPath)
		}
		for _, c := range el {
			if c < 0x20 || c == 0x7f {
				return fmt.Errorf("%w: control character", ErrPath)
			}
		}
	}
	return nil
}

// File is the new content of a file.
type File struct {
	Data       []byte
	Executable bool
}

// Edit is what a change writes: files to write, files to delete, and the message.
type Edit struct {
	Write  map[string]File
	Delete []string
	// Move takes every entry below the folder of the key to the folder of the value, with its
	// object and mode unchanged: files, links and submodules alike (the archive of D-189). The
	// target must be empty; Write and Delete are applied after the moves.
	Move    map[string]string
	Subject string // first line of the commit message, without the trailers
	Body    string // optional details
}

// Change is one action that becomes one commit (prompt 6.1, 6.2).
type Change struct {
	Action  string // Rosdock-Action, for example agent.create
	Author  string // actor of prompt 5.2, for example rosdock-user
	Trigger string // Rosdock-Trigger
	Job     string // Rosdock-Job, if any
	// Build computes the edit on top of the current head, after fetch and rebase. head is
	// nil while the repository has no commit. An error stops the change.
	Build func(ctx context.Context, head *Snapshot) (Edit, error)
}

// ErrNoChange is returned by Commit when the edit changes nothing.
var ErrNoChange = errors.New("repo: nothing to commit")

// Commit fetches and rebases, builds the change on top of the new head, commits it and
// pushes. Without a reachable remote, the commit stays local and the push follows later
// (D-47). It returns the new commit.
func (r *Repo) Commit(ctx context.Context, c Change) (string, error) {
	if c.Build == nil || c.Action == "" || c.Author == "" || c.Trigger == "" {
		return "", errors.New("repo: incomplete change")
	}
	return r.submit(ctx, &c)
}

func (r *Repo) commit(ctx context.Context, c *Change) (string, error) {
	// Fetch and rebase first (prompt 6.1), unless the remote failed less than a minute ago:
	// then the commit stays local at once instead of waiting for the remote again.
	if r.g.remote != nil {
		st := r.Status()
		if st.State == StateOK || st.State == StateRejected || r.now().Sub(st.LastFetch) >= time.Minute {
			sctx, cancel := context.WithTimeout(ctx, commitSyncTimeout)
			r.sync(sctx)
			cancel()
		}
	}
	parent := r.Status().Head
	var head *Snapshot
	if parent != "" {
		head = &Snapshot{g: r.g, Commit: parent}
	}
	edit, err := c.Build(ctx, head)
	if err != nil {
		return "", err
	}
	tree, err := r.buildTree(ctx, parent, edit)
	if err != nil {
		return "", err
	}
	if parent != "" {
		old, err := r.g.run(ctx, call{args: []string{"rev-parse", "--verify", "--end-of-options", parent + "^{tree}"}})
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(string(old)) == tree {
			return "", ErrNoChange
		}
	}
	msg := message(edit, c)
	now := r.now()
	commit, err := r.commitTree(ctx, tree, parent, msg, c.Author, now, now)
	if err != nil {
		return "", err
	}
	if err := r.g.updateRef(ctx, r.localRef(), commit, parent); err != nil {
		return "", err
	}
	r.setStatus(func(s *Status) { s.Head = commit })
	r.log.Info("committed", "action", c.Action, "commit", commit)
	if r.g.remote != nil {
		_ = r.countUnpushed(ctx)
	}
	return commit, nil
}

// message formats a commit message after prompt 6.2. Lines of the trailers never contain a
// line break.
func message(e Edit, c *Change) string {
	var b strings.Builder
	b.WriteString(oneLine(e.Subject))
	b.WriteString("\n\n")
	if body := strings.TrimSpace(strings.ReplaceAll(e.Body, "\r", "")); body != "" {
		b.WriteString(body)
		b.WriteString("\n\n")
	}
	fmt.Fprintf(&b, "Rosdock-Action: %s\n", oneLine(c.Action))
	fmt.Fprintf(&b, "Rosdock-Trigger: %s\n", oneLine(c.Trigger))
	if c.Job != "" {
		fmt.Fprintf(&b, "Rosdock-Job: %s\n", oneLine(c.Job))
	}
	return b.String()
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// identity turns an actor into a name and an address Git accepts: no <, >, line breaks;
// the address under rosdock.invalid (RFC 2606), which no mail system delivers.
func identity(actor string) (name, email string) {
	clean := strings.Map(func(c rune) rune {
		if c == '<' || c == '>' || c == '\n' || c == '\r' || c == 0 {
			return '_'
		}
		return c
	}, oneLine(actor))
	if clean == "" {
		clean = "unknown"
	}
	var lb strings.Builder
	for _, c := range clean {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '.':
			lb.WriteRune(c)
		case c >= 'A' && c <= 'Z':
			lb.WriteRune(c + ('a' - 'A'))
		default:
			if !strings.HasSuffix(lb.String(), "-") {
				lb.WriteByte('-')
			}
		}
	}
	local := strings.Trim(lb.String(), ".-")
	if local == "" || len(local) > 64 {
		local = "user"
	}
	return clean, local + "@rosdock.invalid"
}

// Committer is the committer of every commit rosdock makes (prompt 6.2).
const Committer = "rosdock-bot"

func (r *Repo) commitTree(ctx context.Context, tree, parent, msg, author string, authorDate, commitDate time.Time) (string, error) {
	an, ae := identity(author)
	cn, ce := identity(Committer)
	args := []string{"commit-tree", tree}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	args = append(args, "-F", "-")
	out, err := r.g.run(ctx, call{args: args, stdin: strings.NewReader(msg), env: []string{
		"GIT_AUTHOR_NAME=" + an, "GIT_AUTHOR_EMAIL=" + ae, "GIT_AUTHOR_DATE=" + gitDate(authorDate),
		"GIT_COMMITTER_NAME=" + cn, "GIT_COMMITTER_EMAIL=" + ce, "GIT_COMMITTER_DATE=" + gitDate(commitDate),
	}})
	if err != nil {
		return "", err
	}
	return parseOID(out)
}

func gitDate(t time.Time) string {
	return fmt.Sprintf("@%d +0000", t.Unix())
}

// buildTree writes the tree of parent with the edit applied, through a private index file.
func (r *Repo) buildTree(ctx context.Context, parent string, e Edit) (string, error) {
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	idx := filepath.Join(r.tmp, "index-"+hex.EncodeToString(rnd[:]))
	defer os.Remove(idx)
	env := []string{"GIT_INDEX_FILE=" + idx}
	args := []string{"read-tree", "--empty"}
	if parent != "" {
		args = []string{"read-tree", "--end-of-options", parent}
	}
	if _, err := r.g.run(ctx, call{args: args, env: env}); err != nil {
		return "", err
	}
	var info bytes.Buffer
	if err := r.moveEntries(ctx, parent, e.Move, &info); err != nil {
		return "", err
	}
	paths := make([]string, 0, len(e.Write))
	for p := range e.Write {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if err := checkPath(p); err != nil {
			return "", err
		}
		f := e.Write[p]
		if len(f.Data) > MaxFileBytes {
			return "", fmt.Errorf("%s: %w", p, ErrTooLarge)
		}
		oid, err := r.g.hashObject(ctx, f.Data)
		if err != nil {
			return "", err
		}
		mode := "100644"
		if f.Executable {
			mode = "100755"
		}
		fmt.Fprintf(&info, "%s %s\t%s\x00", mode, oid, p)
	}
	for _, p := range e.Delete {
		if err := checkPath(p); err != nil {
			return "", err
		}
		fmt.Fprintf(&info, "0 %s\t%s\x00", strings.Repeat("0", 40), p)
	}
	if info.Len() > 0 {
		if _, err := r.g.run(ctx, call{args: []string{"update-index", "-z", "--index-info"}, stdin: &info, env: env}); err != nil {
			return "", err
		}
	}
	out, err := r.g.run(ctx, call{args: []string{"write-tree"}, env: env})
	if err != nil {
		return "", err
	}
	return parseOID(out)
}

// ErrMoveTarget is returned when a move of an Edit has nothing to move or its target is
// not empty.
var ErrMoveTarget = errors.New("repo: nothing to move or the target is not empty")

// moveEntries writes the index lines of the moves of an edit into info: every entry below
// the source under the target, and its removal from the source.
func (r *Repo) moveEntries(ctx context.Context, parent string, moves map[string]string, info *bytes.Buffer) error {
	if len(moves) == 0 {
		return nil
	}
	if parent == "" {
		return ErrMoveTarget
	}
	from := make([]string, 0, len(moves))
	for f := range moves {
		from = append(from, f)
	}
	sort.Strings(from)
	// No two moves touch the same folder, as source or as target: their index lines would clash.
	for i, f := range from {
		for _, g := range from[i+1:] {
			for _, a := range []string{f, moves[f]} {
				for _, b := range []string{g, moves[g]} {
					if a == b || strings.HasPrefix(a+"/", b+"/") || strings.HasPrefix(b+"/", a+"/") {
						return ErrMoveTarget
					}
				}
			}
		}
	}
	for _, f := range from {
		to := moves[f]
		if err := checkPath(f); err != nil {
			return err
		}
		if err := checkPath(to); err != nil {
			return err
		}
		if f == to || strings.HasPrefix(to+"/", f+"/") || strings.HasPrefix(f+"/", to+"/") {
			return ErrMoveTarget
		}
		there, err := r.g.lsTree(ctx, parent, to, false)
		if err != nil {
			return err
		}
		if len(there) > 0 {
			return fmt.Errorf("%s: %w", to, ErrMoveTarget)
		}
		entries, err := r.g.lsTree(ctx, parent, f+"/", true)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			return fmt.Errorf("%s: %w", f, ErrMoveTarget)
		}
		for _, en := range entries {
			rel := strings.TrimPrefix(en.Path, f+"/")
			fmt.Fprintf(info, "0 %s\t%s\x00", strings.Repeat("0", 40), en.Path)
			fmt.Fprintf(info, "%s %s\t%s\x00", en.Mode, en.OID, to+"/"+rel)
		}
	}
	return nil
}

// syncAndPush fetches, adopts and pushes; errors end up in the status.
func (r *Repo) syncAndPush(ctx context.Context) {
	r.sync(ctx)
	if r.Status().State == StateOK {
		r.push(ctx)
	}
}

// sync brings the local branch up to date with the remote (prompt 5.7):
//   - a fast-forward is adopted, after OnRemote accepted it;
//   - local commits that the remote does not have yet are rebased onto it;
//   - a remote that dropped commits rosdock knew (force push), a remote with a history of
//     its own, and local commits that do not apply are reported and nothing is adopted.
//
// Errors end up in the status; the caller goes on with the local branch.
func (r *Repo) sync(ctx context.Context) {
	now := r.now()
	remote, err := r.lsRemote(ctx)
	if err != nil {
		r.remoteFailed(err)
		return
	}
	track, err := r.g.revParse(ctx, r.trackRef())
	if err != nil {
		r.internal(err)
		return
	}
	local, err := r.g.revParse(ctx, r.localRef())
	if err != nil {
		r.internal(err)
		return
	}
	state := StateOK
	switch {
	case remote == "":
		// The branch does not exist on the remote yet; the push creates it.
	case remote == track:
		// Nothing new. Local commits on top of it are pushed by the caller.
	default:
		state = r.adoptRemote(ctx, remote, track, local)
	}
	r.setStatus(func(s *Status) {
		s.LastFetch = now
		s.State = state
	})
	_ = r.countUnpushed(ctx)
}

// adoptRemote fetches the remote head and adopts it. It returns the new state.
func (r *Repo) adoptRemote(ctx context.Context, remote, track, local string) string {
	if _, err := r.g.run(ctx, call{remote: true, args: []string{
		"fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--end-of-options",
		r.g.remote.URL, "+refs/heads/" + r.branch + ":" + r.fetchedRef(),
	}}); err != nil {
		r.remoteFailed(err)
		return r.Status().State
	}
	fetched, err := r.g.revParse(ctx, r.fetchedRef())
	if err != nil || fetched == "" {
		r.internal(fmt.Errorf("fetched ref missing: %v", err))
		return StateFailed
	}
	if track != "" {
		ok, err := r.g.isAncestor(ctx, track, fetched)
		if err != nil {
			r.internal(err)
			return StateFailed
		}
		if !ok {
			r.log.Error("the remote dropped commits that rosdock had; nothing was adopted. Restore the branch on the remote, for example by pushing rosdock's state back",
				"remote_head", fetched, "known", track)
			return StateForcePushed
		}
	}
	switch {
	case local == "":
		if err := r.adopt(ctx, "", fetched, fetched, ""); err != nil {
			return StateFailed
		}
	case local == fetched:
		if err := r.g.updateRef(ctx, r.trackRef(), fetched, track); err != nil {
			r.internal(err)
			return StateFailed
		}
	default:
		ff, err := r.g.isAncestor(ctx, local, fetched)
		if err != nil {
			r.internal(err)
			return StateFailed
		}
		if ff {
			if err := r.adopt(ctx, local, fetched, fetched, local); err != nil {
				return StateFailed
			}
			break
		}
		ahead, err := r.g.isAncestor(ctx, fetched, local)
		if err != nil {
			r.internal(err)
			return StateFailed
		}
		if ahead {
			if err := r.g.updateRef(ctx, r.trackRef(), fetched, track); err != nil {
				r.internal(err)
				return StateFailed
			}
			break
		}
		if track == "" {
			r.log.Error("the remote has a history of its own that does not contain rosdock's commits; nothing was adopted. Use an empty remote, or one that holds rosdock's repository",
				"remote_head", fetched)
			return StateUnrelated
		}
		rebased, err := r.rebase(ctx, fetched, local)
		if err != nil {
			if errors.Is(err, errConflict) {
				r.log.Error("rosdock's local commits do not apply on top of the changes from the remote; nothing was adopted. Merge them by hand on the remote",
					"remote_head", fetched, "local_head", local)
				return StateConflict
			}
			r.internal(err)
			return StateFailed
		}
		if err := r.adopt(ctx, track, fetched, rebased, local); err != nil {
			return StateFailed
		}
	}
	return StateOK
}

// adopt hands the changes from..remote to OnRemote and then moves the local branch from
// oldLocal to newLocal and the tracking ref to remote.
func (r *Repo) adopt(ctx context.Context, from, remote, newLocal, oldLocal string) error {
	diffs, err := r.g.diff(ctx, from, remote)
	if err != nil {
		r.internal(err)
		return err
	}
	if r.onRemote != nil {
		if err := r.onRemote(ctx, Update{From: from, To: &Snapshot{g: r.g, Commit: remote}, Changes: diffs}); err != nil {
			r.log.Error("changes from the remote could not be checked; they will be fetched again", "remote_head", remote, "err", err)
			return err
		}
	}
	if err := r.g.updateRef(ctx, r.localRef(), newLocal, oldLocal); err != nil {
		r.internal(err)
		return err
	}
	track, _ := r.g.revParse(ctx, r.trackRef())
	if err := r.g.updateRef(ctx, r.trackRef(), remote, track); err != nil {
		r.internal(err)
		return err
	}
	now := r.now()
	r.setStatus(func(s *Status) {
		s.Head, s.RemoteHead, s.LastChange = newLocal, remote, now
	})
	r.log.Info("changes from the remote adopted", "remote_head", remote, "changed_files", len(diffs))
	return nil
}

var errConflict = errors.New("conflict")

// rebase replays the commits of local that base does not have on top of base, each with a
// three-way merge of its own change (git merge-tree, no working tree). Authors, dates and
// messages stay; the committer is rosdock-bot.
func (r *Repo) rebase(ctx context.Context, base, local string) (string, error) {
	out, err := r.g.run(ctx, call{args: []string{"rev-list", "--reverse", "--topo-order", "--end-of-options", local, "^" + base}})
	if err != nil {
		return "", err
	}
	onto := base
	for c := range strings.FieldsSeq(string(out)) {
		if !validOID(c) {
			return "", errors.New("git rev-list: unexpected output")
		}
		meta, err := r.g.run(ctx, call{args: []string{"show", "-s", "--format=%P%x00%an%x00%at%x00%B", "--end-of-options", c}})
		if err != nil {
			return "", err
		}
		f := strings.SplitN(string(meta), "\x00", 4)
		if len(f) != 4 || strings.Contains(f[0], " ") || !validOID(f[0]) {
			return "", errors.New("rebase: only commits with one parent can be replayed")
		}
		merged, err := r.g.run(ctx, call{args: []string{"merge-tree", "--write-tree", "--no-messages", "--merge-base=" + f[0], "--end-of-options", onto, c}})
		if exitCode(err) == 1 {
			return "", errConflict
		}
		if err != nil {
			return "", err
		}
		first, _, _ := strings.Cut(string(merged), "\n")
		tree, err := parseOID([]byte(first))
		if err != nil {
			return "", err
		}
		var at int64
		if _, err := fmt.Sscanf(f[2], "%d", &at); err != nil {
			return "", errors.New("rebase: unexpected author date")
		}
		onto, err = r.commitTree(ctx, tree, onto, f[3], f[1], time.Unix(at, 0), r.now())
		if err != nil {
			return "", err
		}
	}
	return onto, nil
}

// lsRemote returns the commit of the branch on the remote, or "" if it does not exist.
func (r *Repo) lsRemote(ctx context.Context) (string, error) {
	out, err := r.g.run(ctx, call{remote: true, args: []string{"ls-remote", "--heads", "--end-of-options", r.g.remote.URL, "refs/heads/" + r.branch}})
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		oid, ref, ok := strings.Cut(line, "\t")
		if ok && ref == "refs/heads/"+r.branch && validOID(oid) {
			return oid, nil
		}
	}
	return "", nil
}

// push pushes the local branch if the remote does not have it. A rejection means someone
// pushed in between: the next sync rebases and the push follows. It never forces.
func (r *Repo) push(ctx context.Context) {
	local, err := r.g.revParse(ctx, r.localRef())
	if err != nil || local == "" {
		return
	}
	track, err := r.g.revParse(ctx, r.trackRef())
	if err != nil || track == local {
		return
	}
	out, err := r.g.run(ctx, call{remote: true, args: []string{
		"push", "--porcelain", "--no-verify", "--no-recurse-submodules", "--end-of-options",
		r.g.remote.URL, local + ":refs/heads/" + r.branch,
	}})
	if err != nil {
		if strings.Contains(string(out), "\n!") || strings.HasPrefix(string(out), "!") {
			r.log.Warn("the remote refused the push because it has new commits; rosdock fetches and tries again", "local_head", local)
			r.setStatus(func(s *Status) { s.State, s.PushPending = StateRejected, true })
			return
		}
		r.remoteFailed(err)
		r.setStatus(func(s *Status) { s.PushPending = true })
		return
	}
	if err := r.g.updateRef(ctx, r.trackRef(), local, track); err != nil {
		r.internal(err)
		return
	}
	r.setStatus(func(s *Status) { s.RemoteHead, s.PushPending, s.Unpushed = local, false, 0 })
	r.log.Info("pushed", "commit", local)
}

func (r *Repo) countUnpushed(ctx context.Context) error {
	local, err := r.g.revParse(ctx, r.localRef())
	if err != nil {
		return err
	}
	track, err := r.g.revParse(ctx, r.trackRef())
	if err != nil {
		return err
	}
	n := 0
	if local != "" && local != track {
		args := []string{"rev-list", "--count", "--end-of-options", local}
		if track != "" {
			args = append(args, "^"+track)
		}
		out, err := r.g.run(ctx, call{args: args})
		if err != nil {
			return err
		}
		_, _ = fmt.Sscanf(strings.TrimSpace(string(out)), "%d", &n)
	}
	r.setStatus(func(s *Status) { s.Unpushed, s.PushPending = n, n > 0 })
	return nil
}

// remoteFailed records a failed remote call. git's message names the reason in English
// (LC_ALL=C); it never contains the token.
func (r *Repo) remoteFailed(err error) {
	msg := err.Error()
	state := StateFailed
	switch {
	case strings.Contains(msg, "Authentication failed"), strings.Contains(msg, "error: 401"), strings.Contains(msg, "error: 403"),
		strings.Contains(msg, "could not read Username"), strings.Contains(msg, "terminal prompts disabled"):
		state = StateAuth
	case strings.Contains(msg, "SSL"), strings.Contains(msg, "certificate"):
		state = StateTLS
	case strings.Contains(msg, "Could not resolve"), strings.Contains(msg, "Failed to connect"), strings.Contains(msg, "timed out"),
		strings.Contains(msg, "Connection refused"), strings.Contains(msg, "error: 50"):
		state = StateUnreachable
	}
	r.log.Warn("the Git remote cannot be reached; rosdock works with its local repository and tries again",
		"state", state, "err", err)
	r.setStatus(func(s *Status) {
		s.State = state
		s.LastFetch = r.now()
	})
}

func (r *Repo) internal(err error) {
	r.log.Error("a Git operation failed; check the data directory", "err", err)
}

// Path joins elements of a repository path.
func Path(elem ...string) string {
	return path.Join(elem...)
}
