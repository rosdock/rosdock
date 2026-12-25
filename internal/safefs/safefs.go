// Package safefs gives access to the files of one directory through os.Root (prompt 5.6,
// threat model M-FS-01).
//
// A name can never leave the directory: no "..", no absolute paths, and no symlinks at
// all, not even ones that point inside the directory. Only regular files are read or
// written, reads have a size limit, and writes replace a file atomically.
package safefs

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
)

// ErrName is wrapped by errors for names that are not allowed.
var ErrName = errors.New("name not allowed")

// ErrNotRegular is wrapped by errors for anything other than a regular file or directory,
// in particular symlinks and device files.
var ErrNotRegular = errors.New("not a regular file")

// ErrTooLarge is wrapped by errors for files above the size limit.
var ErrTooLarge = errors.New("file too large")

// Dir is an open directory. All names are relative to it and use "/" as separator.
type Dir struct {
	root *os.Root
}

// Open opens the directory dir.
func Open(dir string) (*Dir, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &Dir{root: r}, nil
}

// PrivateDir creates dir with mode 0700, or checks an existing one: it must be a real
// directory (not a symlink), belong to the current user and grant nothing to group or
// others. It then opens it.
func PrivateDir(dir string) (*Dir, error) {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s: %w: expected a directory", dir, ErrNotRegular)
	}
	if st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s: group or others have access (mode %o); expected 0700", dir, st.Mode().Perm())
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok && int(sys.Uid) != os.Getuid() {
		return nil, fmt.Errorf("%s: belongs to uid %d, not to this process (uid %d)", dir, sys.Uid, os.Getuid())
	}
	d, err := Open(dir)
	if err != nil {
		return nil, err
	}
	// The directory could have been replaced between Lstat and Open.
	st2, err := d.root.Stat(".")
	if err != nil || !os.SameFile(st, st2) {
		_ = d.Close()
		return nil, fmt.Errorf("%s: changed while opening", dir)
	}
	return d, nil
}

// Close closes the directory.
func (d *Dir) Close() error {
	return d.root.Close()
}

// CheckName checks that name is a clean, relative path inside the directory: not empty,
// no "." or ".." elements, no leading or trailing "/", no doubled "/", no NUL byte, no
// backslash.
func CheckName(name string) error {
	switch {
	case name == "", name == ".":
		return fmt.Errorf("%w: empty", ErrName)
	case strings.ContainsAny(name, "\x00\\"):
		return fmt.Errorf("%w: contains NUL or backslash", ErrName)
	case path.IsAbs(name):
		return fmt.Errorf("%w: absolute", ErrName)
	case path.Clean(name) != name:
		return fmt.Errorf("%w: not clean", ErrName)
	}
	for _, el := range strings.Split(name, "/") {
		if el == ".." || el == "." || el == "" {
			return fmt.Errorf("%w: contains %q", ErrName, el)
		}
	}
	return nil
}

// checkParents checks that every directory on the way to name is a real directory.
func (d *Dir) checkParents(name string) error {
	parts := strings.Split(name, "/")
	for i := 1; i < len(parts); i++ {
		p := strings.Join(parts[:i], "/")
		st, err := d.root.Lstat(p)
		if err != nil {
			return err
		}
		if !st.IsDir() {
			return fmt.Errorf("%s: %w: expected a directory", p, ErrNotRegular)
		}
	}
	return nil
}

// lstatRegular returns the file info of name and checks that it is a regular file.
func (d *Dir) lstatRegular(name string) (fs.FileInfo, error) {
	if err := CheckName(name); err != nil {
		return nil, err
	}
	if err := d.checkParents(name); err != nil {
		return nil, err
	}
	st, err := d.root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %w", name, ErrNotRegular)
	}
	return st, nil
}

// Stat returns the file info of the regular file name.
func (d *Dir) Stat(name string) (fs.FileInfo, error) {
	return d.lstatRegular(name)
}

