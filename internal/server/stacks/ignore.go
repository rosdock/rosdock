package stacks

import (
	"bytes"
	"path"
	"strings"
	"unicode/utf8"
)

// The file .rosdockignore in the folder of a stack in the repository lists files of the host
// that do not belong into the repository (prompt 6.4, D-161): one path or pattern per line,
// relative to the folder of the stack. * and ? stand for any characters within one part of the
// path, \ makes the next character plain, # starts a comment. A line that names a folder names
// everything in it.

// Bounds of a .rosdockignore: what lies beyond them counts for nothing.
const (
	MaxIgnoreLines = 500
	maxIgnoreLine  = 512
)

// Ignore is a parsed .rosdockignore.
type Ignore struct {
	patterns []string
}

// ParseIgnore reads a .rosdockignore. Lines that are no valid pattern are skipped.
func ParseIgnore(b []byte) Ignore {
	var out Ignore
	for line := range bytes.SplitSeq(b, []byte{'\n'}) {
		if len(out.patterns) >= MaxIgnoreLines {
			break
		}
		s := strings.TrimSpace(strings.TrimSuffix(string(line), "\r"))
		if s == "" || strings.HasPrefix(s, "#") || len(s) > maxIgnoreLine || !utf8.ValidString(s) {
			continue
		}
		s = strings.TrimSuffix(strings.TrimPrefix(s, "./"), "/")
		if _, err := path.Match(s, ""); err != nil || s == "" {
			continue
		}
		out.patterns = append(out.patterns, s)
	}
	return out
}

// Match reports whether the file p of the stack is ignored: a line names it or one of its
// folders.
func (i Ignore) Match(p string) bool {
	for _, pat := range i.patterns {
		for x := p; x != "." && x != "/" && x != ""; x = path.Dir(x) {
			if ok, _ := path.Match(pat, x); ok {
				return true
			}
		}
	}
	return false
}

// Empty reports whether nothing is ignored.
func (i Ignore) Empty() bool { return len(i.patterns) == 0 }

// AppendIgnore returns the .rosdockignore old with a line for each path that it does not ignore
// yet. Characters that a pattern treats specially are escaped, so that a line names exactly
// its path.
func AppendIgnore(old []byte, paths []string) []byte {
	cur := ParseIgnore(old)
	out := bytes.Clone(old)
	for _, p := range paths {
		if cur.Match(p) {
			continue
		}
		if len(out) > 0 && out[len(out)-1] != '\n' {
			out = append(out, '\n')
		}
		line := escapePattern(p)
		out = append(out, line...)
		out = append(out, '\n')
		cur.patterns = append(cur.patterns, line)
	}
	return out
}

func escapePattern(p string) string {
	var b strings.Builder
	for i, r := range p {
		switch {
		case strings.ContainsRune(`*?[]\`, r), r == '#' && i == 0:
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
