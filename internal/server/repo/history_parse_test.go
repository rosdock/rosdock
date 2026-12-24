package repo

import (
	"strings"
	"testing"
)

// The output of git log is read by position: a path with \x01 and the ID of a commit in it,
// which a remote can put into a tree, starts no commit of its own and is left out.
func TestParseLog(t *testing.T) {
	a, b, fake := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("f", 40)
	raw := "\x01" + a + "\x00\x00M\x00h/s/compose.yaml\x00A\x00h/s/x\x01" + fake + "\x00D\x00h/s/gone.txt\x00" +
		"\x01" + b + "\x00\nD\x00h/s/old.txt\x00"
	got, err := parseLog([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Commit != a || got[1].Commit != b {
		t.Fatalf("commits: %+v", got)
	}
	if c := got[0].Changes; len(c) != 2 || c[0] != (Diff{Status: Modified, Path: "h/s/compose.yaml"}) || c[1] != (Diff{Status: Deleted, Path: "h/s/gone.txt"}) {
		t.Errorf("first: %+v", c)
	}
	if c := got[1].Changes; len(c) != 1 || c[0] != (Diff{Status: Deleted, Path: "h/s/old.txt"}) {
		t.Errorf("second: %+v", c)
	}
	for name, bad := range map[string]string{
		"status first":  "M\x00a\x00",
		"bad commit":    "\x01xyz\x00",
		"bad status":    "\x01" + a + "\x00mm\x00a\x00",
		"path missing":  "\x01" + a + "\x00M\x00",
		"empty path":    "\x01" + a + "\x00M\x00\x00",
		"path as start": "\x01" + a + "\x00M\x00" + "\x01" + b,
	} {
		if got, err := parseLog([]byte(bad)); err == nil && name != "path as start" {
			t.Errorf("%s: %+v", name, got)
		} else if name == "path as start" && (err != nil || len(got) != 1 || len(got[0].Changes) != 0) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
}
