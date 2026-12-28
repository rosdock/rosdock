package textdiff

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

// render writes the hunks in the form of a unified diff without headers, for the tests.
func render(d Diff) string {
	var b strings.Builder
	for i, h := range d.Hunks {
		if i > 0 {
			b.WriteString("@@\n")
		}
		for _, l := range h.Lines {
			fmt.Fprintf(&b, "%s%s %d/%d", l.Op, l.Text, l.Old, l.New)
			if l.NoEOL {
				b.WriteString(" noeol")
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

func TestCompare(t *testing.T) {
	for _, c := range []struct{ name, old, new, want string }{
		{"equal", "a\nb\n", "a\nb\n", ""},
		{"both empty", "", "", ""},
		{"from nothing", "", "a\nb\n", "+a 0/1\n+b 0/2\n"},
		{"to nothing", "a\n", "", "-a 1/0\n"},
		{"one line changed", "a\nb\nc\n", "a\nB\nc\n", " a 1/1\n-b 2/0\n+B 0/2\n c 3/3\n"},
		{"line break at the end", "a\nb", "a\nb\n", " a 1/1\n-b 2/0 noeol\n+b 0/2\n"},
		{"added in the middle", "1\n2\n3\n4\n5\n6\n7\n8\n9\n", "1\n2\n3\n4\nx\n5\n6\n7\n8\n9\n",
			" 2 2/2\n 3 3/3\n 4 4/4\n+x 0/5\n 5 5/6\n 6 6/7\n 7 7/8\n"},
		{"two hunks", "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n", "x\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\ny\n",
			"-1 1/0\n+x 0/1\n 2 2/2\n 3 3/3\n 4 4/4\n@@\n 9 9/9\n 10 10/10\n 11 11/11\n-12 12/0\n+y 0/12\n"},
		{"close changes join", "1\n2\n3\n4\n5\n6\n7\n8\n", "x\n2\n3\n4\n5\n6\n7\ny\n",
			"-1 1/0\n+x 0/1\n 2 2/2\n 3 3/3\n 4 4/4\n 5 5/5\n 6 6/6\n 7 7/7\n-8 8/0\n+y 0/8\n"},
		{"carriage return stays", "a\r\n", "a\n", "-a\r 1/0\n+a 0/1\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := Compare(c.old, c.new)
			if got := render(d); got != c.want {
				t.Errorf("got\n%s\nwant\n%s", got, c.want)
			}
			if d.Replaced || d.Equal() != (c.want == "") || d.Hunks == nil {
				t.Errorf("replaced %v, equal %v, hunks nil %v", d.Replaced, d.Equal(), d.Hunks == nil)
			}
		})
	}
}

func TestReplacedPastTheBound(t *testing.T) {
	d := compare("a\nb\nc\nd\n", "1\nb\n2\nd\n", 2, MaxLines)
	if !d.Replaced {
		t.Fatal("not replaced past the bound")
	}
	if got, want := render(d), "-a 1/0\n-b 2/0\n-c 3/0\n+1 0/1\n+b 0/2\n+2 0/3\n d 4/4\n"; got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if d := compare("a\nb\nc\nd\n", "1\nb\n2\nd\n", 4, MaxLines); d.Replaced {
		t.Fatal("replaced within the bound")
	}
}

// lcs is the length of the longest common subsequence, the slow way.
func lcs(a, b []string) int {
	t := make([][]int, len(a)+1)
	for i := range t {
		t[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				t[i][j] = t[i+1][j+1] + 1
			} else {
				t[i][j] = max(t[i+1][j], t[i][j+1])
			}
		}
	}
	return t[0][0]
}

// check proves that the operations of myers turn a into b, with the fewest edits when ok.
func check(t *testing.T, a, b []string, ops []string, ok bool) {
	t.Helper()
	var gotA, gotB []string
	i, j, edits := 0, 0, 0
	for _, op := range ops {
		switch op {
		case Same:
			if i >= len(a) || j >= len(b) || a[i] != b[j] {
				t.Fatalf("same where the lines differ: %q %q %v", a, b, ops)
			}
			gotA, gotB = append(gotA, a[i]), append(gotB, b[j])
			i++
			j++
		case Del:
			gotA = append(gotA, a[i])
			i++
			edits++
		case Add:
			gotB = append(gotB, b[j])
			j++
			edits++
		}
	}
	if strings.Join(gotA, "") != strings.Join(a, "") || strings.Join(gotB, "") != strings.Join(b, "") {
		t.Fatalf("the operations do not give the texts: %q %q %v", a, b, ops)
	}
	if ok && edits != len(a)+len(b)-2*lcs(a, b) {
		t.Fatalf("%d edits, want %d: %q %q %v", edits, len(a)+len(b)-2*lcs(a, b), a, b, ops)
	}
}

// checkHunks proves that the hunks hold every change once, in order, with the right numbers,
// and at most Context unchanged lines at their ends: walked over both texts, the hunks and the
// unchanged lines between them give the old text and the new one, line by line.
func checkHunks(t *testing.T, old, new string, d Diff) {
	t.Helper()
	a, b := lines(old), lines(new)
	i, j := 0, 0          // lines of a and of b walked so far
	same := func(n int) { // n unchanged lines outside the hunks
		t.Helper()
		if n < 0 || i+n > len(a) || j+n > len(b) {
			t.Fatalf("a gap of %d lines at old %d, new %d", n, i+1, j+1)
		}
		for k := range n {
			if a[i+k] != b[j+k] {
				t.Fatalf("old line %d and new line %d differ outside the hunks", i+k+1, j+k+1)
			}
		}
		i, j = i+n, j+n
	}
	changes := 0
	for _, h := range d.Hunks {
		if len(h.Lines) == 0 {
			t.Fatal("an empty hunk")
		}
		lead := 0
		for lead < len(h.Lines) && h.Lines[lead].Op == Same {
			lead++
		}
		trail := 0
		for trail < len(h.Lines) && h.Lines[len(h.Lines)-1-trail].Op == Same {
			trail++
		}
		if lead > Context || trail > Context || lead == len(h.Lines) {
			t.Fatalf("a hunk with %d and %d unchanged lines around it: %+v", lead, trail, h)
		}
		// The hunk begins where its first line of each text is; a text with no line in it
		// leaves a gap as long as the other.
		gap := -1
		for _, l := range h.Lines {
			if l.Old > 0 {
				gap = l.Old - 1 - i
				break
			}
			if l.New > 0 {
				gap = l.New - 1 - j
				break
			}
		}
		same(gap)
		for _, l := range h.Lines {
			switch l.Op {
			case Same:
				if l.Old != i+1 || l.New != j+1 || i >= len(a) || j >= len(b) || a[i] != b[j] || l.Text != strings.TrimSuffix(a[i], "\n") {
					t.Fatalf("bad unchanged line %+v at old %d, new %d", l, i+1, j+1)
				}
				checkEOL(t, l, a, i)
				i, j = i+1, j+1
			case Del:
				if l.Old != i+1 || l.New != 0 || i >= len(a) || l.Text != strings.TrimSuffix(a[i], "\n") {
					t.Fatalf("bad deleted line %+v at old %d", l, i+1)
				}
				checkEOL(t, l, a, i)
				i++
				changes++
			case Add:
				if l.New != j+1 || l.Old != 0 || j >= len(b) || l.Text != strings.TrimSuffix(b[j], "\n") {
					t.Fatalf("bad added line %+v at new %d", l, j+1)
				}
				checkEOL(t, l, b, j)
				j++
				changes++
			default:
				t.Fatalf("a line with op %q", l.Op)
			}
		}
	}
	if len(a)-i != len(b)-j {
		t.Fatalf("after the hunks %d old and %d new lines are left", len(a)-i, len(b)-j)
	}
	same(len(a) - i)
	switch ops, ok := myers(a, b, MaxEdits); {
	case d.Replaced:
	case ok:
		want := 0
		for _, op := range ops {
			if op != Same {
				want++
			}
		}
		if changes != want {
			t.Fatalf("%d changes in the hunks, want %d", changes, want)
		}
	// Over the whole files the search gives up past MaxEdits; Compare first leaves out the lines
	// both files begin and end with, which belong to some shortest diff. Its search then gives up
	// too, unless one side of the middle is empty: only deleted or only added, the fewest
	// changes there are.
	default:
		if want := max(len(a)-len(b), len(b)-len(a)); changes != want {
			t.Fatalf("%d changes, want %d (only deleted or only added)", changes, want)
		}
	}
}

// checkEOL: only the last line of a text without a line break says so.
func checkEOL(t *testing.T, l Line, text []string, k int) {
	t.Helper()
	if want := k == len(text)-1 && !strings.HasSuffix(text[k], "\n"); l.NoEOL != want {
		t.Fatalf("line %+v: no_eol %v, want %v", l, l.NoEOL, want)
	}
}

func TestMyersMinimal(t *testing.T) {
	alphabet := []string{"a\n", "b\n", "c\n"}
	// Every pair of texts of up to five lines over three letters.
	var all [][]string
	var gen func(prefix []string)
	gen = func(prefix []string) {
		all = append(all, append([]string(nil), prefix...))
		if len(prefix) == 5 {
			return
		}
		for _, l := range alphabet {
			gen(append(prefix, l))
		}
	}
	gen(nil)
	for i, a := range all {
		for j, b := range all {
			if (i*31+j)%7 != 0 { // a seventh of the pairs is enough
				continue
			}
			ops, ok := myers(a, b, MaxEdits)
			if !ok {
				t.Fatal("bound reached")
			}
			check(t, a, b, ops, true)
		}
	}
}

func FuzzCompare(f *testing.F) {
	f.Add("a\nb\nc\n", "a\nc\nd\n", 3)
	f.Add("", "x", 1)
	f.Add("1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n", "1\n2\nx\n4\n5\n6\n7\n8\ny\n10", 0)
	f.Fuzz(func(t *testing.T, old, new string, bound int) {
		if len(old) > 4000 || len(new) > 4000 {
			return
		}
		bound = bound%50 + 1
		if bound < 1 {
			bound += 50
		}
		a, b := lines(old), lines(new)
		ops, ok := myers(a, b, bound)
		check(t, a, b, ops, ok)
		// Without the cut, so that every change is in the hunks; TestCut checks the cut.
		d := compare(old, new, MaxEdits, math.MaxInt)
		checkHunks(t, old, new, d)
		if d.Equal() != (old == new) {
			t.Fatalf("equal %v for %q and %q", d.Equal(), old, new)
		}
	})
}

// A large file that differs on every line gives up at the bound, quickly and within memory.
func TestLargeReplaced(t *testing.T) {
	var a, b strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&a, "old line %d\n", i)
		fmt.Fprintf(&b, "new line %d\n", i)
	}
	d := Compare(a.String(), b.String())
	if !d.Replaced || !d.Cut || len(d.Hunks) != 1 || len(d.Hunks[0].Lines) != MaxLines {
		t.Fatalf("replaced %v, cut %v, %d hunks", d.Replaced, d.Cut, len(d.Hunks))
	}
	if l := d.Hunks[0].Lines[MaxLines-1]; l.Op != Del || l.Old != MaxLines {
		t.Fatalf("last line %+v", l)
	}
}

func TestCut(t *testing.T) {
	h := func(n int) Hunk { return Hunk{Lines: make([]Line, n)} }
	for _, c := range []struct {
		hunks []int
		most  int
		want  []int
		cut   bool
	}{
		{[]int{3, 4}, 7, []int{3, 4}, false},
		{[]int{3, 4}, 6, []int{3, 3}, true},
		{[]int{3, 4}, 3, []int{3}, true},
		{[]int{3, 4}, 2, []int{2}, true},
		{[]int{3, 4}, 0, []int{}, true},
		{[]int{}, 0, []int{}, false},
	} {
		d := Diff{Hunks: []Hunk{}}
		for _, n := range c.hunks {
			d.Hunks = append(d.Hunks, h(n))
		}
		got := cut(d, c.most)
		var sizes []int
		for _, x := range got.Hunks {
			sizes = append(sizes, len(x.Lines))
		}
		if got.Cut != c.cut || !slices.Equal(sizes, c.want) || got.Hunks == nil {
			t.Errorf("%v at %d: %v cut %v", c.hunks, c.most, sizes, got.Cut)
		}
	}
}