// ReadFile reads the regular file name, which may be at most maxBytes long.
func (d *Dir) ReadFile(name string, maxBytes int64) ([]byte, error) {
	st, err := d.lstatRegular(name)
	if err != nil {
		return nil, err
	}
	if st.Size() > maxBytes {
		return nil, fmt.Errorf("%s: %w (%d bytes, limit %d)", name, ErrTooLarge, st.Size(), maxBytes)
	}
	f, err := d.root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// The file that was opened must be the one that was checked.
	st2, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(st, st2) || !st2.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: changed while opening", name)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > maxBytes {
		return nil, fmt.Errorf("%s: %w (limit %d)", name, ErrTooLarge, maxBytes)
	}
	return b, nil
}

// WriteFile writes data to name with mode perm, atomically: it writes a temporary file in
// the same directory and renames it. An existing name must be a regular file; it is
// replaced, not written through.
func (d *Dir) WriteFile(name string, data []byte, perm fs.FileMode) error {
	return d.writeFile(name, data, perm, -1, -1)
}

func (d *Dir) writeFile(name string, data []byte, perm fs.FileMode, uid, gid int) error {
	if err := CheckName(name); err != nil {
		return err
	}
	if err := d.checkParents(name); err != nil {
		return err
	}
	if st, err := d.root.Lstat(name); err == nil && !st.Mode().IsRegular() {
		return fmt.Errorf("%s: %w", name, ErrNotRegular)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return err
	}
	tmp := path.Join(path.Dir(name), ".rosdock-tmp-"+hex.EncodeToString(rnd[:]))
	f, err := d.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
			_ = d.root.Remove(tmp)
		}
	}()
	// The umask must not change the mode.
	if err := f.Chmod(perm); err != nil {
		return err
	}
	if uid >= 0 || gid >= 0 {
		if err := f.Chown(uid, gid); err != nil {
			return err
		}
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := d.root.Rename(tmp, name); err != nil {
		return err
	}
	ok = true
	return nil
}

// AppendFile appends data to the regular file name, creating it with mode perm if it does
// not exist, and syncs it. Unlike WriteFile it is not atomic: a crash can leave the end of
// data out, so a reader of an appended file must cope with an incomplete last line.
func (d *Dir) AppendFile(name string, data []byte, perm fs.FileMode) error {
	if err := CheckName(name); err != nil {
		return err
	}
	if err := d.checkParents(name); err != nil {
		return err
	}
	st, err := d.root.Lstat(name)
	exists := err == nil
	switch {
	case exists && !st.Mode().IsRegular():
		return fmt.Errorf("%s: %w", name, ErrNotRegular)
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return err
	}
	flags := os.O_WRONLY | os.O_APPEND
	if !exists {
		flags |= os.O_CREATE | os.O_EXCL
	}
	f, err := d.root.OpenFile(name, flags, perm)
	if err != nil {
		return err
	}
	defer f.Close()
	// The file that was opened must be the one that was checked.
	st2, err := f.Stat()
	if err != nil {
		return err
	}
	if !st2.Mode().IsRegular() || (exists && !os.SameFile(st, st2)) {
		return fmt.Errorf("%s: changed while opening", name)
	}
	if !exists {
		if err := f.Chmod(perm); err != nil { // the umask must not change the mode
			return err
		}
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return f.Close()
}

// Mkdir creates the directory name with mode perm, or checks that it is a real directory if
// it exists already.
func (d *Dir) Mkdir(name string, perm fs.FileMode) error {
	if err := CheckName(name); err != nil {
		return err
	}
	if err := d.checkParents(name); err != nil {
		return err
	}
	err := d.root.Mkdir(name, perm)
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	st, err2 := d.root.Lstat(name)
	if err2 != nil {
		return err2
	}
	if !st.IsDir() {
		return fmt.Errorf("%s: %w: expected a directory", name, ErrNotRegular)
	}
	if err == nil {
		return d.root.Chmod(name, perm) // the umask must not change the mode
	}
	return nil
}

// Remove removes the regular file name. Symlinks and directories are refused.
func (d *Dir) Remove(name string) error {
	if _, err := d.lstatRegular(name); err != nil {
		return err
	}
	return d.root.Remove(name)
}

// Entry is one entry of a directory. Symlinks, devices and sockets are neither Dir nor Regular.
type Entry struct {
	Name    string
	Dir     bool
	Regular bool
}

// ReadDir lists the directory name ("." for the top) in the order of the names, at most max
// entries; more reports that there are others. Like every other access it follows no symlink.
func (d *Dir) ReadDir(name string, max int) (entries []Entry, more bool, err error) {
	if max < 1 {
		return nil, false, errors.New("safefs: a directory is only listed with a limit")
	}
	if name != "." {
		if err := CheckName(name); err != nil {
			return nil, false, err
		}
		if err := d.checkParents(name + "/x"); err != nil { // name itself is a real directory too
			return nil, false, err
		}
	}
	f, err := d.root.Open(name)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	list, err := f.ReadDir(max + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false, err
	}
	if len(list) > max {
		list, more = list[:max], true
	}
	for _, e := range list {
		entries = append(entries, Entry{Name: e.Name(), Dir: e.IsDir(), Regular: e.Type().IsRegular()})
	}
	slices.SortFunc(entries, func(a, b Entry) int { return strings.Compare(a.Name, b.Name) })
	return entries, more, nil
}

// Owner is the owner and the mode of a file or directory.
type Owner struct {
	UID, GID int
	Mode     fs.FileMode // the permission bits
}

// ownerOf reads the owner of a file info; -1 where the system does not tell.
func ownerOf(st fs.FileInfo) Owner {
	o := Owner{UID: -1, GID: -1, Mode: st.Mode().Perm()}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		o.UID, o.GID = int(sys.Uid), int(sys.Gid)
	}
	return o
}

