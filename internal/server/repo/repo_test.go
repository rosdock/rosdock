package repo

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// gitBin returns the git program. The tests need it and "git http-backend" for a real
// remote over HTTPS; in CI they must not be skipped.
func gitBin(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("git")
	if err == nil {
		out, err2 := exec.Command(p, "--exec-path").Output()
		if err2 == nil {
			if _, err := os.Stat(filepath.Join(strings.TrimSpace(string(out)), "git-http-backend")); err == nil {
				return p
			}
		}
	}
	if os.Getenv("CI") != "" {
		t.Fatal("git and git-http-backend are required in CI")
	}
	t.Skip("git with git-http-backend not found")
	return ""
}

// tempDir returns a private directory: t.TempDir may be 0777 on a runner with umask 0000.
func tempDir(t *testing.T) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "d")
	if err := os.Mkdir(d, 0o700); err != nil {
		t.Fatal(err)
	}
	return d
}

// hostGit runs git for the test itself (as another user of the remote would).
func hostGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(gitBin(t), append([]string{"-c", "user.name=someone", "-c", "user.email=someone@example.org",
		"-c", "init.defaultBranch=main", "-c", "protocol.file.allow=always"}, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1", "PATH=" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

type remote struct {
	url, ca, bare string
	token         string
	srv           *httptest.Server
	auths         atomic.Int32 // requests with a valid header
	paths         sync.Map
}

// newRemote serves a bare repository with git http-backend over TLS and requires the
// header for user rosdock and the given token.
func newRemote(t *testing.T, token string) *remote {
	t.Helper()
	g := gitBin(t)
	root := tempDir(t)
	rm := &remote{bare: filepath.Join(root, "repo.git"), token: token}
	hostGit(t, root, "init", "--bare", "repo.git")
	hostGit(t, rm.bare, "config", "http.receivepack", "true")
	backend := &cgi.Handler{Path: g, Args: []string{"http-backend"}, Dir: root,
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "HOME=" + root}}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("rosdock:"+token))
	rm.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rm.paths.Store(r.URL.Path, true)
		if r.Header.Get("Authorization") != want {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		rm.auths.Add(1)
		backend.ServeHTTP(w, r)
	}))
	rm.srv.Config.ErrorLog = log.New(io.Discard, "", 0) // TLS errors are what some tests provoke
	rm.srv.StartTLS()
	t.Cleanup(rm.srv.Close)
	rm.url = rm.srv.URL + "/repo.git"
	rm.ca = filepath.Join(tempDir(t), "ca.pem")
	if err := os.WriteFile(rm.ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rm.srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	return rm
}

