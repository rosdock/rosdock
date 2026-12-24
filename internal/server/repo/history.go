package repo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Reading the history of a folder for the editor (prompt 6.5, D-188): the files below it, the
// commits that changed it, the changes of one commit and the files that were deleted. All of it
// only reads Git objects; Draft writes objects that no ref names.

// ValidPath reports whether p is a path that rosdock reads and writes in the repository.
func ValidPath(p string) bool {
	return checkPath(p) == nil
}

// ValidOID reports whether s is the full name of an object.
func ValidOID(s string) bool {
	return validOID(s)
}

// Tree returns every entry below the folder dir, at any depth: files, links and submodules,
// never the folders themselves. Paths are those of the repository.
func (s *Snapshot) Tree(ctx context.Context, dir string) ([]Entry, error) {
	if s == nil {
		return nil, nil
	}
	if err := checkPath(dir); err != nil {
		return nil, err
	}
	return s.g.lsTree(ctx, s.Commit, dir+"/", true)
}

// Entry returns the entry at the path p: a file, a link, a submodule or a folder (Type tree).
// ErrNotFound when the commit has nothing there.
func (s *Snapshot) Entry(ctx context.Context, p string) (Entry, error) {
	if s == nil {
		return Entry{}, ErrNotFound
	}
	if err := checkPath(p); err != nil {
		return Entry{}, err
	}
	entries, err := s.g.lsTree(ctx, s.Commit, p, false)
	if err != nil {
		return Entry{}, err
	}
	for _, e := range entries {
		if e.Path == p {
			return e, nil
		}
	}
	return Entry{}, fmt.Errorf("%s: %w", p, ErrNotFound)
}

