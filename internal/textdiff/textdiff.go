// Package textdiff compares two texts line by line, for a person to read: what a file on a host
// holds against what the repository would write over it (O-17). It finds the fewest lines to
// delete and add (Myers, "An O(ND) difference algorithm") up to a bound; past it, the part
// between the lines both texts begin and end with counts as replaced as a whole. A part that is
// only deleted or only added needs no search and is exact, however long.
package textdiff

import "strings"

// Kinds of a line.
const (
	Same = " " // in both texts
	Del  = "-" // only in the old text
	Add  = "+" // only in the new text
)

// MaxEdits bounds the lines deleted and added that a comparison looks for; past it, it gives
// up and replaces the middle as a whole. Memory grows with its square.
const MaxEdits = 1000

// Context is the number of unchanged lines shown around a change.
const Context = 3

// MaxLines bounds the lines a difference holds, so that a file of many short lines does not
// become a page too long to show; past it, the rest is cut off.
const MaxLines = 5000

// Line is one line of a comparison.
type Line struct {
	Op   string `json:"op"`
	Text string `json:"text"` // without its line break
	// Old and New are the numbers of the line in the old and the new text, from 1; 0 where the
	// line is not in that text.
	Old int `json:"old,omitzero"`
	New int `json:"new,omitzero"`
	// NoEOL: the last line of its text, which ends without a line break.
	NoEOL bool `json:"no_eol,omitzero"`
	// Hidden: the text is left out, as it may hold a password (set by the caller).
	Hidden bool `json:"hidden,omitzero"`
}

// Hunk is a run of changes with the unchanged lines around them.
type Hunk struct {
	Lines []Line `json:"lines"`
}

// Diff is the result of a comparison.
type Diff struct {
	Hunks []Hunk `json:"hunks"`
	// Replaced: the search gave up past MaxEdits; the middle is shown as deleted and added
	// whole. A middle only deleted or only added is exact and not replaced.
	Replaced bool `json:"replaced,omitzero"`
	// Cut: more than MaxLines lines; those after them are left out.
	Cut bool `json:"cut,omitzero"`
}

// Equal reports whether the texts are the same.
func (d Diff) Equal() bool { return len(d.Hunks) == 0 }

// Compare compares old with new.
func Compare(old, new string) Diff {
	return compare(old, new, MaxEdits, MaxLines)
}

func compare(old, new string, maxEdits, maxLines int) Diff {
	a, b := lines(old), lines(new)
	// The lines both begin and end with need no search.
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	mid, ok := myers(a[pre:len(a)-suf], b[pre:len(b)-suf], maxEdits)
	ops := make([]string, 0, pre+len(mid)+suf)
	for range pre {
		ops = append(ops, Same)
	}
	ops = append(ops, mid...)
	for range suf {
		ops = append(ops, Same)
	}
	return cut(Diff{Hunks: hunks(a, b, ops), Replaced: !ok}, maxLines)
}

// cut keeps the first most lines of d.
func cut(d Diff, most int) Diff {
	n := 0
	for i, h := range d.Hunks {
		if n+len(h.Lines) > most {
			if rest := most - n; rest > 0 {
				d.Hunks[i].Lines = h.Lines[:rest:rest]
				i++
			}
			d.Hunks, d.Cut = d.Hunks[:i:i], true
			return d
		}
		n += len(h.Lines)
	}
	return d
}

// lines returns the lines of s, each with its line break; the last may have none.
func lines(s string) []string {
	if s == "" {
		return nil
	}
	out := strings.SplitAfter(s, "\n")
	if out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

// myers returns the operations that turn a into b with the fewest deletions and additions, or,
// past maxEdits of them, all of a deleted and all of b added, and false.
func myers(a, b []string, maxEdits int) ([]string, bool) {
	n, m := len(a), len(b)
	if n == 0 || m == 0 {
		return replace(n, m), true
	}
	limit := min(maxEdits, n+m)
	off := limit + 1
	v := make([]int, 2*limit+3)
	// trace[d] holds the furthest x of every diagonal k from -d to d after step d.
	var trace [][]int
	for d := 0; d <= limit; d++ {
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || k != d && v[off+k-1] < v[off+k+1] {
				x = v[off+k+1] // down: a line of b added
			} else {
				x = v[off+k-1] + 1 // right: a line of a deleted
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[off+k] = x
			if x >= n && y >= m {
				return backtrack(trace, d, n, m), true
			}
		}
		trace = append(trace, append([]int(nil), v[off-d:off+d+1]...))
	}
	return replace(n, m), false
}

// backtrack follows the steps of myers back from the end, which step d reached.
func backtrack(trace [][]int, d, x, y int) []string {
	var rev []string
	for ; d > 0; d-- {
		prev := trace[d-1] // index k+(d-1)
		at := func(k int) int { return prev[k+d-1] }
		k := x - y
		var pk int
		if k == -d || k != d && at(k-1) < at(k+1) {
			pk = k + 1
		} else {
			pk = k - 1
		}
		px := at(pk)
		py := px - pk
		for x > px && y > py {
			rev = append(rev, Same)
			x--
			y--
		}
		if x == px {
			rev = append(rev, Add)
			y--
		} else {
			rev = append(rev, Del)
			x--
		}
	}
	for x > 0 && y > 0 {
		rev = append(rev, Same)
		x--
		y--
	}
	out := make([]string, len(rev))
	for i, op := range rev {
		out[len(rev)-1-i] = op
	}
	return out
}

// replace deletes n lines and adds m.
func replace(n, m int) []string {
	out := make([]string, 0, n+m)
	for range n {
		out = append(out, Del)
	}
	for range m {
		out = append(out, Add)
	}
	return out
}

// hunks groups the operations into runs of changes with Context unchanged lines around each;
// runs at most twice that apart join, so that two hunks never share a line.
func hunks(a, b []string, ops []string) []Hunk {
	all := make([]Line, 0, len(ops))
	i, j := 0, 0
	for _, op := range ops {
		switch op {
		case Same:
			all = append(all, line(op, a[i], i+1, j+1, i == len(a)-1))
			i++
			j++
		case Del:
			all = append(all, line(op, a[i], i+1, 0, i == len(a)-1))
			i++
		default:
			all = append(all, line(op, b[j], 0, j+1, j == len(b)-1))
			j++
		}
	}
	var out []Hunk
	for k := 0; k < len(all); {
		if all[k].Op == Same {
			k++
			continue
		}
		start := max(0, k-Context)
		end := k
		for end < len(all) {
			if all[end].Op != Same {
				end++
				continue
			}
			run := end
			for run < len(all) && all[run].Op == Same {
				run++
			}
			if run == len(all) || run-end > 2*Context {
				end = min(end+Context, len(all))
				break
			}
			end = run
		}
		out = append(out, Hunk{Lines: all[start:end]})
		k = end
	}
	if out == nil {
		out = []Hunk{}
	}
	return out
}

func line(op, s string, old, new int, last bool) Line {
	text, eol := strings.CutSuffix(s, "\n")
	return Line{Op: op, Text: text, Old: old, New: new, NoEOL: last && !eol}
}
