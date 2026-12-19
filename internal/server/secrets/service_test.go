package secrets

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/commitmsg"
	"github.com/rosdock/rosdock/internal/server/keys"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/store"
	"github.com/rosdock/rosdock/web"
)

const canary = "canary-value-7f3a"

// sopsPath is the sops program for the tests: ROSDOCK_TEST_SOPS, which the CI builds in the
// version of the image.
func sopsPath(t testing.TB) string {
	t.Helper()
	p := os.Getenv("ROSDOCK_TEST_SOPS")
	if p == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("ROSDOCK_TEST_SOPS is required in CI")
		}
		t.Skip("ROSDOCK_TEST_SOPS is not set")
	}
	return p
}

type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func newSops(t testing.TB, log *slog.Logger) *Sops {
	t.Helper()
	s := &Sops{Path: sopsPath(t), Home: t.TempDir(), Tmp: t.TempDir(), Log: log}
	t.Cleanup(func() {
		for _, dir := range []string{s.Home, s.Tmp} {
			if left, err := os.ReadDir(dir); err != nil || len(left) > 0 {
				t.Errorf("files left in %s: %v %v", dir, left, err)
			}
		}
	})
	return s
}

// Prompt 6.8, M-REPO-07, M-SEC-01: the names stay readable, the values do not; exactly the
// recipients can decrypt; neither value nor key is in a log, an argument or an error.
func TestSops(t *testing.T) {
	t.Parallel()
	var logs logBuffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s, ctx := newSops(t, log), context.Background()
	id, own := identity(t)
	id2, second := identity(t)
	oldID, oldR := classic(t)
	key, err := ParseKey(id)
	if err != nil {
		t.Fatal(err)
	}
	key2, _ := ParseKey(id2)
	plain := "# note " + canary + "\nDB_PASSWORD=" + canary + " x\nQ=\"" + canary + "\\n\"\nEMPTY=\nURL=postgres://u:" + canary + "@db/x?a=b#c\nJSON={\"a\":\"" + canary + "\"}\nUMLAUT=äö€\n"
	enc, err := s.Encrypt(ctx, []byte(plain), key, []string{second, own})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(enc), canary) || !strings.Contains(string(enc), "DB_PASSWORD=ENC[") {
		t.Errorf("%.300s", enc)
	}
	for name, k := range map[string]*Key{"own": key, "second": key2} {
		if got, err := s.Decrypt(ctx, enc, k); err != nil || string(got) != plain {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
	// sops opens the key once for every recipient: the place of its own one does not matter.
	list := []string{own}
	for range 4 {
		_, r := identity(t)
		list = append(list, r)
	}
	many, err := s.Encrypt(ctx, []byte(plain), key, list)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Decrypt(ctx, many, key); err != nil || string(got) != plain {
		t.Errorf("five recipients: %v", err)
	}
	// Without its key: an error that says so.
	otherID, _ := identity(t)
	other, _ := ParseKey(otherID)
	if _, err := s.Decrypt(ctx, enc, other); !errors.Is(err, ErrNoKey) {
		t.Errorf("another key: %v", err)
	}
	// Changed by somebody without the key: refused.
	if _, err := s.Decrypt(ctx, []byte(strings.Replace(string(enc), "EMPTY=", "EMPTY="+canary, 1)), key); err == nil || strings.Contains(err.Error(), canary) {
		t.Errorf("changed file: %v", err)
	}
	if _, err := s.Decrypt(ctx, []byte(strings.Replace(string(enc), "DB_PASSWORD=", "DB_PASSWORT=", 1)), key); err == nil {
		t.Error("a renamed value was accepted")
	}
	// One recipient less: a new data key, and the second one is out.
	less, err := s.Rekey(ctx, enc, key, []string{own})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Decrypt(ctx, less, key); err != nil || string(got) != plain {
		t.Errorf("after removing: %v", err)
	}
	if _, err := s.Decrypt(ctx, less, key2); !errors.Is(err, ErrNoKey) {
		t.Errorf("removed key: %v", err)
	}
	again, err := s.Rekey(ctx, less, key, []string{own, second})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Decrypt(ctx, again, key2); err != nil || string(got) != plain {
		t.Errorf("after adding: %v", err)
	}
	// Never to a classic key, never without rosdock's own.
	for name, list := range map[string][]string{"classic": {own, oldR}, "without own": {second}, "none": nil, "garbage": {own, "x"}} {
		if _, err := s.Encrypt(ctx, []byte(plain), key, list); err == nil {
			t.Errorf("encrypted: %s", name)
		}
		if _, err := s.Rekey(ctx, enc, key, list); err == nil {
			t.Errorf("rekeyed: %s", name)
		}
	}
	oldKey, _ := ParseKey(oldID)
	if _, err := s.Encrypt(ctx, []byte(plain), oldKey, []string{oldR}); err == nil {
		t.Error("encrypted with a classic key only")
	}
	// A file from before, for a classic key: readable, and afterwards only post-quantum (R-19).
	cmd := exec.Command(s.Path, "--config", "/dev/null", "encrypt", "--input-type", "dotenv", "--output-type", "dotenv", "--filename-override", "x.env", "--age", oldR) // #nosec G204 -- test
	cmd.Stdin, cmd.Env = strings.NewReader("A="+canary+"\n"), []string{"HOME=" + t.TempDir()}
	old, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	both, _ := ParseKey(oldID + "\n" + id)
	moved, err := s.Rekey(ctx, old, both, []string{own})
	if err != nil {
		t.Fatal(err)
	}
	if m, err := ReadMeta(moved); err != nil || !slices.Equal(m.Recipients, []string{own}) {
		t.Errorf("after the move: %v", err)
	}
	if got, err := s.Decrypt(ctx, moved, key); err != nil || string(got) != "A="+canary+"\n" {
		t.Errorf("after the move: %v", err)
	}
	// What sops says about a broken file quotes it; rosdock does not pass it on.
	broken := strings.Replace(string(enc), "\n", "\n"+canary+"\n", 1)
	if _, err := s.Decrypt(ctx, []byte(broken), key); err == nil || strings.Contains(err.Error(), canary) {
		t.Errorf("broken file: %v", err)
	}
	for _, secret := range []string{canary, id, id2, oldID} {
		if strings.Contains(logs.String(), secret) {
			t.Error("a value or a key is in the log")
		}
	}
	if !strings.Contains(logs.String(), "program called") {
		t.Error("the calls are not in the log at debug")
	}
	// The program is missing.
	none := &Sops{Path: "/none/sops", Home: s.Home, Tmp: s.Tmp, Log: log}
	if _, err := none.Encrypt(ctx, []byte("A=1"), key, []string{own}); !errors.Is(err, ErrMissing) {
		t.Errorf("no program: %v", err)
	}
}

// What sops gives back is what was there, also for values it treats specially.
func TestSopsRoundTrip(t *testing.T) {
	t.Parallel()
	s, ctx := newSops(t, slog.New(slog.DiscardHandler)), context.Background()
	id, own := identity(t)
	key, _ := ParseKey(id)
	for _, v := range []string{"", " lead", "trail ", "\\", "\\n", "\\\\n", "a\\nb", "a\\tb", "true", "1", "1.0", "null", "#x", "a #b", "$A", "${A:-b}", "`x`", "'q'", "\"q\"", "ENC[x]", "=", "\t", "{}", "é\u2028x"} {
		text := "A=" + v + "\nB=2\n"
		enc, err := s.Encrypt(ctx, []byte(text), key, []string{own})
		var le *LineError
		if errors.As(err, &le) {
			t.Logf("%q refused: %s", v, le.Reason)
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", v, err)
			continue
		}
		if got, err := s.Decrypt(ctx, enc, key); err != nil || string(got) != text {
			t.Errorf("%q became %q %v", v, got, err)
		}
	}
}

type fixture struct {
	t    *testing.T
	dir  string
	repo *repo.Repo
	db   *store.DB
	log  *audit.Log
	logs *logBuffer
	o    Options
}

func start(t *testing.T) *fixture {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not found")
	}
	f := &fixture{t: t, dir: filepath.Join(t.TempDir(), "data"), logs: &logBuffer{}}
	if err := os.Mkdir(f.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	ctx, cancel := context.WithCancel(context.Background())
	if f.db, err = store.Open(ctx, f.dir, log); err != nil {
		t.Fatal(err)
	}
	if f.repo, err = repo.Open(ctx, repo.Options{GitPath: git, DataDir: f.dir, Branch: "main", Log: log}); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { f.repo.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; _ = f.db.Close() })
	msgs, err := commitmsg.Load(web.Locales(), "en")
	if err != nil {
		t.Fatal(err)
	}
	f.log = audit.New(f.db, log)
	f.o = Options{Mode: ModeEncrypted, DataDir: f.dir, Repo: f.repo, DB: f.db, Audit: f.log, Msgs: msgs, Log: log,
		Sops: &Sops{Path: sopsPath(t), Home: filepath.Join(f.dir, "home"), Tmp: filepath.Join(f.dir, "tmp"), Log: log}}
	return f
}