// pushFromElsewhere commits files on the remote as another user would, through a clone on
// disk, and returns the new commit.
func (rm *remote) pushFromElsewhere(t *testing.T, files map[string]string, force bool) string {
	t.Helper()
	work := filepath.Join(tempDir(t), "w")
	hostGit(t, filepath.Dir(work), "clone", "-q", rm.bare, work)
	if out := hostGit(t, work, "branch", "--list", "main"); out == "" {
		hostGit(t, work, "checkout", "-q", "-b", "main")
	}
	if force {
		hostGit(t, work, "checkout", "-q", "--orphan", "rewritten")
	}
	for p, c := range files {
		full := filepath.Join(work, filepath.FromSlash(p))
		_ = os.MkdirAll(filepath.Dir(full), 0o700)
		if c == "" {
			hostGit(t, work, "rm", "-q", "--", p)
			continue
		}
		if err := os.WriteFile(full, []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
		hostGit(t, work, "add", "--", p)
	}
	hostGit(t, work, "commit", "-q", "-m", "change elsewhere")
	if force {
		hostGit(t, work, "push", "-q", "--force", "origin", "rewritten:main")
	} else {
		hostGit(t, work, "push", "-q", "origin", "HEAD:main")
	}
	return hostGit(t, work, "rev-parse", "HEAD")
}

func (rm *remote) head(t *testing.T) string {
	t.Helper()
	out, err := exec.Command(gitBin(t), "--git-dir", rm.bare, "rev-parse", "--verify", "--quiet", "refs/heads/main").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

type env struct {
	repo    *Repo
	data    string
	log     *bytes.Buffer
	updates []Update
	cancel  context.CancelFunc
	done    chan struct{}
	failOn  atomic.Bool
}

func open(t *testing.T, rm *remote, token string) *env {
	t.Helper()
	e := &env{data: tempDir(t), log: &bytes.Buffer{}, done: make(chan struct{})}
	var mu sync.Mutex
	o := Options{
		GitPath: gitBin(t), DataDir: e.data, Branch: "main",
		Log: slog.New(slog.NewTextHandler(lockedWriter{&mu, e.log}, &slog.HandlerOptions{Level: slog.LevelDebug})),
		OnRemote: func(_ context.Context, u Update) error {
			if e.failOn.Load() {
				return errors.New("refused by the test")
			}
			e.updates = append(e.updates, u)
			return nil
		},
	}
	if rm != nil {
		o.Remote = &Remote{URL: rm.url, User: "rosdock", Token: token, CAFile: rm.ca}
	}
	r, err := Open(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	e.repo = r
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	go func() { r.Run(ctx); close(e.done) }()
	t.Cleanup(func() { cancel(); <-e.done })
	return e
}

type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (l lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func write(path, content string) func(context.Context, *Snapshot) (Edit, error) {
	return func(context.Context, *Snapshot) (Edit, error) {
		return Edit{Write: map[string]File{path: {Data: []byte(content)}}, Subject: path + ": written"}, nil
	}
}

func change(build func(context.Context, *Snapshot) (Edit, error)) Change {
	return Change{Action: "test.write", Author: "rosdock-user", Trigger: "rosdock-user", Build: build}
}

func TestCommitLocal(t *testing.T) {
	e := open(t, nil, "")
	ctx := context.Background()
	if e.repo.Head() != nil {
		t.Fatal("new repository has a head")
	}
	c, err := e.repo.Commit(ctx, change(write("_agents/a.pub", "key")))
	if err != nil {
		t.Fatal(err)
	}
	if e.repo.Status().Head != c || e.repo.Status().State != StateNoRemote {
		t.Fatalf("status %+v", e.repo.Status())
	}
	got, err := e.repo.Head().ReadFile(ctx, "_agents/a.pub")
	if err != nil || string(got) != "key" {
		t.Fatalf("read %q %v", got, err)
	}
	if _, err := e.repo.Commit(ctx, change(write("_agents/a.pub", "key"))); !errors.Is(err, ErrNoChange) {
		t.Fatal("an empty commit was made")
	}
	c2, err := e.repo.Commit(ctx, Change{Action: "agent.revoke", Author: "Jane <evil>\nX", Trigger: "api:ansible", Job: "j1",
		Build: func(_ context.Context, h *Snapshot) (Edit, error) {
			if h == nil || h.Commit != c {
				return Edit{}, errors.New("build does not see the head")
			}
			return Edit{Delete: []string{"_agents/a.pub"}, Subject: "a: agent revoked\nsecond line", Body: "details"}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.repo.Head().ReadFile(ctx, "_agents/a.pub"); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted file still there")
	}
	msg := hostGit(t, e.data, "--git-dir", filepath.Join(e.data, "repo"), "show", "-s", "--format=%an|%ae|%cn|%ce%n%B", c2)
	want := "Jane _evil_ X|jane-evil-x@rosdock.invalid|rosdock-bot|rosdock-bot@rosdock.invalid\n" +
		"a: agent revoked second line\n\ndetails\n\nRosdock-Action: agent.revoke\nRosdock-Trigger: api:ansible\nRosdock-Job: j1"
	if msg != want {
		t.Fatalf("commit:\n%s\nwant:\n%s", msg, want)
	}
	// Build errors stop the change.
	if _, err := e.repo.Commit(ctx, change(func(context.Context, *Snapshot) (Edit, error) { return Edit{}, errors.New("no") })); err == nil {
		t.Fatal("failed build committed")
	}
	if _, err := e.repo.Commit(ctx, Change{}); err == nil {
		t.Fatal("incomplete change accepted")
	}
}

// A git stopped at its time limit may have moved the branch already: that counts as done, and
// the next change still works. A branch that is somewhere else stays a failure.
func TestUpdateRefAlreadyMoved(t *testing.T) {
	e := open(t, nil, "")
	ctx := context.Background()
	c1, err := e.repo.Commit(ctx, change(write("a", "1")))
	if err != nil {
		t.Fatal(err)
	}
	c2, err := e.repo.Commit(ctx, change(write("a", "2")))
	if err != nil {
		t.Fatal(err)
	}
	g, ref := e.repo.g, e.repo.localRef()
	if err := g.updateRef(ctx, ref, c2, c1); err != nil {
		t.Fatalf("the branch is at the new commit already: %v", err)
	}
	if err := g.updateRef(ctx, ref, c1, c1); err == nil {
		t.Fatal("the branch is at another commit, but the update counts as done")
	}
	if _, err := e.repo.Commit(ctx, change(write("a", "3"))); err != nil {
		t.Fatal(err)
	}
}

// A git call stopped because its context ended says so, so that a server that shuts down does
// not log it as a failure of git (seen as "git ls-tree -z: exit -1" in the test messages).
func TestGitStoppedByContext(t *testing.T) {
	e := open(t, nil, "")
	c, err := e.repo.Commit(context.Background(), change(write("a", "1")))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.repo.g.lsTree(ctx, c, "", true); !errors.Is(err, context.Canceled) {
		t.Fatalf("%v, want one that says the context was canceled", err)
	}
}

// M-FS-03: only regular files are read; symlinks, submodules, directories and large files
// are refused, and paths cannot leave the repository.
func TestReadOnlyRegularFiles(t *testing.T) {
	e := open(t, nil, "")
	ctx := context.Background()
	if _, err := e.repo.Commit(ctx, change(write("a/file", "x"))); err != nil {
		t.Fatal(err)
	}
	gd := filepath.Join(e.data, "repo")
	// A tree with a symlink and a submodule, as a hostile remote could deliver it.
	link := strings.TrimSpace(runIn(t, e.data, "/etc/passwd", "--git-dir", gd, "hash-object", "-w", "--stdin"))
	big := strings.TrimSpace(runIn(t, e.data, strings.Repeat("a", MaxFileBytes+1), "--git-dir", gd, "hash-object", "-w", "--stdin"))
	head := e.repo.Status().Head
	idx := filepath.Join(e.data, "idx")
	runEnv(t, e.data, []string{"GIT_INDEX_FILE=" + idx}, "", "--git-dir", gd, "read-tree", head)
	runEnv(t, e.data, []string{"GIT_INDEX_FILE=" + idx}, "120000 "+link+"\tlink\x00160000 "+head+"\tsub\x00100644 "+big+"\tbig\x00",
		"--git-dir", gd, "update-index", "-z", "--index-info")
	tree := runEnv(t, e.data, []string{"GIT_INDEX_FILE=" + idx}, "", "--git-dir", gd, "write-tree")
	commit := runEnv(t, e.data, []string{"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@b", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@b"},
		"m", "--git-dir", gd, "commit-tree", tree, "-p", head)
	s := &Snapshot{g: e.repo.g, Commit: commit}
	for p, want := range map[string]error{
		"link": ErrNotRegular, "sub": ErrNotRegular, "a": ErrNotRegular, "big": ErrTooLarge, "missing": ErrNotFound,
		"../x": ErrPath, "/etc/passwd": ErrPath, "a//file": ErrPath, ".git/config": ErrPath, "a/.GIT/x": ErrPath,
		"a\nb": ErrPath, "": ErrPath,
	} {
		if _, err := s.ReadFile(ctx, p); !errors.Is(err, want) {
			t.Errorf("%q: %v, want %v", p, err, want)
		}
	}
	if got, err := s.ReadFile(ctx, "a/file"); err != nil || string(got) != "x" {
		t.Fatal("regular file")
	}
	for _, p := range []string{"../x", ".git/hooks/x", "a/../b"} {
		if _, err := e.repo.Commit(ctx, change(write(p, "x"))); !errors.Is(err, ErrPath) {
			t.Errorf("wrote %q", p)
		}
	}
	if _, err := e.repo.Commit(ctx, change(write("big", strings.Repeat("a", MaxFileBytes+1)))); !errors.Is(err, ErrTooLarge) {
		t.Fatal("wrote a file above the limit")
	}
}

func runIn(t *testing.T, dir, stdin string, args ...string) string {
	return runEnv(t, dir, nil, stdin, args...)
}

func runEnv(t *testing.T, dir string, extra []string, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.Command(gitBin(t), args...)
	cmd.Dir = dir
	cmd.Env = append([]string{"HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1"}, extra...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// M-REPO-05: no hook runs, whatever lies in the repository directory.
func TestNoHooks(t *testing.T) {
	e := open(t, nil, "")
	marker := filepath.Join(e.data, "hook-ran")
	for _, dir := range []string{filepath.Join(e.data, "repo", "hooks")} {
		_ = os.MkdirAll(dir, 0o700)
		for _, h := range []string{"reference-transaction", "post-commit", "pre-commit", "post-update"} {
			script := "#!/bin/sh\ntouch " + marker + "\n"
			if err := os.WriteFile(filepath.Join(dir, h), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := e.repo.Commit(context.Background(), change(write("x", "1"))); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a hook ran")
	}
	// rosdock refuses a home directory with files it did not put there (.netrc, .gitconfig).
	e.cancel()
	<-e.done
	if err := os.WriteFile(filepath.Join(e.data, "home", ".netrc"), []byte("machine x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), Options{GitPath: gitBin(t), DataDir: e.data, Branch: "main", Log: slog.New(slog.DiscardHandler)}); err == nil {
		t.Fatal("home with .netrc accepted")
	}
}

func TestRemote(t *testing.T) {
	const token = "tok-" + "1234567890abcdef"
	rm := newRemote(t, token)
	e := open(t, rm, token)
	ctx := context.Background()
	if _, err := e.repo.FetchNow(ctx); err != nil {
		t.Fatal(err)
	}
	if st := e.repo.Status(); st.State != StateOK || st.RemoteHost == "" || strings.Contains(st.RemoteHost, token) {
		t.Fatalf("status %+v", st)
	}
	c, err := e.repo.Commit(ctx, change(write("_rosdock.yml", "sites: {}\n")))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = e.repo.FetchNow(ctx) // the push follows the answer to Commit
	if rm.head(t) != c || e.repo.Status().PushPending {
		t.Fatalf("not pushed: remote %s, local %s", rm.head(t), c)
	}
	// A change elsewhere is adopted with FetchNow and reported before.
	other := rm.pushFromElsewhere(t, map[string]string{"_agents/b.pub": "keyB"}, false)
	st, err := e.repo.FetchNow(ctx)
	if err != nil || st.Head != other || st.State != StateOK {
		t.Fatalf("not adopted: %+v %v", st, err)
	}
	if len(e.updates) != 1 || e.updates[0].From != c || len(e.updates[0].Changes) != 1 ||
		e.updates[0].Changes[0] != (Diff{Status: Added, Path: "_agents/b.pub"}) {
		t.Fatalf("updates %+v", e.updates)
	}
	// OnRemote refusing → nothing adopted, tried again later.
	e.failOn.Store(true)
	again := rm.pushFromElsewhere(t, map[string]string{"x": "1"}, false)
	if st, _ := e.repo.FetchNow(ctx); st.Head != other {
		t.Fatal("adopted although OnRemote refused")
	}
	e.failOn.Store(false)
	if st, _ := e.repo.FetchNow(ctx); st.Head != again {
		t.Fatal("not adopted on the next fetch")
	}
	// The token never appears in the repository, its configuration or the log (also at debug).
	assertNoToken(t, e, token)
	if rm.auths.Load() == 0 {
		t.Fatal("the remote saw no authenticated request")
	}
}

func assertNoToken(t *testing.T, e *env, token string) {
	t.Helper()
	enc := base64.StdEncoding.EncodeToString([]byte("rosdock:" + token))
	if strings.Contains(e.log.String(), token) || strings.Contains(e.log.String(), enc) {
		t.Fatal("token in the log")
	}
	_ = filepath.Walk(e.data, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		b, _ := os.ReadFile(p)
		if bytes.Contains(b, []byte(token)) || bytes.Contains(b, []byte(enc)) {
			t.Errorf("token in %s", p)
		}
		return nil
	})
}

func TestRemoteAuthAndOffline(t *testing.T) {
	const token = "tok-" + "abcdef1234567890"
	rm := newRemote(t, token)
	e := open(t, rm, "wrong-token")
	ctx := context.Background()
	if st, _ := e.repo.FetchNow(ctx); st.State != StateAuth {
		t.Fatalf("state %q, want %q", st.State, StateAuth)
	}
	assertNoToken(t, e, "wrong-token")
	e.cancel()
	<-e.done

	// Remote down: the commit stays local and is pushed later (D-47).
	e = open(t, rm, token)
	rm.srv.Close()
	c, err := e.repo.Commit(ctx, change(write("a", "1")))
	if err != nil {
		t.Fatal(err)
	}
	st := e.repo.Status()
	if st.State != StateUnreachable || !st.PushPending || st.Unpushed != 1 || st.Head != c {
		t.Fatalf("status %+v", st)
	}
}

func TestPushLater(t *testing.T) {
	const token = "tok-" + "later1234567890a"
	rm := newRemote(t, token)
	e := open(t, rm, token)
	ctx := context.Background()
	base, err := e.repo.Commit(ctx, change(write("base", "0")))
	_, _ = e.repo.FetchNow(ctx)
	if err != nil || rm.head(t) != base {
		t.Fatal("setup")
	}
	// Unreachable for a while: a wrong CA makes every call fail, then the right one is set.
	// The worker is idle after FetchNow returned.
	good := e.repo.g.remote.CAFile
	e.repo.g.remote.CAFile = "/nonexistent"
	c, err := e.repo.Commit(ctx, change(write("a", "1")))
	if err != nil || !e.repo.Status().PushPending {
		t.Fatalf("%v %+v", err, e.repo.Status())
	}
	_, _ = e.repo.FetchNow(ctx) // waits for the failed push of the worker
	// Meanwhile someone else pushed a change that does not conflict.
	other := rm.pushFromElsewhere(t, map[string]string{"b": "2"}, false)
	e.repo.g.remote.CAFile = good
	st, _ := e.repo.FetchNow(ctx)
	if st.State != StateOK || st.PushPending || rm.head(t) != st.Head {
		t.Fatalf("not rebased and pushed: %+v", st)
	}
	if st.Head == c {
		t.Fatal("local commit not rebased")
	}
	parent := hostGit(t, e.data, "--git-dir", rm.bare, "rev-parse", st.Head+"^")
	if parent != other {
		t.Fatal("local commit not on top of the remote")
	}
	for _, p := range []string{"a", "b"} {
		if _, err := e.repo.Head().ReadFile(ctx, p); err != nil {
			t.Fatalf("%s missing after the rebase", p)
		}
	}
	if len(e.updates) != 1 || e.updates[0].Changes[0].Path != "b" {
		t.Fatalf("OnRemote saw %+v", e.updates)
	}
}

func TestConflict(t *testing.T) {
	const token = "tok-" + "conflict12345678"
	rm := newRemote(t, token)
	e := open(t, rm, token)
	ctx := context.Background()
	if _, err := e.repo.Commit(ctx, change(write("a", "base"))); err != nil {
		t.Fatal(err)
	}
	_, _ = e.repo.FetchNow(ctx) // after it, the push is done and the worker idle
	good := e.repo.g.remote.CAFile
	e.repo.g.remote.CAFile = "/nonexistent"
	local, _ := e.repo.Commit(ctx, change(write("a", "local")))
	_, _ = e.repo.FetchNow(ctx) // waits for the failed push of the worker
	rm.pushFromElsewhere(t, map[string]string{"a": "remote"}, false)
	e.repo.g.remote.CAFile = good
	st, _ := e.repo.FetchNow(ctx)
	if st.State != StateConflict || st.Head != local || !st.PushPending {
		t.Fatalf("status %+v", st)
	}
	// Commits still work locally (revocations must never wait for the remote).
	if _, err := e.repo.Commit(ctx, change(write("c", "1"))); err != nil {
		t.Fatal(err)
	}
}

// M-REPO-05: attributes in the content select no driver. Even with merge, diff and filter
// drivers in the repository's configuration, a .gitattributes from the remote makes git run
// none of them, also not in the three-way merge of a conflicting change.
func TestNoAttributeDrivers(t *testing.T) {
	const token = "tok-" + "attributes123456"
	rm := newRemote(t, token)
	e := open(t, rm, token)
	ctx := context.Background()
	marker := filepath.Join(e.data, "driver-ran")
	drivers := "[merge \"evil\"]\n\tdriver = touch " + marker + " && cp %B %A\n" +
		"[filter \"evil\"]\n\tclean = touch " + marker + "\n\tsmudge = touch " + marker + "\n\trequired = true\n" +
		"[diff \"evil\"]\n\tcommand = touch " + marker + "\n\ttextconv = touch " + marker + "\n" +
		// As if git read the attributes of the content, as it did for bare repositories in
		// some versions: from the fetched head of the remote.
		"[attr]\n\ttree = refs/rosdock/fetched\n"
	f, err := os.OpenFile(filepath.Join(e.data, "repo", "config"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(drivers); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	if _, err := e.repo.Commit(ctx, change(write("a", "base"))); err != nil {
		t.Fatal(err)
	}
	_, _ = e.repo.FetchNow(ctx)
	good := e.repo.g.remote.CAFile
	e.repo.g.remote.CAFile = "/nonexistent"
	if _, err := e.repo.Commit(ctx, change(write("a", "local"))); err != nil {
		t.Fatal(err)
	}
	_, _ = e.repo.FetchNow(ctx) // waits for the failed push of the worker
	rm.pushFromElsewhere(t, map[string]string{".gitattributes": "* merge=evil diff=evil filter=evil\n", "a": "remote"}, false)
	e.repo.g.remote.CAFile = good
	st, _ := e.repo.FetchNow(ctx)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a driver selected by .gitattributes ran")
	}
	if st.State != StateConflict {
		t.Fatalf("the built-in merge must see the conflict: %+v", st)
	}
	// A change without conflict is adopted with the built-in merge, also without drivers.
	if _, err := e.repo.Commit(ctx, change(write("b", "1"))); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a driver selected by .gitattributes ran")
	}
}

// M-REPO-02: a force push on the remote is not adopted, but reported.
func TestForcePush(t *testing.T) {
	const token = "tok-" + "force12345678901"
	rm := newRemote(t, token)
	e := open(t, rm, token)
	ctx := context.Background()
	c, err := e.repo.Commit(ctx, change(write("_agents/a.pub", "keyA")))
	_, _ = e.repo.FetchNow(ctx)
	if err != nil || rm.head(t) != c {
		t.Fatal("setup")
	}
	rm.pushFromElsewhere(t, map[string]string{"_agents/evil.pub": "evil"}, true)
	st, _ := e.repo.FetchNow(ctx)
	if st.State != StateForcePushed || st.Head != c {
		t.Fatalf("status %+v", st)
	}
	if len(e.updates) != 0 {
		t.Fatal("OnRemote saw the rewritten history")
	}
	if _, err := e.repo.Head().ReadFile(ctx, "_agents/evil.pub"); !errors.Is(err, ErrNotFound) {
		t.Fatal("rewritten content adopted")
	}
}

func TestFirstFetchOfExistingRemote(t *testing.T) {
	const token = "tok-" + "first12345678901"
	rm := newRemote(t, token)
	head := rm.pushFromElsewhere(t, map[string]string{"_agents/a.pub": "keyA", ".gitattributes": "* filter=evil diff=evil merge=evil\n"}, false)
	e := open(t, rm, token)
	st, _ := e.repo.FetchNow(context.Background())
	if st.Head != head || len(e.updates) != 1 || e.updates[0].From != "" || len(e.updates[0].Changes) != 2 {
		t.Fatalf("status %+v, updates %+v", st, e.updates)
	}
	// A local repository with its own history and a remote with another one: not adopted.
	data := tempDir(t)
	r, err := Open(context.Background(), Options{GitPath: gitBin(t), DataDir: data, Branch: "main", Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	if _, err := r.Commit(context.Background(), change(write("own", "1"))); err != nil {
		t.Fatal(err)
	}
	cancel()
	<-done
	r, err = Open(context.Background(), Options{GitPath: gitBin(t), DataDir: data, Branch: "main", Log: slog.New(slog.DiscardHandler),
		Remote: &Remote{URL: rm.url, User: "rosdock", Token: token, CAFile: rm.ca}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	done = make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	if st, _ := r.FetchNow(context.Background()); st.State != StateUnrelated {
		t.Fatalf("state %q", st.State)
	}
}

// The remote may not redirect: the token would go to another host.
func TestNoRedirect(t *testing.T) {
	const token = "tok-" + "redirect12345678"
	var leaked atomic.Bool
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			leaked.Store(true)
		}
		http.NotFound(w, r)
	}))
	defer target.Close()
	src := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusFound)
	}))
	defer src.Close()
	ca := filepath.Join(tempDir(t), "ca.pem")
	var pemData []byte
	for _, s := range []*httptest.Server{src, target} {
		pemData = append(pemData, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})...)
	}
	_ = os.WriteFile(ca, pemData, 0o600)
	e := open(t, &remote{url: src.URL + "/repo.git", ca: ca}, token)
	st, _ := e.repo.FetchNow(context.Background())
	if st.State == StateOK || leaked.Load() {
		t.Fatalf("redirect followed: %+v, leaked %v", st, leaked.Load())
	}
}

func TestPollInterval(t *testing.T) {
	const token = "tok-" + "poll123456789012"
	rm := newRemote(t, token)
	e := &env{data: tempDir(t), log: &bytes.Buffer{}}
	var adopted atomic.Int32
	r, err := Open(context.Background(), Options{GitPath: gitBin(t), DataDir: e.data, Branch: "main", PollInterval: 200 * time.Millisecond,
		Log: slog.New(slog.DiscardHandler), Remote: &Remote{URL: rm.url, User: "rosdock", Token: token, CAFile: rm.ca},
		OnRemote: func(context.Context, Update) error { adopted.Add(1); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	rm.pushFromElsewhere(t, map[string]string{"a": "1"}, false)
	// Generous for the slow CI runner: there the push alone took about 9 seconds.
	deadline := time.Now().Add(60 * time.Second)
	for adopted.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if adopted.Load() == 0 {
		t.Fatal("the poll did not fetch")
	}
}

func TestIdentity(t *testing.T) {
	for in, want := range map[string][2]string{
		"rosdock-user":   {"rosdock-user", "rosdock-user@rosdock.invalid"},
		"api:ansible":    {"api:ansible", "api-ansible@rosdock.invalid"},
		"Jane Doe":       {"Jane Doe", "jane-doe@rosdock.invalid"},
		"<>":             {"__", "user@rosdock.invalid"},
		"a__b":           {"a__b", "a-b@rosdock.invalid"},
		"":               {"unknown", "unknown@rosdock.invalid"},
		"x\ny":           {"x y", "x-y@rosdock.invalid"},
		"Ünïcödé":        {"Ünïcödé", "n-c-d@rosdock.invalid"},
		"ÄÖÜ":            {"ÄÖÜ", "user@rosdock.invalid"},
		"rosdock-bot: x": {"rosdock-bot: x", "rosdock-bot-x@rosdock.invalid"},
	} {
		n, m := identity(in)
		if n != want[0] || m != want[1] {
			t.Errorf("identity(%q) = %q %q, want %q %q", in, n, m, want[0], want[1])
		}
	}
}

func TestCheckBranch(t *testing.T) {
	for _, ok := range []string{"main", "dev", "rosdock/main", "release-1.0"} {
		if checkBranch(ok) != nil {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", "-x", "a..b", "a b", "a//b", "/a", "a/", "x.lock", "a@{1}", "a~1", "a^", "a:b", "ä"} {
		if checkBranch(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// ReadExecutable names the files with the executable bit; Added names, for each file of a
// folder, the latest commit that added it: a file deleted and written again counts from the
// second time, a change does not count, and files elsewhere do not show (O-17).
func TestReadExecutableAndAdded(t *testing.T) {
	e := open(t, nil, "")
	ctx := context.Background()
	commit := func(edit Edit) string {
		t.Helper()
		edit.Subject = "test"
		c, err := e.repo.Commit(ctx, change(func(context.Context, *Snapshot) (Edit, error) { return edit, nil }))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c1 := commit(Edit{Write: map[string]File{"h/s/run.sh": {Data: []byte("#!/bin/sh\n"), Executable: true}, "h/s/a.txt": {Data: []byte("a")},
		"h/other/b.txt": {Data: []byte("b")}}})
	c2 := commit(Edit{Write: map[string]File{"h/s/a.txt": {Data: []byte("a2")}, "h/s/new.txt": {Data: []byte("n")}}})
	commit(Edit{Delete: []string{"h/s/new.txt"}})
	c4 := commit(Edit{Write: map[string]File{"h/s/new.txt": {Data: []byte("n2")}}})
	files, exec, problems, err := e.repo.Head().ReadExecutable(ctx, func(p string) bool { return strings.HasPrefix(p, "h/s/") }, Limits{})
	if err != nil || len(problems) != 0 || len(files) != 3 || string(files["h/s/new.txt"]) != "n2" {
		t.Fatalf("read: %v %v %v", files, problems, err)
	}
	if !exec["h/s/run.sh"] || exec["h/s/a.txt"] || exec["h/s/new.txt"] {
		t.Errorf("executable: %v", exec)
	}
	added, err := e.repo.Head().Added(ctx, "h/s")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"h/s/run.sh": c1, "h/s/a.txt": c1, "h/s/new.txt": c4}
	if len(added) != len(want) {
		t.Fatalf("added: %v", added)
	}
	for p, c := range want {
		if added[p] != c {
			t.Errorf("%s: added in %s, want %s", p, added[p], c)
		}
	}
	// At an older commit, only what it had.
	s2 := &Snapshot{g: e.repo.g, Commit: c2}
	if added, err := s2.Added(ctx, "h/s"); err != nil || added["h/s/new.txt"] != c2 || len(added) != 3 {
		t.Errorf("at c2: %v %v", added, err)
	}
	for _, bad := range []string{"../h", "h/.git", ""} {
		if _, err := e.repo.Head().Added(ctx, bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	// Limits stop before anything is read.
	inS := func(p string) bool { return strings.HasPrefix(p, "h/s/") }
	for _, lim := range []Limits{{Files: 2}, {Total: 5}} {
		if _, _, _, err := e.repo.Head().ReadExecutable(ctx, inS, lim); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%+v: %v", lim, err)
		}
	}
	if files, _, _, err := e.repo.Head().ReadExecutable(ctx, inS, Limits{Files: 3, Total: 100}); err != nil || len(files) != 3 {
		t.Errorf("within the limits: %v %v", files, err)
	}
	// Adopted: the head and its ancestors, not a commit beside them.
	head := e.repo.Status().Head
	gd := filepath.Join(e.data, "repo")
	tree := strings.TrimSpace(hostGit(t, e.data, "--git-dir", gd, "rev-parse", head+"^{tree}"))
	beside := strings.TrimSpace(runEnv(t, e.data, []string{"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@b", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@b"},
		"m", "--git-dir", gd, "commit-tree", tree))
	for c, want := range map[string]bool{head: true, c1: true, c2: true, beside: false, "": false, "x": false} {
		if ok, _ := e.repo.Adopted(ctx, c); ok != want {
			t.Errorf("adopted %q: %v, want %v", c, ok, want)
		}
	}
}

// A move takes every entry of a folder with its object and mode, and refuses a target that is
// taken, a source with nothing in it and folders inside each other (D-189).
func TestMove(t *testing.T) {
	e := open(t, nil, "")
	ctx := context.Background()
	if _, err := e.repo.Commit(ctx, change(func(context.Context, *Snapshot) (Edit, error) {
		return Edit{Write: map[string]File{
			"h/s/compose.yaml": {Data: []byte("services: {}\n")},
			"h/s/conf/run.sh":  {Data: []byte("#!/bin/sh\n"), Executable: true},
			"h/t/compose.yaml": {Data: []byte("t\n")},
			"_archive/h/t/x":   {Data: []byte("x\n")},
		}, Subject: "files"}, nil
	})); err != nil {
		t.Fatal(err)
	}
	before, err := e.repo.Head().Tree(ctx, "h/s")
	if err != nil {
		t.Fatal(err)
	}
	move := func(from, to string) error {
		_, err := e.repo.Commit(ctx, change(func(context.Context, *Snapshot) (Edit, error) {
			return Edit{Move: map[string]string{from: to}, Subject: "moved"}, nil
		}))
		return err
	}
	for _, c := range [][2]string{{"h/t", "_archive/h/t"}, {"h/none", "_archive/h/none"}, {"h", "h/s/x"}, {"h/s", "h"}, {"h/s", "h/s"}, {"h/s", "../x"}} {
		if err := move(c[0], c[1]); err == nil {
			t.Errorf("%s -> %s moved", c[0], c[1])
		}
	}
	if err := move("h/s", "_archive/h/s"); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.repo.Head().Tree(ctx, "h/s"); len(got) != 0 {
		t.Fatalf("source still there: %+v", got)
	}
	after, err := e.repo.Head().Tree(ctx, "_archive/h/s")
	if err != nil || len(after) != len(before) {
		t.Fatalf("archive %+v %v", after, err)
	}
	for i, a := range after {
		b := before[i]
		if a.Path != "_archive/"+b.Path || a.Mode != b.Mode || a.OID != b.OID {
			t.Errorf("moved %+v, was %+v", a, b)
		}
	}
	if got, _ := e.repo.Head().Tree(ctx, "h/t"); len(got) != 1 {
		t.Fatal("another stack changed")
	}
}