// OwnerOf returns the owner and mode of the regular file name.
func (d *Dir) OwnerOf(name string) (Owner, error) {
	st, err := d.lstatRegular(name)
	if err != nil {
		return Owner{}, err
	}
	return ownerOf(st), nil
}

// DirOwner returns the owner and mode of the directory name ("." for the top).
func (d *Dir) DirOwner(name string) (Owner, error) {
	if name != "." {
		if err := CheckName(name); err != nil {
			return Owner{}, err
		}
		if err := d.checkParents(name + "/x"); err != nil {
			return Owner{}, err
		}
	}
	st, err := d.root.Lstat(name)
	if err != nil {
		return Owner{}, err
	}
	if !st.IsDir() {
		return Owner{}, fmt.Errorf("%s: %w: expected a directory", name, ErrNotRegular)
	}
	return ownerOf(st), nil
}

// WriteFileAs writes like WriteFile and gives the new file the owner uid:gid before it takes
// the place of name; -1 keeps the owner of the writing process.
func (d *Dir) WriteFileAs(name string, data []byte, perm fs.FileMode, uid, gid int) error {
	return d.writeFile(name, data, perm, uid, gid)
}

// MkdirAs creates the directory name like Mkdir and gives a new one the owner uid:gid; an
// existing directory keeps its owner.
func (d *Dir) MkdirAs(name string, perm fs.FileMode, uid, gid int) error {
	if err := CheckName(name); err != nil {
		return err
	}
	if err := d.checkParents(name); err != nil {
		return err
	}
	err := d.root.Mkdir(name, perm)
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	st, err2 := d.root.Lstat(name)
	if err2 != nil {
		return err2
	}
	if !st.IsDir() {
		return fmt.Errorf("%s: %w: expected a directory", name, ErrNotRegular)
	}
	if err != nil {
		return nil // it was there
	}
	// Mode and owner go to the opened directory, never through a link that replaced it.
	f, err := d.root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if fst, err := f.Stat(); err != nil || !os.SameFile(st, fst) {
		return fmt.Errorf("%s: changed while creating", name)
	}
	if err := f.Chmod(perm); err != nil {
		return err
	}
	if uid >= 0 || gid >= 0 {
		return f.Chown(uid, gid)
	}
	return nil
}