func (f *fixture) service() *Service {
	f.t.Helper()
	s, err := New(context.Background(), f.o)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f *fixture) write(files map[string]string) {
	f.t.Helper()
	e := repo.Edit{Subject: "test", Write: map[string]repo.File{}}
	for p, c := range files {
		e.Write[p] = repo.File{Data: []byte(c)}
	}
	if _, err := f.repo.Commit(context.Background(), repo.Change{Action: "test", Author: "a", Trigger: "a",
		Build: func(context.Context, *repo.Snapshot) (repo.Edit, error) { return e, nil }}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) read(p string) string {
	f.t.Helper()
	b, err := f.repo.Head().ReadFile(context.Background(), p)
	if err != nil {
		f.t.Fatal(err)
	}
	return string(b)
}

func (f *fixture) status(s *Service) Status {
	f.t.Helper()
	st, err := s.Status(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	return st
}

// errOf is the error of an action on the recipients.
func errOf(_ Result, err error) error { return err }

func ids(list []Recipient) []string {
	out := []string{}
	for _, r := range list {
		out = append(out, r.ID)
	}
	return out
}

func files(st Status) string {
	var out []string
	for _, f := range st.Files {
		out = append(out, f.Path+":"+f.State)
	}
	return strings.Join(out, " ")
}

// ready creates and confirms the key.
func (f *fixture) ready() *Service {
	f.t.Helper()
	s, ctx := f.service(), context.Background()
	if err := s.CreateKey(ctx, "admin"); err != nil {
		f.t.Fatal(err)
	}
	if err := errOf(s.ConfirmKey(ctx, ids(f.status(s).Recipients), "admin")); err != nil {
		f.t.Fatal(err)
	}
	return s
}

// Prompt 6.8, D-152: the key comes only when somebody asks for it, nothing is encrypted before
// its backup is confirmed, and plain files are then encrypted in one commit.
func TestSetUp(t *testing.T) {
	t.Parallel()
	f, ctx := start(t), context.Background()
	f.write(map[string]string{"nas/shop/.env": "PW=" + canary + "\n", "nas/shop/compose.yaml": "x: 1\n", "nas/wiki/.env": "# nothing yet\n", "_secrets.env": "A=" + canary + "\r\n\r\nB=2"})
	s := f.service()
	if st := f.status(s); st.State != StateNone || files(st) != "_secrets.env:plain nas/shop/.env:plain" || len(st.Recipients) != 0 {
		t.Fatalf("%+v", st)
	}
	if _, err := os.Stat(filepath.Join(f.dir, KeyFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("a key without anybody asking for it")
	}
	if err := errOf(s.ConfirmKey(ctx, nil, "admin")); !errors.Is(err, ErrNotReady) {
		t.Errorf("confirm without a key: %v", err)
	}
	if err := s.CreateKey(ctx, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateKey(ctx, "admin"); !errors.Is(err, ErrExists) {
		t.Errorf("second key: %v", err)
	}
	st := f.status(s)
	if st.State != StateUnconfirmed || st.KeySource != SourceFile || len(st.Recipients) != 1 || !st.Recipients[0].Own {
		t.Fatalf("%+v", st)
	}
	if err := s.EncryptFiles(ctx, []string{"nas/shop/.env"}, "admin"); !errors.Is(err, ErrNotReady) {
		t.Errorf("encrypted before the backup: %v", err)
	}
	if err := errOf(s.ConfirmKey(ctx, []string{"x"}, "admin")); !errors.Is(err, ErrChanged) {
		t.Errorf("confirmed what was not shown: %v", err)
	}
	if err := errOf(s.ConfirmKey(ctx, ids(st.Recipients), "admin")); err != nil {
		t.Fatal(err)
	}
	if st := f.status(s); st.State != StateReady || st.Review != nil || st.Recipients[0].AddedBy != "admin" || st.Recipients[0].Added.IsZero() {
		t.Fatalf("%+v", st)
	}
	if !strings.Contains(f.read(ConfigPath), "age1pq1") || f.read(AttributesPath) != "*.env diff=sopsdiffer\n" {
		t.Errorf("%.300s", f.read(ConfigPath))
	}
	before := f.repo.Head().Commit
	for _, p := range []string{"nas/shop/compose.yaml", "nas/none/.env", "../.env"} {
		if err := s.EncryptFiles(ctx, []string{"nas/shop/.env", p}, "admin"); !errors.Is(err, ErrFile) {
			t.Errorf("%s: %v", p, err)
		}
	}
	if f.repo.Head().Commit != before {
		t.Error("a refused action left a commit")
	}
	if err := s.EncryptFiles(ctx, []string{"nas/shop/.env", "_secrets.env"}, "admin"); err != nil {
		t.Fatal(err)
	}
	if st := f.status(s); files(st) != "_secrets.env:encrypted nas/shop/.env:encrypted" {
		t.Errorf("%s", files(st))
	}
	plain, err := s.o.Sops.Decrypt(ctx, []byte(f.read("_secrets.env")), s.currentKey())
	if err != nil || string(plain) != "A="+canary+"\nB=2\n" {
		t.Errorf("%q %v", plain, err)
	}
	// A comment or a value that somebody added by hand is readable, until it is encrypted too.
	// Values that sops did not sign are refused; a comment is taken in.
	right := f.read("_secrets.env")
	f.write(map[string]string{"_secrets.env": "# OLD=" + canary + "\n" + right, "nas/off/.env": "#PW=" + canary + "\n"})
	if st := f.status(s); files(st) != "_secrets.env:partly nas/off/.env:plain nas/shop/.env:encrypted" {
		t.Errorf("%s", files(st))
	}
	if err := s.EncryptFiles(ctx, []string{"_secrets.env", "nas/off/.env"}, "admin"); err != nil {
		t.Errorf("with a comment: %v", err)
	}
	if st := f.status(s); files(st) != "_secrets.env:encrypted nas/off/.env:encrypted nas/shop/.env:encrypted" || strings.Contains(f.read("_secrets.env"), canary) {
		t.Errorf("%s", files(st))
	}
	f.write(map[string]string{"_secrets.env": "NEW=" + canary + "\n" + right})
	if err := s.EncryptFiles(ctx, []string{"_secrets.env"}, "admin"); err == nil || strings.Contains(err.Error(), canary) {
		t.Errorf("a value without a signature: %v", err)
	}
	f.write(map[string]string{"_secrets.env": right})
	// Nothing to do is no commit and no entry.
	before = f.repo.Head().Commit
	if err := s.EncryptFiles(ctx, []string{"_secrets.env"}, "admin"); err != nil || f.repo.Head().Commit != before {
		t.Errorf("again: %v", err)
	}
	// After a restart everything is as before, and nothing secret is in the log or the database.
	if st := f.status(f.service()); st.State != StateReady || len(st.Recipients) != 1 {
		t.Errorf("after a restart: %+v", st)
	}
	f.noSecrets(strings.TrimSpace(s.currentKey().Text()), canary)
	// The way of a user on their own computer, with .sops.yaml of the repository.
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, ConfigPath), []byte(f.read(ConfigPath)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "new.env"), []byte("N="+canary+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(f.o.Sops.Path, "encrypt", "new.env") // #nosec G204 -- test
	cmd.Dir, cmd.Env = work, []string{"HOME=" + work}
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	f.write(map[string]string{"nas/new/.env": string(out)})
	if st := f.status(s); !strings.Contains(files(st), "nas/new/.env:encrypted") {
		t.Errorf("a file encrypted by a user: %s", files(st))
	}
}

// noSecrets searches the log and the files of the data directory, except the key itself.
func (f *fixture) noSecrets(values ...string) {
	f.t.Helper()
	for _, v := range values {
		if strings.Contains(f.logs.String(), v) {
			f.t.Error("a secret is in the log")
		}
		for _, name := range []string{"rosdock.db", "rosdock.db-wal"} {
			if b, err := os.ReadFile(filepath.Join(f.dir, name)); err == nil && bytes.Contains(b, []byte(v)) {
				f.t.Errorf("a secret is in %s", name)
			}
		}
	}
	for _, d := range []string{"tmp", "home"} {
		left, _ := os.ReadDir(filepath.Join(f.dir, d))
		for _, e := range left {
			if e.Name() != "hooks" {
				f.t.Errorf("left in %s: %s", d, e.Name())
			}
		}
	}
}

// Prompt 6.8: with encrypted files and no key the start is aborted; the old key brings it back.
func TestKeyMissing(t *testing.T) {
	t.Parallel()
	f, ctx := start(t), context.Background()
	s := f.ready()
	f.write(map[string]string{"nas/a/.env": "A=1\n"})
	if err := s.EncryptFiles(ctx, []string{"nas/a/.env"}, "admin"); err != nil {
		t.Fatal(err)
	}
	backup := s.currentKey().Text()
	if err := os.Remove(filepath.Join(f.dir, KeyFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := New(ctx, f.o); !errors.Is(err, ErrKeyMissing) || !strings.Contains(Hint(err), KeyFile) {
		t.Fatalf("start without the key: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.dir, KeyFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Error("a new key was created")
	}
	// Another mode starts, and shows the files.
	f.o.Mode = ModeOff
	if st := f.status(f.service()); st.State != StateOff || len(st.Files) != 1 {
		t.Errorf("off: %+v", st)
	}
	if err := f.service().CreateKey(ctx, "admin"); !errors.Is(err, ErrOff) {
		t.Errorf("off: %v", err)
	}
	f.o.Mode = ModeEncrypted
	// Another key starts too, but nothing is confirmed for it, and it reads nothing.
	other, _ := identity(t)
	f.o.KeyValue = other
	if st := f.status(f.service()); st.State != StateUnconfirmed || files(st) != "nas/a/.env:unreadable" || len(st.Recipients) != 2 {
		t.Errorf("another key: %+v", st)
	}
	f.o.KeyValue = backup
	if st := f.status(f.service()); st.State != StateReady || files(st) != "nas/a/.env:encrypted" || st.KeySource != SourceVariable {
		t.Errorf("the backup: %+v", st)
	}
	// The files arrive later, from a remote: no new key either.
	f.o.KeyValue = ""
	late := &Service{o: f.o}
	late.o.Now = s.o.Now
	if err := late.CreateKey(ctx, "admin"); !errors.Is(err, ErrKeyMissing) {
		t.Errorf("files of a remote: %v", err)
	}
	if st := f.status(late); st.State != StateKeyMissing {
		t.Errorf("%+v", st)
	}
}

// Prompt 6.8: a second key, for emergencies; every file is encrypted again, in one commit.
func TestRecipients(t *testing.T) {
	t.Parallel()
	f, ctx := start(t), context.Background()
	s := f.ready()
	f.write(map[string]string{"nas/a/.env": "A=1\n", "nas/b/.env": "B=1\n", "nas/plain/.env": "C=1\n"})
	if err := s.EncryptFiles(ctx, []string{"nas/a/.env", "nas/b/.env"}, "admin"); err != nil {
		t.Fatal(err)
	}
	id, r := identity(t)
	_, old := classic(t)
	for name, c := range map[string]struct {
		name, key string
		want      error
	}{
		"classic": {"x", old, ErrClassic}, "garbage": {"x", "x", ErrRecipient}, "private": {"x", id, ErrRecipient}, "no name": {" ", r, ErrName},
		"long name": {strings.Repeat("ä", MaxNameRunes+1), r, ErrName}, "line in name": {"a\nb", r, ErrName}, "own": {"x", s.currentKey().Own(), ErrDuplicate},
	} {
		if err := errOf(s.AddRecipient(ctx, c.name, c.key, "admin")); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := errOf(s.AddRecipient(ctx, " Emergency ", r+"\n", "admin")); err != nil {
		t.Fatal(err)
	}
	st := f.status(s)
	if len(st.Recipients) != 2 || st.Recipients[1].Name != "Emergency" || st.Recipients[1].Own || st.Review != nil || files(st) != "nas/a/.env:encrypted nas/b/.env:encrypted nas/plain/.env:plain" {
		t.Fatalf("%+v", st)
	}
	emergency, _ := ParseKey(id)
	if got, err := s.o.Sops.Decrypt(ctx, []byte(f.read("nas/a/.env")), emergency); err != nil || string(got) != "A=1\n" {
		t.Errorf("emergency key: %v", err)
	}
	if err := errOf(s.AddRecipient(ctx, "emergency", r, "admin")); !errors.Is(err, ErrDuplicate) {
		t.Errorf("twice: %v", err)
	}
	own := st.Recipients[0].ID
	if err := errOf(s.RemoveRecipient(ctx, own, "admin")); !errors.Is(err, ErrOwn) {
		t.Errorf("own key removed: %v", err)
	}
	if err := errOf(s.RemoveRecipient(ctx, "x", "admin")); !errors.Is(err, ErrUnknown) {
		t.Errorf("unknown: %v", err)
	}
	if err := errOf(s.RemoveRecipient(ctx, st.Recipients[1].ID, "admin")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.o.Sops.Decrypt(ctx, []byte(f.read("nas/a/.env")), emergency); !errors.Is(err, ErrNoKey) {
		t.Errorf("removed key: %v", err)
	}
	if got, _ := ParseConfig([]byte(f.read(ConfigPath))); len(got) != 1 {
		t.Errorf("%d keys in .sops.yaml", len(got))
	}
}

// remote lets a change look as if it came from the Git remote.
func (f *fixture) remote(s *Service, files map[string]string) {
	f.t.Helper()
	from := f.repo.Head().Commit
	f.write(files)
	u := repo.Update{From: from, To: f.repo.Head()}
	for p := range files {
		u.Changes = append(u.Changes, repo.Diff{Path: p})
	}
	if err := s.OnRemote(context.Background(), u); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) audited(code string) int {
	f.t.Helper()
	var n int
	if err := f.db.Read().QueryRow(`SELECT count(*) FROM audit WHERE code = ?`, code).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// M-REPO-04, D-2: a key that comes with a change of .sops.yaml gets nothing until a person
// accepts it; rejecting writes the accepted ones back.
func TestRemoteRecipients(t *testing.T) {
	t.Parallel()
	f, ctx := start(t), context.Background()
	s := f.ready()
	_, evil := identity(t)
	own := s.currentKey().Own()
	bad, err := RenderConfig([]byte(f.read(ConfigPath)), []string{own, evil})
	if err != nil {
		t.Fatal(err)
	}
	f.remote(s, map[string]string{ConfigPath: string(bad), "nas/a/.env": "A=1\n"})
	if f.audited(audit.SecretsRecipientsPending) != 1 || f.audited(audit.SecretsFilePlain) != 1 || !s.Pending(ctx) {
		t.Error("the change was not noted")
	}
	st := f.status(s)
	if st.Review == nil || len(st.Review.Added) != 1 || st.Review.Added[0].ID != ID(evil) || len(st.Review.Removed) != 0 || len(st.Recipients) != 1 {
		t.Fatalf("%+v", st)
	}
	// Encrypting uses the accepted key only.
	if err := s.EncryptFiles(ctx, []string{"nas/a/.env"}, "admin"); err != nil {
		t.Fatal(err)
	}
	if m, err := ReadMeta([]byte(f.read("nas/a/.env"))); err != nil || !slices.Equal(m.Recipients, []string{own}) {
		t.Errorf("encrypted for %d keys: %v", len(m.Recipients), err)
	}
	// Another change of the keys would hide this one.
	_, second := identity(t)
	if err := errOf(s.AddRecipient(ctx, "x", second, "admin")); !errors.Is(err, ErrUndecided) {
		t.Errorf("added over an open change: %v", err)
	}
	for _, shown := range [][]string{nil, {ID(own)}, {ID(evil), ID(own)}} {
		if err := errOf(s.Decide(ctx, true, shown, "admin")); !errors.Is(err, ErrChanged) {
			t.Errorf("accepted unseen: %v", err)
		}
	}
	if err := errOf(s.Decide(ctx, false, []string{ID(evil)}, "admin")); err != nil {
		t.Fatal(err)
	}
	if got, _ := ParseConfig([]byte(f.read(ConfigPath))); !slices.Equal(got, []string{own}) || s.Pending(ctx) {
		t.Error("rejecting did not write the accepted keys back")
	}
	// Accepting: the files follow.
	f.remote(s, map[string]string{ConfigPath: string(bad)})
	if err := errOf(s.Decide(ctx, true, []string{ID(evil)}, "admin")); err != nil {
		t.Fatal(err)
	}
	if m, _ := ReadMeta([]byte(f.read("nas/a/.env"))); len(m.Recipients) != 2 || s.Pending(ctx) || len(f.status(s).Recipients) != 2 {
		t.Error("the accepted key does not read the files")
	}
	// Never accepted: rosdock's own key left out, a classic key, something other than age.
	without, _ := RenderConfig(nil, []string{evil})
	f.remote(s, map[string]string{ConfigPath: string(without)})
	if err := errOf(s.Decide(ctx, true, []string{ID(own)}, "admin")); !errors.Is(err, ErrOwn) {
		t.Errorf("own key left out: %v", err)
	}
	_, old := classic(t)
	weak, _ := RenderConfig(nil, []string{own, evil, old})
	f.remote(s, map[string]string{ConfigPath: string(weak)})
	if st := f.status(s); !st.Review.Added[0].Refused {
		t.Errorf("%+v", st.Review)
	}
	if err := errOf(s.Decide(ctx, true, []string{ID(old)}, "admin")); !errors.Is(err, ErrClassic) {
		t.Errorf("classic key: %v", err)
	}
	f.remote(s, map[string]string{ConfigPath: "creation_rules: [{kms: 'arn:aws:kms:x'}]\n"})
	if st := f.status(s); st.Review == nil || st.Review.Problem != "foreign" {
		t.Errorf("%+v", st.Review)
	}
	var fe *FileError
	if err := errOf(s.Decide(ctx, false, nil, "admin")); !errors.As(err, &fe) || fe.Path != ConfigPath {
		t.Errorf("foreign file: %v", err)
	}
	// A settings file of sops elsewhere would replace the checked one for whoever runs sops
	// there: it is recorded and shown.
	f.remote(s, map[string]string{"nas/shop/.sops.yaml": "creation_rules: [{unencrypted_regex: '.*'}]\n", "nas/.SOPS.yml": "x: 1\n"})
	if n := f.audited(audit.SecretsConfigStray); n != 1 {
		t.Errorf("%d entries for the stray settings", n)
	}
	if st := f.status(s); !slices.Equal(st.StrayConfigs, []string{"nas/.SOPS.yml", "nas/shop/.sops.yaml"}) {
		t.Errorf("%q", st.StrayConfigs)
	}
	// Encrypting goes on, with the accepted keys.
	f.write(map[string]string{"nas/b/.env": "B=1\n"})
	if err := s.EncryptFiles(ctx, []string{"nas/b/.env"}, "admin"); err != nil {
		t.Errorf("with a foreign .sops.yaml: %v", err)
	}
}

// Setting rosdock up again with the same repository: the keys of .sops.yaml are shown and taken
// over by the person who confirms, and never silently.
func TestSetUpAgain(t *testing.T) {
	t.Parallel()
	f, ctx := start(t), context.Background()
	id, own := identity(t)
	_, second := identity(t)
	conf, _ := RenderConfig(nil, []string{own, second})
	f.write(map[string]string{ConfigPath: string(conf)})
	if err := keys.Create(f.dir, KeyFile, []byte(id+"\n")); err != nil {
		t.Fatal(err)
	}
	s := f.service()
	st := f.status(s)
	if st.State != StateUnconfirmed || len(st.Recipients) != 2 || s.Pending(ctx) {
		t.Fatalf("%+v", st)
	}
	before := f.repo.Head().Commit
	if err := errOf(s.ConfirmKey(ctx, ids(st.Recipients)[:1], "admin")); !errors.Is(err, ErrChanged) {
		t.Errorf("a key that was not shown: %v", err)
	}
	if err := errOf(s.ConfirmKey(ctx, ids(st.Recipients), "admin")); err != nil {
		t.Fatal(err)
	}
	if st := f.status(s); st.State != StateReady || len(st.Recipients) != 2 || st.Review != nil {
		t.Errorf("%+v", st)
	}
	if f.read(ConfigPath) != string(conf) || f.repo.Head().Commit == before {
		t.Error("only .gitattributes should be new")
	}
}

// sopsLines splits an encrypted file into its values and comments and the lines of sops.
func sopsLines(text string) (body, meta []string) {
	for line := range strings.Lines(text) {
		if strings.HasPrefix(line, "sops_") {
			meta = append(meta, line)
		} else {
			body = append(body, line)
		}
	}
	return body, meta
}

// D-154: somebody who can write to the Git remote changes the lines of sops, which its checksum
// does not cover, so that encrypting again would write the values readable. No action of a
// person brings a value readable into the repository, and the file is named as not encrypted
// again.
func TestTampered(t *testing.T) {
	t.Parallel()
	f, ctx := start(t), context.Background()
	s := f.ready()
	own := s.currentKey().Own()
	f.write(map[string]string{"nas/shop/.env": "# database\nDB_PASSWORD=" + canary + "1\nAPI=" + canary + "2\n"})
	if err := s.EncryptFiles(ctx, []string{"nas/shop/.env"}, "admin"); err != nil {
		t.Fatal(err)
	}
	right := f.read("nas/shop/.env")
	body, meta := sopsLines(right)
	comment := body[0] // the encrypted "# database"
	if !strings.HasPrefix(comment, "#ENC[AES256_GCM,") {
		t.Fatalf("%q", comment)
	}
	_, evil := identity(t)
	conf, _ := RenderConfig([]byte(f.read(ConfigPath)), []string{own, evil})
	// The attack of the review: an encrypted comment before every value, a rule that leaves
	// comments readable when encrypting again, one readable comment, a recipient of its own.
	var attacked strings.Builder
	attacked.WriteString("#ENC[x\n")
	for _, line := range body[1:] {
		attacked.WriteString(comment + line)
	}
	for _, line := range meta {
		attacked.WriteString(strings.Replace(line, "sops_unencrypted_suffix=_unencrypted", "sops_unencrypted_comment_regex=^([^E]|E[^N])", 1))
	}
	attacked.WriteString("sops_age__list_1__map_enc=x\nsops_age__list_1__map_recipient=" + evil + "\n")
	// The same without a rule: the lines that sops writes, and a recipient of its own.
	var quiet strings.Builder
	quiet.WriteString("#ENC[x\n")
	for _, line := range body[1:] {
		quiet.WriteString(comment + line)
	}
	for _, line := range meta {
		quiet.WriteString(line)
	}
	quiet.WriteString("sops_age__list_1__map_enc=x\nsops_age__list_1__map_recipient=" + evil + "\n")

	for name, text := range map[string]string{"rule": attacked.String(), "lines": quiet.String()} {
		t.Run(name, func(t *testing.T) {
			f.remote(s, map[string]string{ConfigPath: string(conf), "nas/shop/.env": text})
			st := f.status(s)
			if len(st.Files) != 1 || !st.Files[0].Readable {
				t.Errorf("%+v", st.Files)
			}
			for _, accept := range []bool{false, true} {
				if accept {
					f.remote(s, map[string]string{ConfigPath: string(conf), "nas/shop/.env": text})
				}
				res, err := s.Decide(ctx, accept, []string{ID(evil)}, "admin")
				if err != nil {
					t.Fatalf("accept %v: %v", accept, err)
				}
				got := f.read("nas/shop/.env")
				if strings.Contains(got, canary) {
					t.Fatalf("accept %v: a value is readable:\n%s", accept, got)
				}
				if m, err := ReadMeta([]byte(got)); got == text && (len(res.Skipped) != 1 || res.Skipped[0] != "nas/shop/.env") ||
					got != text && (err != nil || m.Plain || len(res.Skipped) != 0) {
					t.Errorf("accept %v: skipped %v, %+v %v", accept, res.Skipped, m, err)
				}
				if accept {
					if _, err := s.RemoveRecipient(ctx, ID(evil), "admin"); err != nil {
						t.Fatal(err)
					}
				}
			}
			// Adding and removing a key take the same way.
			if f.read("nas/shop/.env") != text {
				f.write(map[string]string{"nas/shop/.env": text})
			}
			_, second := identity(t)
			res, err := s.AddRecipient(ctx, "laptop", second, "admin")
			if err != nil || strings.Contains(f.read("nas/shop/.env"), canary) {
				t.Fatalf("add: %v", err)
			}
			if f.read("nas/shop/.env") == text && len(res.Skipped) != 1 {
				t.Errorf("add: %v", res.Skipped)
			}
			if _, err := s.RemoveRecipient(ctx, ID(second), "admin"); err != nil || strings.Contains(f.read("nas/shop/.env"), canary) {
				t.Fatalf("remove: %v", err)
			}
			f.write(map[string]string{"nas/shop/.env": right})
		})
	}
	if f.audited(audit.SecretsFilePlain) < 2 {
		t.Error("the readable values from the remote were not noted")
	}
}

// D-154: removing a key gives every file a new data key, also one whose lines name only the
// others already; the old data key is in the history of Git.
func TestRemoveRenews(t *testing.T) {
	t.Parallel()
	f, ctx := start(t), context.Background()
	s := f.ready()
	f.write(map[string]string{"nas/a/.env": "A=" + canary + "\n"})
	if err := s.EncryptFiles(ctx, []string{"nas/a/.env"}, "admin"); err != nil {
		t.Fatal(err)
	}
	_, laptop := identity(t)
	if _, err := s.AddRecipient(ctx, "Laptop", laptop, "admin"); err != nil {
		t.Fatal(err)
	}
	// On a computer: the laptop's lines taken out of the file, the data key kept.
	body, meta := sopsLines(f.read("nas/a/.env"))
	var n string
	for _, line := range meta {
		if strings.HasSuffix(strings.TrimSpace(line), "="+laptop) {
			n = strings.TrimPrefix(line[:strings.Index(line, "__map_")], "sops_age__list_")
		}
	}
	if n == "" {
		t.Fatal("the laptop is not in the file")
	}
	var stripped strings.Builder
	for _, line := range body {
		stripped.WriteString(line)
	}
	for _, line := range meta {
		switch {
		case strings.HasPrefix(line, "sops_age__list_"+n+"__"):
		case strings.HasPrefix(line, "sops_age__list_"):
			stripped.WriteString("sops_age__list_0__" + line[strings.Index(line, "__map_")+2:])
		default:
			stripped.WriteString(line)
		}
	}
	f.write(map[string]string{"nas/a/.env": stripped.String()})
	if got, err := s.o.Sops.Decrypt(ctx, []byte(stripped.String()), s.currentKey()); err != nil || string(got) != "A="+canary+"\n" {
		t.Fatalf("the changed file: %v", err)
	}
	if st := f.status(s); files(st) != "nas/a/.env:outdated" {
		t.Fatalf("%s", files(st))
	}
	res, err := s.RemoveRecipient(ctx, ID(laptop), "admin")
	if err != nil || len(res.Skipped) != 0 {
		t.Fatalf("%v %v", res, err)
	}
	if f.read("nas/a/.env") == stripped.String() {
		t.Error("the file kept its data key")
	}
	if st := f.status(s); files(st) != "nas/a/.env:encrypted" {
		t.Errorf("%s", files(st))
	}
}

// What rosdock cannot read is shown, and named after an action, never left out.
func TestSkipped(t *testing.T) {
	t.Parallel()
	f, ctx := start(t), context.Background()
	s := f.ready()
	_, other := identity(t)
	foreign, err := s.o.Sops.Encrypt(ctx, []byte("B=1\n"), s.currentKey(), []string{s.currentKey().Own()})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(s.o.Sops.Path, "--config", "/dev/null", "encrypt", "--input-type", "dotenv", "--output-type", "dotenv", "--filename-override", "x.env", "--age", other) // #nosec G204 -- test
	cmd.Stdin, cmd.Env = strings.NewReader("C=1\n"), []string{"HOME=" + t.TempDir()}
	unreadable, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	f.write(map[string]string{
		"nas/half/.env":    "PW=" + canary + "\nsops_x=1\n",
		"nas/foreign/.env": strings.Replace(string(foreign), "sops_unencrypted_suffix=_unencrypted", "sops_encrypted_suffix=_x", 1),
		"nas/other/.env":   string(unreadable),
	})
	want := "nas/foreign/.env:foreign nas/half/.env:foreign nas/other/.env:unreadable"
	st := f.status(s)
	if files(st) != want {
		t.Errorf("%s", files(st))
	}
	for _, file := range st.Files {
		if file.Readable != (file.Path == "nas/half/.env") {
			t.Errorf("%+v", file)
		}
	}
	_, laptop := identity(t)
	res, err := s.AddRecipient(ctx, "Laptop", laptop, "admin")
	if err != nil || strings.Join(res.Skipped, " ") != "nas/foreign/.env nas/half/.env nas/other/.env" {
		t.Errorf("%v %v", res, err)
	}
	if res, err := s.RemoveRecipient(ctx, ID(laptop), "admin"); err != nil || len(res.Skipped) != 3 {
		t.Errorf("%v %v", res, err)
	}
}
