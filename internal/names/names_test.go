package names

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var stackPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

func TestStack(t *testing.T) {
	valid := []string{"a", "0", "web", "my-app_2", "a" + strings.Repeat("b", 62)}
	for _, n := range valid {
		if err := Stack(n); err != nil {
			t.Errorf("Stack(%q) = %v, want nil", n, err)
		}
	}
	invalid := []string{
		"", "rosdock", "Web", "-web", "_web", "web.app", "web app", "web/app", "../web", "..",
		".", "web\x00", "wéb", "a" + strings.Repeat("b", 63), "web\n", "ＷEB",
	}
	for _, n := range invalid {
		err := Stack(n)
		if err == nil {
			t.Errorf("Stack(%q) = nil, want error", n)
			continue
		}
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("Stack(%q) error %v does not wrap ErrInvalid", n, err)
		}
		if n != "" && n != ReservedStack && strings.Contains(err.Error(), n) {
			t.Errorf("Stack(%q) error repeats the name: %v", n, err)
		}
	}
}

func TestAgent(t *testing.T) {
	label63 := strings.Repeat("a", 63)
	long := strings.Repeat(label63+".", 3) + strings.Repeat("b", 61) // 253 characters
	valid := []string{"a", "host1", "pi-4.home.example", "0", "1-2", label63, long}
	for _, n := range valid {
		if err := Agent(n); err != nil {
			t.Errorf("Agent(%q) = %v, want nil", n, err)
		}
	}
	invalid := []string{
		"", "Host", "host.", ".host", "a..b", "-a", "a-", "a.-b.c", "a_b", "a b", "a/b", "..",
		label63 + "a", long + "b", "hóst", "host\n", "_server",
	}
	for _, n := range invalid {
		err := Agent(n)
		if err == nil {
			t.Errorf("Agent(%q) = nil, want error", n)
			continue
		}
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("Agent(%q) error %v does not wrap ErrInvalid", n, err)
		}
	}
}

func FuzzStack(f *testing.F) {
	for _, s := range []string{"web", "rosdock", "../x", "a-b_c", "", "A", "x/y", "\x00"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		err := Stack(s)
		want := stackPattern.MatchString(s) && s != ReservedStack
		if (err == nil) != want {
			t.Fatalf("Stack(%q) = %v, pattern says valid=%v", s, err, want)
		}
		if err == nil && (!filepath.IsLocal(s) || strings.ContainsAny(s, `/\.`)) {
			t.Fatalf("Stack(%q) accepted a name that is not a single local path element", s)
		}
	})
}

func FuzzAgent(f *testing.F) {
	for _, s := range []string{"host", "a.b.c", "..", "a-", "Host", "", "x/y", "a..b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if Agent(s) != nil {
			return
		}
		if len(s) > maxAgentLen || !filepath.IsLocal(s) || strings.ContainsAny(s, `/\`) {
			t.Fatalf("Agent(%q) accepted an unsafe name", s)
		}
		for _, label := range strings.Split(s, ".") {
			if label == "" || len(label) > maxLabelLen || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
				t.Fatalf("Agent(%q) accepted an invalid label %q", s, label)
			}
			for _, c := range []byte(label) {
				if !isLowerAlnum(c) && c != '-' {
					t.Fatalf("Agent(%q) accepted byte %q", s, c)
				}
			}
		}
	})
}
