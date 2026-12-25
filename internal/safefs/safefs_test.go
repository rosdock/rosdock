package safefs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// setup creates
//
//	outside/secret          a file outside the directory
//	dir/file                a regular file
//	dir/sub/inner           a regular file in a subdirectory
//	dir/link-out  -> ../outside/secret
//	dir/link-in   -> file
//	dir/linkdir   -> sub
//	dir/fifo                a named pipe
func setup(t *testing.T) (*Dir, string) {
	t.Helper()
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	dir := filepath.Join(base, "dir")
	for _, p := range []string{outside, dir, filepath.Join(dir, "sub")} {
		if err := os.Mkdir(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, c string) {
		if err := os.WriteFile(p, []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(outside, "secret"), "OUTSIDE")
	write(filepath.Join(dir, "file"), "content")
	write(filepath.Join(dir, "sub", "inner"), "inner")
	for link, target := range map[string]string{"link-out": "../outside/secret", "link-in": "file", "linkdir": "sub"} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d, dir
}

func TestReadFile(t *testing.T) {
	d, _ := setup(t)
	if b, err := d.ReadFile("file", 100); err != nil || string(b) != "content" {
		t.Fatalf("file: %q %v", b, err)
	}
	if b, err := d.ReadFile("sub/inner", 100); err != nil || string(b) != "inner" {
		t.Fatalf("sub/inner: %q %v", b, err)
	}
	if _, err := d.ReadFile("file", 3); !errors.Is(err, ErrTooLarge) {
		t.Errorf("size limit: %v", err)
	}
}

// TestEscapes tries to leave the directory or to read through links (M-FS-01).
func TestEscapes(t *testing.T) {
	d, _ := setup(t)
	bad := []string{
		"../outside/secret", "/etc/passwd", "link-out", "link-in", "linkdir/inner", "sub/../file",
		"./file", "sub//inner", "sub/", "", ".", "..", "fifo", "sub", "file\x00", `sub\inner`, "missing",
	}
	for _, name := range bad {
		b, err := d.ReadFile(name, 1<<20)
		if err == nil {
			t.Errorf("ReadFile(%q) = %q, want error", name, b)
		}
		if strings.Contains(string(b), "OUTSIDE") {
			t.Errorf("ReadFile(%q) read outside the directory", name)
		}
	}
}

func TestWriteFile(t *testing.T) {
	d, dir := setup(t)
	if err := d.WriteFile("new", []byte("x"), 0o640); err != nil {
		t.Fatal(err)
	}
	st, err := os.Lstat(filepath.Join(dir, "new"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o640 {
		t.Fatalf("mode %o, want 640", st.Mode().Perm())
	}
	if err := d.WriteFile("file", []byte("replaced"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, _ := d.ReadFile("file", 100); string(b) != "replaced" {
		t.Errorf("file = %q", b)
	}
	// No leftovers of temporary files.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".rosdock-tmp-") {
			t.Errorf("temporary file left: %s", e.Name())
		}
	}
	bad := []string{"link-out", "link-in", "linkdir/x", "../outside/new", "/tmp/x", "sub", "fifo", "missing/x"}
	for _, name := range bad {
		if err := d.WriteFile(name, []byte("EVIL"), 0o600); err == nil {
			t.Errorf("WriteFile(%q) succeeded", name)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(filepath.Dir(dir), "outside", "secret")); string(b) != "OUTSIDE" {
		t.Errorf("file outside the directory was changed: %q", b)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "outside", "new")); err == nil {
		t.Error("file created outside the directory")
	}
}

func TestAppendFile(t *testing.T) {
	d, dir := setup(t)
	for _, part := range []string{"one\n", "two\n"} {
		if err := d.AppendFile("log", []byte(part), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := d.ReadFile("log", 100); string(b) != "one\ntwo\n" {
		t.Errorf("log = %q", b)
	}
	if st, _ := os.Lstat(filepath.Join(dir, "log")); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %o, want 600", st.Mode().Perm())
	}
	bad := []string{"link-out", "link-in", "linkdir/x", "../outside/new", "/tmp/x", "sub", "fifo", "missing/x"}
	for _, name := range bad {
		if err := d.AppendFile(name, []byte("EVIL"), 0o600); err == nil {
			t.Errorf("AppendFile(%q) succeeded", name)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(filepath.Dir(dir), "outside", "secret")); string(b) != "OUTSIDE" {
		t.Errorf("file outside the directory was changed: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "file")); string(b) != "content" {
		t.Errorf("the target of link-in was changed: %q", b)
	}
}

func TestMkdir(t *testing.T) {
	d, dir := setup(t)
	if err := d.Mkdir("new", 0o700); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(filepath.Join(dir, "new")); err != nil || !st.IsDir() || st.Mode().Perm() != 0o700 {
		t.Fatalf("new: %v %v", st, err)
	}
	if err := d.Mkdir("new", 0o700); err != nil {
		t.Errorf("an existing directory: %v", err)
	}
	if err := d.Mkdir("sub", 0o700); err != nil {
		t.Errorf("sub: %v", err)
	}
	for _, name := range []string{"file", "linkdir", "link-out", "fifo", "linkdir/x", "../outside/x", "/tmp/x", "missing/x"} {
		if err := d.Mkdir(name, 0o700); err == nil {
			t.Errorf("Mkdir(%q) succeeded", name)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "outside", "x")); err == nil {
		t.Error("directory created outside")
	}
}

func TestRemove(t *testing.T) {
	d, dir := setup(t)
	for _, name := range []string{"link-out", "linkdir", "sub", "../outside/secret"} {
		if err := d.Remove(name); err == nil {
			t.Errorf("Remove(%q) succeeded", name)
		}
	}
	if err := d.Remove("file"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "file")); err == nil {
		t.Error("file still there")
	}
}

// D-189: only an empty directory goes; a link, a file, a full directory and a way outside stay.
func TestRemoveEmptyDir(t *testing.T) {
	d, dir := setup(t)
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"link-out", "linkdir", "file", "sub", "../outside", "linkdir/x"} {
		if gone, _ := d.RemoveEmptyDir(name); gone {
			t.Errorf("RemoveEmptyDir(%q) removed it", name)
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, "sub")); err != nil {
		t.Errorf("sub went: %v", err)
	}
	if gone, err := d.RemoveEmptyDir("empty"); err != nil || !gone {
		t.Fatalf("%v %v", gone, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "empty")); err == nil {
		t.Error("empty still there")
	}
}

func TestPrivateDir(t *testing.T) {
	base := t.TempDir()
	p := filepath.Join(base, "priv")
	d, err := PrivateDir(p)
	if err != nil {
		t.Fatal(err)
	}
	_ = d.Close()
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o700 {
		t.Errorf("mode %o", st.Mode().Perm())
	}
	// Existing again: fine.
	if d, err = PrivateDir(p); err != nil {
		t.Fatal(err)
	}
	_ = d.Close()

	open := filepath.Join(base, "open")
	if err := os.Mkdir(open, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := PrivateDir(open); err == nil {
		t.Error("directory readable by others accepted")
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(p, link); err != nil {
		t.Fatal(err)
	}
	if _, err := PrivateDir(link); err == nil {
		t.Error("symlink accepted")
	}
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := PrivateDir(file); err == nil {
		t.Error("file accepted")
	}
}

func FuzzCheckName(f *testing.F) {
	for _, s := range []string{"a", "a/b", "../a", "/a", "a/./b", "a//b", "a/", ".", "", "a\\b", "a\x00"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		if CheckName(name) != nil {
			return
		}
		if !filepath.IsLocal(name) || strings.Contains(name, "..") && hasDotDotElement(name) {
			t.Fatalf("CheckName(%q) accepted a non-local name", name)
		}
	})
}

func hasDotDotElement(name string) bool {
	for _, el := range strings.Split(name, "/") {
		if el == ".." {
			return true
		}
	}
	return false
}

// FuzzReadFile reads arbitrary names in a directory with links pointing outside and
// checks that nothing outside is ever read.
func FuzzReadFile(f *testing.F) {
	for _, s := range []string{"file", "link-out", "../outside/secret", "linkdir/inner", "sub/inner"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		d, _ := setup(t)
		b, err := d.ReadFile(name, 1<<20)
		if err == nil && strings.Contains(string(b), "OUTSIDE") {
			t.Fatalf("ReadFile(%q) read outside the directory", name)
		}
		if err == nil && name != "file" && name != "sub/inner" {
			t.Fatalf("ReadFile(%q) read something unexpected: %q", name, b)
		}
	})
}

// ReadDir lists names and tells links apart from files; it never goes through a link or out of
// the directory, and stops at the limit.
func TestReadDir(t *testing.T) {
	d, _ := setup(t)
	list, more, err := d.ReadDir(".", 100)
	if err != nil || more {
		t.Fatal(err, more)
	}
	got := ""
	for _, e := range list {
		got += e.Name
		if e.Dir {
			got += "/"
		}
		if e.Regular {
			got += "*"
		}
		got += " "
	}
	if got != "fifo file* link-in link-out linkdir sub/ " {
		t.Errorf("entries: %s", got)
	}
	if list, _, err := d.ReadDir("sub", 100); err != nil || len(list) != 1 || list[0].Name != "inner" {
		t.Errorf("sub: %v %v", list, err)
	}
	if _, _, err := d.ReadDir(".", 0); err == nil {
		t.Error("listed without a limit")
	}
	if list, more, err := d.ReadDir(".", 2); err != nil || !more || len(list) != 2 {
		t.Errorf("limit: %v %v %v", list, more, err)
	}
	for _, n := range []string{"linkdir", "../outside", "/etc", "file", "", "sub/..", "none"} {
		if _, _, err := d.ReadDir(n, 10); err == nil {
			t.Errorf("%q was listed", n)
		}
	}
}

// What deploying needs (prompt 5.6, D-177): owner and mode read and set without following a
// link, a checksum of any size, and the way to a name checked for links.
func TestOwnerAndSum(t *testing.T) {
	d, dir := setup(t)
	if err := d.WriteFileAs("sub/new", []byte("abc"), 0o640, -1, -1); err != nil {
		t.Fatal(err)
	}
	o, err := d.OwnerOf("sub/new")
	if err != nil || o.Mode != 0o640 || o.UID != os.Getuid() {
		t.Errorf("owner %+v, %v", o, err)
	}
	if err := d.SetOwner("sub/new", 0o600, -1, -1); err != nil {
		t.Fatal(err)
	}
	if o, _ := d.OwnerOf("sub/new"); o.Mode != 0o600 {
		t.Errorf("mode %o", o.Mode)
	}
	if err := d.SetOwner("sub/new", 0o4755, -1, -1); err == nil {
		t.Error("setuid was set")
	}
	for _, name := range []string{"link-out", "link-in", "fifo", "linkdir/inner"} {
		if err := d.SetOwner(name, 0o600, -1, -1); err == nil {
			t.Errorf("SetOwner(%s) followed a link or took a special file", name)
		}
		if _, _, err := d.Sum(name); err == nil {
			t.Errorf("Sum(%s) followed a link or took a special file", name)
		}
	}
	sum, n, err := d.Sum("sub/new")
	if err != nil || n != 3 || sum != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("sum %s %d %v", sum, n, err)
	}
	if err := d.MkdirAs("sub/deeper", 0o750, -1, -1); err != nil {
		t.Fatal(err)
	}
	if o, err := d.DirOwner("sub/deeper"); err != nil || o.Mode != 0o750 {
		t.Errorf("dir %+v %v", o, err)
	}
	if _, err := d.DirOwner("linkdir"); err == nil {
		t.Error("DirOwner followed a link")
	}
	for name, want := range map[string]bool{"sub/new": false, "linkdir": true, "linkdir/inner": true, "link-in": true,
		"sub/missing/x": false, "file/x": false} {
		if got, err := d.ThroughLink(name); err != nil || got != want {
			t.Errorf("ThroughLink(%s) = %v, %v", name, got, err)
		}
	}
	if os.Getuid() == 0 {
		if err := d.WriteFileAs("owned", []byte("x"), 0o600, 1234, 5678); err != nil {
			t.Fatal(err)
		}
		if o, _ := d.OwnerOf("owned"); o.UID != 1234 || o.GID != 5678 {
			t.Errorf("owner %+v", o)
		}
	}
	if err := d.RemoveAll("sub"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "outside", "secret")); err != nil {
		t.Errorf("RemoveAll reached outside: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "sub")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("sub is still there: %v", err)
	}
	if err := d.RemoveAll("../outside"); err == nil {
		t.Error("RemoveAll took a name outside")
	}
}

// A Dir of a subdirectory reaches nothing outside it, not through a link inside it either, and
// a link is not opened as the subdirectory.
func TestSub(t *testing.T) {
	d, dir := setup(t)
	for _, p := range []string{"a/x", "b"} {
		if err := os.MkdirAll(filepath.Join(dir, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "b", "secret"), []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../b", filepath.Join(dir, "a", "x", "up")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("b", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Sub("link"); err == nil {
		t.Error("a link was opened as a directory")
	}
	if _, err := d.Sub("missing"); err == nil {
		t.Error("a missing directory was opened")
	}
	a, err := d.Sub("a")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err := a.WriteFile("x/up/secret", []byte("new"), 0o600); err == nil {
		t.Error("written through a link")
	}
	if _, err := a.root.Stat("x/up/secret"); err == nil {
		t.Error("the root of the subdirectory reached outside it")
	}
	if err := a.MkdirAs("x/new", 0o750, -1, -1); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(dir, "a", "x", "new")); err != nil || st.Mode().Perm() != 0o750 {
		t.Errorf("mkdir: %v %v", st, err)
	}
}