// Describe returns the commits with parent, author, date, subject and trailers, without their
// changes. ErrNotFound if the repository lacks one of them.
func (s *Snapshot) Describe(ctx context.Context, commits []string) ([]LogEntry, error) {
	out := make([]LogEntry, 0, len(commits))
	for _, c := range commits {
		if !validOID(c) {
			return nil, ErrNotFound
		}
		out = append(out, LogEntry{Commit: c})
	}
	if s == nil {
		return out, nil
	}
	if err := s.describe(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// ReadEntry reads the content of a regular file that Tree or List returned, of at most
// MaxFileBytes. Links, submodules and folders are refused.
func (s *Snapshot) ReadEntry(ctx context.Context, e Entry) ([]byte, error) {
	if s == nil {
		return nil, ErrNotFound
	}
	if e.Type != "blob" || (e.Mode != "100644" && e.Mode != "100755") || !validOID(e.OID) {
		return nil, fmt.Errorf("%s: %w", e.Path, ErrNotRegular)
	}
	return s.g.catBlob(ctx, e.OID, MaxFileBytes)
}

// Draft writes the tree of parent with the edit applied and a commit of it with parent as its
// only parent, and returns the commit. No ref names it: it is the state a change would make, to
// be checked before the change is committed (D-183). Git removes such objects in time by itself.
func (r *Repo) Draft(ctx context.Context, parent string, e Edit) (string, error) {
	if !validOID(parent) {
		return "", ErrNotFound
	}
	tree, err := r.buildTree(ctx, parent, e)
	if err != nil {
		return "", err
	}
	now := r.now()
	return r.commitTree(ctx, tree, parent, "draft\n", Committer, now, now)
}

// LogEntry is one commit of the history of a folder.
type LogEntry struct {
	Commit  string    `json:"commit"`
	Parent  string    `json:"parent,omitempty"` // the first parent; "" for the first commit
	Author  string    `json:"author"`
	At      time.Time `json:"at"`
	Subject string    `json:"subject"`
	Action  string    `json:"action,omitempty"`  // Rosdock-Action of the message
	Trigger string    `json:"trigger,omitempty"` // Rosdock-Trigger of the message
	// Changes are the files below the folder that the commit changed, against its first parent.
	Changes []Diff `json:"changes"`
}

// Bounds of reading the history.
const (
	maxLogOutput  = 16 << 20
	maxLogEntries = 100
)

// Log returns the commits up to this one that changed something below the folder dir, the newest
// first, after skipping skip of them and at most limit (1 to 100), with the files each changed.
func (s *Snapshot) Log(ctx context.Context, dir string, skip, limit int) ([]LogEntry, error) {
	if s == nil {
		return []LogEntry{}, nil
	}
	if err := checkPath(dir); err != nil {
		return nil, err
	}
	if skip < 0 || limit < 1 || limit > maxLogEntries {
		return nil, errors.New("repo: log: skip or limit out of range")
	}
	raw, err := s.g.run(ctx, call{args: []string{"log", "-z", "--no-renames", "--no-textconv", "--no-ext-diff", "--name-status", "--format=%x01%H",
		"--skip=" + strconv.Itoa(skip), "--max-count=" + strconv.Itoa(limit), "--end-of-options", s.Commit, "--", dir + "/"}, maxOut: maxLogOutput})
	if err != nil {
		return nil, err
	}
	out, err := parseLog(raw)
	if err != nil {
		return nil, err
	}
	if err := s.describe(ctx, out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []LogEntry{}
	}
	return out, nil
}

// Count returns how many commits up to this one changed something below the folder dir.
func (s *Snapshot) Count(ctx context.Context, dir string) (int, error) {
	if s == nil {
		return 0, nil
	}
	if err := checkPath(dir); err != nil {
		return 0, err
	}
	out, err := s.g.run(ctx, call{args: []string{"rev-list", "--count", "--end-of-options", s.Commit, "--", dir + "/"}})
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || n < 0 {
		return 0, errors.New("git rev-list: unexpected count")
	}
	return n, nil
}

// Changes returns the commit with the files below the folder dir that it changed against its
// first parent. ErrNotFound if the repository does not have the commit.
func (s *Snapshot) Changes(ctx context.Context, dir string) (LogEntry, error) {
	if s == nil {
		return LogEntry{}, ErrNotFound
	}
	if err := checkPath(dir); err != nil {
		return LogEntry{}, err
	}
	entries := []LogEntry{{Commit: s.Commit}}
	if err := s.describe(ctx, entries); err != nil {
		return LogEntry{}, err
	}
	e := entries[0]
	args := []string{"diff-tree", "-r", "-z", "--no-renames", "--no-textconv", "--no-ext-diff", "--name-status"}
	if e.Parent == "" {
		args = append(args, "--root", "--end-of-options", s.Commit, "--", dir+"/")
	} else {
		args = append(args, "--end-of-options", e.Parent, s.Commit, "--", dir+"/")
	}
	out, err := s.g.run(ctx, call{args: args, maxOut: 16 << 20})
	if err != nil {
		return LogEntry{}, err
	}
	if e.Parent == "" {
		if first, rest, ok := bytes.Cut(out, []byte{0}); ok && validOID(string(first)) {
			out = rest // --root prints the commit first
		}
	}
	if e.Changes, err = nameStatus(out); err != nil {
		return LogEntry{}, err
	}
	return e, nil
}

// describe fills in the parent, author, date, subject and trailers of each entry, with one call
// of git. The fields are separated by NUL, which no commit message holds.
func (s *Snapshot) describe(ctx context.Context, entries []LogEntry) error {
	if len(entries) == 0 {
		return nil
	}
	const fields = 7
	args := []string{"show", "-s", "-z", "--no-notes",
		"--format=%H%x00%P%x00%an%x00%at%x00%s%x00%(trailers:key=Rosdock-Action,valueonly,separator=%x20)%x00%(trailers:key=Rosdock-Trigger,valueonly,separator=%x20)",
		"--end-of-options"}
	for _, e := range entries {
		args = append(args, e.Commit)
	}
	out, err := s.g.run(ctx, call{args: args, maxOut: maxLogOutput})
	if exitCode(err) == 128 {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	parts := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	if len(parts) != fields*len(entries) {
		return errors.New("git show: unexpected output")
	}
	for i := range entries {
		f := parts[i*fields : (i+1)*fields]
		if f[0] != entries[i].Commit {
			return errors.New("git show: unexpected commit")
		}
		parent, _, _ := strings.Cut(f[1], " ")
		if parent != "" && !validOID(parent) {
			return errors.New("git show: unexpected parent")
		}
		at, err := strconv.ParseInt(f[3], 10, 64)
		if err != nil {
			return errors.New("git show: unexpected date")
		}
		entries[i].Parent, entries[i].Author, entries[i].At = parent, f[2], time.Unix(at, 0).UTC()
		entries[i].Subject = f[4]
		entries[i].Action, entries[i].Trigger = oneLine(f[5]), oneLine(f[6])
		if entries[i].Changes == nil {
			entries[i].Changes = []Diff{}
		}
	}
	return nil
}

// parseLog reads the output of git log -z --name-status --format=%x01%H by position: a commit
// where a status is due, then pairs of status and path. A path is taken as it is, so a path the
// remote put a \x01 into cannot start a commit of its own; such a change is left out, as no file
// of a stack has a control character in its name.
func parseLog(raw []byte) ([]LogEntry, error) {
	var out []LogEntry
	tokens := bytes.Split(raw, []byte{0})
	for i := 0; i < len(tokens); i++ {
		t := bytes.TrimLeft(tokens[i], "\n")
		if len(t) == 0 {
			continue
		}
		if t[0] == 1 {
			if !validOID(string(t[1:])) {
				return nil, errors.New("git log: unexpected output")
			}
			out = append(out, LogEntry{Commit: string(t[1:]), Changes: []Diff{}})
			continue
		}
		if len(out) == 0 || !validStatus(t) || i+1 >= len(tokens) || len(tokens[i+1]) == 0 {
			return nil, errors.New("git log: unexpected output")
		}
		i++
		p := tokens[i]
		if bytes.IndexByte(p, 1) >= 0 {
			continue
		}
		last := &out[len(out)-1]
		last.Changes = append(last.Changes, Diff{Status: string(t[:1]), Path: string(p)})
	}
	return out, nil
}

// validStatus reports whether t is a status of --name-status: a capital letter, perhaps with a
// score.
func validStatus(t []byte) bool {
	if len(t) == 0 || t[0] < 'A' || t[0] > 'Z' {
		return false
	}
	for _, c := range t[1:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// nameStatus reads the pairs of status and path of --name-status -z.
func nameStatus(out []byte) ([]Diff, error) {
	diffs := []Diff{}
	if len(out) == 0 {
		return diffs, nil
	}
	parts := bytes.Split(bytes.TrimSuffix(out, []byte{0}), []byte{0})
	if len(parts)%2 != 0 {
		return nil, errors.New("git: unexpected list of changes")
	}
	for i := 0; i < len(parts); i += 2 {
		st := string(parts[i])
		if len(st) == 0 {
			return nil, errors.New("git: unexpected list of changes")
		}
		diffs = append(diffs, Diff{Status: st[:1], Path: string(parts[i+1])})
	}
	return diffs, nil
}

// Deleted returns, for each file below the folder dir that a commit up to this one deleted and
// that this one does not have, the latest commit that deleted it: what the editor can restore.
// One call of git for the whole folder.
func (s *Snapshot) Deleted(ctx context.Context, dir string) (map[string]string, error) {
	out := map[string]string{}
	if s == nil {
		return out, nil
	}
	if err := checkPath(dir); err != nil {
		return nil, err
	}
	// --name-status, not --name-only: the status between the paths keeps a path from being read
	// as a commit (parseLog).
	raw, err := s.g.run(ctx, call{args: []string{"log", "-z", "--format=%x01%H", "--diff-filter=D", "--name-status", "--no-renames",
		"--end-of-options", s.Commit, "--", dir + "/"}, maxOut: maxAddedOutput})
	if err != nil {
		return nil, err
	}
	entries, err := parseLog(raw)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		for _, d := range e.Changes {
			if d.Status == Deleted && out[d.Path] == "" { // newest first: the latest deletion wins
				out[d.Path] = e.Commit
			}
		}
	}
	if len(out) == 0 {
		return out, nil
	}
	now, err := s.Tree(ctx, dir)
	if err != nil {
		return nil, err
	}
	for _, e := range now {
		delete(out, e.Path) // there again
	}
	return out, nil
}