// Sub opens the directory name as a Dir of its own: no name in it can reach anything outside,
// not even through a link that is swapped in later. name and the way to it must be real
// directories.
func (d *Dir) Sub(name string) (*Dir, error) {
	if err := CheckName(name); err != nil {
		return nil, err
	}
	if err := d.checkParents(name); err != nil {
		return nil, err
	}
	st, err := d.root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s: %w: expected a directory", name, ErrNotRegular)
	}
	r, err := d.root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	sub := &Dir{root: r}
	// The directory could have been replaced by a link between Lstat and OpenRoot.
	if st2, err := r.Stat("."); err != nil || !os.SameFile(st, st2) {
		_ = sub.Close()
		return nil, fmt.Errorf("%s: changed while opening", name)
	}
	return sub, nil
}

// SetOwner sets the mode and the owner of the regular file name; a mode of 0 and an id of -1
// keep what the file has. Only permission bits are set, never setuid, setgid or sticky.
func (d *Dir) SetOwner(name string, mode fs.FileMode, uid, gid int) error {
	if mode&^fs.ModePerm != 0 {
		return fmt.Errorf("%s: only permission bits can be set", name)
	}
	if _, err := d.lstatRegular(name); err != nil {
		return err
	}
	f, err := d.root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s: %w", name, ErrNotRegular)
	}
	if mode != 0 {
		if err := f.Chmod(mode); err != nil {
			return err
		}
	}
	if uid >= 0 || gid >= 0 {
		if err := f.Chown(uid, gid); err != nil {
			return err
		}
	}
	return nil
}

// Sum returns the SHA-256 of the regular file name, in hex, and its size, whatever its size.
func (d *Dir) Sum(name string) (string, int64, error) {
	st, err := d.lstatRegular(name)
	if err != nil {
		return "", 0, err
	}
	f, err := d.root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	st2, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	if !os.SameFile(st, st2) || !st2.Mode().IsRegular() {
		return "", 0, fmt.Errorf("%s: changed while opening", name)
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// RemoveEmptyDir removes the directory name if nothing is in it; removed reports whether it did.
// A directory with an entry, a link or a file is left as it is.
func (d *Dir) RemoveEmptyDir(name string) (removed bool, err error) {
	if err := CheckName(name); err != nil {
		return false, err
	}
	if err := d.checkParents(name); err != nil {
		return false, err
	}
	st, err := d.root.Lstat(name)
	if err != nil {
		return false, err
	}
	if !st.IsDir() {
		return false, fmt.Errorf("%s: %w: expected a directory", name, ErrNotRegular)
	}
	if entries, more, err := d.ReadDir(name, 1); err != nil || len(entries) > 0 || more {
		return false, err
	}
	if err := d.root.Remove(name); err != nil {
		return false, err
	}
	return true, nil
}

// RemoveAll removes the directory name and everything in it. Links inside are removed, not
// followed.
func (d *Dir) RemoveAll(name string) error {
	if err := CheckName(name); err != nil {
		return err
	}
	return d.root.RemoveAll(name)
}

// ThroughLink reports whether the way to name, or name itself, is a symbolic link. A name that
// does not exist, or that lies below a file, leads through no link as far as it goes; whether
// it is a file or a directory is for the caller to check.
func (d *Dir) ThroughLink(name string) (bool, error) {
	if err := CheckName(name); err != nil {
		return false, err
	}
	parts := strings.Split(name, "/")
	for i := 1; i <= len(parts); i++ {
		st, err := d.root.Lstat(strings.Join(parts[:i], "/"))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return false, nil
		case err != nil:
			return false, err
		case st.Mode()&fs.ModeSymlink != 0:
			return true, nil
		case i < len(parts) && !st.IsDir():
			return false, nil // nothing can be below a file
		}
	}
	return false, nil
}
